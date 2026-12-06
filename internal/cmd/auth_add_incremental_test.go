package cmd

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/openclaw/gogcli/internal/googleauth"
	"github.com/openclaw/gogcli/internal/secrets"
)

func TestAuthAddCmd_NoIncludeGrantedScopes(t *testing.T) {
	for _, mode := range []struct {
		name string
		args []string
	}{
		{name: "browser"},
		{name: "manual", args: []string{"--manual"}},
		{name: "remote exchange", args: []string{"--remote", "--step", "2", "--auth-url", "http://localhost/?code=synthetic&state=synthetic"}},
	} {
		t.Run(mode.name, func(t *testing.T) {
			var got googleauth.AuthorizeOptions
			runtime := runtimeWithAuthTestOperations(
				func() (secrets.Store, error) { return newMemSecretsStore(), nil },
				func(_ context.Context, opts googleauth.AuthorizeOptions) (string, error) {
					got = opts
					return "synthetic", nil
				},
				func(context.Context) error { return nil },
				func(context.Context, string, string, []string, time.Duration) (googleauth.Identity, error) {
					return googleauth.Identity{Email: "user@example.com"}, nil
				},
			)
			args := append([]string{"auth", "add", "user@example.com", "--services", "gmail", "--no-include-granted-scopes"}, mode.args...)
			result := executeWithTestRuntime(t, args, runtime)
			if result.err != nil {
				t.Fatal(result.err)
			}
			if !got.DisableIncludeGrantedScopes {
				t.Fatal("incremental grants remain enabled")
			}
			if !strings.Contains(strings.Join(got.Scopes, " "), "gmail.modify") {
				t.Fatal("opt-out must preserve requested service scopes")
			}
		})
	}
}

func TestAuthAddCmd_NoIncludeGrantedScopesRemoteGuidance(t *testing.T) {
	var got googleauth.AuthorizeOptions
	result := executeWithManualAuthURL(t, []string{
		"auth", "add", "user@example.com", "--services", "gmail",
		"--remote", "--step", "1", "--no-include-granted-scopes",
	}, func(_ context.Context, opts googleauth.AuthorizeOptions) (googleauth.ManualAuthURLResult, error) {
		got = opts
		return googleauth.ManualAuthURLResult{URL: "https://example.com/auth"}, nil
	})
	if result.err != nil {
		t.Fatal(result.err)
	}
	if !got.DisableIncludeGrantedScopes || !strings.Contains(result.stderr, "--no-include-granted-scopes") {
		t.Fatalf("opt-out missing from URL options or exchange guidance: %+v, %s", got, result.stderr)
	}
}
