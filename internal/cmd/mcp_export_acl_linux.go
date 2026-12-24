package cmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"golang.org/x/sys/unix"
)

func clearExportACL(_ context.Context, f *os.File) error {
	fd := int(f.Fd())
	var fs unix.Statfs_t
	if err := unix.Fstatfs(fd, &fs); err != nil {
		return err
	}
	if !localExportPermissions(int64(fs.Type) & 0xffffffff) {
		return fmt.Errorf("cannot verify private export permissions on this filesystem")
	}
	names := make([]byte, 65536)
	n, err := unix.Flistxattr(fd, names)
	if errors.Is(err, unix.ENOTSUP) {
		return nil
	}
	if err != nil {
		return err
	}
	for key := range strings.SplitSeq(string(names[:n]), "\x00") {
		switch key {
		case "system.posix_acl_access", "system.posix_acl_default":
			if err := unix.Fremovexattr(fd, key); err != nil {
				return err
			}
		default:
			if strings.Contains(strings.ToLower(key), "acl") {
				return fmt.Errorf("cannot verify inherited export permissions")
			}
		}
	}
	return nil
}

func localExportPermissions(kind int64) bool {
	const zfsMagic = 0x2fc12fc1
	switch kind {
	case unix.EXT4_SUPER_MAGIC, unix.XFS_SUPER_MAGIC, unix.BTRFS_SUPER_MAGIC,
		unix.F2FS_SUPER_MAGIC, unix.BCACHEFS_SUPER_MAGIC, unix.REISERFS_SUPER_MAGIC, zfsMagic,
		unix.TMPFS_MAGIC, unix.RAMFS_MAGIC, unix.OVERLAYFS_SUPER_MAGIC, unix.ECRYPTFS_SUPER_MAGIC:
		return true
	}
	return false
}
