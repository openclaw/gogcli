package cmd

import (
	"bytes"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"testing"
)

func TestMCPExportDoesNotInheritDirectoryACL(t *testing.T) {
	dir := t.TempDir()
	current, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	if err = exec.CommandContext(t.Context(), "/bin/chmod", "+a", "user:"+current.Username+" allow read,file_inherit", dir).Run(); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(dir, "private")
	if err = writePrivateExport(t.Context(), dest, []byte("fixture")); err != nil {
		t.Fatal(err)
	}
	file, err := os.Open(dest)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	info, err := exec.CommandContext(t.Context(), "/bin/ls", "-le", file.Name()).Output()
	if err != nil || bytes.Contains(info, []byte(" allow ")) {
		t.Fatal("inherited access grant on export file", err)
	}
}

func TestMCPExportRejectsNonPrivateMode(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "mode-*")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err = f.Chmod(0o644); err != nil {
		t.Fatal(err)
	}
	if err = checkPrivateExportFile(f); err == nil {
		t.Fatal("unprotected export file accepted")
	}
}

func TestMCPExportRejectsSharedWritableParent(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o777); err != nil {
		t.Fatal(err)
	}
	if err := writePrivateExport(t.Context(), filepath.Join(dir, "mail"), []byte("fixture")); err == nil {
		t.Fatal("untrusted directory accepted")
	}
}

func TestMCPExportRejectsAmbiguousParent(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "folder", "child"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dir, "folder", "child"), filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	original := filepath.Join(dir, "mail")
	if err := os.WriteFile(original, []byte("original"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := writePrivateExport(t.Context(), dir+"/link/../mail", []byte("new")); err == nil {
		t.Error("ambiguous parent accepted")
	}
	data, err := os.ReadFile(original)
	if err != nil || string(data) != "original" {
		t.Error("unrelated destination changed", string(data), err)
	}
}

func TestMCPExportRejectsAncestorSymlink(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target")
	if err := os.MkdirAll(filepath.Join(target, "subdir"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	if err := writePrivateExport(t.Context(), filepath.Join(dir, "link", "subdir", "mail"), []byte("new")); err == nil {
		t.Fatal("ancestor redirect accepted")
	}
}
