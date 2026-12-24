package cmd

import (
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestMCPExportStorageProtectedUserDACL(t *testing.T) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	f, err := createPrivateExportFile(t.Context(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	descriptor, err := windows.GetSecurityInfo(windows.Handle(f.Fd()), windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	assertPrivateExportACL(t, descriptor, user.User.Sid)
}

func assertPrivateExportACL(t *testing.T, sd *windows.SECURITY_DESCRIPTOR, owner *windows.SID) {
	t.Helper()
	acl, _, err := sd.DACL()
	if err != nil {
		t.Fatal(err)
	}
	control, _, err := sd.Control()
	if err != nil {
		t.Fatal(err)
	}
	if acl == nil || acl.AceCount != 1 || control&windows.SE_DACL_PROTECTED == 0 {
		t.Fatalf("DACL is not protected and exclusive to the current user: %s", sd.String())
	}
	var ace *windows.ACCESS_ALLOWED_ACE
	if err := windows.GetAce(acl, 0, &ace); err != nil {
		t.Fatal(err)
	}
	trustee := (*windows.SID)(unsafe.Pointer(&ace.SidStart))
	const fileAllAccess = windows.STANDARD_RIGHTS_REQUIRED | windows.SYNCHRONIZE | 0x1ff
	if ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE || ace.Header.AceFlags != 0 || ace.Mask != fileAllAccess || !trustee.Equals(owner) {
		t.Fatalf("DACL does not grant explicit full access exclusively to the current user: %s", sd.String())
	}
}

func TestExportRequiresVerifiableVolume(t *testing.T) {
	if err := checkExportVolume(windows.InvalidHandle); err == nil {
		t.Fatal("unverified Windows volume accepted")
	}
}
