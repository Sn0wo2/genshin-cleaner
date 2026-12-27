package cleaner

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"unsafe"

	"github.com/Sn0wo2/genshin-cleaner/internal/game"
	"github.com/Sn0wo2/genshin-cleaner/internal/storage"
	"github.com/hashicorp/go-version"
	"golang.org/x/sys/windows"
)

type Action string

const (
	Duplicates   Action = "duplicates"
	Dedupe       Action = "dedupe"
	Hardlinks    Action = "hardlinks"
	Detach       Action = "detach"
	Folders      Action = "folders"
	LinkFolder   Action = "link-folder"
	Compressible Action = "compressible"
	Compressed   Action = "compressed"
	Compress     Action = "compress"
	Decompress   Action = "decompress"
	Dry          Action = "dry"
	Verify       Action = "verify"
	Stubs        Action = "stubs"
	Linked       Action = "linked"
	Delete       Action = "delete"
	Stub         Action = "stub"
	Unstub       Action = "unstub"
	Link         Action = "link"
	Unlink       Action = "unlink"
)

func (a Action) Mutates() bool {
	switch a {
	case Dedupe, Detach, Delete, Stub, Unstub, Link, LinkFolder, Compress, Decompress, Unlink:
		return true
	case Dry, Verify, Stubs, Linked, Duplicates, Hardlinks, Folders, Compressible, Compressed:
		return false
	default:
		return false
	}
}

func (a Action) Validate(sel *Selection, linkDir string) error {
	if a.Mutates() && (sel == nil || (sel.Keep == nil && sel.Drop == nil)) {
		return errors.New("no selection given for mutating action")
	}

	if (a == Link || a == LinkFolder) && linkDir == "" {
		return errors.New("no link library given")
	}

	return nil
}

type Report struct {
	Manifests      *ManifestReport
	Rules          []Rule
	TotalItems     int
	TotalBytes     int64
	DoneItems      int
	FreedBytes     int64
	StubbedInstead int
	AlreadyLinked  int
	Failed         error
}

type Selection struct {
	Keep *[]string `json:"keep,omitempty"`
	Drop *[]string `json:"drop,omitempty"`
}

func Run(g game.Game, action Action, sel *Selection, linkDir string, progress func(force bool, filesDone, filesTotal int, doneBytes, totalBytes int64)) (Report, error) {
	if err := action.Validate(sel, linkDir); err != nil {
		return Report{}, err
	}

	if action.Mutates() || action == Verify {
		root, err := filepath.EvalSymlinks(g.Root)
		if err != nil {
			return Report{}, err
		}

		name := fmt.Sprintf("Global\\genshin-cleaner-%x", sha256.Sum256([]byte(strings.ToLower(root))))

		h, err := windows.CreateMutex(nil, false, windows.StringToUTF16Ptr(name))
		if h != 0 {
			defer func() { _ = windows.CloseHandle(h) }()
		}

		if errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
			return Report{}, errors.New("another inventory operation is running for this installation")
		}

		if err != nil {
			return Report{}, err
		}
	}

	type linkEntry struct {
		rel     string
		library string
		size    int64
		folder  bool
	}

	var lock *storage.Lock
	index := make(map[string]linkEntry)

	linkedTo := func(p, libPath string) bool {
		target, err := os.Readlink(p)
		if err != nil {
			return false
		}

		return strings.EqualFold(filepath.Clean(target), filepath.Clean(libPath))
	}

	inventoryName := func(name string) bool {
		name = strings.ToLower(name)
		if strings.Contains(name, ".fufu_orig") || strings.Contains(name, ".backup.") || strings.HasSuffix(name, "~") {
			return false
		}

		switch filepath.Ext(name) {
		case ".bak", ".tmp", ".old", ".orig", ".backup":
			return false
		}

		return strings.Contains(name, "_versions") || strings.HasPrefix(name, "versions_") || strings.HasSuffix(name, "pkg_version") || strings.Contains(name, "audio") && strings.Contains(name, "versions")
	}
	sparseStub := func(p string, info fs.FileInfo) (bool, error) {
		if info == nil || info.Size() == 0 || info.Mode().Perm()&0o200 != 0 {
			return false, nil
		}

		attr, ok := info.Sys().(*syscall.Win32FileAttributeData)
		if !ok || attr.FileAttributes&windows.FILE_ATTRIBUTE_SPARSE_FILE == 0 {
			return false, nil
		}

		f, err := os.Open(p)
		if err != nil {
			return false, err
		}
		defer func() { _ = f.Close() }()

		var standard struct {
			AllocationSize, EndOfFile int64
			Links                     uint32
			DeletePending, Directory  byte
			_                         [2]byte
		}

		err = windows.GetFileInformationByHandleEx(windows.Handle(f.Fd()), windows.FileStandardInfo, (*byte)(unsafe.Pointer(&standard)), uint32(unsafe.Sizeof(standard))) // #nosec G103 -- Aligned FILE_STANDARD_INFO.
		if err != nil || standard.Links != 1 {
			return false, err
		}

		if standard.AllocationSize == 0 {
			return true, nil
		}

		var data, zero [32 << 10]byte
		for left := info.Size(); left > 0; {
			n := min(left, int64(len(data)))
			if _, err := io.ReadFull(f, data[:n]); err != nil {
				return false, err
			}

			if !bytes.Equal(data[:n], zero[:n]) {
				return false, nil
			}

			left -= n
		}

		return true, nil
	}

	stubbedPaths := func(sizes map[string]int64) ([]string, error) {
		backupRoot := filepath.Clean(storage.BackupRoot(g))

		var (
			out    []string
			failed error
		)

		err := filepath.WalkDir(g.Root, func(p string, d fs.DirEntry, err error) error {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}

			if err != nil {
				return err
			}

			if d.IsDir() {
				if strings.EqualFold(p, backupRoot) {
					return filepath.SkipDir
				}

				return nil
			}

			if !d.Type().IsRegular() {
				return nil
			}

			info, err := d.Info()
			if err != nil {
				return err
			}

			stub, err := sparseStub(p, info)
			if err != nil {
				failed = errors.Join(failed, &os.PathError{Op: "inspect sparse stub", Path: p, Err: err})

				return nil
			}

			if inventoryName(d.Name()) && (info.Size() != 0 || action != Stubs && action != Unstub) {
				return nil
			}

			if info.Size() != 0 && !stub {
				return nil
			}

			if info.Mode().Perm()&0o200 != 0 {
				locked, err := storage.LegacyLock(p, false)
				if err != nil {
					failed = errors.Join(failed, &os.PathError{Op: "inspect lock", Path: p, Err: err})

					return nil
				}

				if !locked {
					return nil
				}
			}

			sizes[strings.ToLower(p)] = info.Size()
			out = append(out, p)

			return nil
		})

		return out, errors.Join(failed, err)
	}

	wof := windows.NewLazySystemDLL("wofutil.dll").NewProc("WofIsExternalFile")
	external := func(p string) (bool, error) {
		name, err := windows.UTF16PtrFromString(p)
		if err != nil {
			return false, err
		}

		var backed, provider uint32

		hr, _, _ := wof.Call(uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(&backed)), uintptr(unsafe.Pointer(&provider)), 0, 0) // #nosec G103 -- Win32 ABI requires native pointers.
		if hr&0x80000000 != 0 {
			return false, fmt.Errorf("WofIsExternalFile: 0x%x", hr)
		}

		return backed != 0 && provider == 2, nil
	}
	folderSize := func(root string) (int64, error) {
		var size int64

		err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}

			if d.IsDir() {
				return nil
			}

			if p == root || !d.Type().IsRegular() {
				return fmt.Errorf("%s: nested link or special file: %w", p, fs.ErrInvalid)
			}

			info, err := d.Info()
			if err == nil {
				size += info.Size()
			}

			return err
		})

		return size, err
	}
	scanRules := func() ([]Rule, int, int64, error) {
		var failed error

		var keep, drop map[string]bool

		if sel != nil {
			selectionSet := func(values *[]string) map[string]bool {
				if values == nil {
					return nil
				}

				set := make(map[string]bool, len(*values))
				for _, value := range *values {
					set[value] = true
				}

				return set
			}
			keep, drop = selectionSet(sel.Keep), selectionSet(sel.Drop)
		}

		selected := func(id, p string) bool {
			return !drop[id] && !drop[p] && (keep == nil || keep[id] || keep[p])
		}

		if action == Duplicates || action == Dedupe || action == Hardlinks || action == Detach {
			split := action == Hardlinks || action == Detach
			bySize := make(map[int64][]string)
			persistent := filepath.Join(g.Data, "Persistent") + string(filepath.Separator)

			err := filepath.WalkDir(g.Root, func(p string, d fs.DirEntry, err error) error {
				if err != nil {
					failed = errors.Join(failed, err)

					return nil
				}

				name := strings.ToLower(d.Name())
				if d.IsDir() {
					if p == g.Root {
						return nil
					}

					if strings.HasPrefix(name, ".genshin-") || name == storage.BackupDir {
						return filepath.SkipDir
					}

					if !split && (strings.Contains(name, "cache") || name == "backup" || name == "temp" || name == "logs" || name == "screenshots") {
						return filepath.SkipDir
					}

					return nil
				}

				if !d.Type().IsRegular() {
					return nil
				}

				if !split {
					if strings.Contains(name, "version") || strings.Contains(name, "revision") || strings.HasSuffix(name, "_orig") {
						return nil
					}

					switch filepath.Ext(name) {
					case ".bak", ".backup", ".tmp", ".log", ".ini", ".lock", ".db", ".sqlite", ".json", ".xml", ".cfg", ".sav", ".old", ".orig", ".i64", ".sys":
						return nil
					}
				}

				info, err := d.Info()
				if err != nil {
					failed = errors.Join(failed, err)

					return nil
				}

				stub, err := sparseStub(p, info)
				if err != nil {
					failed = errors.Join(failed, &PathError{Path: p, Reason: err.Error()})

					return nil
				}

				if split || info.Size() > 0 && !stub {
					bySize[info.Size()] = append(bySize[info.Size()], p)
				}

				return nil
			})
			if err != nil {
				return nil, 0, 0, err
			}

			var (
				out   []Rule
				count int
				total int64
			)

			for size, paths := range bySize {
				if len(paths) < 2 {
					continue
				}

				type key struct {
					volume uint32
					hash   [sha256.Size]byte
					index  uint64
				}

				groups := make(map[key]*Rule)

				slices.SortStableFunc(paths, func(a, b string) int {
					pa, pb := strings.HasPrefix(a, persistent), strings.HasPrefix(b, persistent)
					if pa == pb {
						return 0
					}

					if pa {
						return 1
					}

					return -1
				})

				for _, p := range paths {
					f, err := os.Open(p)
					if err != nil {
						failed = errors.Join(failed, err)

						continue
					}

					var info windows.ByHandleFileInformation

					err = windows.GetFileInformationByHandle(windows.Handle(f.Fd()), &info)

					k := key{volume: info.VolumeSerialNumber}
					if split {
						k.index = uint64(info.FileIndexHigh)<<32 | uint64(info.FileIndexLow)
					} else if err == nil && info.NumberOfLinks == 1 {
						h := sha256.New()
						_, err = io.Copy(h, f)
						h.Sum(k.hash[:0])
					}

					_ = f.Close()

					if err != nil {
						failed = errors.Join(failed, &PathError{Path: p, Reason: err.Error()})

						continue
					}

					if split != (info.NumberOfLinks > 1) {
						continue
					}

					group := groups[k]
					if group == nil {
						id := "duplicates"
						if split {
							id = "hardlinks"
						}

						groups[k] = &Rule{ID: id, Params: []string{p}}

						continue
					}

					if !split && (strings.HasPrefix(p, persistent) || filepath.Ext(p) == "") {
						group.ID = "updateDuplicate"
					}

					if group.ID == "updateDuplicate" && action == Dedupe && !keep[p] && !keep[group.ID] {
						continue
					}

					if !selected(group.ID, p) {
						continue
					}

					group.Targets = append(group.Targets, Target{Path: p, SizeBytes: &size})
					count++
					total += size
				}

				for _, group := range groups {
					if len(group.Targets) > 0 {
						out = append(out, *group)
					}
				}
			}

			slices.SortStableFunc(out, func(a, b Rule) int {
				if *a.Targets[0].SizeBytes != *b.Targets[0].SizeBytes {
					return cmp.Compare(*b.Targets[0].SizeBytes, *a.Targets[0].SizeBytes)
				}

				return strings.Compare(a.Params[0], b.Params[0])
			})

			return out, count, total, failed
		}

		if action == Folders || action == LinkFolder || action == Compressible || action == Compressed || action == Compress || action == Decompress {
			r := Rule{ID: "resources"}

			var total int64

			folders := action == Folders || action == LinkFolder
			if folders {
				r.ID = "folders"
			}

			if drop[r.ID] {
				return nil, 0, 0, nil
			}

			if folders {
				root := filepath.Join(g.Data, "StreamingAssets")
				for _, p := range []string{g.Data, root} {
					info, err := os.Lstat(p)
					if errors.Is(err, fs.ErrNotExist) {
						return nil, 0, 0, nil
					}

					if err != nil {
						return nil, 0, 0, err
					}

					if !info.IsDir() {
						return nil, 0, 0, nil
					}
				}

				entries, err := os.ReadDir(root)
				if err != nil {
					return nil, 0, 0, err
				}

				for _, entry := range entries {
					p := filepath.Join(root, entry.Name())
					if !entry.IsDir() || !selected(r.ID, p) || strings.HasPrefix(entry.Name(), ".genshin-") {
						continue
					}

					size, err := folderSize(p)
					if errors.Is(err, fs.ErrInvalid) {
						continue
					}

					if err != nil {
						return nil, 0, 0, err
					}

					if size > 0 {
						r.Targets = append(r.Targets, Target{Path: p, SizeBytes: &size})
						total += size
					}
				}
			} else {
				if err := wof.Find(); err != nil {
					return nil, 0, 0, err
				}

				_ = filepath.WalkDir(g.Data, func(p string, d fs.DirEntry, err error) error {
					if err != nil {
						failed = errors.Join(failed, &PathError{Path: p, Reason: err.Error()})

						return nil
					}

					if !d.Type().IsRegular() || !selected(r.ID, p) {
						return nil
					}

					info, err := d.Info()
					if err != nil {
						failed = errors.Join(failed, &PathError{Path: p, Reason: err.Error()})

						return nil
					}

					size := info.Size()

					stub, err := sparseStub(p, info)
					if err != nil {
						failed = errors.Join(failed, &PathError{Path: p, Reason: err.Error()})

						return nil
					}

					if stub || size == 0 || (size < 4096 && (action == Compressible || action == Compress)) {
						return nil
					}

					compressed, err := external(p)
					if err != nil {
						failed = errors.Join(failed, &PathError{Path: p, Reason: err.Error()})

						return nil
					}

					if compressed != (action == Compressed || action == Decompress) {
						return nil
					}

					r.Targets = append(r.Targets, Target{Path: p, SizeBytes: &size})
					total += size

					return nil
				})
			}

			if len(r.Targets) == 0 {
				return nil, 0, 0, failed
			}

			return []Rule{r}, len(r.Targets), total, failed
		}

		stubScan := action == Stubs || action == Unstub

		var (
			paths  []string
			locked map[string]int64
			linked map[string]string
		)

		if stubScan {
			locked = make(map[string]int64)
			paths, failed = stubbedPaths(locked)
		} else {
			var err error

			lock, err = storage.LoadLock(g)
			if err != nil {
				return nil, 0, 0, err
			}

			linked = make(map[string]string)

			for _, sec := range lock.Games {
				if sec.Library == "" {
					continue
				}

				for _, rel := range sec.Links {
					p := filepath.Join(g.Root, rel)
					libPath := filepath.Join(sec.Library, rel)

					key := strings.ToLower(p)
					if _, ok := linked[key]; ok {
						continue
					}

					index[key] = linkEntry{rel: rel, library: sec.Library}

					if linkedTo(p, libPath) {
						linked[key] = p
					} else if _, err := os.Lstat(p); errors.Is(err, fs.ErrNotExist) {
						if _, err := os.Stat(libPath); err == nil {
							linked[key] = p
						}
					}
				}
			}
		}

		cutsceneRules := [...]struct {
			ID       string
			Keywords []string
		}{
			{"cutsceneBoy", []string{"boy"}},
			{"cutsceneGirl", []string{"girl"}},
			{"cutsceneMondstadt", []string{"mengde", "mdaq", "venti", "wdlq", "ambor"}},
			{"cutsceneLiyue", []string{"liyue", "lyaq", "ly_", "lq10", "lq11", "xiaopersonal", "shenhebattle", "yunjinopera"}},
			{"cutsceneInazuma", []string{"inazuma", "daoqi", "200803", "200806", "200919", "201104", "200211", "lq12", "shougunboss", "wanyexian"}},
			{"cutsceneSumeru", []string{"sumeru", "xm_", "lq13"}},
			{"cutsceneFontaine", []string{"fontaine", "lq14"}},
			{"cutsceneNatlan", []string{"natlan", "lq15"}},
			{"cutsceneNodKrai", []string{"nodkrai", "nk_", "lq16"}},
			{"cutsceneSnezhnaya", []string{"zd_", "aq70"}},
			{"cutsceneEvents", []string{"battlepass", "changeweather", "eq", "fd_", "gy", "memories", "reunion", "shieldingresources"}},
		}

		ids := make([]string, 0, len(cutsceneRules)+6)
		for _, rule := range cutsceneRules {
			ids = append(ids, rule.ID)
		}

		ids = append(ids, "cutsceneOther", "beyondUgc", "musicGame", "audioAssets", "logsJunk", "oldWebCaches")

		var newest *version.Version

		caches := make(map[string]*version.Version)

		entries, err := os.ReadDir(filepath.Join(g.Data, "webCaches"))
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			failed = errors.Join(failed, err)
		}

		for _, entry := range entries {
			if !entry.IsDir() {
				continue
			}

			if v, err := version.NewVersion(entry.Name()); err == nil {
				caches[strings.ToLower(entry.Name())] = v
				if newest == nil || v.GreaterThan(newest) {
					newest = v
				}
			}
		}

		var (
			count int
			total int64
		)

		rules := make(map[string]*Rule, len(ids))
		covered := make(map[string]bool)
		add := func(id, p string, d fs.DirEntry) {
			if !selected(id, p) {
				return
			}

			rule := rules[id]
			if rule == nil {
				rule = &Rule{ID: id}
				if id == "oldWebCaches" {
					rule.Params = []string{newest.String()}
				}

				rules[id] = rule
			}

			key := strings.ToLower(p)
			if covered[key] {
				return
			}

			size := locked[key]
			if !stubScan {
				_, isLinked := linked[key]
				if action != Link && action != Unlink && (action == Linked) != isLinked {
					return
				}

				var (
					info fs.FileInfo
					err  error
				)
				if action == Linked {
					info, err = os.Stat(p)
					if err != nil {
						rule.Targets = append(rule.Targets, Target{Path: p})
						covered[key] = true

						return
					}
				} else {
					info, err = d.Info()
				}

				if err != nil {
					failed = errors.Join(failed, &PathError{Path: p, Reason: err.Error()})

					return
				}

				size = info.Size()
				if stub, err := sparseStub(p, info); err != nil {
					failed = errors.Join(failed, &PathError{Path: p, Reason: err.Error()})

					return
				} else if size == 0 || stub {
					return
				}
			}

			covered[key] = true
			total += size
			rule.Targets = append(rule.Targets, Target{Path: p, SizeBytes: &size})
		}

		dataInfo, err := os.Lstat(g.Data)
		if err != nil {
			return nil, 0, 0, err
		}

		linkedData := !dataInfo.IsDir()
		classify := func(p, rel string, d fs.DirEntry) {
			name := strings.ToLower(filepath.Base(p))
			if inventoryName(name) {
				return
			}

			rel = strings.ToLower(rel)
			switch {
			case strings.HasPrefix(rel, "streamingassets/videoassets/"), strings.HasPrefix(rel, "persistent/videoassets/"):
				id := "cutsceneOther"

				video := strings.HasSuffix(name, ".usm") || strings.HasSuffix(name, ".usm.bak")
				if video {
					for _, rule := range cutsceneRules {
						if slices.ContainsFunc(rule.Keywords, func(kw string) bool { return strings.Contains(name, kw) }) {
							id = rule.ID

							break
						}
					}
				}

				if video || strings.HasPrefix(rel, "persistent/") {
					add(id, p, d)
				}
			case strings.HasPrefix(rel, "streamingassets/audioassets/beyondugc/"), strings.HasPrefix(rel, "persistent/audioassets/beyondugc/"):
				add("beyondUgc", p, d)
			case strings.HasPrefix(rel, "streamingassets/audioassets/musicgame/"):
				add("musicGame", p, d)
			case strings.HasPrefix(rel, "streamingassets/audioassets/"):
				add("audioAssets", p, d)
			}

			if !linkedData && (rel == "persistent/downloaderror.log" || strings.HasSuffix(name, ".tmp") || strings.HasSuffix(name, ".bak")) {
				add("logsJunk", p, d)
			}

			if cache, ok := strings.CutPrefix(rel, "webcaches/"); ok {
				dir, _, nested := strings.Cut(cache, "/")
				if ver := caches[dir]; nested && ver != nil && ver.LessThan(newest) {
					add("oldWebCaches", p, d)
				}
			}
		}

		if stubScan {
			for _, p := range paths {
				if strings.HasPrefix(p, g.Data+string(filepath.Separator)) {
					classify(p, filepath.ToSlash(p[len(g.Data)+1:]), nil)
				} else if filepath.Dir(p) == g.Root && strings.HasSuffix(strings.ToLower(p), ".log") {
					add("logsJunk", p, nil)
				}
			}
		} else {
			_ = fs.WalkDir(os.DirFS(g.Data), ".", func(rel string, d fs.DirEntry, err error) error {
				if err != nil {
					if rel == "." || !errors.Is(err, fs.ErrNotExist) {
						failed = errors.Join(failed, &PathError{Path: filepath.Join(g.Data, rel), Reason: err.Error()})
					}

					return nil
				}

				if d.IsDir() {
					if linkedData && rel != "." && !strings.Contains(rel, "/") {
						switch strings.ToLower(rel) {
						case "streamingassets", "persistent", "webcaches":
						default:
							return fs.SkipDir
						}
					}

					return nil
				}

				if rel != "." {
					classify(filepath.Join(g.Data, rel), rel, d)
				}

				return nil
			})

			entries, err := os.ReadDir(g.Root)
			failed = errors.Join(failed, err)

			for _, e := range entries {
				if !e.IsDir() && strings.HasSuffix(strings.ToLower(e.Name()), ".log") {
					add("logsJunk", filepath.Join(g.Root, e.Name()), e)
				}
			}
		}

		out := make([]Rule, 0, len(rules)+1)
		for _, id := range ids {
			r := rules[id]
			if r == nil || stubScan && len(r.Targets) == 0 {
				continue
			}

			slices.SortFunc(r.Targets, func(a, b Target) int {
				var sa, sb int64
				if a.SizeBytes != nil {
					sa = *a.SizeBytes
				}

				if b.SizeBytes != nil {
					sb = *b.SizeBytes
				}

				return cmp.Or(cmp.Compare(sb, sa), strings.Compare(a.Path, b.Path))
			})
			count += len(r.Targets)
			out = append(out, *r)
		}

		recorded := Rule{ID: "stubbedIndex"}

		if action == Linked || action == Unlink {
			paths = slices.Sorted(maps.Values(linked))
			recorded.ID = "linkedMissing"
		}

		if len(paths) > 0 {
			missing := false

			for _, p := range paths {
				key := strings.ToLower(p)
				if covered[key] {
					continue
				}

				missing = true

				if sel != nil {
					matches := func(v string) bool { return strings.EqualFold(v, p) }
					if (sel.Keep != nil && !slices.ContainsFunc(*sel.Keep, matches)) ||
						(sel.Drop != nil && slices.ContainsFunc(*sel.Drop, matches)) {
						continue
					}
				}

				t := Target{Path: p}

				if stubScan {
					size := locked[key]
					t.SizeBytes = &size
					total += size
				}

				if action == Linked {
					entry := index[key]

					lib := filepath.Join(entry.library, entry.rel)
					if info, err := os.Lstat(lib); err == nil {
						size := info.Size()
						if info.IsDir() {
							size, err = folderSize(lib)
							if err != nil {
								failed = errors.Join(failed, err)

								continue
							}
						}

						t.SizeBytes = &size
						total += size
					}
				}

				recorded.Targets = append(recorded.Targets, t)
			}

			if missing {
				out = append(out, recorded)
				count += len(recorded.Targets)
			}
		}

		return out, count, total, failed
	}

	var (
		rules   []Rule
		count   int
		total   int64
		scanErr error
	)

	resync := action == Stub && sel.Keep != nil && len(*sel.Keep) == 0
	if action != Verify && !resync {
		rules, count, total, scanErr = scanRules()
	}

	report := Report{Rules: rules, TotalItems: count, TotalBytes: total, Failed: scanErr}
	if !action.Mutates() && action != Verify {
		return report, nil
	}

	if scanErr != nil && (action == Delete || len(rules) == 0) {
		return Report{}, fmt.Errorf("failed to scan cleanup targets: %w", scanErr)
	}

	if action.Mutates() {
		if running, err := game.Running(); err != nil {
			return Report{}, fmt.Errorf("cannot check whether genshin is running: %w", err)
		} else if running {
			return Report{}, errors.New("genshin is running, close it before cleaning")
		}
	}

	var (
		files, bases []string
		manifestErr  error
		tracked      map[string]bool
	)

	if action == Stub || action == Delete || action == Verify || action == Unstub {
		entries, err := os.ReadDir(g.Root)
		manifestErr = err

		for _, e := range entries {
			if e.Type().IsRegular() && strings.HasSuffix(strings.ToLower(e.Name()), "pkg_version") {
				files = append(files, filepath.Join(g.Root, e.Name()))
			}
		}

		bases = append(bases, g.Root, g.Data)
		for _, dir := range []string{"StreamingAssets", "Persistent"} {
			root := filepath.Join(g.Data, dir)

			bases = append(bases, root)
			for _, sub := range []string{"AssetBundles", "AudioAssets", "VideoAssets", "VideoAssets/StandaloneWindows64", "AudioAssets/BeyondUGC", "AudioAssets/MusicGame"} {
				bases = append(bases, filepath.Join(root, sub))
			}

			_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
				if err != nil {
					if p != root || !errors.Is(err, fs.ErrNotExist) {
						manifestErr = errors.Join(manifestErr, err)
					}
				} else if d.Type().IsRegular() && inventoryName(d.Name()) {
					files = append(files, p)
				}

				return nil
			})
		}

		slices.Sort(files)
	}

	if action == Delete {
		if manifestErr != nil {
			return Report{}, fmt.Errorf("cannot read the persist manifests: %w", manifestErr)
		}

		prefixes := make([]string, len(bases))
		for i, base := range bases {
			prefixes[i] = strings.ToLower(strings.TrimRight(base, `\/`)) + string(filepath.Separator)
		}

		candidates := make(map[string][]string, report.TotalItems)
		for _, r := range report.Rules {
			for _, target := range r.Targets {
				key := strings.ToLower(target.Path)
				for _, prefix := range prefixes {
					if rel, ok := strings.CutPrefix(key, prefix); ok {
						candidates[rel] = append(candidates[rel], key)
					}
				}
			}
		}

		tracked = make(map[string]bool)

		for _, p := range files {
			data, err := os.ReadFile(p)
			if err != nil {
				return Report{}, fmt.Errorf("cannot read the persist manifests: %w", err)
			}

			for line := range bytes.SplitSeq(data, []byte("\n")) {
				if len(bytes.TrimSpace(line)) == 0 {
					continue
				}

				var entry struct {
					RemoteName string `json:"remoteName"`
					LocalName  string `json:"localName"`
				}

				if json.Unmarshal(bytes.TrimPrefix(line, []byte("\xef\xbb\xbf")), &entry) != nil {
					return Report{}, fmt.Errorf("cannot read the persist manifests: %s: invalid manifest record", p)
				}

				for _, name := range []string{entry.RemoteName, entry.LocalName} {
					rel := strings.TrimPrefix(name, "/")
					if !filepath.IsLocal(rel) {
						continue
					}

					for _, path := range candidates[strings.ToLower(filepath.Clean(rel))] {
						tracked[path] = true
					}
				}
			}
		}
	}

	var (
		handled        []string
		sizes          = make(map[string]int64)
		freed          int64
		done           int
		stubbedInstead int
		mutationErr    error
	)

	filesTotal, bytesTotal := report.TotalItems, report.TotalBytes

	if progress == nil {
		progress = func(bool, int, int, int64, int64) {}
	}

	stubFile := func(path string, size int64) (err error) {
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}

		if inventoryName(filepath.Base(path)) {
			return errors.New("cannot stub inventory")
		}

		if info.Mode().Type() == fs.ModeIrregular {
			if backed, err := external(path); err != nil || !backed {
				return errors.Join(errors.New("unsupported reparse point"), err)
			}
		} else if !info.Mode().IsRegular() {
			return errors.New("not a regular file")
		}

		if info.Size() != size || size <= 0 {
			return errors.New("stub target changed or is not a regular file")
		}

		if info.Mode().Perm()&0o200 == 0 {
			if err := os.Chmod(path, 0o600); err != nil {
				return err
			}
			defer func() { err = errors.Join(err, os.Chmod(path, 0o400)) }()
		}

		var h windows.Handle
		for retry := false; ; retry = true {
			h, err = windows.CreateFile(windows.StringToUTF16Ptr(path), windows.GENERIC_READ|windows.GENERIC_WRITE, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
			if err != nil {
				return err
			}

			var data windows.ByHandleFileInformation
			if err := windows.GetFileInformationByHandle(h, &data); err != nil {
				return errors.Join(err, windows.CloseHandle(h))
			}

			if data.NumberOfLinks != 1 || int64(data.FileSizeHigh)<<32|int64(data.FileSizeLow) != size {
				return errors.Join(errors.New("cannot stub a linked or changed file"), windows.CloseHandle(h))
			}

			if data.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT == 0 {
				break
			}

			if err := windows.CloseHandle(h); err != nil {
				return err
			}

			if backed, err := external(path); retry || err != nil || !backed {
				return errors.Join(errors.New("unsupported reparse point"), err)
			}

			system, err := windows.GetSystemDirectory()
			if err != nil {
				return err
			}

			cmd := exec.Command(filepath.Join(system, "compact.exe"), "/U", "/EXE", "/Q", "/A", path) // #nosec G204 -- Fixed system executable.

			cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
			if err := cmd.Run(); err != nil {
				return err
			}
		}

		defer func() { err = errors.Join(err, windows.CloseHandle(h)) }()

		var n uint32
		if err := windows.DeviceIoControl(h, windows.FSCTL_SET_SPARSE, nil, 0, nil, 0, &n, nil); err != nil {
			return err
		}

		var span [16]byte
		binary.LittleEndian.PutUint64(span[8:], uint64(size))

		if err := windows.DeviceIoControl(h, windows.FSCTL_SET_ZERO_DATA, &span[0], uint32(len(span)), nil, 0, &n, nil); err != nil {
			return err
		}

		if info.Mode().Perm()&0o200 == 0 {
			return nil
		}

		return os.Chmod(path, 0o400)
	}

	copyFile := windows.NewLazySystemDLL("kernel32.dll").NewProc("CopyFileW")
	replaceDuplicate := func(source, target string) error {
		var handles [2]windows.Handle
		defer func() {
			for _, h := range handles {
				if h != 0 {
					_ = windows.CloseHandle(h)
				}
			}
		}()

		var info [2]windows.ByHandleFileInformation

		for i, p := range []string{source, target} {
			name, err := windows.UTF16PtrFromString(p)
			if err != nil {
				return err
			}

			h, err := windows.CreateFile(name, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
			if err != nil {
				return err
			}

			handles[i] = h
			if err = windows.GetFileInformationByHandle(h, &info[i]); err != nil {
				return err
			}

			if info[i].FileAttributes&(windows.FILE_ATTRIBUTE_DIRECTORY|windows.FILE_ATTRIBUTE_REPARSE_POINT) != 0 {
				return errors.New("expected a regular file")
			}
		}

		a, b := info[0], info[1]

		same := a.FileIndexHigh == b.FileIndexHigh && a.FileIndexLow == b.FileIndexLow
		if a.VolumeSerialNumber != b.VolumeSerialNumber || same != (action == Detach) || !same && b.NumberOfLinks != 1 {
			return errors.New("file identity changed; scan again")
		}

		stage, err := os.MkdirTemp(filepath.Dir(target), ".genshin-link-*")
		if err != nil {
			return err
		}
		defer func() { _ = os.RemoveAll(stage) }()

		tmp := filepath.Join(stage, "copy")

		if action == Detach {
			from, _ := windows.UTF16PtrFromString(target)
			to, _ := windows.UTF16PtrFromString(tmp)

			ok, _, err := copyFile.Call(uintptr(unsafe.Pointer(from)), uintptr(unsafe.Pointer(to)), 1) // #nosec G103 -- Win32 ABI requires native pointers.
			if ok == 0 {
				return err
			}
		} else {
			left, right := make([]byte, 128<<10), make([]byte, 128<<10)

			for {
				var n, m uint32
				if err := windows.ReadFile(handles[0], left, &n, nil); err != nil {
					return err
				}

				if err := windows.ReadFile(handles[1], right, &m, nil); err != nil {
					return err
				}

				if n != m || !bytes.Equal(left[:n], right[:m]) {
					return errors.New("files no longer match")
				}

				if n == 0 {
					break
				}
			}

			if err := os.Link(source, tmp); err != nil {
				return err
			}
		}

		for i, h := range handles {
			_ = windows.CloseHandle(h)
			handles[i] = 0
		}

		return os.Rename(tmp, target)
	}

	for _, r := range report.Rules {
		for _, t := range r.Targets {
			if t.SizeBytes == nil && action != Unlink {
				continue
			}

			var err error

			isTracked := false

			switch action {
			case Dedupe, Detach:
				err = replaceDuplicate(r.Params[0], t.Path)
			case Delete, Stub:
				if action == Delete {
					isTracked = tracked[strings.ToLower(t.Path)]
				}

				if action == Stub || isTracked {
					err = stubFile(t.Path, *t.SizeBytes)
				} else {
					if info, statErr := os.Lstat(t.Path); statErr != nil {
						err = statErr
					} else if info.IsDir() || info.Size() != *t.SizeBytes {
						err = errors.New("delete target changed; scan again")
					} else {
						err = os.Remove(t.Path)
					}
				}
			case Unstub:
				info, statErr := os.Lstat(t.Path)

				stub, inspectErr := sparseStub(t.Path, info)
				switch {
				case statErr != nil:
					err = statErr
				case inspectErr != nil:
					err = inspectErr
				case !info.Mode().IsRegular() || info.Size() != 0 && !stub:
					err = errors.New("not a stub")
				default:
					sizes[strings.ToLower(t.Path)] = info.Size()
					handled = append(handled, t.Path)

					continue
				}
			case Link, LinkFolder, Unlink, Compress, Decompress:
				handled = append(handled, t.Path)

				continue
			case Dry, Verify, Stubs, Linked, Duplicates, Hardlinks, Folders, Compressible, Compressed:
				continue
			}

			if err != nil {
				mutationErr = errors.Join(mutationErr, &PathError{Path: t.Path, Reason: err.Error()})

				continue
			}

			done++

			if action == Delete || action == Stub || action == Dedupe {
				freed += *t.SizeBytes
			}

			if isTracked {
				stubbedInstead++
			}

			progress(true, done, filesTotal, freed, bytesTotal)

			if action == Stub || isTracked {
				handled = append(handled, t.Path)
			}
		}
	}

	switch action {
	case Compress, Decompress:
		system, err := windows.GetSystemDirectory()
		if err != nil {
			return Report{}, err
		}

		args := []string{"/C", "/EXE:LZX", "/I", "/Q", "/A"}
		if action == Decompress {
			args[0], args[1] = "/U", "/EXE"
		}

		diskSize := windows.NewLazySystemDLL("kernel32.dll").NewProc("GetCompressedFileSizeW")
		allocated := func(p string) int64 {
			name, _ := windows.UTF16PtrFromString(p)

			var high uint32

			low, _, err := diskSize.Call(uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(&high))) // #nosec G103 -- Win32 ABI requires native pointers.
			if low&0xffffffff == 0xffffffff && !errors.Is(err, syscall.Errno(0)) {
				return -1
			}

			return int64(high)<<32 | int64(low&0xffffffff)
		}

		var processed int64

		for start := 0; start < len(handled); {
			end, length := start, 0

			var (
				before []int64
				bytes  int64
			)
			for end < len(handled) && end-start < 64 && bytes < 256<<20 {
				p := handled[end]

				length += len(p) + 3
				if length > 30000 && end > start {
					break
				}

				before = append(before, allocated(p))
				bytes += *rules[0].Targets[end].SizeBytes
				end++
			}

			cmd := exec.Command(filepath.Join(system, "compact.exe"), append(args, handled[start:end]...)...) // #nosec G204 -- Fixed system executable; file paths are separate arguments.
			cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
			runErr := cmd.Run()

			for i, p := range handled[start:end] {
				backed, err := external(p)
				if err == nil && backed != (action == Compress) {
					err = runErr
					if err == nil {
						err = errors.New("compact.exe left the file unchanged")
					}
				}

				if err != nil {
					mutationErr = errors.Join(mutationErr, &PathError{Path: p, Reason: err.Error()})

					continue
				}

				done++

				if action == Compress && before[i] >= 0 {
					if after := allocated(p); after >= 0 {
						freed += max(0, before[i]-after)
					}
				}
			}

			processed += bytes
			progress(false, end, filesTotal, processed, bytesTotal)
			start = end
		}
	case Link, LinkFolder, Unlink:
		restore := action == Unlink

		if lock == nil {
			var err error

			lock, err = storage.LoadLock(g)
			if err != nil {
				mutationErr = err

				break
			}
		}

		if restore && len(index) == 0 {
			mutationErr = errors.New("no link library recorded for this game version")

			break
		}

		var (
			section          *storage.GameLock
			previous         string
			total, processed int64
			already          int
		)

		jobs := make([]linkEntry, 0, len(handled))
		recorded := make(map[string]bool)

		if !restore {
			if strings.TrimSpace(linkDir) == "" {
				mutationErr = errors.New("no link library given")

				break
			}

			library, err := filepath.Abs(linkDir)
			if err != nil {
				mutationErr = err

				break
			}

			resolve := func(path string) (string, error) {
				for dir := path; ; dir = filepath.Dir(dir) {
					resolved, err := filepath.EvalSymlinks(dir)
					if err == nil {
						return filepath.Join(resolved, path[len(dir):]), nil
					}

					if !errors.Is(err, fs.ErrNotExist) || dir == filepath.Dir(dir) {
						return "", err
					}
				}
			}

			resolved, err := resolve(library)
			if err != nil {
				mutationErr = err

				break
			}

			root, err := filepath.EvalSymlinks(g.Root)
			if err != nil {
				mutationErr = err

				break
			}

			within := func(root, p string) bool {
				rel, err := filepath.Rel(root, p)

				return err == nil && filepath.IsLocal(rel)
			}

			if within(root, resolved) || within(resolved, root) {
				mutationErr = errors.New("the link library and the game directory must not be nested")

				break
			}

			if err := os.MkdirAll(library, 0o750); err != nil {
				mutationErr = err

				break
			}

			section = lock.Game()

			previous = section.Library
			for _, rel := range section.Links {
				recorded[strings.ToLower(rel)] = true

				if previous == "" || strings.EqualFold(filepath.Clean(previous), library) {
					continue
				}

				p, lib := filepath.Join(g.Root, rel), filepath.Join(previous, rel)

				inUse := linkedTo(p, lib)
				if _, err := os.Lstat(p); errors.Is(err, fs.ErrNotExist) {
					_, err = os.Stat(lib)
					inUse = !errors.Is(err, fs.ErrNotExist)
				}

				if inUse {
					mutationErr = fmt.Errorf("the library %s is still in use; unlink its files first", previous)

					break
				}
			}

			if mutationErr != nil {
				break
			}

			section.Library = library
		}

		for i, p := range handled {
			var job linkEntry

			if restore {
				var ok bool

				job, ok = index[strings.ToLower(p)]
				if !ok {
					continue
				}

				lib := filepath.Join(job.library, job.rel)
				if info, err := os.Lstat(lib); err == nil {
					job.size = info.Size()

					job.folder = info.IsDir()
					if job.folder {
						job.size, err = folderSize(lib)
						if err != nil {
							mutationErr = errors.Join(mutationErr, &PathError{Path: p, Reason: err.Error()})

							continue
						}
					}
				}
			} else {
				info, err := os.Stat(p)
				if err != nil {
					mutationErr = errors.Join(mutationErr, fmt.Errorf("%s: %w", p, err))

					continue
				}

				job = linkEntry{rel: storage.GameRelative(g, p), library: section.Library, size: info.Size(), folder: action == LinkFolder}
				if job.folder {
					job.size = *rules[0].Targets[i].SizeBytes
				} else if stub, err := sparseStub(p, info); err != nil {
					mutationErr = errors.Join(mutationErr, &PathError{Path: p, Reason: err.Error()})

					continue
				} else if stub || job.size == 0 {
					continue
				}

				if !recorded[strings.ToLower(job.rel)] {
					section.Links = append(section.Links, job.rel)
				}
			}

			jobs = append(jobs, job)
			total += job.size
		}

		if !restore {
			if err := lock.Save(); err != nil {
				mutationErr = errors.Join(mutationErr, err)

				break
			}
		}

		dropped := make(map[string]string)

		for _, job := range jobs {
			p, lib := filepath.Join(g.Root, job.rel), filepath.Join(job.library, job.rel)
			key := strings.ToLower(job.rel)

			linked := linkedTo(p, lib)
			if restore && !linked {
				_, err := os.Lstat(p)
				if err == nil {
					dropped[key] = job.library

					continue
				}

				if !errors.Is(err, fs.ErrNotExist) {
					mutationErr = errors.Join(mutationErr, fmt.Errorf("%s: %w", p, err))

					continue
				}

				if _, err := os.Stat(lib); err != nil {
					if errors.Is(err, fs.ErrNotExist) {
						dropped[key] = job.library
					} else {
						mutationErr = errors.Join(mutationErr, fmt.Errorf("%s: library copy unreadable: %w", p, err))
					}

					continue
				}
			}

			if !restore && linked {
				already++
			} else {
				moved, err := lock.Move(job.library, job.rel, restore, job.folder, func(copied int64) {
					progress(false, done, len(jobs), processed+copied, total)
				})
				if err != nil {
					if restore {
						mutationErr = errors.Join(mutationErr, fmt.Errorf("%s: %w", p, err))
					} else {
						mutationErr = errors.Join(mutationErr, &PathError{Path: p, Reason: err.Error()})
						if _, statErr := os.Lstat(p); statErr == nil && !recorded[key] && !linkedTo(p, lib) {
							dropped[key] = job.library
						}
					}

					continue
				}

				if restore {
					dropped[key] = job.library
				} else if moved {
					freed += job.size
				}
			}

			done++
			processed += job.size
			progress(false, done, len(jobs), processed, total)
		}

		if len(dropped) > 0 {
			for _, sec := range lock.Games {
				if !restore && sec != section {
					continue
				}

				sec.Links = slices.DeleteFunc(sec.Links, func(rel string) bool {
					library, ok := dropped[strings.ToLower(rel)]

					return ok && strings.EqualFold(library, sec.Library)
				})
			}

			if !restore && len(section.Links) == 0 && done == 0 {
				section.Library = previous
			}

			mutationErr = errors.Join(mutationErr, lock.Save())
		}

		report.AlreadyLinked = already
	case Stub, Delete, Verify, Unstub:
		if action != Unstub {
			_, err := stubbedPaths(sizes)
			mutationErr = errors.Join(mutationErr, err)

			for _, p := range handled {
				if _, ok := sizes[strings.ToLower(p)]; !ok {
					mutationErr = errors.Join(mutationErr, &PathError{Path: p, Reason: "stub verification failed"})
				}
			}
		}

		if len(sizes) == 0 && action != Verify && action != Stub {
			break
		}

		stats := &ManifestReport{
			Found: len(files), Stubs: len(sizes),
			PermissionDenied: errors.Is(mutationErr, fs.ErrPermission) || errors.Is(scanErr, fs.ErrPermission) || errors.Is(manifestErr, fs.ErrPermission),
		}
		report.Manifests = stats
		manifestErr = errors.Join(manifestErr, stats.Sync(g, action, files, bases, sizes))
		mutationErr = errors.Join(mutationErr, manifestErr)

		if action != Unstub {
			break
		}

		if manifestErr != nil {
			failed := []error{mutationErr}
			for _, p := range handled {
				failed = append(failed, &PathError{Path: p, Reason: "still locked because inventory restoration failed"})
			}

			mutationErr = errors.Join(failed...)

			break
		}

		for _, p := range handled {
			_, err := storage.LegacyLock(p, true)
			if err == nil {
				err = os.Chmod(p, 0o600)
			}

			if err == nil {
				var f *os.File

				f, err = os.OpenFile(p, os.O_WRONLY, 0) // #nosec G304 -- Verify write access to the selected stub.
				if err == nil {
					err = f.Close()
				}

				if err != nil {
					err = errors.Join(err, os.Chmod(p, 0o400))
				}
			}

			if err != nil {
				mutationErr = errors.Join(mutationErr, &PathError{Path: p, Reason: err.Error()})

				continue
			}

			done++
			progress(true, done, filesTotal, freed, bytesTotal)
		}

	case Dry, Stubs, Linked, Duplicates, Hardlinks, Folders, Compressible, Compressed, Dedupe, Detach:
	}

	if action == Compress || action == Decompress || action == Detach {
		progress(true, filesTotal, filesTotal, bytesTotal, bytesTotal)
	} else {
		progress(true, done, filesTotal, freed, bytesTotal)
	}

	report.DoneItems, report.FreedBytes, report.StubbedInstead = done, freed, stubbedInstead
	report.Failed = errors.Join(scanErr, mutationErr)

	return report, nil
}

type PathError struct {
	Path   string
	Reason string
}

func (e *PathError) Error() string { return e.Path + ": " + e.Reason }

type Rule struct {
	ID      string   `json:"id,omitempty"`
	Params  []string `json:"params,omitempty"`
	Targets []Target `json:"targets,omitempty"`
}

type Target struct {
	Path      string `json:"path,omitempty"`
	SizeBytes *int64 `json:"sizeBytes,omitempty"`
}
