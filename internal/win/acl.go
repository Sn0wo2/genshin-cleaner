package win

import (
	"path/filepath"

	"golang.org/x/sys/windows"
)

func ClearReadOnly(path string) error {
	ptr := windows.StringToUTF16Ptr(path)

	attrs, err := windows.GetFileAttributes(ptr)
	if err != nil {
		return err
	}

	if attrs&windows.FILE_ATTRIBUTE_READONLY == 0 {
		return nil
	}

	// Re-read right before writing so attributes changed in between are
	// kept instead of being clobbered by the stale bitmap.
	if fresh, ferr := windows.GetFileAttributes(ptr); ferr == nil {
		attrs = fresh
	}

	return windows.SetFileAttributes(ptr, attrs&^windows.FILE_ATTRIBUTE_READONLY)
}

func SetReadOnly(path string) error {
	ptr := windows.StringToUTF16Ptr(path)

	attrs, err := windows.GetFileAttributes(ptr)
	if err != nil {
		return err
	}

	if attrs&windows.FILE_ATTRIBUTE_READONLY != 0 {
		return nil
	}

	return windows.SetFileAttributes(ptr, attrs|windows.FILE_ATTRIBUTE_READONLY)
}

// NormalizeDACL re-applies the parent directory's DACL to the file with
// inheritance re-enabled, the documented way to refresh copied or locked
// files. A NULL parent DACL grants everyone full control, so it is not
// submitted: the target keeps its own DACL instead of losing its
// restrictions.
func NormalizeDACL(path string) error {
	parent, err := windows.GetNamedSecurityInfo(filepath.Dir(path), windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return err
	}

	dacl, _, err := parent.DACL()
	if err != nil {
		return err
	}

	if dacl == nil {
		return nil
	}

	return windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.UNPROTECTED_DACL_SECURITY_INFORMATION,
		nil, nil, dacl, nil)
}
