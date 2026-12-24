//go:build !windows && !linux && !freebsd && !darwin

package cmd

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"time"
)

func clearExportACL(parent context.Context, f *os.File) error {
	ctx, cancel := context.WithTimeout(parent, 5*time.Second)
	defer cancel()
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "solaris", "illumos":
		cmd = exec.CommandContext(ctx, "/usr/bin/chmod", "A-", "/dev/fd/3")
	default:
		return fmt.Errorf("cannot verify private export permissions on %s", runtime.GOOS)
	}
	cmd.ExtraFiles = []*os.File{f}
	cmd.Env = []string{}
	return cmd.Run()
}
