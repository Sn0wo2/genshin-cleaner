package cleaner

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
	"strconv"
	"strings"

	"github.com/Sn0wo2/genshin-cleaner/internal/game"
	"github.com/Sn0wo2/genshin-cleaner/internal/storage"
)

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

type SyncResult struct {
	Manifests      []string
	Entries        int
	RemovedCount   int
	RemovedBytes   int64
	KeptCount      int
	Revision       string
	RevisionSource string
	Backup         string
}

type stubIndex struct {
	exact map[string]struct{}
}

func newStubIndex() *stubIndex {
	return &stubIndex{
		exact: make(map[string]struct{}, 1024),
	}
}

func (idx *stubIndex) add(value string) {
	clean := filepath.Clean(value)
	idx.exact[strings.ToLower(filepath.ToSlash(clean))] = struct{}{}
}

func (idx *stubIndex) match(remoteName string) bool {
	name := strings.ToLower(strings.TrimPrefix(strings.ReplaceAll(remoteName, "\\", "/"), "/"))
	if name == "" {
		return false
	}

	// A full-path hit identifies the record unambiguously.
	for exact := range idx.exact {
		if strings.HasSuffix(exact, "/"+name) {
			return true
		}
	}

	// Shorter keys (bare name or dir/name) match only when they point at
	// exactly one recorded path: two stubbed files with the same name in
	// different directories must not rewrite each other's records.
	base := path.Base(name)

	parts := strings.Split(name, "/")

	tail := ""
	if len(parts) >= 2 {
		tail = parts[len(parts)-2] + "/" + parts[len(parts)-1]
	}

	hits := 0

	for exact := range idx.exact {
		eParts := strings.Split(exact, "/")
		if eParts[len(eParts)-1] != base {
			continue
		}

		if tail != "" && (len(eParts) < 2 || eParts[len(eParts)-2]+"/"+eParts[len(eParts)-1] != tail) {
			continue
		}

		hits++
	}

	// One recorded path under the shorter key: match. Several: ambiguous —
	// rewriting the wrong record would corrupt a healthy manifest entry.
	return hits == 1
}

func collectStubIndex(g game.Game, paths []string) *stubIndex {
	idx := newStubIndex()

	for _, p := range paths {
		idx.add(p)
	}

	roots := []string{
		filepath.Join(g.Data, "StreamingAssets", "VideoAssets", "StandaloneWindows64"),
		filepath.Join(g.Data, "Persistent", "VideoAssets", "StandaloneWindows64"),
		filepath.Join(g.Data, "StreamingAssets", "AudioAssets", "BeyondUGC"),
		filepath.Join(g.Data, "Persistent", "AudioAssets", "BeyondUGC"),
		filepath.Join(g.Data, "StreamingAssets", "AudioAssets", "MusicGame"),
	}

	for _, root := range roots {
		_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return nil
			}

			info, err := d.Info()
			if err == nil && info.Size() == 0 {
				idx.add(p)
			}

			return nil
		})
	}

	return idx
}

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

			if !bytes.Contains(line, []byte(`"hash"`)) {
				body := bytes.TrimRight(line, " \t\r\n")

				ending := line[len(body):]
				if len(body) > 0 && body[len(body)-1] == '}' {
					body = append(body[:len(body)-1:len(body)-1], []byte(`, "hash": "`+EmptyFileHash+`"}`)...)
					line = slices.Concat(body, ending)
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

func SyncManifests(g game.Game, stubPaths []string) (SyncResult, error) {
	var (
		res        SyncResult
		errs       error
		syncFailed bool
	)

	removed, bytesFreed, kept, cerr := CleanPersistentArtifacts(g, stubPaths)
	res.RemovedCount, res.RemovedBytes, res.KeptCount = len(removed), bytesFreed, kept

	if cerr != nil {
		errs = errors.Join(errs, cerr)
	}

	idx := collectStubIndex(g, stubPaths)

	found, merr := manifests(g)

	errs = errors.Join(errs, merr)
	syncFailed = merr != nil

	for _, p := range found {
		data, rerr := os.ReadFile(p)
		if rerr != nil {
			errs = errors.Join(errs, rerr)
			syncFailed = true

			continue
		}

		out, entries := rewritePersistManifest(data, idx)
		if entries == 0 {
			continue
		}

		if berr := backupManifestFile(g, p, data); berr != nil {
			errs = errors.Join(errs, berr)
			syncFailed = true

			continue
		}

		if werr := writeManifest(p, out); werr != nil {
			errs = errors.Join(errs, werr)
			syncFailed = true

			continue
		}

		res.Manifests = append(res.Manifests, p)
		res.Entries += entries
	}

	// Index the manifests we actually rewrote, so the unified state always
	// reflects which version files were patched — even if other manifests
	// failed and the sync aborted.
	if len(res.Manifests) > 0 {
		if serr := recordManifests(g, res.Manifests); serr != nil {
			errs = errors.Join(errs, serr)
		}
	}

	if syncFailed {
		return res, errs
	}

	if len(res.Manifests) > 0 {
		res.Backup = storage.VersionBackup(g)
	}

	rev, source := newestRevision(g)
	if rev != "" {
		for _, name := range []string{"res_revision", "res_revision_eternal"} {
			p := filepath.Join(g.Data, "Persistent", name)
			if werr := writeManifest(p, []byte(rev)); werr != nil {
				errs = errors.Join(errs, werr)

				continue
			}
		}

		res.Revision, res.RevisionSource = rev, source
	}

	return res, errs
}

func CleanPersistentArtifacts(g game.Game, stubPaths []string) ([]string, int64, int, error) {
	persistent := filepath.Join(g.Data, "Persistent")
	video := filepath.Join(persistent, "VideoAssets")
	streamingVideo := filepath.Join(g.Data, "StreamingAssets", "VideoAssets")

	var (
		removed []string
		freed   int64
		kept    int
		errs    error
	)

	twins := make(map[string]int64, 512)
	stubNames := make(map[string]struct{}, len(stubPaths))

	_ = filepath.WalkDir(streamingVideo, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}

		rel, rerr := filepath.Rel(streamingVideo, p)
		if rerr == nil {
			info, ierr := d.Info()
			if ierr == nil {
				twins[strings.ToLower(filepath.ToSlash(rel))] = info.Size()
			}
		}

		return nil
	})

	for _, p := range stubPaths {
		for _, root := range []string{streamingVideo, video} {
			rel, rerr := filepath.Rel(root, p)
			if rerr != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
				continue
			}

			stubNames[strings.ToLower(filepath.ToSlash(rel))] = struct{}{}
		}
	}

	_ = filepath.WalkDir(video, func(p string, d fs.DirEntry, err error) error {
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

		rel, rerr := filepath.Rel(video, p)
		if rerr != nil {
			return nil
		}

		lower := strings.ToLower(filepath.ToSlash(rel))
		twinSize, hasTwin := twins[lower]
		_, explicit := stubNames[lower]

		if strings.HasSuffix(lower, ".tmp") || (hasTwin && (twinSize == 0 || explicit)) {
			if rerr := os.Remove(p); rerr != nil {
				errs = errors.Join(errs, rerr)
			} else {
				removed = append(removed, p)
				freed += info.Size()
			}

			return nil
		}

		kept++

		return nil
	})

	var dirs []string

	_ = filepath.WalkDir(video, func(p string, d fs.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			dirs = append(dirs, p)
		}

		return nil
	})

	slices.SortFunc(dirs, func(a, b string) int {
		return strings.Count(b, string(os.PathSeparator)) - strings.Count(a, string(os.PathSeparator))
	})

	for _, dir := range dirs {
		_ = os.Remove(dir)
	}

	_ = filepath.WalkDir(persistent, func(p string, d fs.DirEntry, err error) error {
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

		if rerr := os.Remove(p); rerr != nil {
			errs = errors.Join(errs, rerr)
		} else {
			removed = append(removed, p)
			freed += info.Size()
		}

		return nil
	})

	return removed, freed, kept, errs
}

func newestRevision(g game.Game) (string, string) {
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

func revisionFromInfo(g game.Game) string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}

	name := "原神"
	if strings.HasPrefix(strings.ToLower(g.Biz), "hk4e_global") {
		name = "Genshin Impact"
	}

	data, err := os.ReadFile(filepath.Join(home, "AppData", "LocalLow", "miHoYo", name, "info.txt"))
	if err != nil {
		return ""
	}

	line := strings.SplitN(string(data), "\n", 2)[0]
	if m := infoLineRe.FindStringSubmatch(line); m != nil {
		return m[2]
	}

	return ""
}

func (r SyncResult) DescribeSync() string {
	return fmt.Sprintf("manifests=%d entries=%d removed=%d files/%d bytes kept=%d revision=%s(%s)",
		len(r.Manifests), r.Entries, r.RemovedCount, r.RemovedBytes, r.KeptCount, r.Revision, r.RevisionSource)
}
