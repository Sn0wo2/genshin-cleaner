package utils

import (
	"unsafe"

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

var deleteAce = windows.NewLazySystemDLL("advapi32.dll").NewProc("DeleteAce")

func (ACL) LegacyLock(path string, remove bool) (bool, error) {
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return false, err
	}

	dacl, _, err := sd.DACL()
	if err != nil || dacl == nil {
		return false, err
	}

	found := false

	for i := uint32(dacl.AceCount); i > 0; i-- {
		index := i - 1

		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(dacl, index, &ace); err != nil {
			return false, err
		}

		if ace.Header.AceType != windows.ACCESS_DENIED_ACE_TYPE || ace.Header.AceFlags != 0 || ace.Mask != 0x10116 ||
			!(*windows.SID)(unsafe.Pointer(&ace.SidStart)).IsWellKnown(windows.WinWorldSid) { //nolint:gosec // G103: SID is stored inline in the ACE.
			continue
		}

		if !remove {
			return true, nil
		}

		found = true

		if ok, _, err := deleteAce.Call(uintptr(unsafe.Pointer(dacl)), uintptr(index)); ok == 0 { //nolint:gosec // G103: DeleteAce requires the raw DACL pointer.
			return true, err
		}
	}

	if !found {
		return false, nil
	}

	return true, windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.UNPROTECTED_DACL_SECURITY_INFORMATION, nil, nil, dacl, nil)
}
