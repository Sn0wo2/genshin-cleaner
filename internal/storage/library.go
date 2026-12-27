package storage

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

func (s *Lock) Move(library, rel string, restore, folder bool, hook func(int64)) (bool, error) {
	gamePath, libPath := filepath.Join(s.g.Root, rel), filepath.Join(library, rel)
	if !filepath.IsLocal(rel) || filepath.Clean(rel) == "." || !filepath.IsAbs(library) {
		return false, errors.New("invalid library location")
	}

	if !restore {
		root, err := os.OpenRoot(library)
		if err != nil {
			return false, err
		}

		err = root.MkdirAll(filepath.Dir(rel), 0o750)
		_ = root.Close()

		if err != nil {
			return false, err
		}
	}

	gameRoot, err := filepath.EvalSymlinks(s.g.Root)
	if err != nil {
		return false, err
	}

	libRoot, err := filepath.EvalSymlinks(library)
	if err != nil {
		return false, err
	}

	gameDir, err := filepath.EvalSymlinks(filepath.Dir(gamePath))
	if err != nil {
		return false, err
	}

	libDir, err := filepath.EvalSymlinks(filepath.Dir(libPath))
	if err != nil {
		return false, err
	}

	within := func(root, path string) bool {
		rel, err := filepath.Rel(root, path)

		return err == nil && filepath.IsLocal(rel)
	}

	if !within(gameRoot, gameDir) || !within(libRoot, libDir) || within(gameRoot, libRoot) || within(libRoot, gameRoot) {
		return false, errors.New("invalid resource location")
	}

	src, dst := gamePath, libPath
	if restore {
		src, dst = libPath, gamePath
	}

	info, err := os.Lstat(src)
	if err != nil {
		return false, err
	}

	linked := func() bool {
		target, err := os.Readlink(gamePath)

		return err == nil && strings.EqualFold(filepath.Clean(target), libPath)
	}

	nativePath := func(path string) (*uint16, error) {
		if len(path) >= 248 && !strings.HasPrefix(path, `\\?\`) && !strings.HasPrefix(path, `\\.\`) && !strings.HasPrefix(path, `\??\`) {
			if unc, ok := strings.CutPrefix(path, `\\`); ok {
				path = `\\?\UNC\` + unc
			} else if filepath.IsAbs(path) {
				path = `\\?\` + path
			}
		}

		return windows.UTF16PtrFromString(path)
	}

	if folder {
		if !info.IsDir() || !strings.EqualFold(filepath.Dir(gamePath), filepath.Join(s.g.Data, "StreamingAssets")) {
			return false, errors.New("invalid resource folder location")
		}

		move := func() error {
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

				path, _ := nativePath(gamePath)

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

			wasLinked := restore && linked()
			if wasLinked {
				if err := os.Remove(gamePath); err != nil {
					return err
				}
			} else {
				if _, err := os.Lstat(dst); err == nil {
					return fs.ErrExist
				} else if !errors.Is(err, fs.ErrNotExist) {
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

			if wasLinked {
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

			copyFile := windows.NewLazySystemDLL("kernel32.dll").NewProc("CopyFileW")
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

				from, _ := nativePath(p)
				to, _ := nativePath(target)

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
				if wasLinked {
					if !linked() {
						return errors.New("directory link changed")
					}

					if err = os.Remove(gamePath); err != nil {
						return err
					}
				}

				if err = os.Rename(stage, dst); err != nil {
					if wasLinked {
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

		err := move()

		return err == nil, err
	}

	if !info.Mode().IsRegular() {
		return false, fmt.Errorf("expected a regular file: %s", src)
	}

	rename := func(from string) error {
		if restore && linked() {
			return os.Rename(from, dst)
		}

		oldName, err := nativePath(from)
		if err != nil {
			return err
		}

		newName, err := nativePath(dst)
		if err != nil {
			return err
		}

		return windows.MoveFileEx(oldName, newName, 0)
	}

	copyFile := func() error {
		sourceRoot := s.g.Root
		if restore {
			sourceRoot = library
		}

		in, err := os.OpenInRoot(sourceRoot, rel)
		if err != nil {
			return err
		}

		defer func() { _ = in.Close() }()

		tmp, err := os.CreateTemp(filepath.Dir(dst), ".genshin-cleaner-*")
		if err != nil {
			return err
		}

		buf := make([]byte, min(info.Size(), 1<<20))
		for copied := int64(0); copied < info.Size(); {
			chunk := buf[:min(int64(len(buf)), info.Size()-copied)]
			if _, err = io.ReadFull(in, chunk); err != nil {
				break
			}

			if _, err = tmp.Write(chunk); err != nil {
				break
			}

			copied += int64(len(chunk))
			hook(copied)
		}

		if err = errors.Join(err, tmp.Close()); err == nil {
			current, statErr := os.Lstat(src)
			switch {
			case statErr != nil:
				err = statErr
			case !current.Mode().IsRegular() || current.Size() != info.Size() || !current.ModTime().Equal(info.ModTime()):
				err = fmt.Errorf("source changed during migration: %s", src)
			default:
				err = rename(tmp.Name())
			}
		}

		if err != nil {
			_ = os.Remove(tmp.Name())
		}

		return err
	}

	if restore {
		err = rename(src)

		if errors.Is(err, windows.ERROR_NOT_SAME_DEVICE) || errors.Is(err, syscall.EXDEV) {
			if err = copyFile(); err != nil {
				return false, err
			}

			if err := os.Remove(src); err != nil {
				return false, fmt.Errorf("library copy kept at %s: %w", src, err)
			}
		} else if err != nil {
			return false, err
		}

		if info.Mode().Perm()&0o200 == 0 {
			_ = os.Chmod(gamePath, 0o600)
		}

		for dir := libDir; !strings.EqualFold(dir, libRoot) && within(libRoot, dir); dir = filepath.Dir(dir) {
			if os.Remove(dir) != nil {
				break
			}
		}

		return true, nil
	}

	existing, err := os.Lstat(libPath)

	created := errors.Is(err, fs.ErrNotExist)
	if !created {
		if err != nil {
			return false, err
		}

		if !existing.Mode().IsRegular() {
			return false, fmt.Errorf("library entry is not a regular file: %s", libPath)
		}

		if os.SameFile(info, existing) {
			return false, fmt.Errorf("library entry is the game file itself: %s", libPath)
		}

		if existing.Size() != info.Size() {
			return false, fmt.Errorf("library copy differs: %s", libPath)
		}

		var sums [2][sha256.Size]byte

		for i, root := range []string{s.g.Root, library} {
			f, err := os.OpenInRoot(root, rel)
			if err != nil {
				return false, err
			}

			h := sha256.New()
			_, err = io.Copy(h, f)
			_ = f.Close()

			if err != nil {
				return false, err
			}

			h.Sum(sums[i][:0])
		}

		if sums[0] != sums[1] {
			return false, fmt.Errorf("library copy differs: %s", libPath)
		}
	}

	stage, err := os.MkdirTemp(filepath.Dir(gamePath), ".genshin-link-*")
	if err != nil {
		return false, err
	}
	defer func() { _ = os.RemoveAll(stage) }()

	tmp := filepath.Join(stage, "link")
	if err := os.Symlink(libPath, tmp); err != nil {
		if linkErr, ok := errors.AsType[*os.LinkError](err); ok {
			linkErr.New = gamePath
		}

		return false, err
	}

	if created {
		if err := copyFile(); err != nil {
			return false, err
		}
	}

	readOnly := info.Mode().Perm()&0o200 == 0
	if readOnly {
		err = os.Chmod(gamePath, 0o600)
	}

	if err == nil {
		err = os.Rename(tmp, gamePath)
	}

	if err != nil {
		if readOnly {
			err = errors.Join(err, os.Chmod(gamePath, 0o400))
		}

		if created {
			err = errors.Join(err, os.Remove(libPath))
		}

		return false, err
	}

	return created, nil
}
