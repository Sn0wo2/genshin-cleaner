package cleaner

import (
	"bytes"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Sn0wo2/genshin-cleaner/internal/game"
	"github.com/Sn0wo2/genshin-cleaner/internal/storage"
)

func manifests(g game.Game) ([]string, error) {
	entries, err := os.ReadDir(g.Root)
	if err != nil {
		return nil, err
	}

	var (
		found []string
		errs  error
	)

	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(strings.ToLower(entry.Name()), "pkg_version") {
			found = append(found, filepath.Join(g.Root, entry.Name()))
		}
	}

	err = filepath.WalkDir(filepath.Join(g.Data, "Persistent"), func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if os.IsNotExist(err) {
				return nil
			}

			errs = errors.Join(errs, err)

			return nil
		}

		if d.IsDir() {
			return nil
		}

		name := strings.ToLower(d.Name())
		if isManifestBackup(name) {
			return nil
		}

		if (strings.Contains(name, "versions") && strings.Contains(name, "persist")) ||
			(strings.Contains(name, "audio") && strings.Contains(name, "versions")) {
			found = append(found, path)
		}

		return nil
	})
	if err != nil {
		errs = errors.Join(errs, err)
	}

	streaming := filepath.Join(g.Data, "StreamingAssets")
	for _, path := range []string{
		filepath.Join(streaming, "res_versions_streaming"),
		filepath.Join(streaming, "data_versions_streaming"),
		filepath.Join(streaming, "silence_versions_streaming"),
		filepath.Join(streaming, "VideoAssets", "video_versions_streaming"),
	} {
		info, err := os.Stat(path)
		if err != nil {
			if !errors.Is(err, fs.ErrNotExist) {
				errs = errors.Join(errs, err)
			}

			continue
		}

		if !info.IsDir() {
			found = append(found, path)
		}
	}

	slices.Sort(found)

	return found, errs
}

func manifestBases(g game.Game) []string {
	streaming := filepath.Join(g.Data, "StreamingAssets")
	persistent := filepath.Join(g.Data, "Persistent")
	bases := append(make([]string, 0, 10), g.Root, g.Data, streaming, persistent)

	for _, dir := range []string{streaming, persistent} {
		for _, sub := range []string{"AssetBundles", "AudioAssets", "VideoAssets"} {
			bases = append(bases, filepath.Join(dir, sub))
		}
	}

	return bases
}

func isManifestBackup(name string) bool {
	for _, suffix := range []string{".bak", ".orig", ".tmp", ".backup", ".old", "~"} {
		if strings.HasSuffix(name, suffix) {
			return true
		}
	}

	return strings.Contains(name, ".fufu_orig") || strings.Contains(name, ".backup.")
}

func writeManifest(path string, data []byte) error {
	if _, err := os.Stat(path); err == nil {
		if err := prepareWrite(path); err != nil {
			return err
		}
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

	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)

		return err
	}

	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)

		return err
	}

	return nil
}

func updateBaseHash(g game.Game, path string, data []byte) error {
	streaming := filepath.Join(g.Data, "StreamingAssets")
	if !strings.EqualFold(filepath.Clean(path), filepath.Join(streaming, "res_versions_streaming")) {
		return nil
	}

	sum := md5.Sum(data)
	hashPath := filepath.Join(g.Data, "Persistent", "base_res_version_hash")

	if err := os.MkdirAll(filepath.Dir(hashPath), 0o750); err != nil {
		return err
	}

	return writeManifest(hashPath, []byte(hex.EncodeToString(sum[:])))
}

func backupManifestFile(g game.Game, path string, data []byte) error {
	dst := storage.ManifestBackup(g, path)

	saved := make(map[string][]byte)

	if prev, err := os.ReadFile(dst); err == nil {
		for _, line := range bytes.Split(prev, []byte("\n")) {
			trimmed := bytes.TrimRight(line, "\r\n")

			var e struct {
				RemoteName string `json:"remoteName"`
			}

			if json.Unmarshal(trimmed, &e) == nil && e.RemoteName != "" {
				saved[strings.ToLower(e.RemoteName)] = trimmed
			}
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}

	var originals [][]byte

	for _, line := range bytes.Split(data, []byte("\n")) {
		trimmed := bytes.TrimRight(line, "\r\n")
		if len(trimmed) == 0 {
			continue
		}

		var e struct {
			RemoteName string `json:"remoteName"`
			FileSize   int64  `json:"fileSize"`
		}

		if json.Unmarshal(trimmed, &e) != nil || e.RemoteName == "" {
			continue
		}

		if e.FileSize == 0 {
			// Already a stub: keep the previously saved original instead of
			// overwriting it with the zeroed line.
			if orig, ok := saved[strings.ToLower(e.RemoteName)]; ok {
				originals = append(originals, orig)
			}

			continue
		}

		originals = append(originals, trimmed)
	}

	if len(originals) == 0 {
		return nil
	}

	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return err
	}

	return os.WriteFile(dst, append(bytes.Join(originals, []byte("\n")), '\n'), 0o600)
}

func UnstubManifests(g game.Game, paths []string) ([]string, error) {
	backup := storage.VersionBackup(g)
	if _, err := os.Stat(backup); err != nil {
		// No backup for this version: the manifests carry the updater's own
		// entries (or nothing we wrote), so unlocking the files alone is the
		// right outcome and the launcher re-downloads by itself.
		return nil, nil //nolint:nilerr // a missing backup is a no-op, not a failure
	}

	bases := manifestBases(g)

	hit := make(map[string]struct{}, len(paths))
	for _, p := range paths {
		hit[strings.ToLower(filepath.Clean(p))] = struct{}{}
	}

	var (
		changed []string
		errs    error
	)

	found, err := manifests(g)

	errs = errors.Join(errs, err)

	for _, path := range found {
		cur, err := os.ReadFile(path)
		if err != nil {
			errs = errors.Join(errs, err)

			continue
		}

		rel := strings.TrimPrefix(path, g.Root)

		bak, err := os.ReadFile(filepath.Join(backup, rel))
		if err != nil {
			if !errors.Is(err, fs.ErrNotExist) {
				errs = errors.Join(errs, err)
			}

			continue
		}

		bakIdx := make(map[string][]byte)

		for _, line := range bytes.Split(bak, []byte("\n")) {
			var e struct {
				RemoteName string `json:"remoteName"`
			}

			trimmed := bytes.TrimRight(line, "\r\n")
			if json.Unmarshal(trimmed, &e) == nil && e.RemoteName != "" {
				bakIdx[strings.ToLower(e.RemoteName)] = trimmed
			}
		}

		var out bytes.Buffer

		dirty := false

		for _, line := range bytes.SplitAfter(cur, []byte("\n")) {
			var e struct {
				RemoteName string `json:"remoteName"`
				LocalName  string `json:"localName"`
				FileSize   int64  `json:"fileSize"`
			}

			trimmed := bytes.TrimRight(line, "\r\n")
			if json.Unmarshal(trimmed, &e) == nil && e.FileSize == 0 && e.RemoteName != "" &&
				slices.ContainsFunc(bases, func(base string) bool {
					return slices.ContainsFunc([]string{e.RemoteName, e.LocalName}, func(name string) bool {
						_, ok := hit[strings.ToLower(filepath.Join(base, filepath.FromSlash(name)))]

						return name != "" && ok
					})
				}) {
				if orig, ok := bakIdx[strings.ToLower(e.RemoteName)]; ok {
					out.Write(orig)
					out.Write(line[len(trimmed):])

					dirty = true

					continue
				}
			}

			out.Write(line)
		}

		if dirty {
			result := out.Bytes()
			if err := writeManifest(path, result); err != nil {
				errs = errors.Join(errs, err)

				continue
			}

			if err := updateBaseHash(g, path, result); err != nil {
				errs = errors.Join(errs, err)
			}

			changed = append(changed, path)
		} else if strings.EqualFold(filepath.Clean(path), filepath.Join(g.Data, "StreamingAssets", "res_versions_streaming")) {
			if err := updateBaseHash(g, path, cur); err != nil {
				errs = errors.Join(errs, err)
			}
		}
	}

	if len(changed) > 0 {
		if serr := forgetManifests(g, changed); serr != nil {
			errs = errors.Join(errs, serr)
		}
	}

	return changed, errs
}

// recordManifests indexes rewritten manifests in the unified state.
func recordManifests(g game.Game, paths []string) error {
	st, err := storage.LoadLock(g)
	if err != nil {
		return err
	}

	sec := st.Game()
	added := false

	for _, p := range paths {
		rel := storage.GameRelative(g, p)
		if !containsFold(sec.Manifests, rel) {
			sec.Manifests = append(sec.Manifests, rel)
			added = true
		}
	}

	if !added {
		return nil
	}

	return st.Save()
}

// forgetManifests drops restored manifests from the unified state.
func forgetManifests(g game.Game, paths []string) error {
	st, err := storage.LoadLock(g)
	if err != nil {
		return err
	}

	changed := false

	for _, sec := range st.All() {
		if sec == nil || len(sec.Manifests) == 0 {
			continue
		}

		for _, p := range paths {
			rel := storage.GameRelative(g, p)
			if containsFold(sec.Manifests, rel) {
				sec.Manifests = deleteFold(sec.Manifests, rel)
				changed = true
			}
		}
	}

	if !changed {
		return nil
	}

	return st.Save()
}
