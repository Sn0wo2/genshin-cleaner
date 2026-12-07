package cleaner

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Sn0wo2/genshin-cleaner/internal/game"
	"github.com/Sn0wo2/genshin-cleaner/internal/storage"
	"github.com/Sn0wo2/genshin-cleaner/internal/win"
)

// Stub truncates the file to zero bytes and locks it. The file itself and its
// dedicated manifest backup carry the state needed to undo the stub.
func Stub(g game.Game, path string) error {
	_ = g

	return stubFile(path)
}

// Unstub clears the read-only attribute and normalizes the DACL. The game or
// its launcher restores the content afterwards.
func Unstub(g game.Game, path string) error {
	_ = g

	return unstubFile(path)
}

// StubbedPaths returns zero-byte files whose original entries are present in
// the dedicated manifest backups or whose read-only attribute marks them as
// locked, absolute with the on-disk case, keeping only paths that still exist.
func StubbedPaths(g game.Game) ([]string, error) {
	candidates, err := backupStubCandidates(g)
	if err != nil {
		return nil, err
	}

	found := make(map[string]string, len(candidates))

	add := func(p string, info fs.FileInfo) {
		if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() || info.Size() != 0 {
			return
		}

		found[strings.ToLower(filepath.Clean(p))] = filepath.Clean(p)
	}

	for _, p := range candidates {
		info, err := os.Lstat(p)
		if err != nil {
			continue
		}

		add(p, info)
	}

	backupRoot := filepath.Clean(storage.BackupRoot(g))

	err = filepath.WalkDir(g.Root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}

			return err
		}

		p = filepath.Clean(p)

		if d.IsDir() {
			if strings.EqualFold(p, backupRoot) {
				return filepath.SkipDir
			}

			return nil
		}

		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}

		info, ierr := d.Info()
		if ierr != nil {
			return ierr
		}

		key := strings.ToLower(p)
		if _, ok := found[key]; ok {
			found[key] = p
		}

		if info.Mode().Perm()&0o200 == 0 {
			add(p, info)
		}

		return nil
	})
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}

	out := make([]string, 0, len(found))
	for _, p := range found {
		out = append(out, p)
	}

	slices.Sort(out)

	return out, nil
}

func backupStubCandidates(g game.Game) ([]string, error) {
	root := storage.BackupRoot(g)

	entries, err := os.ReadDir(root)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}

	if err != nil {
		return nil, err
	}

	bases := manifestBases(g)
	seen := make(map[string]struct{})

	var out []string

	add := func(name string) {
		if name == "" {
			return
		}

		for _, base := range bases {
			p := filepath.Join(base, filepath.FromSlash(name))

			key := strings.ToLower(filepath.ToSlash(p))
			if _, ok := seen[key]; ok {
				continue
			}

			seen[key] = struct{}{}

			out = append(out, p)
		}
	}

	for _, ver := range entries {
		if !ver.IsDir() {
			continue
		}

		err := filepath.WalkDir(filepath.Join(root, ver.Name()), func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				if errors.Is(err, fs.ErrNotExist) {
					return nil
				}

				return err
			}

			if d.IsDir() || isBackupStateFile(d.Name()) {
				return nil
			}

			backup, rerr := manifestBackupEntries(p)
			if rerr != nil {
				return rerr
			}

			for name := range backup {
				add(name)
			}

			return nil
		})
		if err != nil {
			return nil, err
		}
	}

	return out, nil
}

func stubFile(path string) error {
	if info, err := os.Lstat(path); err == nil && info.Mode()&os.ModeSymlink != 0 {
		return errors.New("refusing to stub a symbolic link; unlink it first")
	}

	if _, err := os.Stat(path); err == nil {
		if err := prepareWrite(path); err != nil {
			return err
		}
	}

	werr := os.WriteFile(path, nil, 0o600)
	if werr != nil {
		if uerr := unstubFile(path); uerr != nil {
			return errors.Join(werr, uerr)
		}

		werr = os.WriteFile(path, nil, 0o600)
	}

	if werr != nil {
		return werr
	}

	// A stub stays locked: the launcher must not refill the placeholder.
	return win.SetReadOnly(path)
}

func unstubFile(path string) error {
	if err := win.NormalizeDACL(path); err != nil {
		return err
	}

	return win.ClearReadOnly(path)
}

func prepareWrite(path string) error {
	err := win.ClearReadOnly(path)
	if err == nil {
		return nil
	}

	if uerr := unstubFile(path); uerr != nil {
		return errors.Join(err, uerr)
	}

	return nil
}

func deleteFold(list []string, v string) []string {
	return slices.DeleteFunc(list, func(s string) bool { return strings.EqualFold(s, v) })
}
