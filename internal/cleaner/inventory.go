package cleaner

import (
	"bytes"
	"cmp"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/Sn0wo2/genshin-cleaner/internal/game"
	"github.com/Sn0wo2/genshin-cleaner/internal/storage"
	"github.com/cespare/xxhash/v2"
)

const (
	EmptyFileMD5  = "d41d8cd98f00b204e9800998ecf8427e"
	EmptyFileHash = "ef46db3751d8e999"
)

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

func (stats *ManifestReport) Sync(g game.Game, action Action, files, bases []string, sizes map[string]int64) error {
	type manifestEntry struct {
		RemoteName string `json:"remoteName"`
		LocalName  string `json:"localName"`
		FileSize   int64  `json:"fileSize"`
		MD5        string `json:"md5"`
		Hash       string `json:"hash"`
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

		_, writeErr := tmp.Write(data)
		if err := errors.Join(writeErr, tmp.Close()); err != nil {
			_ = os.Remove(tmp.Name())

			return err
		}

		if info != nil && info.Mode().Perm()&0o200 == 0 {
			if err := os.Chmod(path, 0o600); err != nil {
				_ = os.Remove(tmp.Name())

				return err
			}
			defer func() { err = errors.Join(err, os.Chmod(path, 0o400)) }()
		}

		if err := os.Rename(tmp.Name(), path); err != nil {
			_ = os.Remove(tmp.Name())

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

	type digest struct{ md5, hash string }

	zeros := map[int64]digest{0: {EmptyFileMD5, EmptyFileHash}}

	names := make(map[string]bool, len(sizes))
	for path, size := range sizes {
		names[filepath.Base(path)] = true

		if size > 0 {
			zeros[size] = digest{}
		}
	}

	if len(zeros) > 1 {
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

	persistent := filepath.Join(g.Data, "Persistent")

	streaming := filepath.Join(g.Data, "StreamingAssets")

	preferred := make([]string, 0, len(bases))
	for _, base := range bases {
		if alt, ok := strings.CutPrefix(base, streaming); ok {
			base = persistent + alt
		} else if alt, ok := strings.CutPrefix(base, persistent); ok {
			base = streaming + alt
		}

		preferred = append(preferred, base)
	}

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
			if name == "" || len(names) == 0 || !names[strings.ToLower(filepath.Base(filepath.Clean(name)))] || !filepath.IsLocal(name) {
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

	var failures []error

	verifyOnly := action == Verify
	restore := action == Unstub
	bom := []byte("\xef\xbb\xbf")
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
				if _, selected := sizes[strings.ToLower(p)]; selected {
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
				if json.Unmarshal(line, &e) != nil || e.RemoteName == "" && e.LocalName == "" || e.FileSize <= 0 {
					return fmt.Errorf("invalid backup %s", dst)
				}

				key := strings.ToLower(cmp.Or(e.RemoteName, e.LocalName))
				if _, exists := originals[key]; exists {
					return fmt.Errorf("duplicate backup key %q", key)
				}

				keys = append(keys, key)
				originals[key] = line
			}

			var out bytes.Buffer

			content := bytes.TrimPrefix(data, bom)
			offset, last := len(data)-len(content), 0

			var (
				touched     []string
				dirtyBackup bool
			)

			seen := make(map[string]bool)

			lineNo := 0
			for line := range bytes.SplitAfterSeq(content, []byte("\n")) {
				lineNo++

				start := offset
				offset += len(line)

				body := bytes.TrimRight(line, "\r\n")
				if len(bytes.TrimSpace(body)) == 0 {
					continue
				}

				var entry manifestEntry
				if json.Unmarshal(body, &entry) != nil || entry.RemoteName == "" && entry.LocalName == "" {
					return fmt.Errorf("unsupported inventory format at line %d", lineNo)
				}

				path, ok := stubPath(p, entry)

				var (
					child childRecord
					ref   bool
				)

				if rootInventory {
					name := strings.TrimPrefix(cmp.Or(entry.LocalName, entry.RemoteName), "/")
					child, ref = children[strings.ToLower(filepath.ToSlash(filepath.Clean(name)))]
					ref = ref && (verifyOnly || child.tracked)
				}

				if !ok && !ref {
					continue
				}

				key := strings.ToLower(cmp.Or(entry.RemoteName, entry.LocalName))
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
							failures = append(failures, &PathError{Path: p, Reason: fmt.Sprintf("line %d: child inventory mismatch (%s)", lineNo, key)})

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

				case restore:
					if orig == nil || bytes.Equal(orig, body) || !consistent {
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

					if !reflect.DeepEqual(metadata[0], metadata[1]) {
						return fmt.Errorf("metadata changed for %s", key)
					}

					expected = orig
				case !consistent:
					if entry.FileSize <= 0 {
						return fmt.Errorf("line %d: invalid original size for %s", lineNo, key)
					}

					if verifyOnly {
						failures = append(failures, &PathError{Path: p, Reason: fmt.Sprintf("line %d: stub size or digest mismatch (%s)", lineNo, key)})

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

				if !ref {
					touched = append(touched, path)
				}

				if !bytes.Equal(body, expected) {
					if last == 0 {
						out.Grow(len(data))
					}

					out.Write(data[last:start])
					out.Write(expected)

					last = start + len(body)
				}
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

			if last != 0 && !verifyOnly {
				out.Write(data[last:])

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

				data = out.Bytes()
				stats.Changed++
			}

			if !rootInventory {
				sum := md5.Sum(data) // #nosec G401 -- Game inventory format.
				children[strings.ToLower(storage.GameRelative(g, p))] = childRecord{int64(len(data)), digest{hex.EncodeToString(sum[:]), fmt.Sprintf("%016x", xxhash.Sum64(data))}, len(touched) > 0 || prev != nil}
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

			failures = append(failures, &PathError{Path: p, Reason: err.Error()})
		}
	}

	stats.Matched = len(matched)

	if !restore {
		for _, path := range slices.Sorted(maps.Keys(sizes)) {
			if !matched[path] {
				stats.Problems = append(stats.Problems, path)
			}
		}
	}

	return errors.Join(failures...)
}
