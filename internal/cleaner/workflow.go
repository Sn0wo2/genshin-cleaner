package cleaner

import (
	"bytes"
	"cmp"
	"crypto/md5"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"unsafe"

	"github.com/Sn0wo2/caelum"
	"github.com/Sn0wo2/genshin-cleaner/internal/game"
	"github.com/Sn0wo2/genshin-cleaner/internal/storage"
	"github.com/Sn0wo2/genshin-cleaner/internal/utils"
	"github.com/cespare/xxhash/v2"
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

type ManifestReport struct {
	PermissionDenied bool     `json:"permissionDenied,omitempty"`
	Revisions        []string `json:"revisions,omitempty"`
	Found            int      `json:"found"`
	Parsed           int      `json:"parsed"`
	Changed          int      `json:"changed"`
	Verified         int      `json:"verified"`
	Stubs            int      `json:"stubs"`
	Matched          int      `json:"matched"`
	Problems         []string `json:"problems,omitempty"`
}

type Report struct {
	Manifests      *ManifestReport
	Rules          []Rule
	TotalItems     int
	TotalBytes     int64
	DoneItems      int
	FreedBytes     int64
	StubbedInstead int
	Failed         error
}

type Selection struct {
	Keep *[]string `json:"keep,omitempty"`
	Drop *[]string `json:"drop,omitempty"`
}

func Run(g game.Game, action Action, sel *Selection, linkDir string, progress func(force bool, filesDone, filesTotal int, doneBytes, totalBytes int64)) (Report, error) {
	if action.Mutates() && (sel == nil || (sel.Keep == nil && sel.Drop == nil)) {
		return Report{}, errors.New("no selection given for mutating action")
	}

	if (action == Link || action == LinkFolder) && linkDir == "" {
		return Report{}, errors.New("no link library given")
	}

	if action == Stub || action == Delete || action == Unstub || action == Verify {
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
	}

	linkIndex := func(g game.Game) (*storage.Lock, map[string]linkEntry, error) {
		st, err := storage.LoadLock(g)
		if err != nil {
			return nil, nil, err
		}

		index := make(map[string]linkEntry)

		for _, sec := range st.All() {
			if sec == nil || sec.Library == "" {
				continue
			}

			for _, rel := range sec.Links {
				index[strings.ToLower(rel)] = linkEntry{rel: rel, library: sec.Library}
			}
		}

		return st, index, nil
	}

	linkedTo := func(p, libPath string) bool {
		fi, err := os.Lstat(p)
		if err != nil || fi.Mode()&(fs.ModeSymlink|fs.ModeIrregular) == 0 {
			return false
		}

		target, err := os.Readlink(p)
		if err != nil {
			return false
		}

		return strings.EqualFold(filepath.Clean(target), filepath.Clean(libPath))
	}

	manifestBases := func(persistentFirst bool) []string {
		streaming := filepath.Join(g.Data, "StreamingAssets")
		persistent := filepath.Join(g.Data, "Persistent")
		bases := append(make([]string, 0, 16), g.Root, g.Data)

		dirs := []string{streaming, persistent}
		if persistentFirst {
			slices.Reverse(dirs)
		}

		for _, dir := range dirs {
			bases = append(bases, dir)
			for _, sub := range []string{"AssetBundles", "AudioAssets", "VideoAssets"} {
				bases = append(bases, filepath.Join(dir, sub))
			}

			bases = append(bases, filepath.Join(dir, "VideoAssets", "StandaloneWindows64"), filepath.Join(dir, "AudioAssets", "BeyondUGC"), filepath.Join(dir, "AudioAssets", "MusicGame"))
		}

		return bases
	}

	type manifestEntry struct {
		RemoteName string `json:"remoteName"`
		LocalName  string `json:"localName"`
		FileSize   int64  `json:"fileSize"`
		MD5        string `json:"md5"`
		Hash       string `json:"hash"`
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
		if info == nil || info.Size() == 0 {
			return false, nil
		}

		attr, ok := info.Sys().(*syscall.Win32FileAttributeData)
		if !ok || attr.FileAttributes&windows.FILE_ATTRIBUTE_SPARSE_FILE == 0 || info.Mode().Perm()&0o200 != 0 {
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

	stubbedPaths := func(g game.Game, sizes map[string]int64) ([]string, error) {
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
				locked, err := (utils.ACL{}).LegacyLock(p, false)
				if err != nil {
					failed = errors.Join(failed, &os.PathError{Op: "inspect lock", Path: p, Err: err})

					return nil
				}

				if !locked {
					return nil
				}
			}

			sizes[strings.ToLower(filepath.Clean(p))] = info.Size()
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
	scanRules := func(g game.Game, sel *Selection, action Action) ([]Rule, int, int64, error) {
		type scanRule struct {
			ID      string
			Params  []string
			Targets map[string]struct{}
		}

		collectRules := func(g game.Game) ([]scanRule, error) {
			for _, path := range []string{g.Root, g.Data} {
				if _, err := os.Stat(path); err != nil {
					return nil, err
				}
			}

			streaming := filepath.Join(g.Data, "StreamingAssets")
			webCaches := filepath.Join(g.Data, "webCaches")

			entries, err := os.ReadDir(webCaches)

			var errs error

			if err != nil && !errors.Is(err, fs.ErrNotExist) {
				errs = errors.Join(errs, err)
				entries = nil
			}

			scan := func(root string, match func(string) bool) map[string]struct{} {
				targets := make(map[string]struct{})

				if filepath.Dir(root) == filepath.Join(streaming, "AudioAssets") {
					if parent, err := os.Lstat(filepath.Dir(root)); err == nil && !parent.IsDir() {
						return targets
					}
				}

				info, err := os.Lstat(root)
				if err != nil {
					if !errors.Is(err, fs.ErrNotExist) {
						errs = errors.Join(errs, err)
					}

					return targets
				}

				if !info.IsDir() {
					return targets
				}

				var walkErr error

				_ = filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
					if err != nil {
						if !errors.Is(err, fs.ErrNotExist) {
							walkErr = errors.Join(walkErr, err)
						}

						return nil
					}

					if entry.IsDir() || inventoryName(entry.Name()) {
						return nil
					}

					relative, err := filepath.Rel(root, path)
					if err != nil {
						walkErr = errors.Join(walkErr, err)

						return nil
					}

					if match == nil || match(filepath.ToSlash(relative)) {
						targets[path] = struct{}{}
					}

					return nil
				})

				errs = errors.Join(errs, walkErr)

				return targets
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

			cutscenes := make(map[string]map[string]struct{}, len(cutsceneRules)+1)
			for _, r := range cutsceneRules {
				cutscenes[r.ID] = make(map[string]struct{})
			}

			cutscenes["cutsceneOther"] = make(map[string]struct{})

			for _, persistent := range []bool{false, true} {
				cwd := filepath.Join(streaming, "VideoAssets")
				if persistent {
					cwd = filepath.Join(g.Data, "Persistent", "VideoAssets")
				}

				for path := range scan(cwd, nil) {
					name := strings.ToLower(filepath.Base(path))

					video := strings.HasSuffix(name, ".usm") || strings.HasSuffix(name, ".usm.bak")
					if !video && !persistent {
						continue
					}

					id := "cutsceneOther"

					if video {
						for _, r := range cutsceneRules {
							if slices.ContainsFunc(r.Keywords, func(kw string) bool { return strings.Contains(name, kw) }) {
								id = r.ID

								break
							}
						}
					}

					cutscenes[id][path] = struct{}{}
				}
			}

			logs := scan(g.Data, func(rel string) bool {
				rel = strings.ToLower(rel)

				return rel == "persistent/downloaderror.log" || strings.HasSuffix(rel, ".tmp") || strings.HasSuffix(rel, ".bak")
			})

			rootEntries, err := os.ReadDir(g.Root)
			if err != nil {
				errs = errors.Join(errs, err)
			} else {
				for _, entry := range rootEntries {
					if !entry.IsDir() && strings.HasSuffix(strings.ToLower(entry.Name()), ".log") {
						logs[filepath.Join(g.Root, entry.Name())] = struct{}{}
					}
				}
			}

			ugc := scan(filepath.Join(streaming, "AudioAssets", "BeyondUGC"), nil)
			maps.Copy(ugc, scan(filepath.Join(g.Data, "Persistent", "AudioAssets", "BeyondUGC"), nil))

			audioPacks := scan(filepath.Join(streaming, "AudioAssets"), func(rel string) bool {
				lower := strings.ToLower(rel)

				return !strings.HasPrefix(lower, "beyondugc/") && !strings.HasPrefix(lower, "musicgame/")
			})

			rules := make([]scanRule, 0, len(cutsceneRules)+6)
			for _, r := range cutsceneRules {
				rules = append(rules, scanRule{ID: r.ID, Targets: cutscenes[r.ID]})
			}

			rules = append(rules, scanRule{ID: "cutsceneOther", Targets: cutscenes["cutsceneOther"]})

			rules = append(rules,
				scanRule{ID: "beyondUgc", Targets: ugc},
				scanRule{ID: "musicGame", Targets: scan(filepath.Join(streaming, "AudioAssets", "MusicGame"), nil)},
				scanRule{ID: "audioAssets", Targets: audioPacks},
				scanRule{ID: "logsJunk", Targets: logs},
			)

			var versions []*version.Version

			for _, entry := range entries {
				if entry.IsDir() {
					if ver, err := version.NewVersion(entry.Name()); err == nil {
						versions = append(versions, ver)
					}
				}
			}

			slices.SortFunc(versions, (*version.Version).Compare)

			if len(versions) > 0 {
				newest := versions[len(versions)-1]
				oldCaches := make(map[string]struct{})

				for _, cache := range versions[:len(versions)-1] {
					if cache.Compare(newest) >= 0 {
						continue
					}

					maps.Copy(oldCaches, scan(filepath.Join(webCaches, cache.Original()), nil))
				}

				rules = append(rules, scanRule{ID: "oldWebCaches", Params: []string{newest.String()}, Targets: oldCaches})
			}

			return rules, errs
		}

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

					if drop[group.ID] || drop[p] || keep != nil && !keep[p] && !keep[group.ID] {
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

			selected := func(p string) bool { return !drop[p] && (keep == nil || keep[r.ID] || keep[p]) }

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
					if !entry.IsDir() || !selected(p) || strings.HasPrefix(entry.Name(), ".genshin-") {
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

					if !d.Type().IsRegular() || !selected(p) {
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

		collected, failed := collectRules(g)

		stubScan := action == Stubs || action == Unstub

		var index map[string]linkEntry

		if !stubScan {
			var linkedErr error

			_, index, linkedErr = linkIndex(g)
			if linkedErr != nil {
				return nil, 0, 0, linkedErr
			}
		}

		linked := make(map[string]string, len(index))
		for _, entry := range index {
			p := filepath.Join(g.Root, filepath.FromSlash(entry.rel))
			libPath := filepath.Join(entry.library, filepath.FromSlash(entry.rel))

			if linkedTo(p, libPath) {
				linked[strings.ToLower(filepath.Clean(p))] = p

				continue
			}

			if _, err := os.Lstat(p); errors.Is(err, fs.ErrNotExist) {
				if _, err := os.Stat(libPath); err == nil {
					linked[strings.ToLower(filepath.Clean(p))] = p
				}
			}
		}

		var (
			out   = make([]Rule, 0, len(collected))
			count int
			total int64
		)

		stat := os.Lstat
		if action == Linked {
			stat = os.Stat
		}

		var (
			paths  []string
			locked map[string]int64
		)

		if stubScan {
			var err error

			locked = make(map[string]int64)
			paths, err = stubbedPaths(g, locked)
			failed = errors.Join(failed, err)
		}

		seen := make(map[string]bool)
		for _, r := range collected {
			if len(r.Targets) == 0 || drop[r.ID] {
				continue
			}

			targets := make([]Target, 0, len(r.Targets))
			keepRule := keep == nil || keep[r.ID]
			selected := false

			for p := range r.Targets {
				if (!keepRule && !keep[p]) || drop[p] {
					continue
				}

				selected = true

				key := strings.ToLower(filepath.Clean(p))
				if seen[key] {
					continue
				}

				seen[key] = true
				_, isLinked := linked[key]

				info, err := stat(p)
				if err != nil {
					if action == Linked {
						if isLinked {
							targets = append(targets, Target{Path: p})
						}

						continue
					}

					if stubScan && errors.Is(err, fs.ErrNotExist) {
						continue
					}

					failed = errors.Join(failed, &PathError{Path: p, Reason: err.Error()})

					continue
				}

				size := info.Size()
				if stubScan {
					if _, ok := locked[strings.ToLower(filepath.Clean(p))]; !ok {
						continue
					}
				} else if stub, err := sparseStub(p, info); err != nil {
					failed = errors.Join(failed, &PathError{Path: p, Reason: err.Error()})

					continue
				} else if size == 0 || stub {
					continue
				}

				if action != Link && action != Unlink && (action == Linked) != isLinked {
					continue
				}

				total += size
				targets = append(targets, Target{Path: p, SizeBytes: &size})
			}

			if !selected || stubScan && len(targets) == 0 {
				continue
			}

			count += len(targets)
			slices.SortFunc(targets, func(a, b Target) int {
				sa, sb := int64(0), int64(0)
				if a.SizeBytes != nil {
					sa = *a.SizeBytes
				}

				if b.SizeBytes != nil {
					sb = *b.SizeBytes
				}

				if sa != sb {
					return cmp.Compare(sb, sa)
				}

				return strings.Compare(a.Path, b.Path)
			})
			out = append(out, Rule{ID: r.ID, Params: r.Params, Targets: targets})
		}

		var recorded Rule

		switch action {
		case Stubs, Unstub:
			recorded.ID = "stubbedIndex"
		case Linked, Unlink:
			paths = slices.Sorted(maps.Values(linked))
			recorded.ID = "linkedMissing"
		case Verify, Dry, Delete, Stub, Link, Duplicates, Dedupe, Hardlinks, Detach, Folders, LinkFolder, Compressible, Compressed, Compress, Decompress:
		}

		if len(paths) > 0 {
			covered := make(map[string]struct{}, count)

			for _, r := range out {
				for _, t := range r.Targets {
					covered[strings.ToLower(filepath.Clean(t.Path))] = struct{}{}
				}
			}

			missing := false

			for _, p := range paths {
				if _, ok := covered[strings.ToLower(filepath.Clean(p))]; ok {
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
					size := locked[strings.ToLower(filepath.Clean(p))]
					t.SizeBytes = &size
					total += size
				}

				if action == Linked {
					entry := index[strings.ToLower(storage.GameRelative(g, p))]

					lib := filepath.Join(entry.library, filepath.FromSlash(entry.rel))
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
		rules, count, total, scanErr = scanRules(g, sel, action)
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
	var tracked map[string]struct{}

	manifests := func() ([]string, error) {
		var found []string
		entries, err := os.ReadDir(g.Root)
		if err != nil {
			return nil, err
		}

		for _, e := range entries {
			if e.Type().IsRegular() && strings.HasSuffix(strings.ToLower(e.Name()), "pkg_version") {
				found = append(found, filepath.Join(g.Root, e.Name()))
			}
		}

		var failed error

		for _, dir := range []string{"StreamingAssets", "Persistent"} {
			root := filepath.Join(g.Data, dir)
			err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
				if err != nil {
					if p != root || !errors.Is(err, fs.ErrNotExist) {
						failed = errors.Join(failed, err)
					}
					return nil
				}

				if !d.Type().IsRegular() {
					return nil
				}

				if inventoryName(d.Name()) {
					found = append(found, p)
				}

				return nil
			})
			failed = errors.Join(failed, err)
		}
		slices.Sort(found)

		return found, failed
	}
	if action == Delete {
		bases := manifestBases(false)
		tracked = make(map[string]struct{}, 8192)

		found, err := manifests()
		if err != nil {
			return Report{}, fmt.Errorf("cannot read the persist manifests: %w", err)
		}

		for _, p := range found {
			data, err := os.ReadFile(p)
			if err != nil {
				return Report{}, fmt.Errorf("cannot read the persist manifests: %w", err)
			}

			for line := range bytes.SplitSeq(data, []byte("\n")) {
				var entry struct {
					RemoteName string `json:"remoteName"`
					LocalName  string `json:"localName"`
				}

				if json.Unmarshal(bytes.TrimSpace(bytes.TrimPrefix(line, []byte("\xef\xbb\xbf"))), &entry) != nil {
					if len(bytes.TrimSpace(line)) == 0 {
						continue
					}

					return Report{}, fmt.Errorf("cannot read the persist manifests: %s: invalid manifest record", p)
				}

				for _, name := range []string{entry.RemoteName, entry.LocalName} {
					if name == "" {
						continue
					}

					rel := filepath.FromSlash(strings.TrimPrefix(name, "/"))
					if !filepath.IsLocal(rel) {
						continue
					}
					for _, base := range bases {
						tracked[strings.ToLower(filepath.Join(base, rel))] = struct{}{}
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

	notify := func(force bool, done, files int, freed, bytes int64) {
		if progress != nil {
			progress(force, done, files, freed, bytes)
		}
	}
	reportChunk := func(done, files int, freed, bytes int64) { notify(false, done, files, freed, bytes) }

	unstubFile := func(path string) error {
		if _, err := (utils.ACL{}).LegacyLock(path, true); err != nil {
			return err
		}
		return (utils.ACL{}).ClearReadOnly(path)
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
			if err := (utils.ACL{}).ClearReadOnly(path); err != nil {
				return err
			}
			defer func() { err = errors.Join(err, (utils.ACL{}).SetReadOnly(path)) }()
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
		return (utils.ACL{}).SetReadOnly(path)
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
				if action == Delete && len(tracked) != 0 {
					_, isTracked = tracked[strings.ToLower(filepath.Clean(t.Path))]
				}

				if action == Stub || isTracked {
					err = stubFile(t.Path, *t.SizeBytes)
				} else {
					err = os.RemoveAll(t.Path)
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
					sizes[strings.ToLower(filepath.Clean(t.Path))] = info.Size()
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

			if action != Unlink || t.SizeBytes != nil {
				notify(true, done, filesTotal, freed, bytesTotal)
			}

			if action == Stub || isTracked {
				handled = append(handled, t.Path)
			}
		}
	}

	copyOver := func(src, dst string, hook func(int64)) error {
		tmp, err := os.CreateTemp(filepath.Dir(dst), ".genshin-cleaner-*")
		if err != nil {
			return err
		}

		tmpName := tmp.Name()

		in, err := os.Open(src)
		if err != nil {
			_ = tmp.Close()
			_ = os.Remove(tmpName)

			return err
		}

		var copied int64

		if hook == nil {
			_, err = io.Copy(tmp, in)
		} else {
			buf := make([]byte, 1<<20)

			for {
				n, rerr := in.Read(buf)
				if n > 0 {
					if _, werr := tmp.Write(buf[:n]); werr != nil {
						err = werr

						break
					}

					copied += int64(n)
					hook(copied)
				}

				if rerr == io.EOF {
					break
				}

				if rerr != nil {
					err = rerr

					break
				}
			}
		}

		_ = in.Close()
		if cerr := tmp.Close(); err == nil {
			err = cerr
		}

		if err == nil {
			_ = (utils.ACL{}).ClearReadOnly(dst)
			err = os.Rename(tmpName, dst)
		}

		if err != nil {
			_ = os.Remove(tmpName)

			return err
		}

		return nil
	}

	resolve := func(p string) string {
		if r, err := filepath.EvalSymlinks(filepath.Clean(p)); err == nil {
			return r
		}

		return filepath.Clean(p)
	}

	within := func(root, p string) bool {
		rel, err := filepath.Rel(root, p)

		return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator))
	}

	insideDir := func(root, p string) bool {
		return within(resolve(root), resolve(p))
	}

	moveFolder := func(gamePath, libPath, library string, restore bool, hook func(int64)) error {
		if !strings.EqualFold(filepath.Dir(gamePath), filepath.Join(g.Data, "StreamingAssets")) || !insideDir(g.Root, filepath.Dir(gamePath)) || !insideDir(library, filepath.Dir(libPath)) || insideDir(g.Root, filepath.Dir(libPath)) {
			return errors.New("invalid resource folder location")
		}

		createLink := func() error {
			err := os.Symlink(libPath, gamePath)
			if !errors.Is(err, windows.ERROR_PRIVILEGE_NOT_HELD) || len(filepath.VolumeName(libPath)) != 2 {
				return err
			}

			name, _ := windows.UTF16FromString(libPath)
			substitute, _ := windows.UTF16FromString(`\??\` + libPath)

			length := 8 + len(substitute) + len(name)
			if length*2 > 16384 {
				return windows.ERROR_FILENAME_EXCED_RANGE
			}

			buf := make([]uint16, length)
			buf[0], buf[1] = windows.IO_REPARSE_TAG_MOUNT_POINT&0xffff, windows.IO_REPARSE_TAG_MOUNT_POINT>>16
			buf[2] = uint16(length*2 - 8)
			buf[5], buf[6], buf[7] = uint16(len(substitute)*2-2), uint16(len(substitute)*2), uint16(len(name)*2-2) // #nosec G115 -- Both UTF-16 buffers fit the 16 KiB limit above.
			copy(buf[8:], substitute)
			copy(buf[8+len(substitute):], name)

			if err = os.Mkdir(gamePath, 0o750); err != nil {
				return err
			}

			path, _ := windows.UTF16PtrFromString(gamePath)

			h, err := windows.CreateFile(path, windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
			if err == nil {
				var returned uint32

				err = windows.DeviceIoControl(h, windows.FSCTL_SET_REPARSE_POINT, (*byte)(unsafe.Pointer(&buf[0])), uint32(length*2), nil, 0, &returned, nil) // #nosec G103 -- Win32 ABI requires native pointers.
				_ = windows.CloseHandle(h)
			}

			if err != nil {
				return errors.Join(err, os.Remove(gamePath))
			}

			return nil
		}

		src, dst := gamePath, libPath
		if restore {
			src, dst = libPath, gamePath
		}

		if info, err := os.Lstat(src); err != nil {
			return err
		} else if !info.IsDir() {
			return errors.New("expected a real directory")
		}

		linked := restore && linkedTo(gamePath, libPath)
		if !linked {
			if _, err := os.Lstat(dst); err == nil {
				return fs.ErrExist
			} else if !errors.Is(err, fs.ErrNotExist) {
				return err
			}
		}

		if linked {
			if err := os.Remove(gamePath); err != nil {
				return err
			}
		}

		err := os.Rename(src, dst)
		if err == nil {
			if restore {
				return nil
			}

			if err = createLink(); err != nil {
				return errors.Join(err, os.Rename(dst, src))
			}

			return nil
		}

		if linked {
			if rollback := createLink(); rollback != nil {
				return errors.Join(err, rollback)
			}
		}

		if !errors.Is(err, windows.ERROR_NOT_SAME_DEVICE) && !errors.Is(err, syscall.EXDEV) {
			return err
		}

		stage, err := os.MkdirTemp(filepath.Dir(dst), ".genshin-copy-*")
		if err != nil {
			return err
		}
		defer func() { _ = os.RemoveAll(stage) }()

		var copied int64

		files := make(map[string]fs.FileInfo)

		err = filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
			if err != nil || p == src {
				return err
			}

			rel, err := filepath.Rel(src, p)
			if err != nil {
				return err
			}

			target := filepath.Join(stage, rel)
			if d.IsDir() {
				return os.Mkdir(target, 0o750)
			}

			if !d.Type().IsRegular() {
				return fmt.Errorf("cannot move nested link: %s", p)
			}

			info, err := d.Info()
			if err != nil {
				return err
			}

			from, _ := windows.UTF16PtrFromString(p)
			to, _ := windows.UTF16PtrFromString(target)

			ok, _, err := copyFile.Call(uintptr(unsafe.Pointer(from)), uintptr(unsafe.Pointer(to)), 1) // #nosec G103 -- Win32 ABI requires native pointers.
			if ok == 0 {
				return &os.PathError{Op: "copy", Path: p, Err: err}
			}

			files[rel] = info
			copied += info.Size()
			hook(copied)

			return nil
		})
		if err != nil {
			return err
		}

		err = filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}

			rel, err := filepath.Rel(src, p)
			if err != nil {
				return err
			}

			info, err := d.Info()
			if err != nil {
				return err
			}

			old := files[rel]
			if old == nil || !info.Mode().IsRegular() || info.Size() != old.Size() || !info.ModTime().Equal(old.ModTime()) {
				return fmt.Errorf("source changed during migration: %s", p)
			}

			delete(files, rel)

			return nil
		})
		if err != nil {
			return err
		}

		if len(files) != 0 {
			return errors.New("source files removed during migration")
		}

		if restore {
			if linked {
				if !linkedTo(gamePath, libPath) {
					return errors.New("directory link changed")
				}

				if err = os.Remove(gamePath); err != nil {
					return err
				}
			}

			if err = os.Rename(stage, dst); err != nil {
				if linked {
					return errors.Join(err, createLink())
				}

				return err
			}

			return os.RemoveAll(src)
		}

		backup, err := os.MkdirTemp(filepath.Dir(src), ".genshin-move-*")
		if err != nil {
			return err
		}
		defer func() { _ = os.Remove(backup) }()

		original := filepath.Join(backup, "original")

		if err = os.Rename(stage, dst); err != nil {
			return err
		}

		if err = os.Rename(src, original); err != nil {
			return errors.Join(err, os.RemoveAll(dst))
		}

		if err = createLink(); err != nil {
			if rollback := os.Rename(original, src); rollback != nil {
				return errors.Join(err, rollback)
			}

			return errors.Join(err, os.RemoveAll(dst))
		}

		return os.RemoveAll(original)
	}

	writeManifest := func(path string, data []byte) (err error) {
		info, err := os.Lstat(path)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}

		if info != nil && !info.Mode().IsRegular() {
			return &PathError{Path: path, Reason: "unsupported inventory target"}
		}

		tmp, err := os.CreateTemp(filepath.Dir(path), ".manifest-*.tmp")
		if err != nil {
			return err
		}

		tmpName := tmp.Name()

		if _, err := tmp.Write(data); err != nil {
			_ = tmp.Close()
			_ = os.Remove(tmpName)

			return err
		}

		err = tmp.Close()
		if err == nil && info != nil && info.Mode().Perm()&0o200 == 0 {
			err = (utils.ACL{}).ClearReadOnly(path)
			if err == nil {
				defer func() { err = errors.Join(err, (utils.ACL{}).SetReadOnly(path)) }()
			}
		}
		if err == nil {
			err = os.Rename(tmpName, path)
		}

		if err != nil {
			_ = os.Remove(tmpName)

			return err
		}

		check, err := os.ReadFile(path)
		if err != nil {
			return err
		}

		if !bytes.Equal(check, data) {
			return &PathError{Path: path, Reason: "read-back mismatch"}
		}

		return nil
	}
	if action == Stub || action == Delete || action == Verify {
		_, err := stubbedPaths(g, sizes)
		mutationErr = errors.Join(mutationErr, err)

		for _, p := range handled {
			if _, ok := sizes[strings.ToLower(filepath.Clean(p))]; !ok {
				mutationErr = errors.Join(mutationErr, &PathError{Path: p, Reason: "stub verification failed"})
			}
		}
	}

	type digest struct{ md5, hash string }

	zeros := map[int64]digest{0: {EmptyFileMD5, EmptyFileHash}}

	if len(sizes) > 0 {
		for _, size := range sizes {
			zeros[size] = digest{}
		}

		md, xx := md5.New(), xxhash.New() // #nosec G401 -- Game manifest format.
		buf := make([]byte, 1<<20)

		var offset int64
		for _, size := range slices.Sorted(maps.Keys(zeros)) {
			for offset < size {
				block := buf[:min(int64(len(buf)), size-offset)]
				md.Write(block)
				_, _ = xx.Write(block)
				offset += int64(len(block))
			}

			zeros[size] = digest{hex.EncodeToString(md.Sum(nil)), fmt.Sprintf("%016x", xx.Sum64())}
		}
	}

	bases := manifestBases(false)
	persistent := filepath.Join(g.Data, "Persistent")
	preferred := manifestBases(true)
	lookup := func(p string) (string, bool) {
		key := strings.ToLower(p)
		if _, ok := sizes[key]; ok {
			return key, true
		}

		const video = "\\videoassets\\"

		root, name, ok := strings.Cut(key, video)
		if !ok {
			return "", false
		}

		const platform = "standalonewindows64\\"

		alt, nested := strings.CutPrefix(name, platform)
		if !nested {
			alt = platform + name
		}

		_, ok = sizes[root+video+alt]
		if ok {
			_, err := os.Lstat(p)
			ok = errors.Is(err, fs.ErrNotExist)
		}

		return root + video + alt, ok
	}
	stubPath := func(manifest string, e manifestEntry) (string, bool) {
		roots := bases
		if strings.HasPrefix(manifest, persistent+string(filepath.Separator)) {
			roots = preferred
		}

		local := strings.TrimPrefix(e.LocalName, "/")
		for _, name := range []string{local, strings.TrimPrefix(e.RemoteName, "/")} {
			if len(sizes) == 0 || !filepath.IsLocal(name) {
				continue
			}

			for i, base := range roots {
				if path, ok := lookup(filepath.Join(base, name)); ok {
					if local != "" && name != local {
						if !filepath.IsLocal(local) {
							return "", false
						}

						for _, root := range roots {
							if _, err := os.Lstat(filepath.Join(root, local)); !errors.Is(err, fs.ErrNotExist) {
								return "", false
							}
						}
					}

					for _, earlier := range roots[:i] {
						if _, err := os.Lstat(filepath.Join(earlier, name)); !errors.Is(err, fs.ErrNotExist) {
							return "", false
						}
					}

					return path, true
				}
			}
		}

		return "", false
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
			notify(false, end, filesTotal, processed, bytesTotal)
			start = end
		}
	case Link, LinkFolder:
		type linkResult struct {
			Linked     int
			Already    int
			MovedBytes int64
		}

		link := func(g game.Game, library string, paths []string, prog func(int, int, int64, int64)) (res linkResult, errs error) {
			if strings.TrimSpace(library) == "" {
				return res, errors.New("no link library given")
			}

			if abs, err := filepath.Abs(filepath.Clean(library)); err == nil {
				library = abs
			}

			validateLibrary := func(g game.Game, library string) error {
				if strings.TrimSpace(library) == "" {
					return errors.New("no link library given")
				}

				resolve := func(p string) string {
					p = filepath.Clean(p)

					dir, rest := p, ""

					for {
						eval, err := filepath.EvalSymlinks(dir)
						if err == nil {
							return filepath.Join(eval, rest)
						}

						parent := filepath.Dir(dir)
						if parent == dir {
							return p
						}

						rest = filepath.Join(filepath.Base(dir), rest)
						dir = parent
					}
				}

				library = resolve(library)
				root := resolve(g.Root)

				for _, pair := range [][2]string{{root, library}, {library, root}} {
					if within(pair[0], pair[1]) {
						return errors.New("the link library and the game directory must not be nested")
					}
				}

				return nil
			}

			if err := validateLibrary(g, library); err != nil {
				return res, err
			}

			if err := os.MkdirAll(library, 0o750); err != nil {
				return res, err
			}

			st, err := storage.LoadLock(g)
			if err != nil {
				return res, err
			}

			sec := st.Game()
			prevLibrary := sec.Library

			if prev := prevLibrary; prev != "" && !strings.EqualFold(filepath.Clean(prev), library) {
				for _, rel := range sec.Links {
					gamePath := filepath.Join(g.Root, filepath.FromSlash(rel))
					oldLibPath := filepath.Join(prev, filepath.FromSlash(rel))

					if linkedTo(gamePath, oldLibPath) {
						return res, fmt.Errorf("the library %s is still in use; unlink its files first", prev)
					}

					if _, err := os.Lstat(gamePath); errors.Is(err, fs.ErrNotExist) {
						if _, serr := os.Stat(oldLibPath); serr == nil || !errors.Is(serr, fs.ErrNotExist) {
							return res, fmt.Errorf("the library %s is still in use; unlink its files first", prev)
						}
					}
				}
			}

			sec.Library = library

			recorded := make(map[string]struct{}, len(sec.Links))
			added := make(map[string]struct{})

			for _, rel := range sec.Links {
				recorded[strings.ToLower(rel)] = struct{}{}
			}

			type job struct {
				path string
				size int64
			}

			var (
				planned []job
				total   int64
			)

			for i, p := range paths {
				info, err := os.Stat(p)
				if err != nil {
					errs = errors.Join(errs, fmt.Errorf("%s: %w", p, err))

					continue
				}

				size := info.Size()
				if action == LinkFolder {
					size = *rules[0].Targets[i].SizeBytes
				}

				stub, err := sparseStub(p, info)
				if err != nil {
					errs = errors.Join(errs, &PathError{Path: p, Reason: err.Error()})

					continue
				}

				if size == 0 || stub {
					continue
				}

				rel := storage.GameRelative(g, p)

				key := strings.ToLower(rel)
				if _, ok := recorded[key]; !ok {
					recorded[key] = struct{}{}
					added[key] = struct{}{}

					sec.Links = append(sec.Links, rel)
				}

				planned = append(planned, job{p, size})
				total += size
			}

			if err := st.Save(); err != nil {
				return res, err
			}

			var (
				doneFiles int
				doneBytes int64
			)

			linkFile := func(g game.Game, library, p string, size int64, hook func(int64)) (already bool, moved int64, err error) {
				if action == LinkFolder {
					libPath := storage.LibraryPath(g, library, p)
					if err := os.MkdirAll(filepath.Dir(libPath), 0o750); err != nil {
						return false, 0, err
					}

					return false, size, moveFolder(p, libPath, library, false, hook)
				}

				_ = (utils.ACL{}).ClearReadOnly(p)

				libPath := storage.LibraryPath(g, library, p)

				libInfo, libErr := os.Lstat(libPath)

				created := errors.Is(libErr, fs.ErrNotExist)
				if libErr != nil {
					if !created {
						return false, 0, libErr
					}

					if err := os.MkdirAll(filepath.Dir(libPath), 0o750); err != nil {
						return false, 0, err
					}
				} else if linkedTo(p, libPath) {
					return true, 0, nil
				}

				if resolved, rerr := filepath.EvalSymlinks(filepath.Dir(libPath)); rerr == nil && insideDir(g.Root, resolved) {
					return false, 0, fmt.Errorf("library path resolves inside the game directory: %s", libPath)
				}

				sameContent := func(a, b string) (bool, error) {
					hashFile := func(p string) ([]byte, error) {
						file, err := os.Open(p)
						if err != nil {
							return nil, err
						}
						defer func() { _ = file.Close() }()

						hash := sha256.New()
						if _, err := io.Copy(hash, file); err != nil {
							return nil, err
						}

						return hash.Sum(nil), nil
					}

					sumA, err := hashFile(a)
					if err != nil {
						return false, err
					}

					sumB, err := hashFile(b)
					if err != nil {
						return false, err
					}

					return bytes.Equal(sumA, sumB), nil
				}

				if created {
					if err := copyOver(p, libPath, hook); err != nil {
						return false, 0, err
					}

					moved = size
				} else {
					if libInfo.Mode()&fs.ModeSymlink != 0 || !libInfo.Mode().IsRegular() {
						return false, 0, fmt.Errorf("library entry is not a regular file: %s", libPath)
					}

					libInfo, ierr := os.Stat(libPath)
					if ierr != nil {
						return false, 0, ierr
					}

					gameInfo, gerr := os.Stat(p)
					if gerr != nil {
						return false, 0, gerr
					}

					if os.SameFile(gameInfo, libInfo) {
						return false, 0, fmt.Errorf("library entry is the game file itself: %s", libPath)
					}

					if libInfo.Size() != size {
						return false, 0, fmt.Errorf("library copy differs: %s", libPath)
					}

					same, cerr := sameContent(p, libPath)
					if cerr != nil {
						return false, 0, cerr
					}

					if !same {
						return false, 0, fmt.Errorf("library copy differs: %s", libPath)
					}
				}

				if err := os.Remove(p); err != nil {
					if created {
						_ = os.Remove(libPath)
					}

					return false, 0, err
				}

				if err := os.Symlink(libPath, p); err != nil {
					if rerr := copyOver(libPath, p, hook); rerr != nil {
						return false, 0, errors.Join(err, fmt.Errorf("restore failed, library copy kept at %s: %w", libPath, rerr))
					}

					if created {
						_ = os.Remove(libPath)
					}

					return false, 0, err
				}

				return false, moved, nil
			}

			for _, j := range planned {
				p := j.path

				if _, err := os.Stat(p); err != nil {
					errs = errors.Join(errs, err)

					continue
				}

				base := doneBytes
				hook := func(copied int64) {
					doneBytes = base + copied

					if prog != nil {
						prog(doneFiles, len(planned), doneBytes, total)
					}
				}

				already, moved, lerr := linkFile(g, library, p, j.size, hook)
				if lerr != nil {
					errs = errors.Join(errs, &PathError{Path: p, Reason: lerr.Error()})

					if _, statErr := os.Lstat(p); statErr == nil && !linkedTo(p, storage.LibraryPath(g, library, p)) {
						rel := storage.GameRelative(g, p)
						if _, isNew := added[strings.ToLower(rel)]; isNew {
							sec.Links = slices.DeleteFunc(sec.Links, func(s string) bool { return strings.EqualFold(s, rel) })

							if len(sec.Links) == 0 && res.Linked == 0 && res.Already == 0 {
								sec.Library = prevLibrary
							}

							if serr := st.Save(); serr != nil {
								errs = errors.Join(errs, serr)
							}
						}
					}

					continue
				}

				doneFiles++
				doneBytes = base + j.size

				if prog != nil {
					prog(doneFiles, len(planned), doneBytes, total)
				}

				if moved > 0 {
					res.MovedBytes += moved
				}

				if already {
					res.Already++
				} else {
					res.Linked++
				}
			}

			return res, errs
		}

		res, err := link(g, linkDir, handled, reportChunk)
		mutationErr = errors.Join(mutationErr, err)
		done = res.Linked + res.Already
		freed = res.MovedBytes

		_ = caelum.Info(fmt.Sprintf("link: moved %d, already linked %d, moved %d bytes",
			res.Linked, res.Already, res.MovedBytes), caelum.String("source", "backend"))
	case Unlink:
		unlink := func(g game.Game, paths []string, prog func(int, int, int64, int64)) ([]string, error) {
			st, index, err := linkIndex(g)
			if err != nil {
				return nil, err
			}

			if len(index) == 0 {
				return nil, errors.New("no link library recorded for this game version")
			}

			type job struct {
				rel     string
				game    string
				lib     string
				libRoot string
				libSize int64
			}

			jobs := make([]job, 0, len(paths))

			var (
				total int64
				errs  error
			)

			for _, p := range paths {
				rel := storage.GameRelative(g, p)

				entry, ok := index[strings.ToLower(rel)]
				if !ok {
					continue
				}

				gamePath := filepath.Join(g.Root, filepath.FromSlash(entry.rel))
				libPath := filepath.Join(entry.library, filepath.FromSlash(entry.rel))

				size := int64(0)
				if info, serr := os.Stat(libPath); serr == nil {
					size = info.Size()
					if info.IsDir() {
						size, serr = folderSize(libPath)
						if serr != nil {
							errs = errors.Join(errs, &PathError{Path: p, Reason: serr.Error()})

							continue
						}
					}
				}

				jobs = append(jobs, job{rel: entry.rel, game: gamePath, lib: libPath, libRoot: entry.library, libSize: size})
				total += size
			}

			var (
				unlinked  []string
				dropped   = make(map[string]struct{}, len(jobs))
				doneFiles int
				doneBytes int64
			)

			unlinkJob := func(gamePath, libPath, libRoot string, hook func(int64)) (moved, stale bool, err error) {
				if _, err := os.Lstat(gamePath); err != nil {
					if !errors.Is(err, fs.ErrNotExist) {
						return false, false, err
					}

					if _, serr := os.Stat(libPath); serr != nil {
						if errors.Is(serr, fs.ErrNotExist) {
							return false, true, nil
						}

						return false, false, fmt.Errorf("library copy unreadable: %w", serr)
					}
				} else if !linkedTo(gamePath, libPath) {
					return false, true, nil
				}

				moveBack := func(libPath, gamePath, libRoot string, hook func(int64)) error {
					info, err := os.Lstat(libPath)
					if err != nil {
						return err
					}

					if info.IsDir() {
						return moveFolder(gamePath, libPath, libRoot, true, hook)
					}

					if err := os.Remove(gamePath); err != nil && !errors.Is(err, fs.ErrNotExist) {
						return err
					}

					err = os.Rename(libPath, gamePath)
					if errors.Is(err, syscall.EXDEV) {
						if err = copyOver(libPath, gamePath, hook); err != nil {
							return err
						}

						if err := os.Remove(libPath); err != nil {
							return fmt.Errorf("library copy kept at %s: %w", libPath, err)
						}
					} else if err != nil {
						return err
					}

					_ = (utils.ACL{}).ClearReadOnly(gamePath)

					pruneEmptyDirs := func(root, dir string) {
						root = filepath.Clean(root)

						for {
							dir = filepath.Clean(dir)
							if !insideDir(root, dir) || strings.EqualFold(dir, root) {
								return
							}

							if os.Remove(dir) != nil {
								return
							}

							dir = filepath.Dir(dir)
						}
					}

					pruneEmptyDirs(libRoot, filepath.Dir(libPath))

					return nil
				}

				err = moveBack(libPath, gamePath, libRoot, hook)

				return err == nil, false, err
			}

			for _, j := range jobs {
				base := doneBytes
				hook := func(copied int64) {
					doneBytes = base + copied

					if prog != nil {
						prog(doneFiles, len(jobs), doneBytes, total)
					}
				}

				moved, stale, jerr := unlinkJob(j.game, j.lib, j.libRoot, hook)
				if jerr != nil {
					errs = errors.Join(errs, fmt.Errorf("%s: %w", j.game, jerr))

					continue
				}

				if moved {
					doneFiles++
					doneBytes = base + j.libSize

					if prog != nil {
						prog(doneFiles, len(jobs), doneBytes, total)
					}

					unlinked = append(unlinked, j.game)
				}

				if moved || stale {
					dropped[strings.ToLower(j.rel)] = struct{}{}
				}
			}

			for _, sec := range st.All() {
				if sec == nil || len(sec.Links) == 0 {
					continue
				}

				sec.Links = slices.DeleteFunc(sec.Links, func(rel string) bool {
					_, ok := dropped[strings.ToLower(rel)]

					return ok
				})
			}

			if serr := st.Save(); serr != nil {
				errs = errors.Join(errs, serr)
			}

			return unlinked, errs
		}

		unlinked, err := unlink(g, handled, reportChunk)
		mutationErr = errors.Join(mutationErr, err)
		done = len(unlinked)

		_ = caelum.Info(fmt.Sprintf("unlink: moved back %d independent copies", len(unlinked)), caelum.String("source", "backend"))
	case Stub, Delete, Verify, Unstub:
		if len(sizes) == 0 && action != Verify && action != Stub {
			break
		}

		files, scanFailed := manifests()
		stats := &ManifestReport{Found: len(files), Stubs: len(sizes)}
		report.Manifests = stats

		for _, dir := range []string{filepath.Join(g.Data, "StreamingAssets", "AssetBundles"), persistent} {
			for _, name := range []string{"res_revision", "res_revision_eternal", "data_revision", "silence_revision", "audio_revision"} {
				path := filepath.Join(dir, name)

				raw, err := os.ReadFile(path) // #nosec G304 -- Fixed local revision markers.
				if errors.Is(err, fs.ErrNotExist) {
					continue
				}

				value := strings.TrimSpace(string(raw))
				if _, parseErr := strconv.ParseUint(value, 10, 64); err != nil || parseErr != nil {
					stats.Problems = append(stats.Problems, path+" (unreadable revision)")

					continue
				}

				stats.Revisions = append(stats.Revisions, filepath.Base(dir)+"/"+name+" = "+value)
			}
		}

		matched := make(map[string]bool)
		inventoryErr := scanFailed
		stats.PermissionDenied = errors.Is(mutationErr, fs.ErrPermission) || errors.Is(scanErr, fs.ErrPermission) || errors.Is(scanFailed, fs.ErrPermission)
		verifyOnly := action == Verify
		restore := action == Unstub
		bom := []byte("\xef\xbb\xbf")
		keyOf := func(e manifestEntry) string { return strings.ToLower(cmp.Or(e.RemoteName, e.LocalName)) }
		patch := func(line []byte, size int64, sum digest) ([]byte, error) {
			dec := json.NewDecoder(bytes.NewReader(line))
			if t, err := dec.Token(); err != nil || t != json.Delim('{') {
				return nil, errors.New("expected JSON object")
			}

			var (
				out  bytes.Buffer
				last int64
			)

			seen := make(map[string]bool)

			for dec.More() {
				t, err := dec.Token()
				if err != nil {
					return nil, err
				}

				key, _ := t.(string)
				if seen[key] {
					return nil, fmt.Errorf("duplicate field %q", key)
				}

				seen[key] = true

				var raw json.RawMessage
				if err := dec.Decode(&raw); err != nil {
					return nil, err
				}

				var value string

				switch key {
				case "fileSize":
					if len(raw) == 0 || raw[0] < '0' || raw[0] > '9' {
						return nil, errors.New("invalid fileSize")
					}

					value = strconv.FormatInt(size, 10)
				case "md5", "hash":
					h := sum.hash
					if key == "md5" {
						h = sum.md5
					}

					var old string
					if json.Unmarshal(raw, &old) != nil || len(old) != len(h) {
						return nil, fmt.Errorf("invalid %s", key)
					}

					if _, err := hex.DecodeString(old); err != nil {
						return nil, err
					}

					value = strconv.Quote(h)
				default:
					continue
				}

				end := dec.InputOffset()
				out.Write(line[last : end-int64(len(raw))])
				out.WriteString(value)

				last = end
			}

			if !seen["fileSize"] || !seen["md5"] && !seen["hash"] {
				return nil, errors.New("missing fileSize or digest")
			}

			out.Write(line[last:])

			return out.Bytes(), nil
		}

		type childRecord struct {
			size    int64
			sum     digest
			tracked bool
		}

		children := make(map[string]childRecord)

		slices.SortStableFunc(files, func(a, b string) int {
			return cmp.Compare(strings.Count(b, string(filepath.Separator)), strings.Count(a, string(filepath.Separator)))
		})

		for _, p := range files {
			rootInventory := strings.EqualFold(filepath.Dir(p), g.Root)

			syncFile := func() error {
				childChecks := 0

				if restore {
					if _, selected := sizes[strings.ToLower(filepath.Clean(p))]; selected {
						return nil
					}
				}

				dst := storage.ManifestBackup(g, p)

				prev, err := os.ReadFile(dst)
				if err != nil && !errors.Is(err, fs.ErrNotExist) {
					return err
				}

				if restore && prev == nil && !rootInventory {
					return nil
				}

				data, err := os.ReadFile(p)
				if err != nil {
					return err
				}

				if len(bytes.TrimSpace(bytes.TrimPrefix(data, bom))) == 0 {
					return errors.New("empty inventory")
				}

				originals := make(map[string][]byte)

				var keys []string

				for line := range bytes.SplitSeq(bytes.TrimPrefix(prev, bom), []byte("\n")) {
					line = bytes.TrimSuffix(line, []byte("\r"))
					if len(bytes.TrimSpace(line)) == 0 {
						continue
					}

					var e manifestEntry
					if json.Unmarshal(line, &e) != nil || keyOf(e) == "" || e.FileSize <= 0 {
						return fmt.Errorf("invalid backup %s", dst)
					}

					key := keyOf(e)
					if _, exists := originals[key]; exists {
						return fmt.Errorf("duplicate backup key %q", key)
					}

					keys = append(keys, key)
					originals[key] = line
				}

				var out bytes.Buffer
				if bytes.HasPrefix(data, bom) {
					out.Write(bom)
				}

				var (
					touched     []string
					dirtyBackup bool
				)

				seen := make(map[string]bool)

				lineNo := 0
				for line := range bytes.SplitAfterSeq(bytes.TrimPrefix(data, bom), []byte("\n")) {
					lineNo++

					body := bytes.TrimRight(line, "\r\n")
					if len(bytes.TrimSpace(body)) == 0 {
						out.Write(line)

						continue
					}

					var entry manifestEntry
					if json.Unmarshal(body, &entry) != nil || keyOf(entry) == "" {
						return fmt.Errorf("unsupported inventory format at line %d", lineNo)
					}

					path, ok := stubPath(p, entry)
					child, ref := children[strings.ToLower(filepath.ToSlash(filepath.Clean(strings.TrimPrefix(cmp.Or(entry.LocalName, entry.RemoteName), "/"))))]

					ref = ref && rootInventory && (verifyOnly || child.tracked)
					if !ok && !ref {
						out.Write(line)

						continue
					}

					key := keyOf(entry)
					if seen[key] {
						return fmt.Errorf("ambiguous inventory key %q", key)
					}

					seen[key] = true
					size := sizes[path]
					sum := zeros[size]

					if ref {
						size, sum = child.size, child.sum
					}

					expected, err := patch(body, size, sum)
					if err != nil {
						return fmt.Errorf("line %d: %w", lineNo, err)
					}

					var check manifestEntry
					if json.Unmarshal(expected, &check) != nil || check.FileSize != size || check.MD5 != "" && check.MD5 != sum.md5 || check.Hash != "" && check.Hash != sum.hash {
						return fmt.Errorf("line %d: digest verification failed", lineNo)
					}

					orig := originals[key]

					consistent := entry.FileSize == size && (entry.MD5 == "" || strings.EqualFold(entry.MD5, sum.md5)) && (entry.Hash == "" || strings.EqualFold(entry.Hash, sum.hash))
					if consistent {
						expected = body
					}

					switch {
					case ref:
						if !consistent {
							if verifyOnly {
								mutationErr = errors.Join(mutationErr, &PathError{Path: p, Reason: fmt.Sprintf("line %d: child inventory mismatch (%s)", lineNo, key)})

								out.Write(line)

								continue
							}

							if orig == nil {
								if entry.FileSize <= 0 {
									return fmt.Errorf("invalid child inventory size for %s", key)
								}

								keys = append(keys, key)
								originals[key] = body
								dirtyBackup = true
							} else if restore {
								var original manifestEntry
								if json.Unmarshal(orig, &original) == nil && original.FileSize == size && strings.EqualFold(original.MD5, check.MD5) && strings.EqualFold(original.Hash, check.Hash) {
									originalPatch, err := patch(orig, size, sum)
									if err == nil && bytes.Equal(originalPatch, expected) {
										expected = orig
									}
								}
							}
						}

						childChecks++

						out.Write(expected)
						out.Write(line[len(body):])

						continue
					case restore:
						if orig == nil || bytes.Equal(orig, body) {
							out.Write(line)

							continue
						}

						var metadata [2]map[string]any

						for i, record := range [][]byte{orig, body} {
							decoder := json.NewDecoder(bytes.NewReader(record))
							decoder.UseNumber()

							if err := decoder.Decode(&metadata[i]); err != nil {
								return fmt.Errorf("invalid restore record %s: %w", key, err)
							}

							for _, name := range []string{"fileSize", "md5", "hash"} {
								delete(metadata[i], name)
							}
						}

						if !consistent {
							out.Write(line)

							continue
						}

						if !reflect.DeepEqual(metadata[0], metadata[1]) {
							return fmt.Errorf("metadata changed for %s", key)
						}

						expected = orig
					case !consistent:
						if entry.FileSize <= 0 {
							return fmt.Errorf("line %d: invalid original size for %s", lineNo, key)
						}

						if verifyOnly {
							mutationErr = errors.Join(mutationErr, &PathError{Path: p, Reason: fmt.Sprintf("line %d: stub size or digest mismatch (%s)", lineNo, key)})

							out.Write(line)

							continue
						}

						if orig == nil {
							keys = append(keys, key)
						}

						if !bytes.Equal(orig, body) {
							if orig != nil && (strings.EqualFold(entry.Hash, sum.hash) || strings.EqualFold(entry.MD5, sum.md5)) {
								fixed, err := patch(orig, size, sum)
								if err != nil || !bytes.Equal(fixed, expected) {
									return fmt.Errorf("conflicting backup for %s", key)
								}

								break
							}

							originals[key] = body
							dirtyBackup = true
						}
					case orig == nil:
						stats.Problems = append(stats.Problems, fmt.Sprintf("%s:%d missing original record (%s)", p, lineNo, key))
					}

					touched = append(touched, path)

					out.Write(expected)
					out.Write(line[len(body):])
				}

				stats.Parsed++

				if dirtyBackup && !verifyOnly {
					var payload bytes.Buffer
					for _, key := range keys {
						payload.Write(originals[key])
						payload.WriteByte('\n')
					}

					if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
						return err
					}

					if err := writeManifest(dst, payload.Bytes()); err != nil {
						return err
					}
				}

				if !verifyOnly && !bytes.Equal(data, out.Bytes()) {
					current, err := os.ReadFile(p)
					if err != nil {
						return err
					}

					if !bytes.Equal(current, data) {
						return errors.New("inventory changed during operation")
					}

					if err := writeManifest(p, out.Bytes()); err != nil {
						return err
					}

					stats.Changed++
				}

				if !rootInventory {
					sum := md5.Sum(out.Bytes()) // #nosec G401 -- Game inventory format.
					children[strings.ToLower(storage.GameRelative(g, p))] = childRecord{int64(out.Len()), digest{hex.EncodeToString(sum[:]), fmt.Sprintf("%016x", xxhash.Sum64(out.Bytes()))}, len(touched) > 0 || prev != nil}
				}

				if (verifyOnly || len(touched) > 0 || prev != nil) && strings.EqualFold(p, filepath.Join(g.Data, "StreamingAssets", "res_versions_streaming")) {
					hash := []byte(children[strings.ToLower(storage.GameRelative(g, p))].sum.md5)
					dest := filepath.Join(persistent, "base_res_version_hash")

					actual, err := os.ReadFile(dest) // #nosec G304 -- Fixed local resource digest.
					if err != nil && !errors.Is(err, fs.ErrNotExist) {
						return err
					}

					if !bytes.EqualFold(bytes.TrimSpace(actual), hash) {
						if verifyOnly {
							return errors.New("base_res_version_hash missing or inconsistent")
						}

						if err := os.MkdirAll(persistent, 0o750); err != nil {
							return err
						}

						if err := writeManifest(dest, hash); err != nil {
							return err
						}
					}
				}

				for _, path := range touched {
					matched[path] = true
				}

				stats.Verified += len(touched) + childChecks

				return nil
			}
			if err := syncFile(); err != nil {
				stats.PermissionDenied = stats.PermissionDenied || errors.Is(err, fs.ErrPermission)
				inventoryErr = errors.Join(inventoryErr, &PathError{Path: p, Reason: err.Error()})
			}
		}

		mutationErr = errors.Join(mutationErr, inventoryErr)
		stats.Matched = len(matched)

		if !restore {
			for _, path := range slices.Sorted(maps.Keys(sizes)) {
				if !matched[path] {
					stats.Problems = append(stats.Problems, path)
				}
			}

			break
		}

		if inventoryErr != nil {
			failed := []error{mutationErr}
			for _, p := range handled {
				failed = append(failed, &PathError{Path: p, Reason: "still locked because inventory restoration failed"})
			}

			mutationErr = errors.Join(failed...)

			break
		}

		for _, p := range handled {
			err := unstubFile(p)
			if err == nil {
				var f *os.File

				f, err = os.OpenFile(p, os.O_WRONLY, 0) // #nosec G304 -- Verify write access to the selected stub.
				if err == nil {
					err = f.Close()
				}

				if err != nil {
					err = errors.Join(err, (utils.ACL{}).SetReadOnly(p))
				}
			}

			if err != nil {
				mutationErr = errors.Join(mutationErr, &PathError{Path: p, Reason: err.Error()})

				continue
			}

			done++
			notify(true, done, filesTotal, freed, bytesTotal)
		}

	case Dry, Stubs, Linked, Duplicates, Hardlinks, Folders, Compressible, Compressed, Dedupe, Detach:
	}

	if action == Compress || action == Decompress || action == Detach {
		notify(true, filesTotal, filesTotal, bytesTotal, bytesTotal)
	} else {
		notify(true, done, filesTotal, freed, bytesTotal)
	}

	report.DoneItems, report.FreedBytes, report.StubbedInstead = done, freed, stubbedInstead
	report.Failed = errors.Join(scanErr, mutationErr)

	if stubbedInstead > 0 {
		_ = caelum.Info(fmt.Sprintf("%d manifest-tracked media file(s) kept as stubs instead of being deleted", stubbedInstead), caelum.String("source", "backend"))
	}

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

const (
	EmptyFileMD5  = "d41d8cd98f00b204e9800998ecf8427e"
	EmptyFileHash = "ef46db3751d8e999"
)
