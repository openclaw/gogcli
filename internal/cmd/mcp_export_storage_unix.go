//go:build !windows

package cmd

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"golang.org/x/sys/unix"
)

func writePrivateExport(ctx context.Context, dest string, data []byte) error {
	for part := range strings.SplitSeq(dest, "/") {
		if part == ".." {
			return fmt.Errorf("export path must not contain parent directory references")
		}
	}
	if strings.HasSuffix(dest, "/") || strings.HasSuffix(dest, "/.") {
		return fmt.Errorf("export requires a file path")
	}
	parent, err := openExportParent(filepath.Dir(dest))
	if err != nil {
		return err
	}
	defer func() { _ = unix.Close(parent) }()
	var stat unix.Stat_t
	if err = unix.Fstat(parent, &stat); err != nil {
		return err
	}
	if (stat.Uid != 0 && int(stat.Uid) != os.Geteuid()) || (stat.Mode&0o022 != 0 && stat.Mode&unix.S_ISVTX == 0) {
		return fmt.Errorf("export requires a trusted destination directory")
	}
	stage := ".gog-export-" + rand.Text()
	if err = unix.Mkdirat(parent, stage, 0o700); err != nil {
		return err
	}
	defer func() { _ = unix.Unlinkat(parent, stage, unix.AT_REMOVEDIR) }()
	fd, err := unix.Openat(parent, stage, exportDirectoryFlags, 0)
	if err != nil {
		return err
	}
	staging := os.NewFile(uintptr(fd), stage)
	defer staging.Close()
	if err = unix.Fstat(fd, &stat); err != nil {
		return err
	}
	if int(stat.Uid) != os.Geteuid() || stat.Mode&0o777 != 0o700 {
		return fmt.Errorf("private staging directory required")
	}
	if err = clearExportACL(ctx, staging); err != nil {
		return err
	}
	target, err := unix.Openat(fd, "data", unix.O_CREAT|unix.O_EXCL|unix.O_WRONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0o600)
	if err != nil {
		return err
	}
	defer func() { _ = unix.Unlinkat(fd, "data", 0) }()
	file := os.NewFile(uintptr(target), "data")
	if err = clearExportACL(ctx, file); err == nil {
		err = checkPrivateExportFile(file)
	}
	if err == nil {
		_, err = file.Write(data)
	}
	if err == nil {
		err = file.Sync()
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	return unix.Renameat(fd, "data", parent, filepath.Base(dest))
}

func checkPrivateExportFile(f *os.File) error {
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm() != 0o600 {
		return fmt.Errorf("export volume does not enforce private file permissions")
	}
	return nil
}

const exportDirectoryFlags = unix.O_RDONLY | unix.O_DIRECTORY | unix.O_CLOEXEC | unix.O_NOFOLLOW

func openExportParent(dir string) (int, error) {
	start := "."
	if filepath.IsAbs(dir) {
		start = "/"
		if runtime.GOOS == "darwin" {
			for _, alias := range []string{"/tmp", "/var", "/etc"} {
				if dir == alias || strings.HasPrefix(dir, alias+"/") {
					dir = "/private" + dir
					break
				}
			}
		}
	}
	parent, err := unix.Open(start, exportDirectoryFlags, 0)
	if err != nil {
		return -1, err
	}
	for part := range strings.SplitSeq(dir, "/") {
		if part == "" || part == "." {
			continue
		}
		if part == ".." {
			_ = unix.Close(parent)
			return -1, fmt.Errorf("invalid export parent")
		}
		next, openErr := unix.Openat(parent, part, exportDirectoryFlags, 0)
		if errors.Is(openErr, unix.ENOENT) {
			openErr = unix.Mkdirat(parent, part, 0o700)
			if openErr == nil || errors.Is(openErr, unix.EEXIST) {
				next, openErr = unix.Openat(parent, part, exportDirectoryFlags, 0)
			}
		}
		_ = unix.Close(parent)
		if openErr != nil {
			return -1, openErr
		}
		parent = next
	}
	return parent, nil
}
