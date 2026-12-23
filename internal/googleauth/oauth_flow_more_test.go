package googleauth

import (
	"context"
	"net"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"
)

func TestNewOAuthCallbackServer_ReadTimeout(t *testing.T) {
	t.Parallel()

	srv := newOAuthCallbackServer(http.NotFoundHandler())
	if srv.ReadTimeout == 0 {
		t.Fatal("ReadTimeout must be set")
	}

	if srv.ReadHeaderTimeout == 0 {
		t.Fatal("ReadHeaderTimeout must be set")
	}

	if srv.IdleTimeout == 0 {
		t.Fatal("IdleTimeout must be set")
	}

	if srv.MaxHeaderBytes == 0 {
		t.Fatal("MaxHeaderBytes must be set")
	}
}

func TestAuthURLParams(t *testing.T) {
	t.Parallel()

	cfg := oauth2.Config{
		ClientID:    "id",
		Endpoint:    oauth2.Endpoint{AuthURL: "https://example.com/auth"},
		RedirectURL: "http://localhost",
		Scopes:      []string{"s1"},
	}

	for _, tc := range []struct {
		name       string
		opts       AuthorizeOptions
		wantHint   string
		wantPrompt string
	}{
		{name: "no account"},
		{name: "blank", opts: AuthorizeOptions{LoginHint: "  ", DisableIncludeGrantedScopes: true}},
		{name: "consent only", opts: AuthorizeOptions{ForceConsent: true}, wantPrompt: "consent"},
		{
			name: "select account", opts: AuthorizeOptions{LoginHint: " " + testLoginHint + " "},
			wantHint: testLoginHint, wantPrompt: "select_account",
		},
		{
			name: "select and consent", opts: AuthorizeOptions{LoginHint: testLoginHint, ForceConsent: true},
			wantHint: testLoginHint, wantPrompt: "select_account consent",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			u, err := url.Parse(cfg.AuthCodeURL("state", tc.opts.authURLParams(testCodeVerifier)...))
			if err != nil {
				t.Fatal(err)
			}

			q := u.Query()
			if q.Get("access_type") != "offline" {
				t.Fatal("missing offline access")
			}

			if tc.opts.DisableIncludeGrantedScopes {
				if q.Has("include_granted_scopes") {
					t.Fatal("unexpected incremental grants")
				}
			} else if q.Get("include_granted_scopes") != "true" {
				t.Fatal("missing incremental grants")
			}

			checkAccountParams(t, q, tc.wantHint, tc.wantPrompt)
		})
	}
}

func TestLimitedGmailOAuthURLPreservesExactScopes(t *testing.T) {
	t.Parallel()

	for _, mode := range []GmailScopeMode{"modify", GmailScopeSend, GmailScopeReadSend} {
		t.Run(string(mode), func(t *testing.T) {
			t.Parallel()

			scopes, err := ScopesForManageWithOptions([]Service{ServiceGmail}, ScopeOptions{GmailScope: mode})
			if err != nil {
				t.Fatalf("scopes: %v", err)
			}

			cfg := oauth2.Config{ClientID: "synthetic-client", Endpoint: google.Endpoint, Scopes: scopes}

			opts := AuthorizeOptions{ForceConsent: true, DisableIncludeGrantedScopes: true}

			authURL, err := url.Parse(cfg.AuthCodeURL("synthetic-state", opts.authURLParams(testCodeVerifier)...))
			if err != nil {
				t.Fatalf("parse OAuth URL: %v", err)
			}

			query := authURL.Query()
			if authURL.Host != "accounts.google.com" || query.Get("access_type") != "offline" ||
				query.Get("prompt") != "consent" || query.Get("code_challenge_method") != "S256" ||
				query.Get("include_granted_scopes") != "" {
				t.Fatalf("unexpected Google OAuth request: host=%q query=%v", authURL.Host, query)
			}

			if got := strings.Fields(query.Get("scope")); strings.Join(got, " ") != strings.Join(scopes, " ") {
				t.Fatalf("OAuth scopes = %v, want exactly %v", got, scopes)
			}
		})
	}
}

func TestRandomState(t *testing.T) {
	t.Parallel()

	var s1 string

	if state, err := randomState(); err != nil {
		t.Fatalf("randomState: %v", err)
	} else {
		s1 = state
	}

	var s2 string

	if state, err := randomState(); err != nil {
		t.Fatalf("randomState: %v", err)
	} else {
		s2 = state
	}

	if s1 == "" || s2 == "" || s1 == s2 {
		t.Fatalf("expected two non-empty distinct states")
	}
	// base64 RawURLEncoding charset should not include '+' or '/' or '='.
	if strings.ContainsAny(s1, "+/=") || strings.ContainsAny(s2, "+/=") {
		t.Fatalf("unexpected charset: %q %q", s1, s2)
	}
}

func TestNormalizeRedirectURI(t *testing.T) {
	t.Parallel()

	got, err := normalizeRedirectURI("https://host.example/oauth2/callback")
	if err != nil {
		t.Fatalf("normalizeRedirectURI: %v", err)
	}

	if got != "https://host.example/oauth2/callback" {
		t.Fatalf("unexpected redirect uri: %q", got)
	}

	got, err = normalizeRedirectURI("https://host.example")
	if err != nil {
		t.Fatalf("normalizeRedirectURI host-only: %v", err)
	}

	if got != "https://host.example/" {
		t.Fatalf("expected trailing slash for host-only uri, got: %q", got)
	}

	if _, err := normalizeRedirectURI("host-only/path"); err == nil {
		t.Fatalf("expected error for invalid redirect uri")
	}

	if _, err := normalizeRedirectURI("https://host.example/cb?x=1"); err == nil {
		t.Fatalf("expected error when redirect uri has query")
	}
}

func TestAuthorize_InvalidRedirectURI(t *testing.T) {
	t.Parallel()

	_, err := Authorize(context.Background(), AuthorizeOptions{
		Scopes:      []string{"s1"},
		Manual:      true,
		RedirectURI: "host-only/path",
	})
	if err == nil {
		t.Fatalf("expected invalid redirect uri error")
	}

	if !strings.Contains(err.Error(), "parse redirect uri") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestNormalizeListenAddr(t *testing.T) {
	t.Parallel()

	tests := []struct {
		in   string
		want string
	}{
		{in: "", want: "127.0.0.1:0"},
		{in: "0.0.0.0", want: "0.0.0.0:0"},
		{in: "0.0.0.0:8080", want: "0.0.0.0:8080"},
		{in: "[::1]", want: "[::1]:0"},
		{in: "[::1]:9090", want: "[::1]:9090"},
	}
	for _, tt := range tests {
		got, err := normalizeListenAddr(tt.in)
		if err != nil {
			t.Fatalf("normalizeListenAddr(%q): %v", tt.in, err)
		}

		if got != tt.want {
			t.Fatalf("normalizeListenAddr(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}

	if _, err := normalizeListenAddr("::1"); err == nil {
		t.Fatalf("expected raw IPv6 without brackets to be rejected")
	}
}

func TestResolveServerRedirectURI(t *testing.T) {
	t.Parallel()

	ln, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}

	t.Cleanup(func() { _ = ln.Close() })

	got := resolveServerRedirectURI(ln, "https://host.example/oauth2/callback")
	if got != "https://host.example/oauth2/callback" {
		t.Fatalf("unexpected redirect override: %q", got)
	}

	got = resolveServerRedirectURI(ln, "")
	if !strings.Contains(got, "127.0.0.1:") {
		t.Fatalf("expected local listener redirect, got %q", got)
	}
}

func TestResolveServerRedirectURIUsesIPv6LoopbackListener(t *testing.T) {
	t.Parallel()

	ln, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "[::1]:0")
	if err != nil {
		t.Skipf("IPv6 loopback unavailable: %v", err)
	}

	t.Cleanup(func() { _ = ln.Close() })

	got := resolveServerRedirectURI(ln, "")
	if !strings.HasPrefix(got, "http://[::1]:") {
		t.Fatalf("expected IPv6 listener redirect, got %q", got)
	}
}
