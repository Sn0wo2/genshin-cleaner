package genshin

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// Empty-file fingerprints used by every miHoYo manifest for a 0-byte asset.
// The game validates all three fields, not just fileSize: leaving md5/hash at
// their old values is what made an earlier 7.x attempt re-download the file.
const (
	EmptyFileMD5  = "d41d8cd98f00b204e9800998ecf8427e"
	EmptyFileHash = "ef46db3751d8e999"
)

var (
	manifestMD5Re  = regexp.MustCompile(`("md5"\s*:\s*")[0-9a-fA-F]{32}(")`)
	manifestHashRe = regexp.MustCompile(`("hash"\s*:\s*")[0-9a-fA-F]{16}(")`)
	manifestSizeRe = regexp.MustCompile(`("fileSize"\s*:\s*)\d+`)
	infoLineRe     = regexp.MustCompile(`([A-Za-z]+Win[0-9.]+)_\d+_(\d+)_(\d+)_(\d+)_(\d+)`)
)

// SyncResult reports the GenshinSlimmer-style manifest synchronisation pass.
type SyncResult struct {
	Manifests      []string // persist manifests whose bytes changed
	Entries        int      // manifest lines pinned to the empty-file triple
	RemovedCount   int      // partial-download / duplicate files removed
	RemovedBytes   int64    // bytes reclaimed by that cleanup
	KeptCount      int      // Persistent files kept because no StreamingAssets twin exists
	Revision       string   // R written to res_revision / res_revision_eternal
	RevisionSource string   // where R came from
	Backup         string   // backup directory, empty if nothing changed
}

// PersistManifests lists the manifests the in-game patcher actually trusts:
// every *versions*persist* file under Persistent plus the audio variants.
// Streaming manifests (res_versions_streaming, video_versions_streaming) and
// the launcher's pkg_version are deliberately NOT touched: pinning those was
// what made the previous attempt diverge from what the game expects.
func PersistManifests(g Genshin) ([]string, error) {
	root := filepath.Join(g.Data, "Persistent")

	var out []string

	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if os.IsNotExist(err) {
				return nil
			}

			return err
		}

		if d.IsDir() {
			return nil
		}

		name := strings.ToLower(d.Name())
		if isManifestBackup(name) {
			return nil
		}

		persist := strings.Contains(name, "versions") && strings.Contains(name, "persist")

		audio := strings.Contains(name, "audio") && strings.Contains(name, "versions")
		if persist || audio {
			out = append(out, path)
		}

		return nil
	})
	if err != nil {
		return nil, err
	}

	sort.Strings(out)

	return out, nil
}

func isManifestBackup(name string) bool {
	for _, suffix := range []string{".bak", ".orig", ".tmp", ".backup", ".old", "~"} {
		if strings.HasSuffix(name, suffix) {
			return true
		}
	}

	return strings.Contains(name, ".fufu_orig") || strings.Contains(name, ".backup.")
}

type stubIndex struct {
	names map[string]struct{} // lower-case base name
	tails map[string]struct{} // lower-case "parent/base" suffix
	exact map[string]struct{} // lower-case absolute path
}

func newStubIndex() *stubIndex {
	return &stubIndex{
		names: make(map[string]struct{}, 1024),
		tails: make(map[string]struct{}, 1024),
		exact: make(map[string]struct{}, 1024),
	}
}

func (idx *stubIndex) add(path string) {
	clean := filepath.Clean(path)
	slash := strings.ToLower(filepath.ToSlash(clean))
	idx.exact[slash] = struct{}{}

	parts := strings.Split(slash, "/")
	if len(parts) == 0 {
		return
	}

	idx.names[parts[len(parts)-1]] = struct{}{}

	if len(parts) >= 2 {
		idx.tails[parts[len(parts)-2]+"/"+parts[len(parts)-1]] = struct{}{}
	}
}

func (idx *stubIndex) match(remoteName string) bool {
	name := strings.ToLower(strings.TrimPrefix(strings.ReplaceAll(remoteName, "\\", "/"), "/"))
	if name == "" {
		return false
	}

	if _, ok := idx.names[path.Base(name)]; ok {
		return true
	}

	parts := strings.Split(name, "/")
	if len(parts) >= 2 {
		if _, ok := idx.tails[parts[len(parts)-2]+"/"+parts[len(parts)-1]]; ok {
			return true
		}
	}

	for exact := range idx.exact {
		if strings.HasSuffix(exact, "/"+name) {
			return true
		}
	}

	return false
}

// CollectStubIndex builds the lookup from the explicit paths we just stubbed
// plus every 0-byte media file already present in the known asset roots. The
// second half matters for --post-update: a launcher can leave a 0-byte file
// behind without the manifest entry being pinned.
func CollectStubIndex(g Genshin, paths []string) *stubIndex {
	idx := newStubIndex()

	for _, path := range paths {
		idx.add(path)
	}

	roots := []string{
		filepath.Join(g.Data, "StreamingAssets", "VideoAssets", "StandaloneWindows64"),
		filepath.Join(g.Data, "Persistent", "VideoAssets", "StandaloneWindows64"),
		filepath.Join(g.Data, "StreamingAssets", "AudioAssets", "BeyondUGC"),
		filepath.Join(g.Data, "Persistent", "AudioAssets", "BeyondUGC"),
		filepath.Join(g.Data, "StreamingAssets", "AudioAssets", "MusicGame"),
	}

	for _, root := range roots {
		_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return nil
			}

			info, err := d.Info()
			if err == nil && info.Size() == 0 {
				idx.add(path)
			}

			return nil
		})
	}

	return idx
}

// rewritePersistManifest pins every line whose remoteName matches a stub.
// It edits only the three value fields, preserving key order, spacing and the
// CRLF line endings the game itself writes.
func rewritePersistManifest(data []byte, idx *stubIndex) ([]byte, int) {
	var out bytes.Buffer

	entries := 0

	for _, line := range bytes.SplitAfter(data, []byte("\n")) {
		if len(line) == 0 {
			continue
		}

		var entry struct {
			RemoteName string `json:"remoteName"`
		}

		trimmed := bytes.TrimSpace(line)
		if len(trimmed) > 0 && json.Unmarshal(trimmed, &entry) == nil && entry.RemoteName != "" && idx.match(entry.RemoteName) {
			before := line
			line = manifestSizeRe.ReplaceAll(line, []byte(`${1}0`))
			line = manifestMD5Re.ReplaceAll(line, []byte(`${1}`+EmptyFileMD5+`${2}`))
			line = manifestHashRe.ReplaceAll(line, []byte(`${1}`+EmptyFileHash+`${2}`))

			// Very old manifests omit hash entirely. Add it before the closing
			// brace so the strict 7.1+ check has a value to compare.
			if !bytes.Contains(line, []byte(`"hash"`)) {
				body := bytes.TrimRight(line, "\r\n")

				ending := line[len(body):]
				if len(body) > 0 && body[len(body)-1] == '}' {
					body = append(body[:len(body)-1:len(body)-1], []byte(`, "hash": "`+EmptyFileHash+`"}`)...)
					line = append(body, ending...)
				}
			}

			if !bytes.Equal(before, line) {
				entries++
			}
		}

		out.Write(line)
	}

	if entries == 0 {
		return data, 0
	}

	return out.Bytes(), entries
}

// SyncManifests performs the full GenshinSlimmer v14 sync:
//
//  1. delete Persistent\VideoAssets duplicates/partial downloads and
//     Persistent\*versions_remote*;
//  2. pin every stubbed asset in every *versions*persist* manifest to
//     0 / d41d8... / ef46db...;
//  3. write res_revision + res_revision_eternal from the newest R we know.
//
// It never touches res_versions_streaming, video_versions_streaming or
// pkg_version. Those are launcher-facing manifests; the in-game checker reads
// the persist set.
func SyncManifests(g Genshin, stubPaths []string) (SyncResult, error) {
	var (
		res  SyncResult
		errs error
	)

	removed, bytesFreed, kept, cerr := CleanPersistentArtifacts(g, stubPaths)
	res.RemovedCount, res.RemovedBytes, res.KeptCount = len(removed), bytesFreed, kept

	if cerr != nil {
		errs = errors.Join(errs, cerr)
	}

	idx := CollectStubIndex(g, stubPaths)

	manifests, merr := PersistManifests(g)
	if merr != nil {
		return res, errors.Join(errs, merr)
	}

	for _, path := range manifests {
		data, rerr := os.ReadFile(path)
		if rerr != nil {
			errs = errors.Join(errs, rerr)

			continue
		}

		out, entries := rewritePersistManifest(data, idx)
		if entries == 0 {
			continue
		}

		if berr := backupManifestFile(g, path, data); berr != nil {
			errs = errors.Join(errs, berr)

			continue
		}

		if werr := writeManifest(path, out, false); werr != nil {
			errs = errors.Join(errs, werr)

			continue
		}

		res.Manifests = append(res.Manifests, path)
		res.Entries += entries
	}

	if len(res.Manifests) > 0 {
		res.Backup = filepath.Join(g.Root, backupDir, g.Ver)
	}

	rev, source := newestRevision(g)
	if rev != "" {
		for _, name := range []string{"res_revision", "res_revision_eternal"} {
			path := filepath.Join(g.Data, "Persistent", name)
			if werr := writeManifest(path, []byte(rev), false); werr != nil {
				errs = errors.Join(errs, werr)

				continue
			}
		}

		res.Revision, res.RevisionSource = rev, source
	}

	return res, errs
}

// backupManifestFile keeps a pristine copy per manifest. A manifest that
// already contains our empty-file md5 is a patched one, so an existing backup
// must not be overwritten with it. A pristine manifest (fresh install or a
// major update) always refreshes the backup, which is what makes --restore
// work across silent updates of the same game version.
func backupManifestFile(g Genshin, path string, data []byte) error {
	dst := filepath.Join(g.Root, backupDir, g.Ver, strings.TrimPrefix(path, g.Root))

	// A manifest that already contains our empty-file md5 is patched. Keep an
	// existing pristine backup, but never create a new one from patched bytes.
	if bytes.Contains(data, []byte(EmptyFileMD5)) {
		return nil
	}

	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return err
	}

	return os.WriteFile(dst, data, 0o600)
}

// CleanPersistentArtifacts removes state that makes the game ignore a perfectly
// valid 0-byte stub:
//
//   - Persistent\VideoAssets is a patched copy of StreamingAssets\VideoAssets.
//     If it exists, the game happily uses it instead of the stub. Only files
//     that have a StreamingAssets twin are deleted; anything unique is kept so
//     a user cannot lose the only copy of an asset.
//   - Persistent\*versions_remote* are server manifests that can override the
//     local persist set.
func CleanPersistentArtifacts(g Genshin, stubPaths []string) ([]string, int64, int, error) {
	persistent := filepath.Join(g.Data, "Persistent")
	video := filepath.Join(persistent, "VideoAssets")
	streamingVideo := filepath.Join(g.Data, "StreamingAssets", "VideoAssets")

	var (
		removed []string
		freed   int64
		kept    int
		errs    error
	)

	// lower-case relative path -> size in StreamingAssets, and the subset of
	// names the caller explicitly stubbed
	twins := make(map[string]int64, 512)
	stubNames := make(map[string]struct{}, len(stubPaths))

	_ = filepath.WalkDir(streamingVideo, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}

		rel, rerr := filepath.Rel(streamingVideo, path)
		if rerr == nil {
			info, ierr := d.Info()
			if ierr == nil {
				twins[strings.ToLower(filepath.ToSlash(rel))] = info.Size()
			}
		}

		return nil
	})

	for _, p := range stubPaths {
		stubNames[strings.ToLower(filepath.Base(p))] = struct{}{}
	}

	_ = filepath.WalkDir(video, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if !os.IsNotExist(err) {
				errs = errors.Join(errs, err)
			}

			return nil
		}

		if d.IsDir() {
			return nil
		}

		info, ierr := d.Info()
		if ierr != nil {
			errs = errors.Join(errs, ierr)

			return nil
		}

		rel, rerr := filepath.Rel(video, path)
		if rerr != nil {
			return nil
		}

		lower := strings.ToLower(filepath.ToSlash(rel))
		twinSize, hasTwin := twins[lower]
		_, explicit := stubNames[strings.ToLower(filepath.Base(path))]

		if strings.HasSuffix(lower, ".tmp") || (hasTwin && (twinSize == 0 || explicit)) {
			if rerr := os.Remove(path); rerr != nil {
				errs = errors.Join(errs, rerr)
			} else {
				removed = append(removed, path)
				freed += info.Size()
			}

			return nil
		}

		kept++

		return nil
	})

	// Remove now-empty directories, deepest first. WalkDir visits parents
	// before children, so a single pass would always fail on a parent that
	// still holds a kept file's subdirectory.
	var dirs []string

	_ = filepath.WalkDir(video, func(path string, d fs.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			dirs = append(dirs, path)
		}

		return nil
	})

	slices.SortFunc(dirs, func(a, b string) int {
		return strings.Count(b, string(os.PathSeparator)) - strings.Count(a, string(os.PathSeparator))
	})

	for _, dir := range dirs {
		_ = os.Remove(dir) // fails when non-empty, which is exactly what we want
	}

	// Remove remote manifests anywhere under Persistent.
	_ = filepath.WalkDir(persistent, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}

		lower := strings.ToLower(d.Name())
		if !strings.Contains(lower, "versions_remote") {
			return nil
		}

		info, ierr := d.Info()
		if ierr != nil {
			return nil
		}

		if rerr := os.Remove(path); rerr != nil {
			errs = errors.Join(errs, rerr)
		} else {
			removed = append(removed, path)
			freed += info.Size()
		}

		return nil
	})

	return removed, freed, kept, errs
}

// newestRevision returns the newest resource revision we can establish without
// launching the game: the local info.txt written by the client on its last
// successful dispatch, then the current res_revision file. Revisions are
// monotonically increasing, so the larger value is the safer one.
func newestRevision(g Genshin) (string, string) {
	type candidate struct {
		value  string
		source string
	}

	var candidates []candidate

	if v := revisionFromInfo(g); v != "" {
		candidates = append(candidates, candidate{v, "info.txt"})
	}

	if data, err := os.ReadFile(filepath.Join(g.Data, "Persistent", "res_revision")); err == nil {
		if v := strings.TrimSpace(string(data)); v != "" {
			candidates = append(candidates, candidate{v, "res_revision"})
		}
	}

	best := candidate{}

	for _, c := range candidates {
		if _, err := strconv.ParseInt(c.value, 10, 64); err != nil {
			continue
		}

		if best.value == "" || compareNumeric(c.value, best.value) > 0 {
			best = c
		}
	}

	return best.value, best.source
}

func compareNumeric(a, b string) int {
	ai, aerr := strconv.ParseInt(a, 10, 64)

	bi, berr := strconv.ParseInt(b, 10, 64)
	if aerr != nil || berr != nil {
		return strings.Compare(a, b)
	}

	switch {
	case ai < bi:
		return -1
	case ai > bi:
		return 1
	default:
		return 0
	}
}

func revisionFromInfo(g Genshin) string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}

	names := []string{"原神", "Genshin Impact"}
	if strings.HasPrefix(strings.ToLower(g.Biz), "hk4e_global") {
		names[0], names[1] = names[1], names[0]
	}

	for _, name := range names {
		data, err := os.ReadFile(filepath.Join(home, "AppData", "LocalLow", "miHoYo", name, "info.txt"))
		if err != nil {
			continue
		}

		line := strings.SplitN(string(data), "\n", 2)[0]
		if m := infoLineRe.FindStringSubmatch(line); m != nil {
			return m[2]
		}
	}

	return ""
}

// DescribeSync is a compact one-line summary for logs.
func (r SyncResult) DescribeSync() string {
	return fmt.Sprintf("manifests=%d entries=%d removed=%d files/%d bytes kept=%d revision=%s(%s)",
		len(r.Manifests), r.Entries, r.RemovedCount, r.RemovedBytes, r.KeptCount, r.Revision, r.RevisionSource)
}
