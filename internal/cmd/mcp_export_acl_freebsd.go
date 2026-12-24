package cmd

import (
	"context"
	"fmt"
	"os"
	"runtime"
	"unsafe"

	"golang.org/x/sys/unix"
)

func clearExportACL(_ context.Context, f *os.File) error {
	const (
		pcACLNFS4     = 64
		aclTypeNFS4   = 4
		aclUserObj    = 1
		aclEntryAllow = 0x100
		metadataOnly  = 0x200 | 0x1000 | 0x8000
	)
	enabled, err := unix.Fpathconf(int(f.Fd()), pcACLNFS4)
	if err != nil || enabled == 0 {
		return err
	}
	var acl struct {
		Max, Count uint32
		Spare      [4]uint32
		Entries    [254]struct {
			Tag, ID, Perm uint32
			Type, Flags   uint16
		}
	}
	acl.Max = uint32(len(acl.Entries))
	_, _, errno := unix.Syscall(unix.SYS___ACL_GET_FD, f.Fd(), aclTypeNFS4, uintptr(unsafe.Pointer(&acl)))
	runtime.KeepAlive(f)
	if errno != 0 {
		return errno
	}
	if acl.Count > uint32(len(acl.Entries)) {
		return fmt.Errorf("invalid export ACL")
	}
	for _, entry := range acl.Entries[:acl.Count] {
		if entry.Type == aclEntryAllow && entry.Tag != aclUserObj && entry.Perm&^metadataOnly != 0 {
			return fmt.Errorf("export would inherit non-owner access")
		}
	}
	return nil
}
