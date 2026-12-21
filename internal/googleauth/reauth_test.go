package googleauth

import (
	"context"
	"errors"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/oauth2"

	"github.com/openclaw/gogcli/internal/secrets"
)

var (
	errReauthTestUserDenied     = errors.New("user denied access")
	errReauthTestKeychainLocked = errors.New("keychain locked")
)

func TestReauthSuccess(t *testing.T) {
	authorizeCalled := false
	identityCalled := false

	opts := ReauthOptions{
		Email:                "user@example.com",
		Client:               "default",
		Services:             []string{"calendar"},
		Scopes:               []string{"https://www.googleapis.com/auth/calendar"},
		EnsureKeychainAccess: func(context.Context) error { return nil },
		Confirm:              func(context.Context, string) (bool, error) { return true, nil },
		AuthorizeFunc: func(ctx context.Context, authOpts AuthorizeOptions) (string, error) {
			authorizeCalled = true

			if authOpts.ForceConsent != true {
				t.Fatalf("expected ForceConsent=true")
			}

			if authOpts.DisableIncludeGrantedScopes {
				t.Fatal("reauth without stored scopes must preserve incremental grants")
			}

			if authOpts.Client != "default" {
				t.Fatalf("expected client 'default', got %q", authOpts.Client)
			}

			return "new-refresh-token", nil
		},
		FetchIdentityFunc: func(ctx context.Context, client string, refreshToken string, scopes []string, timeout time.Duration) (Identity, error) {
			identityCalled = true

			if refreshToken != "new-refresh-token" {
				t.Fatalf("expected new-refresh-token, got %q", refreshToken)
			}

			return Identity{Subject: "sub123", Email: "user@example.com"}, nil
		},
		Stderr: &bytesBuffer{},
	}

	tok, err := Reauth(context.Background(), opts)
	if err != nil {
		t.Fatalf("Reauth: %v", err)
	}

	if !authorizeCalled {
		t.Fatal("AuthorizeFunc was not called")
	}

	if !identityCalled {
		t.Fatal("FetchIdentityFunc was not called")
	}

	if tok.RefreshToken != "new-refresh-token" {
		t.Fatalf("expected new-refresh-token, got %q", tok.RefreshToken)
	}

	if tok.Email != "user@example.com" {
		t.Fatalf("expected user@example.com, got %q", tok.Email)
	}

	if tok.Subject != "sub123" {
		t.Fatalf("expected sub123, got %q", tok.Subject)
	}
}

func TestReauthAuthorizeFailure(t *testing.T) {
	opts := ReauthOptions{
		Email:                "user@example.com",
		Client:               "default",
		Services:             []string{"calendar"},
		Scopes:               []string{"https://www.googleapis.com/auth/calendar"},
		EnsureKeychainAccess: func(context.Context) error { return nil },
		Confirm:              func(context.Context, string) (bool, error) { return true, nil },
		AuthorizeFunc: func(ctx context.Context, authOpts AuthorizeOptions) (string, error) {
			return "", errReauthTestUserDenied
		},
		FetchIdentityFunc: func(context.Context, string, string, []string, time.Duration) (Identity, error) {
			t.Fatal("FetchIdentityFunc should not be called on authorize failure")
			return Identity{}, nil
		},
		Stderr: &bytesBuffer{},
	}

	_, err := Reauth(context.Background(), opts)
	if err == nil {
		t.Fatal("expected error")
	}

	if !strings.Contains(err.Error(), "authorization failed") {
		t.Fatalf("error should mention authorization failed: %v", err)
	}
}

func TestReauthRequiresConfirmation(t *testing.T) {
	opts := ReauthOptions{
		Email:  "user@example.com",
		Client: "default",
		Scopes: []string{"scope"},
	}
	if _, err := Reauth(context.Background(), opts); err == nil || !strings.Contains(err.Error(), "confirmation callback is required") {
		t.Fatalf("Reauth() error = %v, want missing confirmation error", err)
	}

	authorized := false
	opts.Confirm = func(context.Context, string) (bool, error) { return false, nil }

	opts.AuthorizeFunc = func(context.Context, AuthorizeOptions) (string, error) {
		authorized = true
		return "token", nil
	}
	if _, err := Reauth(context.Background(), opts); err == nil || !strings.Contains(err.Error(), "cancelled") {
		t.Fatalf("Reauth() error = %v, want cancellation", err)
	}

	if authorized {
		t.Fatal("authorization started after confirmation was declined")
	}
}

func TestReauthMissingEmail(t *testing.T) {
	opts := ReauthOptions{
		Client: "default",
		Scopes: []string{"scope"},
	}

	_, err := Reauth(context.Background(), opts)
	if err == nil {
		t.Fatal("expected error for missing email")
	}
}

func TestReauthMissingScopes(t *testing.T) {
	opts := ReauthOptions{
		Email:  "user@example.com",
		Client: "default",
	}

	_, err := Reauth(context.Background(), opts)
	if err == nil {
		t.Fatal("expected error for missing scopes")
	}
}

func TestReauthKeychainAccessFailure(t *testing.T) {
	opts := ReauthOptions{
		Email:   "user@example.com",
		Client:  "default",
		Scopes:  []string{"scope"},
		Confirm: func(context.Context, string) (bool, error) { return true, nil },
		EnsureKeychainAccess: func(context.Context) error {
			return errReauthTestKeychainLocked
		},
	}

	_, err := Reauth(context.Background(), opts)
	if err == nil {
		t.Fatal("expected error")
	}

	if !strings.Contains(err.Error(), "keychain") {
		t.Fatalf("error should mention keychain: %v", err)
	}
}

func TestReauthEmailMismatch(t *testing.T) {
	opts := ReauthOptions{
		Email:                "user@example.com",
		Client:               "default",
		Services:             []string{"calendar"},
		Scopes:               []string{"https://www.googleapis.com/auth/calendar"},
		EnsureKeychainAccess: func(context.Context) error { return nil },
		Confirm:              func(context.Context, string) (bool, error) { return true, nil },
		AuthorizeFunc: func(ctx context.Context, authOpts AuthorizeOptions) (string, error) {
			return "new-refresh-token", nil
		},
		FetchIdentityFunc: func(context.Context, string, string, []string, time.Duration) (Identity, error) {
			// Return a *different* email than requested
			return Identity{Subject: "sub456", Email: "other@example.com"}, nil
		},
		Stderr: &bytesBuffer{},
	}

	_, err := Reauth(context.Background(), opts)
	if err == nil {
		t.Fatal("expected error for email mismatch")
	}

	if !strings.Contains(err.Error(), "authorized as other@example.com") {
		t.Fatalf("error should mention email mismatch: %v", err)
	}
}

func TestReauthRejectsIdentityWithoutEmail(t *testing.T) {
	opts := ReauthOptions{
		Email:    "user@example.com",
		Client:   "default",
		Services: []string{"calendar"},
		Scopes:   []string{"https://www.googleapis.com/auth/calendar"},
		Confirm:  func(context.Context, string) (bool, error) { return true, nil },
		AuthorizeFunc: func(context.Context, AuthorizeOptions) (string, error) {
			return "new-refresh-token", nil
		},
		FetchIdentityFunc: func(context.Context, string, string, []string, time.Duration) (Identity, error) {
			return Identity{Subject: "sub123"}, nil
		},
		Stderr: &bytesBuffer{},
	}

	if _, err := Reauth(context.Background(), opts); err == nil || !strings.Contains(err.Error(), "did not include an email") {
		t.Fatalf("Reauth() error = %v, want missing email error", err)
	}
}

func TestReauthPreservesStoredScopes(t *testing.T) {
	var requestedScopes []string
	var requestedServices []string
	var disableIncludeGrantedScopes bool

	opts := ReauthOptions{
		Email:    "user@example.com",
		Client:   "default",
		Services: []string{"calendar"},                                 // narrowed — only the triggering request's service
		Scopes:   []string{"https://www.googleapis.com/auth/calendar"}, // narrowed
		StoredToken: &secrets.Token{
			Scopes: []string{
				"https://www.googleapis.com/auth/calendar",
				"https://www.googleapis.com/auth/gmail.modify",
				"https://www.googleapis.com/auth/drive",
			},
			Services: []string{"calendar", "gmail", "drive"},
		},
		EnsureKeychainAccess: func(context.Context) error { return nil },
		Confirm:              func(context.Context, string) (bool, error) { return true, nil },
		AuthorizeFunc: func(ctx context.Context, authOpts AuthorizeOptions) (string, error) {
			requestedScopes = authOpts.Scopes
			disableIncludeGrantedScopes = authOpts.DisableIncludeGrantedScopes
			requestedServices = make([]string, len(authOpts.Services))

			for i, svc := range authOpts.Services {
				requestedServices[i] = string(svc)
			}

			return "new-refresh-token", nil
		},
		FetchIdentityFunc: func(context.Context, string, string, []string, time.Duration) (Identity, error) {
			return Identity{Subject: "sub123", Email: "user@example.com"}, nil
		},
		Stderr: &bytesBuffer{},
	}

	tok, err := Reauth(context.Background(), opts)
	if err != nil {
		t.Fatalf("Reauth: %v", err)
	}

	// Should request the stored token's full scopes, not the narrowed set
	if len(requestedScopes) != 3 {
		t.Fatalf("expected 3 scopes (preserved from stored token), got %d: %v", len(requestedScopes), requestedScopes)
	}

	// Should request the stored token's full services
	if len(requestedServices) != 3 {
		t.Fatalf("expected 3 services (preserved from stored token), got %d: %v", len(requestedServices), requestedServices)
	}

	if len(tok.Scopes) != 3 {
		t.Fatalf("returned token should have 3 scopes, got %d: %v", len(tok.Scopes), tok.Scopes)
	}

	if !disableIncludeGrantedScopes {
		t.Fatal("reauth must not reintroduce Gmail settings access")
	}
}

func TestReauthReplaysStoredAdsScopeOnlyForAdsRequests(t *testing.T) {
	const (
		gmailScope = "https://www.googleapis.com/auth/gmail.modify"
		adsScope   = "https://www.googleapis.com/auth/adwords"
	)

	for _, tc := range []struct {
		name         string
		services     []string
		scopes       []string
		wantScopes   []string
		wantServices []string
		wantNarrowed bool
		wantNotice   bool
	}{
		{
			name:         "gmail request drops stored ads",
			services:     []string{"gmail"},
			scopes:       []string{gmailScope},
			wantScopes:   []string{gmailScope},
			wantServices: []string{"gmail"},
			wantNarrowed: true,
			wantNotice:   true,
		},
		{
			name:         "ads request keeps stored ads",
			services:     []string{"ads"},
			scopes:       []string{adsScope},
			wantScopes:   []string{gmailScope, adsScope},
			wantServices: []string{"gmail", "ads"},
			wantNarrowed: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var requestedScopes, requestedServices []string
			var narrowed bool

			stderr := &bytesBuffer{}
			opts := ReauthOptions{
				Email:    "user@example.com",
				Client:   "default",
				Services: tc.services,
				Scopes:   tc.scopes,
				StoredToken: &secrets.Token{
					Scopes:   []string{gmailScope, adsScope},
					Services: []string{"gmail", "ads"},
				},
				EnsureKeychainAccess: func(context.Context) error { return nil },
				Confirm:              func(context.Context, string) (bool, error) { return true, nil },
				AuthorizeFunc: func(ctx context.Context, authOpts AuthorizeOptions) (string, error) {
					requestedScopes = authOpts.Scopes
					narrowed = authOpts.DisableIncludeGrantedScopes

					for _, svc := range authOpts.Services {
						requestedServices = append(requestedServices, string(svc))
					}

					return "new-refresh-token", nil
				},
				FetchIdentityFunc: func(context.Context, string, string, []string, time.Duration) (Identity, error) {
					return Identity{Subject: "sub123", Email: "user@example.com"}, nil
				},
				Stderr: stderr,
			}

			tok, err := Reauth(context.Background(), opts)
			if err != nil {
				t.Fatalf("Reauth: %v", err)
			}

			if strings.Join(requestedScopes, " ") != strings.Join(tc.wantScopes, " ") {
				t.Fatalf("requested scopes = %v, want %v", requestedScopes, tc.wantScopes)
			}

			if strings.Join(requestedServices, " ") != strings.Join(tc.wantServices, " ") {
				t.Fatalf("requested services = %v, want %v", requestedServices, tc.wantServices)
			}

			if strings.Join(tok.Scopes, " ") != strings.Join(tc.wantScopes, " ") {
				t.Fatalf("stored scopes = %v, want %v", tok.Scopes, tc.wantScopes)
			}

			if narrowed != tc.wantNarrowed {
				t.Fatalf("DisableIncludeGrantedScopes = %v, want %v", narrowed, tc.wantNarrowed)
			}

			if gotNotice := strings.Contains(string(stderr.data), "--services user,ads"); gotNotice != tc.wantNotice {
				t.Fatalf("ads notice shown = %v, want %v; stderr: %s", gotNotice, tc.wantNotice, stderr.data)
			}
		})
	}
}

func TestReauthPreservesLimitedGmailGrants(t *testing.T) {
	for _, tc := range []struct {
		name   string
		scopes []string
		exact  bool
	}{
		{name: "modify only", scopes: []string{"openid", "email", "https://www.googleapis.com/auth/gmail.modify"}, exact: true},
		{name: "full preset", scopes: []string{"https://www.googleapis.com/auth/gmail.modify", "https://www.googleapis.com/auth/gmail.settings.basic", "https://www.googleapis.com/auth/gmail.settings.sharing"}},
		{name: "send only", scopes: []string{"https://www.googleapis.com/auth/gmail.send"}, exact: true},
		{name: "read only", scopes: []string{"https://www.googleapis.com/auth/gmail.readonly"}, exact: true},
		{name: "read and send", scopes: []string{"https://www.googleapis.com/auth/gmail.readonly", "https://www.googleapis.com/auth/gmail.send"}, exact: true},
		{name: "read send and calendar", scopes: []string{"https://www.googleapis.com/auth/gmail.send", "https://www.googleapis.com/auth/calendar"}, exact: true},
		{name: "modify with compose", scopes: []string{"https://www.googleapis.com/auth/gmail.compose", "https://www.googleapis.com/auth/gmail.modify"}, exact: true},
		{name: "modify with send", scopes: []string{"https://www.googleapis.com/auth/gmail.send", "https://www.googleapis.com/auth/gmail.modify"}, exact: true},
		{name: "settings access", scopes: []string{"https://www.googleapis.com/auth/gmail.send", "https://www.googleapis.com/auth/gmail.settings.basic"}},
		{name: "non Gmail", scopes: []string{"https://www.googleapis.com/auth/calendar"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opts := ReauthOptions{
				Email:       "user@example.com",
				Client:      "default",
				Services:    []string{"gmail"},
				Scopes:      []string{"https://www.googleapis.com/auth/gmail.send"},
				StoredToken: &secrets.Token{Services: []string{"gmail"}, Scopes: tc.scopes},
				Confirm:     func(context.Context, string) (bool, error) { return true, nil },
				AuthorizeFunc: func(_ context.Context, authOpts AuthorizeOptions) (string, error) {
					if !slices.Equal(authOpts.Scopes, tc.scopes) {
						t.Fatalf("reauth scopes = %v, want %v", authOpts.Scopes, tc.scopes)
					}

					if authOpts.DisableIncludeGrantedScopes != tc.exact {
						t.Fatalf("disable incremental grants = %t, want %t", authOpts.DisableIncludeGrantedScopes, tc.exact)
					}

					return "new-refresh-token", nil
				},
				FetchIdentityFunc: func(context.Context, string, string, []string, time.Duration) (Identity, error) {
					return Identity{Email: "user@example.com"}, nil
				},
				Stderr: &bytesBuffer{},
			}
			if _, err := Reauth(context.Background(), opts); err != nil {
				t.Fatalf("reauth: %v", err)
			}
		})
	}
}

func TestReauthPreservesLimitedCalendarGrants(t *testing.T) {
	const calendar = "https://www.googleapis.com/auth/calendar"
	for _, tc := range []struct {
		name   string
		scopes []string
		exact  bool
	}{
		{name: "read only", scopes: []string{"openid", calendar + ".readonly"}, exact: true},
		{name: "read only with event writes", scopes: []string{calendar + ".readonly", calendar + ".events"}, exact: true},
		{name: "read only with Gmail modify", scopes: []string{calendar + ".readonly", "https://www.googleapis.com/auth/gmail.modify"}, exact: true},
		{name: "full calendar", scopes: []string{calendar}},
		{name: "full calendar with readonly", scopes: []string{calendar + ".readonly", calendar}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opts := ReauthOptions{
				Email:       "user@example.com",
				Client:      "default",
				Scopes:      []string{calendar},
				StoredToken: &secrets.Token{Services: []string{"calendar"}, Scopes: tc.scopes},
				Confirm:     func(context.Context, string) (bool, error) { return true, nil },
				AuthorizeFunc: func(_ context.Context, authOpts AuthorizeOptions) (string, error) {
					cfg := oauth2.Config{Endpoint: oauth2.Endpoint{AuthURL: "https://example.invalid/auth"}, Scopes: authOpts.Scopes}

					authURL, err := url.Parse(cfg.AuthCodeURL("state", authURLParams(authOpts.ForceConsent, !authOpts.DisableIncludeGrantedScopes)...))
					if err != nil {
						t.Fatal(err)
					}

					if got := authURL.Query().Get("include_granted_scopes"); (got == "") != tc.exact {
						t.Fatalf("include_granted_scopes = %q, want exact grant %t", got, tc.exact)
					}

					if got := authURL.Query().Get("scope"); got != strings.Join(tc.scopes, " ") {
						t.Fatalf("scopes = %q, want stored scopes %v", got, tc.scopes)
					}

					return "synthetic-refresh-token", nil
				},
				FetchIdentityFunc: func(context.Context, string, string, []string, time.Duration) (Identity, error) {
					return Identity{Email: "user@example.com"}, nil
				},
				Stderr: &bytesBuffer{},
			}
			if _, err := Reauth(context.Background(), opts); err != nil {
				t.Fatalf("reauth: %v", err)
			}
		})
	}
}

func TestReauthKeepsNarrowedPhotosGrantNarrow(t *testing.T) {
	const (
		photosRead   = "https://www.googleapis.com/auth/photoslibrary.readonly.appcreateddata"
		photosAppend = "https://www.googleapis.com/auth/photoslibrary.appendonly"
	)

	for _, tc := range []struct {
		name    string
		scopes  []string
		disable bool
	}{
		{name: "photos read-only", scopes: []string{photosRead}, disable: true},
		{name: "photos read-only with calendar", scopes: []string{photosRead, "https://www.googleapis.com/auth/calendar"}, disable: true},
		{name: "photos append", scopes: []string{photosRead, photosAppend}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opts := ReauthOptions{
				Email:       "user@example.com",
				Client:      "default",
				Services:    []string{"photos"},
				Scopes:      []string{photosRead},
				StoredToken: &secrets.Token{Services: []string{"photos"}, Scopes: tc.scopes},
				Confirm:     func(context.Context, string) (bool, error) { return true, nil },
				AuthorizeFunc: func(_ context.Context, authOpts AuthorizeOptions) (string, error) {
					if authOpts.DisableIncludeGrantedScopes != tc.disable {
						t.Fatalf("disable incremental grants = %t, want %t", authOpts.DisableIncludeGrantedScopes, tc.disable)
					}

					return "new-refresh-token", nil
				},
				FetchIdentityFunc: func(context.Context, string, string, []string, time.Duration) (Identity, error) {
					return Identity{Email: "user@example.com"}, nil
				},
				Stderr: &bytesBuffer{},
			}
			if _, err := Reauth(context.Background(), opts); err != nil {
				t.Fatalf("reauth: %v", err)
			}
		})
	}
}

func TestReauthPreservesIncrementalGrantsWhenStoredScopesAreMissing(t *testing.T) {
	opts := ReauthOptions{
		Email:       "user@example.com",
		Client:      "default",
		Services:    []string{"calendar"},
		Scopes:      []string{"https://www.googleapis.com/auth/calendar"},
		StoredToken: &secrets.Token{Services: []string{"gmail", "calendar"}},
		Confirm:     func(context.Context, string) (bool, error) { return true, nil },
		AuthorizeFunc: func(_ context.Context, authOpts AuthorizeOptions) (string, error) {
			if authOpts.DisableIncludeGrantedScopes {
				t.Fatal("incomplete stored scope metadata must preserve existing grants")
			}

			return "new-refresh-token", nil
		},
		FetchIdentityFunc: func(context.Context, string, string, []string, time.Duration) (Identity, error) {
			return Identity{Email: "user@example.com"}, nil
		},
		Stderr: &bytesBuffer{},
	}
	if _, err := Reauth(context.Background(), opts); err != nil {
		t.Fatalf("reauth: %v", err)
	}
}

func TestServicesFromScopes(t *testing.T) {
	// Calendar scope should match calendar service
	services := servicesFromScopes([]string{"https://www.googleapis.com/auth/calendar"})
	if len(services) != 1 || services[0] != ServiceCalendar {
		t.Fatalf("expected [calendar], got %v", services)
	}

	// Gmail scopes should match gmail service
	services = servicesFromScopes([]string{
		"https://www.googleapis.com/auth/gmail.modify",
		"https://www.googleapis.com/auth/gmail.settings.basic",
		"https://www.googleapis.com/auth/gmail.settings.sharing",
	})
	if len(services) != 1 || services[0] != ServiceGmail {
		t.Fatalf("expected [gmail], got %v", services)
	}

	// Unknown scopes should return empty
	services = servicesFromScopes([]string{"https://unknown.example.com/scope"})
	if len(services) != 0 {
		t.Fatalf("expected empty, got %v", services)
	}
}

// bytesBuffer is a minimal io.Writer for capturing stderr output in tests.
type bytesBuffer struct {
	data []byte
}

func (b *bytesBuffer) Write(p []byte) (int, error) {
	b.data = append(b.data, p...)
	return len(p), nil
}

func (b *bytesBuffer) String() string {
	return string(b.data)
}
