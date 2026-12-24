package cmd

import (
	"context"
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/openclaw/gogcli/internal/app"
	"github.com/openclaw/gogcli/internal/config"
	"github.com/openclaw/gogcli/internal/googleauth"
	"github.com/openclaw/gogcli/internal/secrets"
)

func TestExecute_AuthAdd_JSON(t *testing.T) {
	store := newMemSecretsStore()

	var authorizedScopes []string
	runtime := &app.Runtime{Auth: app.AuthOperations{
		OpenSecretsStore:     func() (secrets.Store, error) { return store, nil },
		EnsureKeychainAccess: func(context.Context) error { return nil },
		AuthorizeGoogle: func(_ context.Context, opts googleauth.AuthorizeOptions) (string, error) {
			if len(opts.Services) != 2 || !slices.Contains(opts.Services, googleauth.ServiceCalendar) || !slices.Contains(opts.Services, googleauth.ServiceGmail) {
				t.Fatalf("authorized services = %v", opts.Services)
			}
			authorizedScopes = slices.Clone(opts.Scopes)
			return "rt", nil
		},
		FetchAuthorizedIdentity: func(context.Context, string, string, []string, time.Duration) (googleauth.Identity, error) {
			return googleauth.Identity{Email: "a@b.com"}, nil
		},
	}}

	result := executeWithTestRuntime(t, []string{
		"--json", "auth", "add", "a@b.com", "--services", "calendar,gmail",
	}, runtime)
	if result.err != nil {
		t.Fatalf("Execute: %v", result.err)
	}

	var parsed struct {
		Stored   bool     `json:"stored"`
		Email    string   `json:"email"`
		Services []string `json:"services"`
	}
	if err := json.Unmarshal([]byte(result.stdout), &parsed); err != nil {
		t.Fatalf("json parse: %v\nout=%q", err, result.stdout)
	}
	if !parsed.Stored || parsed.Email != "a@b.com" || !slices.Equal(parsed.Services, []string{"calendar", "gmail"}) {
		t.Fatalf("unexpected: %#v", parsed)
	}

	tok, err := store.GetToken(config.DefaultClientName, "a@b.com")
	if err != nil {
		t.Fatalf("GetToken: %v", err)
	}
	if tok.RefreshToken != "rt" || !slices.Equal(tok.Services, parsed.Services) {
		t.Fatalf("unexpected stored grant for %v", tok.Services)
	}
	wantScopes := []string{
		"email",
		"https://www.googleapis.com/auth/calendar",
		"https://www.googleapis.com/auth/gmail.modify",
		"https://www.googleapis.com/auth/gmail.settings.basic",
		"https://www.googleapis.com/auth/gmail.settings.sharing",
		"https://www.googleapis.com/auth/userinfo.email",
		"openid",
	}
	if !slices.Equal(authorizedScopes, wantScopes) {
		t.Fatalf("authorized scopes %v, want %v", authorizedScopes, wantScopes)
	}
	if !slices.Equal(tok.Scopes, authorizedScopes) {
		t.Fatalf("stored scopes %v, authorized %v", tok.Scopes, authorizedScopes)
	}
}
