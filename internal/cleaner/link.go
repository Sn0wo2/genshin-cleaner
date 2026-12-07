package cleaner

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/Sn0wo2/genshin-cleaner/internal/game"
	"github.com/Sn0wo2/genshin-cleaner/internal/storage"
	"github.com/Sn0wo2/genshin-cleaner/internal/win"
)

// Progress reports ongoing file operations: completed file count, total file
// count and cumulative bytes moved. The callback runs on the caller's
// goroutine and must stay cheap.
type Progress func(filesDone, filesTotal int, doneBytes, totalBytes int64)

// copyHook receives the cumulative number of bytes copied so far for the
// current file.
type copyHook func(copied int64)

type LinkResult struct {
	Linked     []string
	Already    []string
	MovedBytes int64
}

// linkEntry is one recorded link: its slash-relative path (original case) and
// the library it points into.
type linkEntry struct {
	rel     string
	library string
}

// linkIndex loads the unified state and maps lower-cased relative paths to
// their recorded entry across all version sections, so links and stubs
// survive game version upgrades.
func linkIndex(g game.Game) (*storage.Lock, map[string]linkEntry, error) {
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

func Link(g game.Game, library string, paths []string, prog Progress) (res LinkResult, errs error) {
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

	st, err := storage.LoadLock(g)
	if err != nil {
		return res, err
	}

	sec := st.Game()
	prevLibrary := sec.Library

	if prev := prevLibrary; prev != "" && !strings.EqualFold(filepath.Clean(prev), library) {
		// Switching libraries would orphan links into the old one — including
		// entries whose game file is still missing and can only be restored
		// from the previous library.
		for _, rel := range sec.Links {
			gamePath := filepath.Join(g.Root, filepath.FromSlash(rel))
			oldLibPath := filepath.Join(prev, filepath.FromSlash(rel))

			if linkedTo(gamePath, oldLibPath) {
				return res, fmt.Errorf("the library %s is still in use; unlink its files first", prev)
			}

			if _, err := os.Lstat(gamePath); errors.Is(err, fs.ErrNotExist) {
				// The game file is gone. Switching is only safe when the old
				// library copy is definitively absent; an offline or
				// unreadable library may still hold the only copy.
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

	var (
		planned []string
		sizes   []int64
	)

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
			added[strings.ToLower(rel)] = struct{}{}

			sec.Links = append(sec.Links, rel)
		}

		planned = append(planned, p)
		sizes = append(sizes, info.Size())
	}

	// Persist the plan before touching any file: a crash must never leave a
	// moved file without a record pointing at its library copy.
	if err := st.Save(); err != nil {
		return res, err
	}

	var (
		doneFiles int
		doneBytes int64
		total     int64
	)

	for _, s := range sizes {
		total += s
	}

	for i, p := range planned {
		info, err := os.Stat(p)
		if err != nil {
			errs = errors.Join(errs, fmt.Errorf("%s: %w", p, err))

			continue
		}

		base := doneBytes
		hook := func(copied int64) {
			doneBytes = base + copied

			if prog != nil {
				prog(doneFiles, len(planned), doneBytes, total)
			}
		}

		_, already, moved, lerr := linkFile(g, library, p, info.Size(), hook)
		if lerr != nil {
			errs = errors.Join(errs, fmt.Errorf("%s: %w", p, lerr))

			// The game file is untouched, so the planned record has no
			// recovery value and must not turn a conflicting library entry
			// into a restore source later. When the game file is missing the
			// record stays: the data may already sit in the library. Only a
			// record this call added is rolled back; an older record may
			// already point at a usable library copy.
			if _, statErr := os.Lstat(p); statErr == nil {
				if _, isNew := added[strings.ToLower(storage.GameRelative(g, p))]; isNew {
					sec.Links = deleteFold(sec.Links, storage.GameRelative(g, p))

					if len(sec.Links) == 0 && len(res.Linked) == 0 && len(res.Already) == 0 {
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
		doneBytes = base + sizes[i]

		if prog != nil {
			prog(doneFiles, len(planned), doneBytes, total)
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

func linkFile(g game.Game, library, p string, size int64, hook copyHook) (linked, already bool, moved int64, err error) {
	_ = win.ClearReadOnly(p)

	libPath := storage.LibraryPath(g, library, p)

	libInfo, libErr := os.Lstat(libPath)
	if libErr == nil {
		if linkedTo(p, libPath) {
			return true, true, 0, nil
		}

		// A junction inside the library can redirect onto the game
		// directory; refuse targets that resolve back into the game.
		if resolved, rerr := filepath.EvalSymlinks(filepath.Dir(libPath)); rerr == nil && insideDir(g.Root, resolved) {
			return false, false, 0, fmt.Errorf("library path resolves inside the game directory: %s", libPath)
		}

		// Only an independent regular file in the library may be reused; a
		// link there would point back at the game copy being removed.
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

		// A junction inside the library can resolve onto the game file
		// itself; reusing it would delete the only copy of the data.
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
			if rerr := copyOver(libPath, p, hook); rerr != nil {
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

	// A junction inside the library can redirect onto the game directory;
	// refuse targets that resolve back into the game.
	if resolved, rerr := filepath.EvalSymlinks(filepath.Dir(libPath)); rerr == nil && insideDir(g.Root, resolved) {
		return false, false, 0, fmt.Errorf("library path resolves inside the game directory: %s", libPath)
	}

	if err := copyOver(p, libPath, hook); err != nil {
		return false, false, 0, err
	}

	if err := os.Remove(p); err != nil {
		_ = os.Remove(libPath)

		return false, false, 0, err
	}

	if err := os.Symlink(libPath, p); err != nil {
		if rerr := copyOver(libPath, p, hook); rerr != nil {
			return false, false, 0, errors.Join(err, fmt.Errorf("restore failed, library copy kept at %s: %w", libPath, rerr))
		}

		_ = os.Remove(libPath)

		return false, false, 0, err
	}

	return true, false, size, nil
}

// Unlink turns recorded links back into independent game files: the library
// copy is moved (or, across volumes, copied and dropped) onto the game path,
// so the library keeps nothing for the unlinked files.
func Unlink(g game.Game, paths []string, prog Progress) ([]string, error) {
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

	for _, p := range paths {
		rel := storage.GameRelative(g, p)

		entry, ok := index[strings.ToLower(rel)]
		if !ok {
			continue // not recorded: nothing this tool can undo
		}

		// Work on the recorded original-case path: callers may pass any case,
		// and the restored file must keep its recorded name.
		gamePath := filepath.Join(g.Root, filepath.FromSlash(entry.rel))
		libPath := filepath.Join(entry.library, filepath.FromSlash(entry.rel))

		size := int64(0)
		if info, serr := os.Stat(libPath); serr == nil && info.Mode().IsRegular() {
			size = info.Size()
		}

		jobs = append(jobs, job{rel: entry.rel, game: gamePath, lib: libPath, libRoot: entry.library, libSize: size})
	}

	var total int64
	for _, j := range jobs {
		total += j.libSize
	}

	var (
		unlinked  []string
		dropped   = make(map[string]struct{}, len(jobs))
		errs      error
		doneFiles int
		doneBytes int64
	)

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
			dropped[strings.ToLower(j.rel)] = struct{}{}
		} else if stale {
			// Not a link into the library any more and no data missing: the
			// record is obsolete and must not surface as a restore source.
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

// unlinkJob restores one path. moved reports that the game file holds the
// data again; stale reports a record that no longer describes anything.
func unlinkJob(gamePath, libPath, libRoot string, hook copyHook) (moved, stale bool, err error) {
	if _, err := os.Lstat(gamePath); err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			return false, false, err
		}

		// A crash between removing the game file and creating the link
		// leaves the path missing with the data safe in the library.
		if _, serr := os.Stat(libPath); serr != nil {
			if errors.Is(serr, fs.ErrNotExist) {
				return false, true, nil // nothing on either side: dead record
			}

			return false, false, fmt.Errorf("library copy unreadable: %w", serr)
		}

		if err := moveBack(libPath, gamePath, libRoot, hook); err != nil {
			return false, false, err
		}

		return true, false, nil
	}

	if linkedTo(gamePath, libPath) {
		if err := moveBack(libPath, gamePath, libRoot, hook); err != nil {
			return false, false, err
		}

		return true, false, nil
	}

	return false, true, nil
}

// moveBack moves the library copy onto the game path. On the same volume
// this is a plain rename; across volumes it copies and drops the original.
func moveBack(libPath, gamePath, libRoot string, hook copyHook) error {
	// The destination may still be the symbolic link; remove it first so the
	// rename replaces it instead of writing through it.
	if err := os.Remove(gamePath); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}

	err := os.Rename(libPath, gamePath)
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

	// The restored file must be writable for the game and its launcher.
	_ = win.ClearReadOnly(gamePath)

	pruneEmptyDirs(libRoot, filepath.Dir(libPath))

	return nil
}

// pruneEmptyDirs removes dir and its ancestors while they are empty, never
// touching the library root itself.
func pruneEmptyDirs(root, dir string) {
	root = filepath.Clean(root)

	for {
		dir = filepath.Clean(dir)
		if !insideDir(root, dir) || strings.EqualFold(dir, root) {
			return
		}

		if os.Remove(dir) != nil {
			return // not empty or unremovable: stop
		}

		dir = filepath.Dir(dir)
	}
}

// LinkedPaths returns the recorded links that still exist as symbolic links
// into their library, or whose game file is missing while the library holds
// the data (restore sources for unlink). Keys are lower-cased absolute paths
// for matching; values keep the recorded original case.
func LinkedPaths(g game.Game) (map[string]string, error) {
	_, index, err := linkIndex(g)
	if err != nil {
		return nil, err
	}

	out := make(map[string]string, len(index))

	for _, entry := range index {
		p := filepath.Join(g.Root, filepath.FromSlash(entry.rel))
		libPath := filepath.Join(entry.library, filepath.FromSlash(entry.rel))

		if linkedTo(p, libPath) {
			out[strings.ToLower(filepath.Clean(p))] = p

			continue
		}

		if _, err := os.Lstat(p); errors.Is(err, fs.ErrNotExist) {
			if _, lerr := os.Stat(libPath); lerr == nil {
				out[strings.ToLower(filepath.Clean(p))] = p
			}
		}
	}

	return out, nil
}

// StubbedPaths returns the recorded stubbed files (locked zero-byte copies)
// across all version sections, absolute with original case, keeping only
// paths that still exist on disk.
func StubbedPaths(g game.Game) ([]string, error) {
	st, err := storage.LoadLock(g)
	if err != nil {
		return nil, err
	}

	seen := make(map[string]struct{})

	var out []string

	for _, sec := range st.All() {
		if sec == nil {
			continue
		}

		for _, rel := range sec.Stubbed {
			p := filepath.Join(g.Root, filepath.FromSlash(rel))
			key := strings.ToLower(filepath.Clean(p))

			if _, ok := seen[key]; ok {
				continue
			}

			if info, err := os.Lstat(p); err != nil || info.Size() != 0 {
				continue // gone or already restored: the record is stale
			}

			seen[key] = struct{}{}

			out = append(out, p)
		}
	}

	slices.Sort(out)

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

func copyOver(src, dst string, hook copyHook) error {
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

// insideDir reports whether p lies inside root. Both sides are resolved
// where possible, so a junctioned selection root still contains the
// physical paths behind it.
func insideDir(root, p string) bool {
	return within(resolve(root), resolve(p))
}

func resolve(p string) string {
	if r, err := filepath.EvalSymlinks(filepath.Clean(p)); err == nil {
		return r
	}

	return filepath.Clean(p)
}

func within(root, p string) bool {
	rel, err := filepath.Rel(root, p)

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
