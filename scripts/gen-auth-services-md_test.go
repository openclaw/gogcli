package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openclaw/gogcli/internal/googleauth"
)

func TestMainUpdatesDocsPage(t *testing.T) {
	orig, _ := os.Getwd()

	dir := t.TempDir()
	if err := os.Chdir(dir); err != nil {
		t.Fatalf("chdir: %v", err)
	}

	t.Cleanup(func() { _ = os.Chdir(orig) })

	page := filepath.Join(dir, docsPath)
	if err := os.MkdirAll(filepath.Dir(page), 0o750); err != nil {
		t.Fatalf("mkdir docs: %v", err)
	}

	if err := os.WriteFile(page, []byte("# Test\n"+startMarker+"\n"+endMarker+"\n"), 0o600); err != nil {
		t.Fatalf("write docs page: %v", err)
	}

	main()

	updated, err := os.ReadFile(page)
	if err != nil {
		t.Fatalf("read docs page: %v", err)
	}

	text := string(updated)
	if !strings.Contains(text, startMarker) || !strings.Contains(text, endMarker) {
		t.Fatalf("missing markers: %q", text)
	}

	if !strings.Contains(text, "|") {
		t.Fatalf("expected markdown table: %q", text)
	}
}

func TestDocsAuthServicesBlockIsFresh(t *testing.T) {
	pagePath := filepath.Join("..", docsPath)

	data, err := os.ReadFile(pagePath)
	if err != nil {
		t.Fatalf("read %s: %v", pagePath, err)
	}

	got, ok := authServicesBlock(string(data))
	if !ok {
		t.Fatalf("missing auth services markers in %s", pagePath)
	}

	want := strings.TrimRight(googleauth.ServicesMarkdown(googleauth.ServicesInfo()), "\n")
	if got != want {
		t.Fatalf("docs auth services block is stale; run go run ./scripts/gen-auth-services-md.go")
	}
}

func authServicesBlock(content string) (string, bool) {
	content = strings.ReplaceAll(content, "\r\n", "\n")

	start := strings.Index(content, startMarker)
	end := strings.Index(content, endMarker)

	if start == -1 || end == -1 || end < start {
		return "", false
	}

	start += len(startMarker)
	block := content[start:end]
	block = strings.TrimPrefix(block, "\n")
	block = strings.TrimSuffix(block, "\n")

	return block, true
}
