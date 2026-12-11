package utils

import (
	"path/filepath"

	"golang.org/x/sys/windows"
)

type ACL struct{}

func (ACL) ClearReadOnly(path string) error {
	ptr := windows.StringToUTF16Ptr(path)

	attrs, err := windows.GetFileAttributes(ptr)
	if err != nil {
		return err
	}

	if attrs&windows.FILE_ATTRIBUTE_READONLY == 0 {
		return nil
	}

	if fresh, ferr := windows.GetFileAttributes(ptr); ferr == nil {
		attrs = fresh
	}

	return windows.SetFileAttributes(ptr, attrs&^windows.FILE_ATTRIBUTE_READONLY)
}

func (ACL) SetReadOnly(path string) error {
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

func (ACL) NormalizeDACL(path string) error {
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
