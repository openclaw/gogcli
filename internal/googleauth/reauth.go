package googleauth

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/openclaw/gogcli/internal/secrets"
)

var (
	errReauthEmailRequired        = errors.New("reauth: email is required")
	errReauthClientRequired       = errors.New("reauth: client is required")
	errReauthScopesRequired       = errors.New("reauth: scopes are required")
	errReauthConfirmationRequired = errors.New("reauth: confirmation callback is required")
	errReauthCancelled            = errors.New("reauth: cancelled")
	errReauthIdentityEmailMissing = errors.New("reauth: authorized identity did not include an email")
	errReauthAuthorizedAsMismatch = errors.New("reauth: authorized account does not match expected account")
)

// ReauthOptions configures an automatic re-authorization flow triggered
// when the stored refresh token is expired or revoked.
type ReauthOptions struct {
	Email    string
	Client   string
	Services []string
	Scopes   []string
	// StoredToken, if non-nil, provides the full scope/service set from the
	// original authorization. When present, its Scopes and Services are used
	// for the re-authorization instead of the triggering request's narrower
	// scopes, preventing silent grant narrowing.
	StoredToken *secrets.Token
	// EnsureKeychainAccess ensures the keychain is accessible for writes.
	// May be nil if keychain access is not needed (e.g. file backend).
	EnsureKeychainAccess func(context.Context) error
	// AuthorizeFunc performs the OAuth authorization flow. If nil,
	// googleauth.Authorize is used.
	AuthorizeFunc func(context.Context, AuthorizeOptions) (string, error)
	// FetchIdentityFunc fetches the authorized identity. If nil,
	// googleauth.IdentityForRefreshToken is used.
	FetchIdentityFunc func(context.Context, string, string, []string, time.Duration) (Identity, error)
	// Confirm obtains explicit user consent before opening a browser. Auto-
	// reauthorization fails closed when no confirmation callback is provided.
	Confirm func(context.Context, string) (bool, error)
	// Timeout for the browser flow. If zero, defaults to 2 minutes.
	Timeout time.Duration
	// Stderr is where progress messages are written. If nil, os.Stderr is used.
	Stderr interface {
		Write([]byte) (int, error)
	}
}

// Reauth performs an automatic re-authorization when the stored refresh
// token is expired or revoked (invalid_grant). It launches a browser-based
// OAuth flow using the same client, services, and scopes as the original
// authorization and returns replacement token metadata to the caller. The
// token-source owner is responsible for persistence and the in-memory swap.
//
// It returns replacement token metadata so the caller can persist it and
// update any in-memory token source that still holds the revoked token.
//
// This is the auto-reauth counterpart to `gog auth add`, designed to be
// called from the retry transport when an invalid_grant error is detected
// during an API call.
func Reauth(ctx context.Context, opts ReauthOptions) (secrets.Token, error) {
	if opts.Email == "" {
		return secrets.Token{}, errReauthEmailRequired
	}

	if opts.Client == "" {
		return secrets.Token{}, errReauthClientRequired
	}

	if len(opts.Scopes) == 0 {
		return secrets.Token{}, errReauthScopesRequired
	}

	stderr := opts.Stderr
	if stderr == nil {
		stderr = os.Stderr
	}

	timeout := opts.Timeout
	if timeout == 0 {
		timeout = 2 * time.Minute
	}

	authorizeFn := opts.AuthorizeFunc
	if authorizeFn == nil {
		authorizeFn = Authorize
	}

	fetchIdentityFn := opts.FetchIdentityFunc
	if fetchIdentityFn == nil {
		fetchIdentityFn = IdentityForRefreshToken
	}

	if opts.Confirm == nil {
		return secrets.Token{}, errReauthConfirmationRequired
	}

	confirmed, err := opts.Confirm(ctx, opts.Email)
	if err != nil {
		return secrets.Token{}, fmt.Errorf("reauth: confirmation: %w", err)
	}

	if !confirmed {
		return secrets.Token{}, errReauthCancelled
	}

	if opts.EnsureKeychainAccess != nil {
		if keychainErr := opts.EnsureKeychainAccess(ctx); keychainErr != nil {
			return secrets.Token{}, fmt.Errorf("reauth: keychain access: %w", keychainErr)
		}
	}

	// Determine the scopes and services to request. Prefer the stored
	// token's full scope set to prevent silent grant narrowing (e.g. a
	// calendar command narrowing a gmail+calendar+drive grant).
	reauthScopes := opts.Scopes

	reauthServices := opts.Services
	if opts.StoredToken != nil {
		if len(opts.StoredToken.Scopes) > 0 {
			reauthScopes = opts.StoredToken.Scopes
		}

		if len(opts.StoredToken.Services) > 0 {
			reauthServices = opts.StoredToken.Services
		}
	}

	// Google can require passkey enrollment before granting the Ads scope, which
	// blocks the whole consent screen. Replay it only when this request needs Ads.
	droppedAds := false
	if opts.StoredToken != nil && !requestsAds(opts.Scopes, opts.Services) {
		reauthScopes, droppedAds = withoutAdsScopes(reauthScopes)
		reauthServices = slices.DeleteFunc(slices.Clone(reauthServices), isAdsService)

		if len(reauthScopes) == 0 {
			reauthScopes = opts.Scopes
		}
	}

	// Convert service strings to Service types.
	services := make([]Service, 0, len(reauthServices))
	for _, s := range reauthServices {
		svc, parseErr := ParseService(s)
		if parseErr != nil {
			// If we can't parse the service label, use the scopes directly.
			slog.Debug("reauth: could not parse service label, using scopes only", "service", s, "err", parseErr)

			continue
		}

		services = append(services, svc)
	}

	// If we couldn't parse any services, derive them from the scopes.
	if len(services) == 0 {
		services = servicesFromScopes(reauthScopes)
	}

	fmt.Fprintln(stderr, "Re-authorizing…")

	if droppedAds {
		fmt.Fprintf(stderr, "Skipping the Google Ads scope because Google may require a passkey for it; run `gog auth add %s --services user,ads --force-consent` if you need Ads access.\n", opts.Email)
	}

	narrowed := droppedAds || (opts.StoredToken != nil && hasLimitedGrant(opts.StoredToken.Scopes))

	authorizeOpts := AuthorizeOptions{
		LoginHint:                   opts.Email,
		Services:                    services,
		Scopes:                      reauthScopes,
		ForceConsent:                true, // Ensure Google returns a new refresh token
		DisableIncludeGrantedScopes: narrowed,
		Timeout:                     timeout,
		Client:                      opts.Client,
	}

	refreshToken, err := authorizeFn(ctx, authorizeOpts)
	if err != nil {
		return secrets.Token{}, fmt.Errorf("reauth: authorization failed: %w", err)
	}

	// Fetch the authorized identity to verify the email matches.
	identity, err := fetchIdentityFn(ctx, opts.Client, refreshToken, reauthScopes, 15*time.Second)
	if err != nil {
		return secrets.Token{}, fmt.Errorf("reauth: fetch authorized identity: %w", err)
	}

	authorizedEmail := strings.TrimSpace(identity.Email)
	if authorizedEmail == "" {
		return secrets.Token{}, errReauthIdentityEmailMissing
	}

	// Verify the authorized account matches the expected email.
	if !strings.EqualFold(strings.TrimSpace(authorizedEmail), strings.TrimSpace(opts.Email)) {
		return secrets.Token{}, fmt.Errorf("%w: authorized as %s, expected %s", errReauthAuthorizedAsMismatch, authorizedEmail, opts.Email)
	}

	serviceNames := make([]string, 0, len(services))
	for _, svc := range services {
		serviceNames = append(serviceNames, string(svc))
	}

	sort.Strings(serviceNames)

	updated := secrets.Token{
		Client:       opts.Client,
		Subject:      identity.Subject,
		Email:        authorizedEmail,
		Services:     serviceNames,
		Scopes:       reauthScopes,
		CreatedAt:    time.Now().UTC(),
		RefreshToken: refreshToken,
	}

	fmt.Fprintln(stderr, "Re-authorization successful. Retrying request…")

	return updated, nil
}

// hasLimitedPhotosGrant reports a Photos grant narrowed to read-only (app-created
// read scope without appendonly). Reauthorizing it must not ask Google to include
// previously granted scopes, or an earlier append grant would come back.
func hasLimitedPhotosGrant(scopes []string) bool {
	readonly := false

	for _, scope := range scopes {
		switch scope {
		case photosScopeAppendOnly:
			return false
		case photosScopeReadonlyAppCreated:
			readonly = true
		}
	}

	return readonly
}

func hasLimitedGrant(scopes []string) bool {
	if hasLimitedGmailGrant(scopes) || hasLimitedPhotosGrant(scopes) {
		return true
	}

	for _, service := range serviceOrder {
		if service == ServiceGmail || containsScopes(scopes, serviceInfoByService[service].scopes) {
			continue
		}

		for _, mode := range []ScopeOptions{{Readonly: true}, {DriveScope: DriveScopeFile}, {DriveScope: DriveScopeReadonly}} {
			selected, err := scopesForServiceWithOptions(service, mode)
			if err == nil && containsScopes(scopes, selected) {
				return true
			}
		}
	}

	return false
}

func containsScopes(granted, required []string) bool {
	for _, scope := range required {
		if !slices.Contains(granted, scope) {
			return false
		}
	}

	return len(required) != 0
}

func hasLimitedGmailGrant(scopes []string) bool {
	const gmailPrefix = "https://www.googleapis.com/auth/gmail."
	limited := false

	for _, scope := range scopes {
		switch scope {
		case gmailPrefix + "send", gmailPrefix + "readonly", gmailModifyScope:
			limited = true
		case "https://mail.google.com/":
			return false
		default:
			if strings.HasPrefix(scope, gmailPrefix+"settings.") {
				return false
			}
		}
	}

	return limited
}

func isAdsService(service string) bool {
	return strings.EqualFold(strings.TrimSpace(service), string(ServiceAds))
}

func requestsAds(scopes []string, services []string) bool {
	if slices.ContainsFunc(services, isAdsService) {
		return true
	}

	for _, scope := range serviceInfoByService[ServiceAds].scopes {
		if slices.Contains(scopes, scope) {
			return true
		}
	}

	return false
}

func withoutAdsScopes(scopes []string) ([]string, bool) {
	adsScopes := serviceInfoByService[ServiceAds].scopes
	kept := slices.DeleteFunc(slices.Clone(scopes), func(scope string) bool {
		return slices.Contains(adsScopes, scope)
	})

	return kept, len(kept) != len(scopes)
}

// servicesFromScopes attempts to derive the service list from a set of
// OAuth scopes. This is a best-effort fallback when the service label
// is not available or cannot be parsed.
func servicesFromScopes(scopes []string) []Service {
	scopeSet := make(map[string]struct{}, len(scopes))
	for _, s := range scopes {
		scopeSet[s] = struct{}{}
	}

	var matched []Service

	for _, svc := range serviceOrder {
		info, ok := serviceInfoByService[svc]
		if !ok || !info.user {
			continue
		}

		// Check if all scopes for this service are present in the scope set.
		allPresent := true

		for _, svcScope := range info.scopes {
			if _, ok := scopeSet[svcScope]; !ok {
				allPresent = false
				break
			}
		}

		if allPresent {
			matched = append(matched, svc)
		}
	}

	if len(matched) == 0 {
		// Fallback: return empty, Authorize will use the scopes directly.
		return nil
	}

	return matched
}
