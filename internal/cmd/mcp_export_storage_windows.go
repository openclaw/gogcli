package cmd

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

func writePrivateExport(ctx context.Context, dest string, data []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	full, err := filepath.Abs(dest)
	if err != nil {
		return err
	}
	if !filepath.IsLocal(filepath.Base(full)) || strings.Contains(strings.TrimPrefix(full, filepath.VolumeName(full)), ":") || strings.HasSuffix(dest, "\\") || strings.HasSuffix(dest, "/") {
		return fmt.Errorf("invalid export destination")
	}
	dir := filepath.Dir(full)
	if err = os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	name, err := windows.UTF16FromString(full)
	if err != nil || len(name) > 32767 {
		return fmt.Errorf("invalid export path")
	}
	f, err := createPrivateExportFile(ctx, dir)
	if err != nil {
		return err
	}
	defer f.Close()
	handle := windows.Handle(f.Fd())
	published := false
	defer func() {
		if !published {
			dispose := byte(1)
			_ = windows.SetFileInformationByHandle(handle, windows.FileDispositionInfo, &dispose, 1)
		}
	}()
	if _, err = f.Write(data); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	const lengthOffset = 2 * int(unsafe.Sizeof(windows.Handle(0)))
	const nameOffset = lengthOffset + 4
	var rename [nameOffset + 2*32768]byte
	rename[0] = 1
	var nameBytes uint32
	for _, ch := range name[:len(name)-1] {
		binary.LittleEndian.PutUint16(rename[nameOffset+int(nameBytes):], ch)
		nameBytes += 2
	}
	binary.LittleEndian.PutUint32(rename[lengthOffset:], nameBytes)
	if err = windows.SetFileInformationByHandle(handle, windows.FileRenameInfo, &rename[0], uint32(len(rename))); err != nil {
		return fmt.Errorf("publish export: %w", err)
	}
	published = true
	return nil
}

func privateExportDescriptor() (*windows.SECURITY_DESCRIPTOR, error) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return nil, err
	}
	return windows.SecurityDescriptorFromString("D:P(A;;FA;;;" + user.User.Sid.String() + ")")
}

func createPrivateExportFile(_ context.Context, dir string) (*os.File, error) {
	sd, err := privateExportDescriptor()
	if err != nil {
		return nil, err
	}
	sa := windows.SecurityAttributes{SecurityDescriptor: sd}
	sa.Length = uint32(unsafe.Sizeof(sa))
	path := filepath.Join(dir, ".gog-export-"+rand.Text())
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	handle, err := windows.CreateFile(name, windows.GENERIC_READ|windows.GENERIC_WRITE|windows.DELETE, 0, &sa, windows.CREATE_NEW, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return nil, err
	}
	if err = checkExportVolume(handle); err != nil {
		_ = windows.CloseHandle(handle)
		_ = os.Remove(path)
		return nil, err
	}
	return os.NewFile(uintptr(handle), path), nil
}

func checkExportVolume(handle windows.Handle) error {
	var flags uint32
	if err := windows.GetVolumeInformationByHandle(handle, nil, 0, nil, nil, &flags, nil, 0); err != nil {
		return fmt.Errorf("check export volume: %w", err)
	}
	if flags&windows.FILE_PERSISTENT_ACLS == 0 {
		return fmt.Errorf("export volume does not support private file permissions")
	}
	return nil
}
