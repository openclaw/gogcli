package cmd

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestMCPDriveDownloadSelection(t *testing.T) {
	for _, selectors := range [][]string{nil, {"drive"}, {"read"}, {"drive.*"}} {
		if hasMCPTool(mcpEnabledTools(McpCmd{AllowTool: selectors}, nil), "drive_download") {
			t.Fatalf("implicit download enabled: %v", selectors)
		}
	}
	if !hasMCPTool(mcpEnabledTools(McpCmd{AllowTool: []string{"drive_download"}}, nil), "drive_download") {
		t.Fatal("explicit download missing")
	}
}

func TestMCPArtifactStoreLimitsAndCleanup(t *testing.T) {
	store := &mcpArtifactStore{}
	defer store.close()
	dirs := make([]string, 0, mcpArtifactSlots)
	for range mcpArtifactSlots {
		dir, err := store.reserve()
		if err != nil {
			t.Fatal(err)
		}
		dirs = append(dirs, dir)
	}
	if _, err := store.reserve(); err == nil {
		t.Fatal("capacity not enforced")
	}
	store.remove(dirs[0])
	if _, err := os.Stat(dirs[0]); !os.IsNotExist(err) {
		t.Fatalf("artifact not removed: %v", err)
	}
	dir, err := store.reserve()
	if err != nil {
		t.Fatal(err)
	}
	expires := store.expire(dir)
	if time.Until(expires) < 14*time.Minute || time.Until(expires) > mcpArtifactTTL {
		t.Fatalf("expiry: %s", expires)
	}
	store.close()
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("shutdown left artifact: %v", err)
	}
}

func TestMCPDriveArtifactChildProcess(t *testing.T) {
	if os.Getenv("GOG_MCP_DRIVE_TEST_CHILD") != "1" {
		return
	}
	delimiter := slices.Index(os.Args, "--")
	if delimiter < 0 {
		os.Exit(99)
	}
	os.Exit(ExitCode(Execute(os.Args[delimiter+1:])))
}

func TestMCPDriveDownloadSubprocess(t *testing.T) {
	t.Setenv("GOG_MCP_DRIVE_TEST_CHILD", "1")
	t.Setenv("GOG_ACCESS_TOKEN", "")
	t.Setenv("GOG_AUTH_MODE", "")
	t.Setenv("GOG_HOME", t.TempDir())
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("alt") == "media" || strings.HasSuffix(r.URL.Path, "/export") {
			io.WriteString(w, "synthetic PDF")
			return
		}
		mime := "application/pdf"
		if strings.HasSuffix(r.URL.Path, "/document") {
			mime = driveMimeGoogleDoc
		}
		json.NewEncoder(w).Encode(map[string]any{"id": strings.TrimPrefix(r.URL.Path, "/drive/v3/files/"), "name": "../../untrusted.pdf", "mimeType": mime})
	}))
	defer server.Close()
	t.Setenv("GOG_GOOGLE_API_BASE_URL", server.URL)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, id string
		limit    int
		fail     bool
	}{{"pdf", "pdf", 100, false}, {"document export", "document", 100, false}, {"too large", "pdf", 3, true}} {
		t.Run(tc.name, func(t *testing.T) {
			store := &mcpArtifactStore{}
			defer store.close()
			tool := mcpDriveDownloadTool()
			args, err := tool.BuildArgs(mcpGmailRequest(tool.Name, map[string]any{"file_id": tc.id, "max_bytes": tc.limit}))
			if err != nil {
				t.Fatal(err)
			}
			base := append([]string{"-test.run=^TestMCPDriveArtifactChildProcess$", "--"}, mcpParentRootArgs(&RootFlags{Account: "fixture@example.com", ReadOnly: true})...)
			result := mcpRunGogTool(t.Context(), mcpRunOptions{self: self, tool: tool, baseArgs: base, commandArgs: args, safetySuffix: []string{"--readonly"}, timeout: 15 * time.Second, maxOutputBytes: 8192, artifacts: store})
			encoded, _ := json.Marshal(result.StructuredContent)
			if result.IsError != tc.fail {
				t.Fatalf("error=%t result=%s", result.IsError, encoded)
			}
			if tc.fail {
				if len(store.dirs) != 0 {
					t.Fatal("failed download retained artifact")
				}
				return
			}
			var receipt struct {
				Stdout struct {
					Path, SHA256 string
					Size         int64
					ExpiresAt    string `json:"expires_at"`
				}
			}
			if err = json.Unmarshal(encoded, &receipt); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(receipt.Stdout.Path)
			if err != nil || string(data) != "synthetic PDF" || receipt.Stdout.Size != 13 || len(receipt.Stdout.SHA256) != 64 {
				t.Fatalf("receipt=%s read=%s err=%v", encoded, data, err)
			}
			if strings.Contains(filepath.Base(receipt.Stdout.Path), "untrusted") {
				t.Fatal("untrusted filename selected output")
			}
			if _, err = time.Parse(time.RFC3339, receipt.Stdout.ExpiresAt); err != nil {
				t.Fatal(err)
			}
			store.close()
			if _, err = os.Stat(receipt.Stdout.Path); !os.IsNotExist(err) {
				t.Fatalf("shutdown failed: %v", err)
			}
		})
	}
}
