package cmd

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"time"

	"golang.org/x/sys/unix"
)

func clearExportACL(parent context.Context, f *os.File) error {
	var volume unix.Statfs_t
	if err := unix.Fstatfs(int(f.Fd()), &volume); err != nil {
		return err
	}
	if volume.Flags&unix.MNT_IGNORE_OWNERSHIP != 0 {
		return fmt.Errorf("export volume ignores ownership")
	}
	ctx, cancel := context.WithTimeout(parent, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/bin/chmod", "-N", "/dev/fd/3")
	cmd.ExtraFiles = []*os.File{f}
	cmd.Env = []string{}
	return cmd.Run()
}
