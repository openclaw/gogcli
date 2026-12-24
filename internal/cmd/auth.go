package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/openclaw/gogcli/internal/app"
	"github.com/openclaw/gogcli/internal/authclient"
	"github.com/openclaw/gogcli/internal/config"
	"github.com/openclaw/gogcli/internal/googleapi"
	"github.com/openclaw/gogcli/internal/googleauth"
	"github.com/openclaw/gogcli/internal/input"
	"github.com/openclaw/gogcli/internal/secrets"
)

func confirmReauthorization(ctx context.Context, email string) (bool, error) {
	prompt := fmt.Sprintf("Refresh token for %s expired or was revoked. Re-authorize now? [y/N]: ", strings.TrimSpace(email))
	line, err := input.PromptLineFrom(ctx, prompt, stdinReader(ctx))
	if err != nil {
		if errors.Is(err, io.EOF) || errors.Is(err, os.ErrClosed) {
			return false, nil
		}
		return false, fmt.Errorf("read confirmation: %w", err)
	}

	answer := strings.ToLower(strings.TrimSpace(line))
	return answer == "y" || answer == "yes", nil
}

func openAuthSecretsStore(ctx context.Context) (secrets.Store, error) {
	if runtime, ok := app.FromContext(ctx); ok && runtime.Auth.OpenSecretsStore != nil {
		return runtime.Auth.OpenSecretsStore()
	}
	return nil, errRuntimeRequired
}

func authorizeGoogleAccount(ctx context.Context, opts googleauth.AuthorizeOptions) (string, error) {
	if err := bindManualAuthStateStore(ctx, &opts); err != nil {
		return "", err
	}
	if runtime, ok := app.FromContext(ctx); ok && runtime.Auth.AuthorizeGoogle != nil {
		return runtime.Auth.AuthorizeGoogle(ctx, opts)
	}
	return "", fmt.Errorf("%w: Google authorization", errRuntimeServiceRequired)
}

func bindManualAuthStateStore(ctx context.Context, opts *googleauth.AuthorizeOptions) error {
	if !opts.Manual || opts.ManualStateStore != nil {
		return nil
	}
	layout, err := commandLayout(ctx, config.PathKindConfig)
	if err != nil {
		return err
	}
	store, err := googleauth.NewManualStateStore(layout)
	if err != nil {
		return err
	}
	opts.ManualStateStore = store
	return nil
}

func fetchAuthIdentity(
	ctx context.Context,
	client string,
	refreshToken string,
	scopes []string,
	timeout time.Duration,
) (googleauth.Identity, error) {
	if runtime, ok := app.FromContext(ctx); ok && runtime.Auth.FetchAuthorizedIdentity != nil {
		return runtime.Auth.FetchAuthorizedIdentity(ctx, client, refreshToken, scopes, timeout)
	}
	return googleauth.Identity{}, fmt.Errorf("%w: authorized identity", errRuntimeServiceRequired)
}

func ensureKeychainAccessIfNeeded(ctx context.Context) error {
	backendInfo, err := resolveKeyringBackendInfo(ctx)
	if err != nil {
		return fmt.Errorf("resolve keyring backend: %w", err)
	}
	if backendInfo.Value == strFile {
		return nil
	}
	if runtime, ok := app.FromContext(ctx); ok && runtime.Auth.EnsureKeychainAccess != nil {
		return runtime.Auth.EnsureKeychainAccess(ctx)
	}
	return fmt.Errorf("%w: keychain access", errRuntimeServiceRequired)
}

func resolveKeyringBackendInfo(ctx context.Context) (secrets.KeyringBackendInfo, error) {
	if runtime, ok := app.FromContext(ctx); ok {
		return runtimeKeyringBackendInfo(runtime)
	}
	return secrets.KeyringBackendInfo{}, errRuntimeRequired
}

func normalizeEmail(value string) string {
	return strings.ToLower(strings.TrimSpace(value))
}

const (
	authTypeOAuth               = "oauth"
	authTypeServiceAccount      = "service_account"
	authTypeOAuthServiceAccount = "oauth+service_account"
)

type AuthCmd struct {
	CheckOperation AuthCheckOperationCmd `cmd:"" name:"check-operation" help:"Compare a Docs, Sheets or Drive operation with local command rules and recorded OAuth scopes (offline)"`
	Setup          AuthSetupCmd          `cmd:"" name:"setup" help:"Guide Google Cloud, OAuth client, and account setup"`
	Credentials    AuthCredentialsCmd    `cmd:"" name:"credentials" help:"Manage OAuth client credentials"`
	Add            AuthAddCmd            `cmd:"" name:"add" help:"Authorize a Google Account or Google Workspace account and store a refresh token"`
	Import         AuthImportCmd         `cmd:"" name:"import" help:"Import a required refresh token and optional current access token non-interactively"`
	Services       AuthServicesCmd       `cmd:"" name:"services" help:"List supported auth services and scopes"`
	List           AuthListCmd           `cmd:"" name:"list" help:"List stored accounts"`
	Doctor         AuthDoctorCmd         `cmd:"" name:"doctor" help:"Diagnose auth, keyring, and refresh-token issues"`
	Aliases        AuthAliasCmd          `cmd:"" name:"alias" help:"Manage account aliases"`
	Status         AuthStatusCmd         `cmd:"" name:"status" help:"Show auth configuration and keyring backend"`
	Keyring        AuthKeyringCmd        `cmd:"" name:"keyring" help:"Configure keyring backend"`
	Rekey          AuthRekeyCmd          `cmd:"" name:"rekey" help:"Write a verified copy of the file keyring to <outdir> using GOG_KEYRING_NEW_PASSWORD; leave the live keyring untouched"`
	Remove         AuthRemoveCmd         `cmd:"" name:"remove" help:"Remove a stored refresh token"`
	Tokens         AuthTokensCmd         `cmd:"" name:"tokens" help:"Manage stored refresh tokens"`
	Manage         AuthManageCmd         `cmd:"" name:"manage" help:"Open interactive accounts manager in browser" aliases:"login"`
	ServiceAcct    AuthServiceAccountCmd `cmd:"" name:"service-account" help:"Configure service account (Workspace only; domain-wide delegation)"`
	Keep           AuthKeepCmd           `cmd:"" name:"keep" help:"Configure service account for Google Keep (Workspace only)"`
}

func parseAuthServices(servicesCSV string) ([]googleauth.Service, error) {
	trimmed := strings.ToLower(strings.TrimSpace(servicesCSV))
	if trimmed == "" || trimmed == "user" || trimmed == "all-user" || trimmed == literalAll {
		return googleauth.UserServices(), nil
	}

	parts := strings.Split(servicesCSV, ",")
	seen := make(map[googleauth.Service]struct{})
	out := make([]googleauth.Service, 0, len(parts))
	for _, p := range parts {
		// A preset inside a list expands to the default set, so opt-ins compose: "user,ads".
		switch strings.ToLower(strings.TrimSpace(p)) {
		case "user", "all-user", literalAll:
			for _, svc := range googleauth.UserServices() {
				if _, ok := seen[svc]; !ok {
					seen[svc] = struct{}{}
					out = append(out, svc)
				}
			}
			continue
		}
		svc, err := googleauth.ParseService(p)
		if err != nil {
			return nil, usage(err.Error())
		}
		switch svc {
		case googleauth.ServiceAdmin, googleauth.ServiceGroups, googleauth.ServiceKeep:
			return nil, usage(fmt.Sprintf("%s auth is Workspace/service-account-only. Use: gog auth service-account set <email> --key <service-account.json>", svc))
		}
		if _, ok := seen[svc]; ok {
			continue
		}
		seen[svc] = struct{}{}
		out = append(out, svc)
	}

	return out, nil
}

func splitCommaList(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	out := make([]string, 0)
	fields := strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == '\n' || r == '\t' || r == ' '
	})
	for _, f := range fields {
		f = strings.TrimSpace(f)
		if f == "" {
			continue
		}
		out = append(out, f)
	}
	return out
}

func commandReauthorizer(runtime *app.Runtime, dependencies googleapi.AuthDependencies) googleapi.ReauthFunc {
	return func(ctx context.Context, email string, client string, services []string, scopes []string, storedToken *secrets.Token) (secrets.Token, error) {
		ctx = app.WithRuntime(ctx, runtime)
		ctx = authclient.WithCredentialsReader(ctx, dependencies.ReadCredentials)
		ctx = authclient.WithSecretsStoreOpener(ctx, dependencies.OpenTokens)
		ctx = authclient.WithEmailReferenceUpdater(ctx, authclient.EmailReferenceUpdater(dependencies.UpdateEmailReferences))
		ctx = authclient.WithClientResolver(ctx, dependencies.ResolveClient)
		opts := googleauth.ReauthOptions{
			Email:                email,
			Client:               client,
			Services:             services,
			Scopes:               scopes,
			StoredToken:          storedToken,
			EnsureKeychainAccess: ensureKeychainAccessIfNeeded,
			AuthorizeFunc:        authorizeGoogleAccount,
			FetchIdentityFunc:    fetchAuthIdentity,
			Confirm:              confirmReauthorization,
			Stderr:               runtime.IO.Err,
		}
		return googleauth.Reauth(ctx, opts)
	}
}
