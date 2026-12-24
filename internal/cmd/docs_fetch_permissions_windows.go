package cmd

import (
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

func docsFetchPrivate(file *os.File) bool {
	token := windows.GetCurrentProcessToken()
	user, err := token.GetTokenUser()
	if err != nil {
		return false
	}
	sd, err := windows.GetSecurityInfo(windows.Handle(file.Fd()), windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return false
	}
	return docsFetchPrivateACL(sd, user.User.Sid, token.IsElevated())
}

func docsFetchPrivateACL(sd *windows.SECURITY_DESCRIPTOR, user *windows.SID, elevated bool) bool {
	owner, _, err := sd.Owner()
	if err != nil || owner == nil || (!windows.EqualSid(owner, user) && !(elevated && owner.IsWellKnown(windows.WinBuiltinAdministratorsSid))) {
		return false
	}
	acl, _, err := sd.DACL()
	if err != nil || acl == nil {
		return false
	}
	for i := uint32(0); i < uint32(acl.AceCount); i++ {
		var entry *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(acl, i, &entry); err != nil {
			return false
		}
		if entry.Header.AceType == windows.ACCESS_DENIED_ACE_TYPE || entry.Header.AceFlags&windows.INHERIT_ONLY_ACE != 0 {
			continue
		}
		if entry.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE {
			return false
		}
		sid := (*windows.SID)(unsafe.Pointer(&entry.SidStart)) // #nosec G103 -- Windows stores the variable-length SID inline at SidStart.
		if !windows.EqualSid(user, sid) && !sid.IsWellKnown(windows.WinBuiltinAdministratorsSid) && !sid.IsWellKnown(windows.WinLocalSystemSid) {
			return false
		}
	}
	return true
}
