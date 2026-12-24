package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openclaw/gogcli/internal/config"
	"github.com/openclaw/gogcli/internal/googleauth"
)

func TestAuthServiceAccountGmailScopePersistence(t *testing.T) {
	for _, keyring := range []bool{false, true} {
		t.Run(map[bool]string{false: "file", true: "keyring"}[keyring], func(t *testing.T) {
			root := t.TempDir()
			runtime := runtimeWithAuthStore(newMemSecretsStore())
			runtime.ServiceAccounts = config.NewServiceAccountStore(config.Layout{ConfigDir: root, DataDir: root, ExplicitData: true})
			// Keep one keyring instance across write and read.
			secrets := newMemSecretsStore()
			runtime.ServiceAccounts = runtime.ServiceAccounts.WithSecrets(func() (config.ServiceAccountSecrets, error) { return secrets, nil })
			keyPath := filepath.Join(root, "input.json")
			if err := os.WriteFile(keyPath, []byte(`{"type":"service_account","client_email":"fixture@example.com"}`), 0o600); err != nil {
				t.Fatal(err)
			}
			args := []string{"auth", "service-account", "set", "user@example.com", "--key", keyPath, "--gmail-scope", "send", "--dwd-scopes", "https://www.googleapis.com/auth/gmail.send"}
			if keyring {
				args = append(args, "--keyring")
			}
			captureStdout(t, func() {
				if err := executeWithRuntime(args, runtime); err != nil {
					t.Fatal(err)
				}
			})
			file, exists, err := runtime.ServiceAccounts.Read("user@example.com", false)
			if err != nil || !exists {
				t.Fatalf("read: exists=%t err=%v", exists, err)
			}
			mode, scopes, err := googleauth.ServiceAccountGmailScopes(file.Data)
			if err != nil || mode != googleauth.GmailScopeSend || len(scopes) != 1 {
				t.Fatalf("%s %v %v", mode, scopes, err)
			}
			out := captureStdout(t, func() {
				if err := executeWithRuntime([]string{"--json", "auth", "service-account", "status", "user@example.com"}, runtime); err != nil {
					t.Fatal(err)
				}
			})
			if !strings.Contains(out, `"gmail_scope": "send"`) {
				t.Fatalf("status: %s", out)
			}
			bad := append([]string(nil), args...)
			for i, arg := range bad {
				if arg == "--dwd-scopes" {
					bad[i+1] = "https://www.googleapis.com/auth/gmail.readonly"
				}
			}
			if err := executeWithRuntime(bad, runtime); err == nil {
				t.Fatal("missing DWD grant accepted")
			}
		})
	}
}
