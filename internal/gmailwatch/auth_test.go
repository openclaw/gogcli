package gmailwatch

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestAuthorizerOIDCAndSharedTokenFallback(t *testing.T) {
	t.Parallel()

	verified := false
	authorizer := &Authorizer{
		Config: AuthConfig{
			VerifyOIDC:   true,
			OIDCEmail:    "service@example.com",
			OIDCAudience: "push",
			SharedToken:  "shared",
		},
		Verify: func(_ context.Context, token, audience, email string) (bool, error) {
			verified = true

			if token != "oidc" || audience != "push" || email != "service@example.com" {
				t.Fatalf("verify args = %q %q %q", token, audience, email)
			}

			return true, nil
		},
	}

	request := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "https://example.com/hook", nil)
	request.Header.Set("Authorization", "Bearer oidc")

	if !authorizer.Authorize(request) || !verified {
		t.Fatal("OIDC request was not authorized")
	}

	authorizer.Verify = func(context.Context, string, string, string) (bool, error) {
		return false, errors.New("invalid token") //nolint:err113 // Test-only verifier failure.
	}

	request = httptest.NewRequestWithContext(context.Background(), http.MethodPost, "https://example.com/hook?token=shared", nil)
	if !authorizer.Authorize(request) {
		t.Fatal("shared-token fallback was not authorized")
	}
}

func TestAuthorizerRequiresSubscriptionSettings(t *testing.T) {
	t.Parallel()

	request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "https://example.com/hook", nil)
	request.Header.Set("Authorization", "Bearer sample")

	for _, config := range []AuthConfig{
		{VerifyOIDC: true, OIDCEmail: "push@example.com"},
		{VerifyOIDC: true, OIDCAudience: "push"},
		{VerifyOIDC: true, OIDCAudience: "push", OIDCEmail: " "},
		{VerifyOIDC: true, OIDCAudience: " ", OIDCEmail: "push@example.com"},
	} {
		auth := Authorizer{
			Config: config,
			Verify: func(context.Context, string, string, string) (bool, error) {
				t.Fatal("unexpected verification with incomplete settings")

				return false, nil
			},
		}

		if auth.Authorize(request) {
			t.Fatal("expected both subscription settings")
		}
	}
}

func TestBearerAndSharedTokens(t *testing.T) {
	t.Parallel()

	request := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "https://example.com/hook?token=query", nil)
	request.Header.Set("Authorization", "Bearer oidc")

	if BearerToken(request) != "oidc" {
		t.Fatalf("bearer = %q", BearerToken(request))
	}

	if !SharedTokenMatches(request, "query") {
		t.Fatal("query token did not match")
	}

	request.Header.Set("x-gog-token", "header")

	if !SharedTokenMatches(request, "header") || SharedTokenMatches(request, "query") {
		t.Fatal("header token precedence mismatch")
	}
}
