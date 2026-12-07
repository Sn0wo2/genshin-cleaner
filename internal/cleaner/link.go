package cleaner

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Sn0wo2/genshin-cleaner/internal/game"
	"github.com/Sn0wo2/genshin-cleaner/internal/storage"
	"github.com/Sn0wo2/genshin-cleaner/internal/win"
)

type linkState struct {
	Version string   `json:"version"`
	Library string   `json:"library"`
	Links   []string `json:"links"`
}

type LinkResult struct {
	Linked     []string
	Already    []string
	MovedBytes int64
}

func loadLinkState(g game.Game) (*linkState, error) {
	data, err := os.ReadFile(storage.LinkState(g))
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, fs.ErrNotExist
		}

		return nil, err
	}

	var st linkState
	if json.Unmarshal(data, &st) != nil || st.Library == "" || len(st.Links) == 0 {
		return nil, fmt.Errorf("%s: invalid link state", storage.LinkState(g))
	}

	return &st, nil
}

func saveLinkState(g game.Game, st *linkState) error {
	path := storage.LinkState(g)
	if len(st.Links) == 0 {
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}

		return nil
	}

	slices.Sort(st.Links)
	st.Links = slices.Compact(st.Links)

	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}

	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}

	tmp, err := os.CreateTemp(filepath.Dir(path), ".links-*.json")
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

func Link(g game.Game, library string, paths []string) (res LinkResult, errs error) {
	if strings.TrimSpace(library) == "" {
		return res, errors.New("no link library given")
	}

	if abs, err := filepath.Abs(filepath.Clean(library)); err == nil {
		library = abs
	}

	if err := validateLibrary(g, library); err != nil {
		return res, err
	}

	if err := os.MkdirAll(library, 0o750); err != nil {
		return res, err
	}

	state := &linkState{Version: g.Ver, Library: library}

	prev, lerr := loadLinkState(g)
	if lerr != nil && !errors.Is(lerr, fs.ErrNotExist) {
		return res, lerr
	}

	if prev != nil {
		if !strings.EqualFold(filepath.Clean(prev.Library), library) {
			for _, rel := range prev.Links {
				gamePath := filepath.Join(g.Root, filepath.FromSlash(rel))
				oldLibPath := filepath.Join(prev.Library, filepath.FromSlash(rel))

				if linkedTo(gamePath, oldLibPath) {
					return res, fmt.Errorf("the library %s is still in use; unlink its files first", prev.Library)
				}

				if _, err := os.Lstat(gamePath); errors.Is(err, fs.ErrNotExist) {
					if _, serr := os.Stat(oldLibPath); serr == nil || !errors.Is(serr, fs.ErrNotExist) {
						return res, fmt.Errorf("the library %s is still in use; unlink its files first", prev.Library)
					}
				}
			}
		} else {
			state.Links = prev.Links
		}
	}

	recorded := make(map[string]struct{}, len(state.Links))
	for _, rel := range state.Links {
		recorded[strings.ToLower(rel)] = struct{}{}
	}

	var planned []string

	for _, p := range paths {
		info, err := os.Stat(p)
		if err != nil {
			errs = errors.Join(errs, fmt.Errorf("%s: %w", p, err))

			continue
		}

		if info.Size() == 0 {
			continue
		}

		rel := storage.GameRelative(g, p)
		if _, ok := recorded[strings.ToLower(rel)]; !ok {
			recorded[strings.ToLower(rel)] = struct{}{}

			state.Links = append(state.Links, rel)
		}

		planned = append(planned, p)
	}

	if err := saveLinkState(g, state); err != nil {
		return res, err
	}

	for _, p := range planned {
		info, err := os.Stat(p)
		if err != nil {
			errs = errors.Join(errs, fmt.Errorf("%s: %w", p, err))

			continue
		}

		_, already, moved, lerr := linkFile(g, library, p, info.Size())
		if lerr != nil {
			errs = errors.Join(errs, fmt.Errorf("%s: %w", p, lerr))

			if _, statErr := os.Lstat(p); statErr == nil {
				state.Links = slices.DeleteFunc(state.Links, func(r string) bool {
					return strings.EqualFold(r, storage.GameRelative(g, p))
				})

				if serr := saveLinkState(g, state); serr != nil {
					errs = errors.Join(errs, serr)
				}
			}

			continue
		}

		if moved > 0 {
			res.MovedBytes += moved
		}

		if already {
			res.Already = append(res.Already, p)
		} else {
			res.Linked = append(res.Linked, p)
		}
	}

	return res, errs
}

func linkFile(g game.Game, library, p string, size int64) (linked, already bool, moved int64, err error) {
	_ = win.ClearReadOnly(p)

	libPath := storage.LibraryPath(g, library, p)

	libInfo, libErr := os.Lstat(libPath)
	if libErr == nil {
		if linkedTo(p, libPath) {
			return true, true, 0, nil
		}

		if resolved, rerr := filepath.EvalSymlinks(filepath.Dir(libPath)); rerr == nil && insideDir(g.Root, resolved) {
			return false, false, 0, fmt.Errorf("library path resolves inside the game directory: %s", libPath)
		}

		if libInfo.Mode()&fs.ModeSymlink != 0 || !libInfo.Mode().IsRegular() {
			return false, false, 0, fmt.Errorf("library entry is not a regular file: %s", libPath)
		}

		libInfo, ierr := os.Stat(libPath)
		if ierr != nil {
			return false, false, 0, ierr
		}

		gameInfo, gerr := os.Stat(p)
		if gerr != nil {
			return false, false, 0, gerr
		}

		if os.SameFile(gameInfo, libInfo) {
			return false, false, 0, fmt.Errorf("library entry is the game file itself: %s", libPath)
		}

		if libInfo.Size() != size {
			return false, false, 0, fmt.Errorf("library copy differs: %s", libPath)
		}

		same, cerr := sameContent(p, libPath)
		if cerr != nil {
			return false, false, 0, cerr
		}

		if !same {
			return false, false, 0, fmt.Errorf("library copy differs: %s", libPath)
		}

		if err := os.Remove(p); err != nil {
			return false, false, 0, err
		}

		if err := os.Symlink(libPath, p); err != nil {
			if rerr := copyOver(libPath, p); rerr != nil {
				return false, false, 0, errors.Join(err, fmt.Errorf("restore failed, library copy kept at %s: %w", libPath, rerr))
			}

			return false, false, 0, err
		}

		return true, false, 0, nil
	} else if !errors.Is(libErr, fs.ErrNotExist) {
		return false, false, 0, libErr
	} else if err := os.MkdirAll(filepath.Dir(libPath), 0o750); err != nil {
		return false, false, 0, err
	}

	if resolved, rerr := filepath.EvalSymlinks(filepath.Dir(libPath)); rerr == nil && insideDir(g.Root, resolved) {
		return false, false, 0, fmt.Errorf("library path resolves inside the game directory: %s", libPath)
	}

	if err := copyOver(p, libPath); err != nil {
		return false, false, 0, err
	}

	if err := os.Remove(p); err != nil {
		_ = os.Remove(libPath)

		return false, false, 0, err
	}

	if err := os.Symlink(libPath, p); err != nil {
		if rerr := copyOver(libPath, p); rerr != nil {
			return false, false, 0, errors.Join(err, fmt.Errorf("restore failed, library copy kept at %s: %w", libPath, rerr))
		}

		_ = os.Remove(libPath)

		return false, false, 0, err
	}

	return true, false, size, nil
}

func Unlink(g game.Game, paths []string) ([]string, error) {
	state, err := loadLinkState(g)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}

	if state == nil || state.Library == "" {
		return nil, errors.New("no link library recorded for this game version")
	}

	var (
		unlinked []string
		pruned   = make(map[string]struct{})
		errs     error
	)

	recorded := make(map[string]struct{}, len(state.Links))
	for _, rel := range state.Links {
		recorded[strings.ToLower(rel)] = struct{}{}
	}

	for _, p := range paths {
		if _, err := os.Lstat(p); err != nil {
			if !errors.Is(err, fs.ErrNotExist) {
				errs = errors.Join(errs, fmt.Errorf("%s: %w", p, err))

				continue
			}

			if _, ok := recorded[strings.ToLower(storage.GameRelative(g, p))]; !ok {
				continue
			}

			libPath := storage.LibraryPath(g, state.Library, p)
			if _, lerr := os.Stat(libPath); lerr != nil {
				if errors.Is(lerr, fs.ErrNotExist) {
					pruned[strings.ToLower(storage.GameRelative(g, p))] = struct{}{}
				} else {
					errs = errors.Join(errs, fmt.Errorf("%s: library copy unreadable: %w", p, lerr))
				}

				continue
			}

			if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
				errs = errors.Join(errs, fmt.Errorf("%s: %w", p, err))

				continue
			}

			if rerr := copyOver(libPath, p); rerr != nil {
				errs = errors.Join(errs, fmt.Errorf("%s: %w", p, rerr))

				continue
			}

			unlinked = append(unlinked, p)

			continue
		}

		restored, stale, err := unlinkOne(g, state.Library, p)
		if err != nil {
			errs = errors.Join(errs, fmt.Errorf("%s: %w", p, err))

			continue
		}

		if restored {
			unlinked = append(unlinked, p)
		} else if stale {
			pruned[strings.ToLower(storage.GameRelative(g, p))] = struct{}{}
		}
	}

	dropped := make(map[string]struct{}, len(unlinked)+len(pruned))
	maps.Copy(dropped, pruned)

	for _, p := range unlinked {
		dropped[strings.ToLower(storage.GameRelative(g, p))] = struct{}{}
	}

	state.Links = slices.DeleteFunc(state.Links, func(rel string) bool {
		_, ok := dropped[strings.ToLower(rel)]

		return ok
	})

	if serr := saveLinkState(g, state); serr != nil {
		errs = errors.Join(errs, serr)
	}

	return unlinked, errs
}

func unlinkOne(g game.Game, library, p string) (restored, stale bool, err error) {
	libPath := storage.LibraryPath(g, library, p)
	if !linkedTo(p, libPath) {
		return false, true, nil
	}

	return true, false, copyOver(libPath, p)
}

func LinkedPaths(g game.Game) (map[string]struct{}, error) {
	state, err := loadLinkState(g)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}

	if state == nil || state.Library == "" {
		return map[string]struct{}{}, nil
	}

	out := make(map[string]struct{}, len(state.Links))

	for _, rel := range state.Links {
		p := filepath.Join(g.Root, filepath.FromSlash(rel))
		libPath := filepath.Join(state.Library, filepath.FromSlash(rel))

		if linkedTo(p, libPath) {
			out[strings.ToLower(filepath.Clean(p))] = struct{}{}

			continue
		}

		if _, err := os.Lstat(p); errors.Is(err, fs.ErrNotExist) {
			if _, lerr := os.Stat(libPath); lerr == nil {
				out[strings.ToLower(filepath.Clean(p))] = struct{}{}
			}
		}
	}

	return out, nil
}

func linkedTo(p, libPath string) bool {
	fi, err := os.Lstat(p)
	if err != nil || fi.Mode()&fs.ModeSymlink == 0 {
		return false
	}

	target, err := os.Readlink(p)
	if err != nil {
		return false
	}

	return strings.EqualFold(filepath.Clean(target), filepath.Clean(libPath))
}

func copyOver(src, dst string) error {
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

	_, err = io.Copy(tmp, in)

	_ = in.Close()
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}

	if err == nil {
		_ = win.ClearReadOnly(dst)
		err = os.Rename(tmpName, dst)
	}

	if err != nil {
		_ = os.Remove(tmpName)

		return err
	}

	return nil
}

func validateLibrary(g game.Game, library string) error {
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
		if rel, err := filepath.Rel(pair[0], pair[1]); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
			return errors.New("the link library and the game directory must not be nested")
		}
	}

	return nil
}

func insideDir(root, p string) bool {
	rel, err := filepath.Rel(filepath.Clean(root), filepath.Clean(p))

	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator))
}

func sameContent(a, b string) (bool, error) {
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

func hashFile(p string) ([]byte, error) {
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
