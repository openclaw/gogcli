package main

import (
	"fmt"
	"os"
	"strings"

	"github.com/openclaw/gogcli/internal/googleauth"
)

const (
	docsPath    = "docs/oauth-services.md"
	startMarker = "<!-- auth-services:start -->"
	endMarker   = "<!-- auth-services:end -->"
)

func main() {
	data, err := os.ReadFile(docsPath)
	if err != nil {
		fatalf("read OAuth services page: %v", err)
	}

	content := string(data)
	start := strings.Index(content, startMarker)
	end := strings.Index(content, endMarker)

	if start == -1 || end == -1 || end < start {
		fatalf("missing markers %q ... %q in %s", startMarker, endMarker, docsPath)
	}

	table := googleauth.ServicesMarkdown(googleauth.ServicesInfo())
	if table == "" {
		fatalf("empty services table")
	}
	table = strings.TrimRight(table, "\n")

	replacement := startMarker + "\n" + table + "\n" + endMarker
	updated := content[:start] + replacement + content[end+len(endMarker):]

	if updated == content {
		return
	}

	if err := os.WriteFile(docsPath, []byte(updated), 0o600); err != nil { //nolint:gosec // path is a repo-local generated docs target
		fatalf("write OAuth services page: %v", err)
	}
}

func fatalf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, format+"\n", args...)
	os.Exit(1)
}
