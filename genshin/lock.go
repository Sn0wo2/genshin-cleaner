package genshin

import (
	"errors"
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
)

func Lock(path string) error {
	// Order matters. The deny ACE below covers FileSystemRights.Write, which
	// includes FILE_WRITE_ATTRIBUTES -- so once it is in place,
	// SetFileAttributes(READONLY) fails with ACCESS_DENIED. Set the attribute
	// first, then the ACE. (FufuLauncher's own stub writer does the same: it
	// marks the staging file read-only, applies the DACL, then renames.)
	//
	// Re-locking an already locked file must stay a no-op: the attribute write
	// would be denied by our own ACE. The DACL write is safe to repeat because
	// WRITE_DAC (0x40000) is not part of the denied mask.
	attrs, err := windows.GetFileAttributes(windows.StringToUTF16Ptr(path))
	if err != nil {
		return err
	}

	readOnly := attrs&windows.FILE_ATTRIBUTE_READONLY != 0

	if !readOnly {
		if err := windows.SetFileAttributes(windows.StringToUTF16Ptr(path), attrs|windows.FILE_ATTRIBUTE_READONLY); err != nil {
			return err
		}
	}

	restore := func() {
		if !readOnly {
			_ = windows.SetFileAttributes(windows.StringToUTF16Ptr(path), attrs)
		}
	}

	sd, err := windows.SecurityDescriptorFromString("D:(D;;0x00010116;;;WD)")
	if err != nil {
		restore()

		return err
	}

	dacl, _, err := sd.DACL()
	if err != nil {
		restore()

		return err
	}

	if err := windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.UNPROTECTED_DACL_SECURITY_INFORMATION,
		nil, nil, dacl, nil); err != nil {
		restore()

		return err
	}

	return nil
}

func Stub(path string) error {
	_ = Unstub(path)
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		return err
	}

	return Lock(path)
}

func Unstub(path string) error {
	parent, err := windows.GetNamedSecurityInfo(filepath.Dir(path), windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return err
	}

	dacl, _, err := parent.DACL()
	if err != nil {
		return err
	}

	if err := windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.UNPROTECTED_DACL_SECURITY_INFORMATION,
		nil, nil, dacl, nil); err != nil {
		return err
	}

	attrs, err := windows.GetFileAttributes(windows.StringToUTF16Ptr(path))
	if err != nil {
		return err
	}

	return windows.SetFileAttributes(windows.StringToUTF16Ptr(path), attrs&^windows.FILE_ATTRIBUTE_READONLY)
}

// StubPlain truncates a file to 0 bytes and strips any legacy deny-write
// lock. GenshinSlimmer v14 showed the in-game checker accepts a plain 0-byte
// file once the persist manifests are pinned; ACLs caused -9908 and download
// loops, so --stub deliberately does not create them anymore.
func StubPlain(path string) error {
	if _, err := os.Stat(path); err == nil {
		if err := prepareWrite(path); err != nil {
			return err
		}
	}

	werr := os.WriteFile(path, nil, 0o600)
	if werr == nil {
		return nil
	}

	// A legacy Fufu-style stub carries an explicit deny-write ACE. Removing
	// that DACL needs WRITE_DAC, so only fall back to it when the plain write
	// actually failed (which is also the only case that needs elevation).
	if uerr := Unstub(path); uerr != nil {
		return errors.Join(werr, uerr)
	}

	return os.WriteFile(path, nil, 0o600)
}

// prepareWrite clears the read-only attribute and, only when that is denied,
// falls back to resetting the DACL from the parent directory.
func prepareWrite(path string) error {
	err := clearReadOnly(path)
	if err == nil {
		return nil
	}

	if uerr := Unstub(path); uerr != nil {
		return errors.Join(err, uerr)
	}

	return nil
}

// clearReadOnly removes FILE_ATTRIBUTE_READONLY without touching the DACL.
// Game files are owned by BUILTIN\Administrators but grant Authenticated
// Users Modify, so this works unelevated while SetNamedSecurityInfo would not.
func clearReadOnly(path string) error {
	attrs, err := windows.GetFileAttributes(windows.StringToUTF16Ptr(path))
	if err != nil {
		return err
	}

	if attrs&windows.FILE_ATTRIBUTE_READONLY == 0 {
		return nil
	}

	return windows.SetFileAttributes(windows.StringToUTF16Ptr(path), attrs&^windows.FILE_ATTRIBUTE_READONLY)
}
