package cmd

import (
	"errors"
	"os"
	"testing"

	"golang.org/x/sys/unix"
)

func TestMCPRejectUnverifiedExportACL(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "private-*")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err = clearExportACL(t.Context(), f); err != nil {
		t.Fatal(err)
	}
	err = unix.Fsetxattr(int(f.Fd()), "user.test_acl", []byte("fixture"), 0)
	if errors.Is(err, unix.ENOTSUP) {
		t.Skip("filesystem does not support extended attributes")
	}
	if err != nil {
		t.Fatal(err)
	}
	if err = clearExportACL(t.Context(), f); err == nil {
		t.Fatal("unverified extended ACL accepted")
	}
}

func TestMCPPrivateExportRequiresLocalLinuxPermissions(t *testing.T) {
	for _, kind := range []int64{unix.V9FS_MAGIC, unix.SMB2_SUPER_MAGIC, unix.CIFS_SUPER_MAGIC, unix.NFS_SUPER_MAGIC, unix.EXFAT_SUPER_MAGIC, unix.FUSE_SUPER_MAGIC, 0} {
		if localExportPermissions(kind) {
			t.Errorf("unverified volume %#x accepted", kind)
		}
	}
	for _, kind := range []int64{unix.EXT4_SUPER_MAGIC, unix.TMPFS_MAGIC, unix.BTRFS_SUPER_MAGIC, unix.XFS_SUPER_MAGIC, unix.OVERLAYFS_SUPER_MAGIC} {
		if !localExportPermissions(kind) {
			t.Errorf("local volume %#x rejected", kind)
		}
	}
}
