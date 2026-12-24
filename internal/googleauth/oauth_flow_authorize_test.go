package googleauth

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"golang.org/x/oauth2"

	"github.com/openclaw/gogcli/internal/config"
)

var (
	errMissingRedirectState          = errors.New("missing redirect/state")
	errUnexpectedCodeChallengeMethod = errors.New("unexpected code_challenge_method")
	errUnexpectedCodeChallenge       = errors.New("unexpected code_challenge")
	errExposedCodeVerifier           = errors.New("auth URL exposed code_verifier")
)

const (
	testLoginHint    = "Team+ops&qa%tag@example.com"
	testRedirectURI  = "http://127.0.0.1:55555/oauth2/callback"
	testCodeVerifier = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-._~"
)

func checkAccountParams(t *testing.T, q url.Values, hint, prompt string) {
	t.Helper()

	for key, want := range map[string]string{"login_hint": hint, "prompt": prompt} {
		if want == "" {
			if q.Has(key) {
				t.Errorf("unexpected %s", key)
			}
		} else if got := q[key]; len(got) != 1 || got[0] != want {
			t.Errorf("%s = %q, want one value %q", key, got, want)
		}
	}
}

func captureAuthorizationURL(t *testing.T) func() url.Values {
	t.Helper()

	f, err := os.CreateTemp(t.TempDir(), "stderr")
	if err != nil {
		t.Fatal(err)
	}

	original := os.Stderr
	os.Stderr = f

	t.Cleanup(func() {
		os.Stderr = original
		_ = f.Close()
	})

	return func() url.Values {
		t.Helper()

		data, err := os.ReadFile(f.Name())
		if err != nil {
			t.Fatal(err)
		}

		for line := range strings.Lines(string(data)) {
			if strings.HasPrefix(line, oauthEndpoint.AuthURL+"?") {
				u, err := url.Parse(strings.TrimSpace(line))
				if err != nil {
					t.Fatal(err)
				}

				return u.Query()
			}
		}

		t.Fatal("missing authorization URL")

		return nil
	}
}

func pkceChallengeForTest() string {
	sum := sha256.Sum256([]byte(testCodeVerifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func useTestOAuthClient(t *testing.T) {
	t.Helper()

	read, endpoint := readClientCredentials, oauthEndpoint
	state, verifier := randomStateFn, generateVerifierFn
	open, redirect := openBrowserFn, manualRedirectURIFn

	t.Cleanup(func() {
		readClientCredentials, oauthEndpoint = read, endpoint
		randomStateFn, generateVerifierFn = state, verifier
		openBrowserFn, manualRedirectURIFn = open, redirect
	})

	readClientCredentials = func(string) (config.ClientCredentials, error) {
		return config.ClientCredentials{ClientID: "id", ClientSecret: "secret"}, nil
	}
	oauthEndpoint = oauth2EndpointForTest("http://127.0.0.1:1")
}

func useStdinPipe(t *testing.T) *os.File {
	t.Helper()

	orig := os.Stdin

	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("pipe: %v", err)
	}
	os.Stdin = r

	t.Cleanup(func() {
		os.Stdin = orig
		_ = r.Close()
	})

	return w
}

func useTokenServer(t *testing.T, want map[string]string) {
	t.Helper()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/token" {
			http.NotFound(w, r)
			return
		}

		if err := r.ParseForm(); err != nil {
			http.Error(w, "bad form", http.StatusBadRequest)
			return
		}

		if r.Form.Get("grant_type") != "authorization_code" {
			http.Error(w, "bad grant_type", http.StatusBadRequest)
			return
		}

		if r.Form.Get("code") == "" {
			http.Error(w, "missing code", http.StatusBadRequest)
			return
		}

		for field, value := range want {
			if r.Form.Get(field) != value {
				t.Errorf("unexpected %s in token request", field)
				http.Error(w, "bad "+field, http.StatusBadRequest)

				return
			}
		}

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token":  "at",
			"refresh_token": "rt",
			"token_type":    "Bearer",
			"expires_in":    3600,
		})
	}))
	t.Cleanup(srv.Close)
	oauthEndpoint = oauth2EndpointForTest(srv.URL)
}

func newTestManualStateStore(t *testing.T) *ManualStateStore {
	t.Helper()

	store, err := NewManualStateStore(config.Layout{ConfigDir: t.TempDir()})
	if err != nil {
		t.Fatalf("new manual state store: %v", err)
	}

	return store
}

func TestAuthorize_MissingScopes(t *testing.T) {
	_, err := Authorize(context.Background(), AuthorizeOptions{})
	if err == nil || !strings.Contains(err.Error(), "missing scopes") {
		t.Fatalf("expected missing scopes error, got: %v", err)
	}
}

func TestAuthorize_Manual_Success(t *testing.T) {
	assertAuthorizeManualSuccess(t, "\n")
}

func TestAuthorize_Manual_Success_NoNewline(t *testing.T) {
	assertAuthorizeManualSuccess(t, "")
}

func authorizeFromStdin(t *testing.T, input string) (string, error) {
	t.Helper()
	useTestOAuthClient(t)
	randomStateFn = func() (string, error) { return "state123", nil }
	manualRedirectURIFn = func(context.Context) (string, error) { return testRedirectURI, nil }

	useTokenServer(t, nil)

	w := useStdinPipe(t)
	if _, err := w.WriteString(input); err != nil {
		t.Fatalf("write callback: %v", err)
	}

	if err := w.Close(); err != nil {
		t.Fatalf("close pipe: %v", err)
	}

	return Authorize(context.Background(), AuthorizeOptions{
		Scopes: []string{"s1"}, Manual: true, Timeout: 2 * time.Second,
		ManualStateStore: newTestManualStateStore(t),
	})
}

func assertAuthorizeManualSuccess(t *testing.T, suffix string) {
	t.Helper()

	rt, err := authorizeFromStdin(t, testRedirectURI+"?code=abc&state=state123"+suffix)
	if err != nil || rt != "rt" {
		t.Fatalf("Authorize: token %q, error %v", rt, err)
	}
}

func TestAuthorize_Manual_AccountSelection(t *testing.T) {
	useTestOAuthClient(t)
	printedURL := captureAuthorizationURL(t)

	if err := useStdinPipe(t).Close(); err != nil {
		t.Fatal(err)
	}

	_, err := Authorize(t.Context(), AuthorizeOptions{
		LoginHint: testLoginHint, ForceConsent: true, Manual: true, Scopes: []string{"s1"},
		ManualStateStore: newTestManualStateStore(t),
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation after printing URL, got %v", err)
	}

	checkAccountParams(t, printedURL(), testLoginHint, "select_account consent")
}

func TestAuthorize_Manual_CancelEOF(t *testing.T) {
	if _, err := authorizeFromStdin(t, ""); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got: %v", err)
	}
}

func TestAuthorize_Manual_StateMismatch(t *testing.T) {
	_, err := authorizeFromStdin(t, testRedirectURI+"?code=abc&state=DIFFERENT\n")
	if err == nil || !strings.Contains(err.Error(), "state mismatch") {
		t.Fatalf("expected state mismatch, got: %v", err)
	}
}

func TestAuthorize_Manual_AuthCode(t *testing.T) {
	useTestOAuthClient(t)
	stateStore := newTestManualStateStore(t)

	if err := stateStore.save("", []string{"s1"}, false, "state123", testRedirectURI, testCodeVerifier); err != nil {
		t.Fatalf("save manual state: %v", err)
	}

	stateCalled := false
	randomStateFn = func() (string, error) {
		stateCalled = true
		return "state123", nil
	}

	useTokenServer(t, nil)

	rt, err := Authorize(context.Background(), AuthorizeOptions{
		Scopes:           []string{"s1"},
		Manual:           true,
		AuthCode:         "abc",
		Timeout:          2 * time.Second,
		ManualStateStore: stateStore,
	})
	if err != nil {
		t.Fatalf("Authorize: %v", err)
	}

	if rt != "rt" {
		t.Fatalf("unexpected refresh token: %q", rt)
	}

	if stateCalled {
		t.Fatalf("unexpected state generation in auth-code flow")
	}
}

func TestAuthorize_Manual_AuthCode_WithRedirectURI(t *testing.T) {
	useTestOAuthClient(t)
	stateStore := newTestManualStateStore(t)

	wantRedirectURI := "https://host.example/oauth2/callback"
	if err := stateStore.save("", []string{"s1"}, false, "state123", wantRedirectURI, testCodeVerifier); err != nil {
		t.Fatalf("save manual state: %v", err)
	}

	useTokenServer(t, map[string]string{"redirect_uri": wantRedirectURI})

	rt, err := Authorize(context.Background(), AuthorizeOptions{
		Scopes:           []string{"s1"},
		Manual:           true,
		AuthCode:         "abc",
		RedirectURI:      wantRedirectURI,
		Timeout:          2 * time.Second,
		ManualStateStore: stateStore,
	})
	if err != nil {
		t.Fatalf("Authorize: %v", err)
	}

	if rt != "rt" {
		t.Fatalf("unexpected refresh token: %q", rt)
	}
}

func TestAuthorize_Manual_AuthURL_PrefersAuthURLRedirectOverOverride(t *testing.T) {
	useTestOAuthClient(t)
	stateStore := newTestManualStateStore(t)

	redirectFromAuthURL := "https://from-auth-url.example/oauth2/callback"
	if err := stateStore.save("", []string{"s1"}, false, "state123", redirectFromAuthURL, testCodeVerifier); err != nil {
		t.Fatalf("save manual state: %v", err)
	}

	useTokenServer(t, map[string]string{"redirect_uri": redirectFromAuthURL})

	rt, err := Authorize(context.Background(), AuthorizeOptions{
		Scopes:           []string{"s1"},
		Manual:           true,
		AuthURL:          redirectFromAuthURL + "?code=abc",
		RedirectURI:      "https://override.example/oauth2/callback",
		Timeout:          2 * time.Second,
		ManualStateStore: stateStore,
	})
	if err != nil {
		t.Fatalf("Authorize: %v", err)
	}

	if rt != "rt" {
		t.Fatalf("unexpected refresh token: %q", rt)
	}
}

func TestAuthorize_Manual_AuthURL_RequireState(t *testing.T) {
	useTestOAuthClient(t)

	for _, tc := range []struct {
		name             string
		callback, stored string
		want             error
	}{
		{"missing state", "", "", errMissingState},
		{"empty cache", "&state=state123", "", errManualStateMissing},
		{"different state", "&state=DIFFERENT", "state123", errManualStateMissing},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := newTestManualStateStore(t)
			if tc.stored != "" {
				if err := store.save("default", []string{"s1"}, false, tc.stored, testRedirectURI, testCodeVerifier); err != nil {
					t.Fatalf("save manual state: %v", err)
				}
			}

			_, err := Authorize(context.Background(), AuthorizeOptions{
				Scopes:           []string{"s1"},
				Manual:           true,
				AuthURL:          testRedirectURI + "?code=abc" + tc.callback,
				RequireState:     true,
				Client:           "default",
				Timeout:          2 * time.Second,
				ManualStateStore: store,
			})
			if !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
		})
	}
}

func TestAuthorize_ServerFlow_Success(t *testing.T) {
	useTestOAuthClient(t)

	generateVerifierFn = func() string { return testCodeVerifier }

	useTokenServer(t, map[string]string{"code_verifier": testCodeVerifier})

	printedURL := captureAuthorizationURL(t)
	openBrowserFn = func(authURL string) error {
		u, err := url.Parse(authURL)
		if err != nil {
			return fmt.Errorf("parse auth url: %w", err)
		}
		q := u.Query()
		checkAccountParams(t, q, testLoginHint, "select_account")

		if got := q.Get("code_challenge_method"); got != "S256" {
			return fmt.Errorf("%w: got %q", errUnexpectedCodeChallengeMethod, got)
		}

		if got, want := q.Get("code_challenge"), pkceChallengeForTest(); got != want {
			return fmt.Errorf("%w: got %q want %q", errUnexpectedCodeChallenge, got, want)
		}

		if got := q.Get("code_verifier"); got != "" {
			return fmt.Errorf("%w: got %q", errExposedCodeVerifier, got)
		}

		return sendOAuthCallback(q, "code=abc&state=%s")
	}

	rt, err := Authorize(context.Background(), AuthorizeOptions{
		LoginHint: testLoginHint,
		Scopes:    []string{"s1"},
		Timeout:   2 * time.Second,
	})
	if err != nil {
		t.Fatalf("Authorize: %v", err)
	}

	checkAccountParams(t, printedURL(), "", "select_account")

	if rt != "rt" {
		t.Fatalf("unexpected refresh token: %q", rt)
	}
}

func TestAuthorize_Manual_AuthURL_UsesStoredPKCEVerifier(t *testing.T) {
	useTestOAuthClient(t)
	stateStore := newTestManualStateStore(t)
	randomStateFn = func() (string, error) { return "state123", nil }
	generateVerifierFn = func() string { return testCodeVerifier }

	useTokenServer(t, map[string]string{"code_verifier": testCodeVerifier})

	res, err := ManualAuthURL(context.Background(), AuthorizeOptions{
		Scopes:           []string{"s1"},
		Manual:           true,
		Timeout:          2 * time.Second,
		ManualStateStore: stateStore,
	})
	if err != nil {
		t.Fatalf("ManualAuthURL: %v", err)
	}

	parsed, err := url.Parse(res.URL)
	if err != nil {
		t.Fatalf("parse auth URL: %v", err)
	}

	if got := parsed.Query().Get("code_challenge_method"); got != "S256" {
		t.Fatalf("expected S256 challenge method, got %q", got)
	}

	if got, want := parsed.Query().Get("code_challenge"), pkceChallengeForTest(); got != want {
		t.Fatalf("unexpected code challenge: got %q want %q", got, want)
	}

	redirectURI := parsed.Query().Get("redirect_uri")
	state := parsed.Query().Get("state")

	rt, err := Authorize(context.Background(), AuthorizeOptions{
		Scopes:           []string{"s1"},
		Manual:           true,
		AuthURL:          redirectURI + "?code=abc&state=" + url.QueryEscape(state),
		Timeout:          2 * time.Second,
		ManualStateStore: stateStore,
	})
	if err != nil {
		t.Fatalf("Authorize: %v", err)
	}

	if rt != "rt" {
		t.Fatalf("unexpected refresh token: %q", rt)
	}
}

func TestAuthorize_ServerFlow_CallbackErrors(t *testing.T) {
	tests := []struct {
		name     string
		query    string
		wantText string
	}{
		{name: "missing_code", query: "state=%s", wantText: "missing code"},
		{name: "state_mismatch", query: "code=abc&state=WRONG", wantText: "state mismatch"},
		{name: "oauth_error", query: "error=access_denied&state=%s", wantText: "authorization error"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			useTestOAuthClient(t)

			useTokenServer(t, nil)

			openBrowserFn = func(authURL string) error {
				u, err := url.Parse(authURL)
				if err != nil {
					return fmt.Errorf("parse auth url: %w", err)
				}

				return sendOAuthCallback(u.Query(), tt.query)
			}

			_, err := Authorize(context.Background(), AuthorizeOptions{
				Scopes:  []string{"s1"},
				Timeout: 2 * time.Second,
			})
			if err == nil || !strings.Contains(err.Error(), tt.wantText) {
				t.Fatalf("expected %q error, got: %v", tt.wantText, err)
			}
		})
	}
}

func oauth2EndpointForTest(base string) oauth2.Endpoint {
	return oauth2.Endpoint{
		AuthURL:  base + "/auth",
		TokenURL: base + "/token",
	}
}

func sendOAuthCallback(auth url.Values, query string) error {
	redirect, state := auth.Get("redirect_uri"), auth.Get("state")
	if redirect == "" || state == "" {
		return errMissingRedirectState
	}

	callback := redirect + "?" + strings.ReplaceAll(query, "%s", url.QueryEscape(state))

	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, callback, nil)
	if err != nil {
		return fmt.Errorf("build callback request: %w", err)
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return fmt.Errorf("send callback request: %w", err)
	}

	if err := resp.Body.Close(); err != nil {
		return fmt.Errorf("close callback response: %w", err)
	}

	return nil
}
