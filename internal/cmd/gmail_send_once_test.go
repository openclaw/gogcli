package cmd

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"google.golang.org/api/gmail/v1"

	gogapi "github.com/openclaw/gogcli/internal/googleapi"
)

// TestGmailSendCommandsDoNotReplayAfterServerError proves every command that
// delivers, imports, or stores a message makes exactly one attempt when Gmail
// answers with a 5xx. A 5xx does not prove the write failed, and Gmail has no
// idempotency key, so a replay can deliver the same email twice or leave a
// duplicate draft.
// The service uses the production RetryTransport, which replays other 5xx
// requests once.
func TestGmailSendCommandsDoNotReplayAfterServerError(t *testing.T) {
	setTestConfigHome(t)

	dir := t.TempDir()
	emlPath := filepath.Join(dir, "import.eml")
	if err := os.WriteFile(emlPath, []byte(testImportEML), 0o600); err != nil {
		t.Fatalf("write EML: %v", err)
	}
	rawPath := filepath.Join(dir, "raw.eml")
	raw := "From: a@b.com\r\nTo: x@y.com\r\nSubject: S\r\n\r\nB\r\n"
	if err := os.WriteFile(rawPath, []byte(raw), 0o600); err != nil {
		t.Fatalf("write raw message: %v", err)
	}

	cases := []struct {
		name     string
		args     []string
		sendPath string
	}{
		{
			name:     "send",
			args:     []string{"gmail", "send", "--to", "x@y.com", "--subject", "S", "--body", "B"},
			sendPath: "/gmail/v1/users/me/messages/send",
		},
		{
			name:     "send raw file",
			args:     []string{"gmail", "send", "--raw-file", rawPath},
			sendPath: "/gmail/v1/users/me/messages/send",
		},
		{
			name:     "reply",
			args:     []string{"gmail", "reply", "orig-msg-1", "--body", "B"},
			sendPath: "/gmail/v1/users/me/messages/send",
		},
		{
			name:     "forward",
			args:     []string{"gmail", "forward", "orig-msg-1", "--to", "x@y.com"},
			sendPath: "/gmail/v1/users/me/messages/send",
		},
		{
			name:     "drafts send",
			args:     []string{"gmail", "drafts", "send", "d1"},
			sendPath: "/gmail/v1/users/me/drafts/send",
		},
		{
			name:     "drafts create",
			args:     []string{"gmail", "drafts", "create", "--to", "x@y.com", "--subject", "S", "--body", "B"},
			sendPath: "/gmail/v1/users/me/drafts",
		},
		{
			name:     "drafts create raw file",
			args:     []string{"gmail", "drafts", "create", "--raw-file", rawPath},
			sendPath: "/gmail/v1/users/me/drafts",
		},
		{
			name:     "drafts reply",
			args:     []string{"gmail", "drafts", "reply", "orig-msg-1", "--body", "B"},
			sendPath: "/gmail/v1/users/me/drafts",
		},
		{
			name:     "drafts forward",
			args:     []string{"gmail", "drafts", "forward", "orig-msg-1", "--to", "x@y.com"},
			sendPath: "/gmail/v1/users/me/drafts",
		},
		{
			name:     "import",
			args:     []string{"gmail", "import", emlPath},
			sendPath: "/gmail/v1/users/me/messages/import",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var mu sync.Mutex
			attempts := 0
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch {
				case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, tc.sendPath):
					mu.Lock()
					attempts++
					mu.Unlock()
					w.WriteHeader(http.StatusServiceUnavailable)
					_, _ = w.Write([]byte(`{"error":{"code":503,"message":"backend error","status":"UNAVAILABLE"}}`))
				case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/settings/sendAs"):
					_ = json.NewEncoder(w).Encode(map[string]any{"sendAs": []map[string]any{
						{"sendAsEmail": "a@b.com", "isPrimary": true, "verificationStatus": "accepted"},
					}})
				case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/messages/orig-msg-1"):
					_ = json.NewEncoder(w).Encode(mockOriginalMessage(false))
				default:
					t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
					http.NotFound(w, r)
				}
			}))
			defer srv.Close()

			client := &http.Client{Transport: gogapi.NewRetryTransport(http.DefaultTransport)}
			svc := newGoogleTestServiceWithEndpoint(t, client, srv.URL+"/", gmail.NewService)

			args := append([]string{"--json", "--no-input", "--account", "a@b.com"}, tc.args...)
			result := executeWithGmailTestService(t, args, svc)
			if result.err == nil {
				t.Fatalf("expected the 503 to surface as an error; stdout=%q", result.stdout)
			}

			mu.Lock()
			defer mu.Unlock()
			if attempts != 1 {
				t.Fatalf("%s attempts = %d, want exactly 1 (no replay after 5xx); err=%v", tc.sendPath, attempts, result.err)
			}
		})
	}
}
