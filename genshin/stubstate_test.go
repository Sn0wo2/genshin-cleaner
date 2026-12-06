//go:build windows

package genshin

import (
	"os"
	"path/filepath"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

// fufuStubDenyMask is the access mask FufuLauncher's CutsceneProtectionService
// denies to Everyone on a cleaned asset:
//
//	StubDenyRights = FileSystemRights.Write | FileSystemRights.Delete
//
// FileSystemRights.Write itself is WriteData|AppendData|WriteExtendedAttributes|
// WriteAttributes == 0x116, so the combined mask is 0x10116.
const fufuStubDenyMask = 0x10116

// everyoneSid is S-1-1-0, the trustee FufuLauncher uses ("WD" in SDDL).
var everyoneSid = "S-1-1-0"

// hasEveryoneDenyWrite mirrors HasEveryoneDenyWriteRule in
// CutsceneProtectionService.cs: an explicit (non-inherited) deny ACE for
// Everyone whose mask includes FileSystemRights.Write.
func hasEveryoneDenyWrite(t *testing.T, path string) bool {
	t.Helper()

	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatalf("GetNamedSecurityInfo: %v", err)
	}

	acl, _, err := sd.DACL()
	if err != nil || acl == nil {
		return false
	}

	sid, err := windows.StringToSid(everyoneSid)
	if err != nil {
		t.Fatalf("StringToSid: %v", err)
	}

	for i := uint32(0); i < uint32(acl.AceCount); i++ {
		var ace *windows.ACCESS_ALLOWED_ACE

		if err := windows.GetAce(acl, i, &ace); err != nil {
			continue
		}

		// ACCESS_DENIED_ACE has the same layout as ACCESS_ALLOWED_ACE for the
		// header + mask + first SID dword, which is all we need here.
		if ace.Header.AceType != windows.ACCESS_DENIED_ACE_TYPE {
			continue
		}

		mask := ace.Mask
		if mask&fufuStubDenyMask != fufuStubDenyMask {
			continue
		}

		aceSid := (*windows.SID)(unsafe.Pointer(&ace.SidStart))

		if aceSid.Equals(sid) {
			return true
		}
	}

	return false
}

// IsStubbedAndLocked is the exact predicate FufuLauncher uses to decide that a
// cleaned asset may be skipped during its post-update verify:
//
//	attr not reparse/directory
//	 && length == 0
//	 && (ReadOnly || Everyone deny-write)
//
// If this returns false for a stub produced by Stub(), the cleaner's output
// does not survive a FufuLauncher >= 1.7.2.5 update and the 40 GB comes back.
func fufuIsStubbedAndLocked(t *testing.T, path string) bool {
	t.Helper()

	info, err := os.Lstat(path)
	if err != nil {
		return false
	}

	if info.Mode()&os.ModeSymlink != 0 || info.IsDir() {
		return false
	}

	if info.Size() != 0 {
		return false
	}

	attrs, err := windows.GetFileAttributes(windows.StringToUTF16Ptr(path))
	if err != nil {
		return false
	}

	return attrs&windows.FILE_ATTRIBUTE_READONLY != 0 || hasEveryoneDenyWrite(t, path)
}

func TestStubSatisfiesFufuStubPredicate(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "cutscene.usm")

	if err := os.WriteFile(path, []byte("full cutscene bytes"), 0o644); err != nil {
		t.Fatal(err)
	}

	// a full-size file must NOT look like a stub
	if fufuIsStubbedAndLocked(t, path) {
		t.Fatal("a full-size file must not satisfy the stub predicate")
	}

	if err := Stub(path); err != nil {
		t.Fatalf("Stub: %v", err)
	}

	if !fufuIsStubbedAndLocked(t, path) {
		t.Fatal("a stubbed file does not satisfy FufuLauncher's stub predicate")
	}

	// both halves of the predicate should hold, exactly like Fufu's own writer
	attrs, err := windows.GetFileAttributes(windows.StringToUTF16Ptr(path))
	if err != nil {
		t.Fatal(err)
	}

	if attrs&windows.FILE_ATTRIBUTE_READONLY == 0 {
		t.Error("ReadOnly attribute not set; only the ACL would carry the lock")
	}

	if !hasEveryoneDenyWrite(t, path) {
		t.Error("Everyone deny-write ACE missing")
	}

	// and it must round-trip
	if err := Unstub(path); err != nil {
		t.Fatalf("Unstub: %v", err)
	}

	if fufuIsStubbedAndLocked(t, path) && func() bool {
		a, _ := windows.GetFileAttributes(windows.StringToUTF16Ptr(path))
		return a&windows.FILE_ATTRIBUTE_READONLY != 0
	}() {
		t.Error("lock survived Unstub")
	}
}

func TestLockIsIdempotentOnLockedFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "stub.usm")

	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatal(err)
	}

	if err := Lock(path); err != nil {
		t.Fatalf("first Lock: %v", err)
	}

	// re-locking must not fail just because our own ACE denies WriteAttributes
	if err := Lock(path); err != nil {
		t.Fatalf("second Lock: %v", err)
	}

	if !fufuIsStubbedAndLocked(t, path) {
		t.Fatal("stub predicate broken after a second Lock")
	}

	if err := Unstub(path); err != nil {
		t.Fatalf("Unstub: %v", err)
	}
}
