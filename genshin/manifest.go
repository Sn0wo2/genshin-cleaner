package genshin

import (
	"bytes"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

const backupDir = "genshin-cleaner-backup"

var (
	md5Re  = regexp.MustCompile(`("md5": ")[0-9a-f]{32}(")`)
	hashRe = regexp.MustCompile(`("hash": ")[0-9a-f]{16}(")`)
	sizeRe = regexp.MustCompile(`("fileSize": )\d+`)
)

func (g Genshin) manifests() []string {
	var found []string

	entries, _ := os.ReadDir(g.Root)
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(strings.ToLower(entry.Name()), "pkg_version") {
			found = append(found, filepath.Join(g.Root, entry.Name()))
		}
	}

	streaming := filepath.Join(g.Data, "StreamingAssets")
	persistent := filepath.Join(g.Data, "Persistent")

	for _, path := range []string{
		filepath.Join(persistent, "res_versions_persist"),
		filepath.Join(persistent, "data_versions_persist"),
		filepath.Join(persistent, "silence_data_versions_persist"),
		filepath.Join(streaming, "res_versions_streaming"),
		filepath.Join(streaming, "data_versions_streaming"),
		filepath.Join(streaming, "silence_versions_streaming"),
		filepath.Join(streaming, "VideoAssets", "video_versions_streaming"),
	} {
		if info, err := os.Stat(path); err == nil && !info.IsDir() {
			found = append(found, path)
		}
	}

	return found
}

func manifestBases(g Genshin) []string {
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

func rewrite(data []byte, bases []string, hit map[string]struct{}, empty bool) []byte {
	var out bytes.Buffer

	for _, line := range bytes.SplitAfter(data, []byte("\n")) {
		var entry struct {
			RemoteName string `json:"remoteName"`
			LocalName  string `json:"localName"`
		}

		if json.Unmarshal(line, &entry) == nil && slices.ContainsFunc(bases, func(base string) bool {
			return slices.ContainsFunc([]string{entry.RemoteName, entry.LocalName}, func(name string) bool {
				_, ok := hit[strings.ToLower(filepath.Join(base, filepath.FromSlash(name)))]

				return name != "" && ok
			})
		}) {
			if !empty {
				continue
			}

			line = sizeRe.ReplaceAll(hashRe.ReplaceAll(md5Re.ReplaceAll(line, []byte("${1}d41d8cd98f00b204e9800998ecf8427e${2}")), []byte("${1}ef46db3751d8e999${2}")), []byte("${1}0"))
		}

		out.Write(line)
	}

	return out.Bytes()
}

func writeManifest(path string, data []byte, lock bool) error {
	if _, err := os.Stat(path); err == nil {
		if err := prepareWrite(path); err != nil {
			return err
		}
	}

	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}

	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)

		return err
	}

	if lock {
		return Lock(path)
	}

	return nil
}

func updateBaseHash(g Genshin, path string, data []byte, lock bool) error {
	streaming := filepath.Join(g.Data, "StreamingAssets")
	if !strings.EqualFold(filepath.Clean(path), filepath.Join(streaming, "res_versions_streaming")) {
		return nil
	}

	sum := md5.Sum(data)
	hashPath := filepath.Join(g.Data, "Persistent", "base_res_version_hash")

	return writeManifest(hashPath, []byte(hex.EncodeToString(sum[:])), lock)
}

func BackupManifests(g Genshin) (string, error) {
	dir := filepath.Join(g.Root, backupDir, g.Ver)
	if _, err := os.Stat(dir); err == nil {
		return dir, nil
	}

	tmp := dir + ".tmp"
	_ = os.RemoveAll(tmp)

	for _, path := range g.manifests() {
		data, err := os.ReadFile(path)
		if err == nil {
			dst := filepath.Join(tmp, strings.TrimPrefix(path, g.Root))
			if err = os.MkdirAll(filepath.Dir(dst), 0o700); err == nil {
				err = os.WriteFile(dst, data, 0o600)
			}
		}

		if err != nil {
			_ = os.RemoveAll(tmp)

			return "", err
		}
	}

	if err := os.Rename(tmp, dir); err != nil {
		return "", err
	}

	return dir, nil
}

func RewriteManifests(g Genshin, paths []string, empty bool) (string, []string, error) {
	bases := manifestBases(g)

	hit := make(map[string]struct{}, len(paths))
	for _, path := range paths {
		hit[strings.ToLower(filepath.Clean(path))] = struct{}{}
	}

	type change struct {
		path string
		data []byte
	}

	var (
		changes []change
		errs    error
	)

	for _, path := range g.manifests() {
		data, err := os.ReadFile(path)
		if err != nil {
			errs = errors.Join(errs, err)

			continue
		}

		if out := rewrite(data, bases, hit, empty); !bytes.Equal(out, data) {
			changes = append(changes, change{path, out})
		}
	}

	if len(changes) == 0 {
		return "", nil, errs
	}

	backup, err := BackupManifests(g)
	if err != nil {
		return "", nil, errors.Join(errs, err)
	}

	changed := make([]string, 0, len(changes))

	for _, c := range changes {
		if err := writeManifest(c.path, c.data, true); err != nil {
			errs = errors.Join(errs, err)

			continue
		}

		if err := updateBaseHash(g, c.path, c.data, true); err != nil {
			errs = errors.Join(errs, err)
		}

		changed = append(changed, c.path)
	}

	return backup, changed, errs
}

func UnstubManifests(g Genshin, paths []string) ([]string, error) {
	backup := filepath.Join(g.Root, backupDir, g.Ver)
	if _, err := os.Stat(backup); err != nil {
		return nil, fmt.Errorf("no manifest backup for version %s", g.Ver)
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

	for _, path := range g.manifests() {
		cur, err := os.ReadFile(path)
		if err != nil {
			errs = errors.Join(errs, err)

			continue
		}

		rel := strings.TrimPrefix(path, g.Root)

		bak, err := os.ReadFile(filepath.Join(backup, rel))
		if err != nil {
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
			if json.Unmarshal(trimmed, &e) == nil && e.FileSize == 0 {
				matched := slices.ContainsFunc(bases, func(base string) bool {
					return slices.ContainsFunc([]string{e.RemoteName, e.LocalName}, func(name string) bool {
						_, ok := hit[strings.ToLower(filepath.Join(base, filepath.FromSlash(name)))]

						return name != "" && ok
					})
				})

				if matched {
					if orig, ok := bakIdx[strings.ToLower(e.RemoteName)]; ok {
						out.Write(orig)
						out.Write(line[len(trimmed):])

						dirty = true

						continue
					}
				}
			}

			out.Write(line)
		}

		if !dirty {
			continue
		}

		result := out.Bytes()
		if err := writeManifest(path, result, false); err != nil {
			errs = errors.Join(errs, err)

			continue
		}

		if err := updateBaseHash(g, path, result, false); err != nil {
			errs = errors.Join(errs, err)
		}

		changed = append(changed, path)
	}

	return changed, errs
}

func RestoreManifests(g Genshin) ([]string, error) {
	root := filepath.Join(g.Root, backupDir)

	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, err
	}

	entries = slices.DeleteFunc(entries, func(e fs.DirEntry) bool { return !e.IsDir() })
	if len(entries) == 0 {
		return nil, errors.New("no manifest backup found")
	}

	latest := filepath.Join(root, entries[len(entries)-1].Name())

	var (
		restored []string
		errs     error
	)

	_ = filepath.WalkDir(latest, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			errs = errors.Join(errs, err)

			return nil
		}

		if d.Name() == "stubs.json" {
			return nil
		}

		data, err := os.ReadFile(path)
		if err != nil {
			errs = errors.Join(errs, err)

			return nil
		}

		dst := filepath.Join(g.Root, strings.TrimPrefix(path, latest))
		if err := writeManifest(dst, data, false); err != nil {
			errs = errors.Join(errs, err)

			return nil
		}

		if err := updateBaseHash(g, dst, data, false); err != nil {
			errs = errors.Join(errs, err)
		}

		restored = append(restored, dst)

		return nil
	})

	return restored, errs
}
