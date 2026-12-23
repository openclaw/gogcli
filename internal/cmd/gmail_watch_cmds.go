package cmd

import (
	"context"
	"errors"
	"net"
	"net/http"
	neturl "net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/alecthomas/kong"
	"google.golang.org/api/gmail/v1"
	"google.golang.org/api/idtoken"

	"github.com/openclaw/gogcli/internal/authclient"
	"github.com/openclaw/gogcli/internal/gmailwatch"
	"github.com/openclaw/gogcli/internal/googleapi"
	"github.com/openclaw/gogcli/internal/outfmt"
	"github.com/openclaw/gogcli/internal/ui"
)

var (
	newOIDCValidator    = idtoken.NewValidator
	listenAndServe      = func(srv *http.Server) error { return srv.ListenAndServe() }
	errNoHookConfigured = errors.New("no hook configured")
)

type GmailWatchCmd struct {
	Start  GmailWatchStartCmd  `cmd:"" name:"start" aliases:"begin" help:"Start Gmail watch for Pub/Sub"`
	Status GmailWatchStatusCmd `cmd:"" name:"status" aliases:"ls" help:"Show stored watch state"`
	Renew  GmailWatchRenewCmd  `cmd:"" name:"renew" aliases:"update" help:"Renew Gmail watch using stored config"`
	Stop   GmailWatchStopCmd   `cmd:"" name:"stop" aliases:"rm,delete" help:"Stop Gmail watch and clear stored state"`
	Serve  GmailWatchServeCmd  `cmd:"" name:"serve" help:"Run Pub/Sub push handler"`
	Pull   GmailWatchPullCmd   `cmd:"" name:"pull" help:"Run Pub/Sub pull consumer"`
}

type GmailWatchStartCmd struct {
	Topic       string   `name:"topic" help:"Pub/Sub topic (projects/.../topics/...)"`
	Labels      []string `name:"label" help:"Label IDs or names (repeatable, comma-separated)"`
	TTL         string   `name:"ttl" help:"Renew after duration (seconds or Go duration)"`
	HookURL     string   `name:"hook-url" help:"Webhook URL to forward messages"`
	HookToken   string   `name:"hook-token" help:"Webhook bearer token"`
	IncludeBody bool     `name:"include-body" help:"Include text/plain body in hook payload"`
	MaxBytes    int      `name:"max-bytes" help:"Max bytes of body to include" default:"20000"`
}

func (c *GmailWatchStartCmd) Run(ctx context.Context, kctx *kong.Context, flags *RootFlags) error {
	if strings.TrimSpace(c.Topic) == "" {
		return usage("--topic is required")
	}
	ttl, err := parseDurationSeconds(c.TTL)
	if err != nil {
		return err
	}
	maxChanged := flagProvided(kctx, "max-bytes")
	hook, err := hookFromFlags(c.HookURL, c.HookToken, c.IncludeBody, c.MaxBytes, maxChanged, false)
	if err != nil {
		if errors.Is(err, errNoHookConfigured) {
			hook = nil
		} else {
			return err
		}
	}

	if dryRunErr := dryRunExit(ctx, flags, "gmail.watch.start", map[string]any{
		"topic":   strings.TrimSpace(c.Topic),
		"labels":  c.Labels,
		"ttl_raw": strings.TrimSpace(c.TTL),
		"ttl":     ttl.String(),
		"hook":    hook,
	}); dryRunErr != nil {
		return dryRunErr
	}

	account, svc, err := requireGmailService(ctx, flags)
	if err != nil {
		return err
	}
	labelIDs, err := resolveLabelIDsWithService(svc, c.Labels)
	if err != nil {
		return err
	}

	resp, err := requestGmailWatch(ctx, svc, c.Topic, labelIDs)
	if err != nil {
		return err
	}
	state, err := buildWatchState(account, c.Topic, labelIDs, resp, ttl, hook)
	if err != nil {
		return err
	}

	store, err := newGmailWatchStore(ctx, account)
	if err != nil {
		return err
	}
	if err := store.Update(func(s *gmailWatchState) error {
		gmailwatch.ApplyWatchRegistration(s, state)
		return nil
	}); err != nil {
		return err
	}

	return writeWatchState(ctx, store.Get(), false)
}

type GmailWatchStatusCmd struct {
	ShowSecrets bool `help:"Show secret values (e.g. hook token) in plaintext"`
}

func (c *GmailWatchStatusCmd) Run(ctx context.Context, flags *RootFlags) error {
	account, err := requireAccount(flags)
	if err != nil {
		return err
	}
	state, err := readGmailWatchState(ctx, account)
	if err != nil {
		return err
	}
	return writeWatchState(ctx, state, c.ShowSecrets)
}

type GmailWatchRenewCmd struct {
	TTL string `name:"ttl" help:"Renew after duration (seconds or Go duration)"`
}

func (c *GmailWatchRenewCmd) Run(ctx context.Context, flags *RootFlags) error {
	ttl, err := parseDurationSeconds(c.TTL)
	if err != nil {
		return err
	}

	if dryRunErr := dryRunExit(ctx, flags, "gmail.watch.renew", map[string]any{
		"ttl_raw": strings.TrimSpace(c.TTL),
		"ttl":     ttl.String(),
	}); dryRunErr != nil {
		return dryRunErr
	}

	account, err := requireAccount(flags)
	if err != nil {
		return err
	}
	store, err := loadGmailWatchStore(ctx, account)
	if err != nil {
		return err
	}
	state := store.Get()
	if strings.TrimSpace(state.Topic) == "" {
		return errors.New("stored watch state missing topic")
	}

	svc, err := gmailService(ctx, account)
	if err != nil {
		return err
	}
	resp, err := requestGmailWatch(ctx, svc, state.Topic, state.Labels)
	if err != nil {
		return err
	}
	updated, err := buildWatchState(account, state.Topic, state.Labels, resp, ttl, state.Hook)
	if err != nil {
		return err
	}
	if ttl == 0 {
		updated.RenewAfterMs = state.RenewAfterMs
	}

	if err := store.Update(func(s *gmailWatchState) error {
		gmailwatch.ApplyWatchRegistration(s, updated)
		return nil
	}); err != nil {
		return err
	}

	return writeWatchState(ctx, store.Get(), false)
}

type GmailWatchStopCmd struct{}

func (c *GmailWatchStopCmd) Run(ctx context.Context, flags *RootFlags) error {
	u := ui.FromContext(ctx)

	if confirmErr := dryRunAndConfirmDestructive(ctx, flags, "gmail.watch.stop", map[string]any{
		"clear_state": true,
	}, "stop gmail watch and clear stored state"); confirmErr != nil {
		return confirmErr
	}

	account, svc, err := requireGmailService(ctx, flags)
	if err != nil {
		return err
	}
	if stopErr := svc.Users.Stop("me").Do(); stopErr != nil {
		return stopErr
	}
	store, err := newGmailWatchStore(ctx, account)
	if err != nil {
		return err
	}
	if err := store.Remove(); err != nil {
		return err
	}
	if outfmt.IsJSON(ctx) {
		return outfmt.WriteJSON(ctx, stdoutWriter(ctx), map[string]any{"stopped": true})
	}
	u.Out().Linef("stopped\ttrue")
	return nil
}

type GmailWatchServeCmd struct {
	Bind          string   `name:"bind" help:"Bind address" default:"127.0.0.1"`
	Port          int      `name:"port" help:"Listen port" default:"8788"`
	Path          string   `name:"path" help:"Push handler path" default:"/gmail-pubsub"`
	FetchDelay    string   `name:"fetch-delay" help:"Delay before fetching Gmail history (seconds or duration)" default:"3s"`
	Timezone      string   `name:"timezone" short:"z" help:"Output timezone (IANA name, e.g. America/New_York, UTC). Default: GOG_TIMEZONE, config, then local"`
	Local         bool     `name:"local" help:"Use local timezone (default behavior, useful to override --timezone)"`
	VerifyOIDC    bool     `name:"verify-oidc" help:"Verify Pub/Sub OIDC tokens (requires --oidc-email and --oidc-audience)"`
	OIDCEmail     string   `name:"oidc-email" help:"Expected service account email"`
	OIDCAudience  string   `name:"oidc-audience" help:"Expected OIDC audience"`
	SharedToken   string   `name:"token" help:"Shared token for x-gog-token or ?token="`
	TokenEnv      string   `name:"token-env" help:"Read shared token from the named environment variable"`
	HookURL       string   `name:"hook-url" help:"Webhook URL to forward messages"`
	HookToken     string   `name:"hook-token" help:"Webhook bearer token"`
	HookTokenEnv  string   `name:"hook-token-env" help:"Read webhook bearer token from the named environment variable"`
	IncludeBody   bool     `name:"include-body" help:"Include text/plain body in hook payload"`
	MaxBytes      int      `name:"max-bytes" help:"Max bytes of body to include" default:"20000"`
	HistoryTypes  []string `name:"history-types" help:"History types to include (repeatable, comma-separated: messageAdded,messageDeleted,labelAdded,labelRemoved). Default: messageAdded"`
	ExcludeLabels string   `name:"exclude-labels" help:"List of Gmail label IDs to exclude from hook payload (e.g. SPAM,TRASH,Label_123). Set to empty string to disable." default:"SPAM,TRASH"`
	SaveHook      bool     `name:"save-hook" help:"Persist hook settings to watch state"`
}

func (c *GmailWatchServeCmd) Run(ctx context.Context, kctx *kong.Context, flags *RootFlags) error {
	u := ui.FromContext(ctx)
	account, err := requireAccount(flags)
	if err != nil {
		return err
	}
	if !strings.HasPrefix(c.Path, "/") {
		return usage("--path must start with '/'")
	}
	if c.Port <= 0 {
		return usage("--port must be > 0")
	}
	sharedToken, err := resolveWatchToken(kctx, c.SharedToken, c.TokenEnv, "token")
	if err != nil {
		return err
	}
	hookToken, err := resolveWatchToken(kctx, c.HookToken, c.HookTokenEnv, "hook-token")
	if err != nil {
		return err
	}
	if !c.VerifyOIDC && sharedToken == "" && !isLoopbackHost(c.Bind) {
		return usage("--verify-oidc or --token required when binding non-loopback")
	}
	if c.VerifyOIDC {
		if validationErr := gmailwatch.ValidateOIDC(c.OIDCEmail, c.OIDCAudience); validationErr != nil {
			return usage(validationErr.Error())
		}
	}
	if c.OIDCEmail != "" && !c.VerifyOIDC {
		return usage("--oidc-email requires --verify-oidc")
	}
	if c.OIDCAudience != "" && !c.VerifyOIDC {
		return usage("--oidc-audience requires --verify-oidc")
	}

	loc, err := resolveOutputLocation(ctx, c.Timezone, c.Local, stderrWriter(ctx))
	if err != nil {
		return err
	}

	historyTypes, err := parseHistoryTypes(c.HistoryTypes)
	if err != nil {
		return err
	}
	fetchDelay, err := parseDurationSeconds(c.FetchDelay)
	if err != nil {
		return err
	}
	if fetchDelay < 0 {
		return usage("--fetch-delay must be >= 0")
	}

	if flags != nil && flags.DryRun {
		dryRunState, stateFound, stateErr := readGmailWatchStateOptional(ctx, account)
		if stateErr != nil {
			return stateErr
		}
		dryRunHook, hookErr := resolveWatchHookFromFlags(kctx, dryRunState, watchHookFlagValues{
			URL:           c.HookURL,
			Token:         hookToken,
			TokenProvided: c.HookTokenEnv != "",
			IncludeBody:   c.IncludeBody,
			MaxBytes:      c.MaxBytes,
		}, true)
		if hookErr != nil {
			if !errors.Is(hookErr, errNoHookConfigured) {
				return hookErr
			}
			dryRunHook = nil
		}
		hookSource := "none"
		if strings.TrimSpace(c.HookURL) != "" {
			hookSource = "flags"
		} else if stateFound && dryRunState.Hook != nil {
			hookSource = "stored"
		}
		maxBodyBytes := defaultHookMaxBytes
		includeBody := c.IncludeBody
		hookTokenSet := hookToken != ""
		if dryRunHook != nil {
			includeBody = dryRunHook.IncludeBody
			hookTokenSet = dryRunHook.Token != ""
			if dryRunHook.MaxBytes > 0 {
				maxBodyBytes = dryRunHook.MaxBytes
			}
		}
		return dryRunExit(ctx, flags, "gmail.watch.serve", map[string]any{
			"account": account,
			"listen":  net.JoinHostPort(c.Bind, strconv.Itoa(c.Port)),
			"path":    c.Path,
			"auth": map[string]any{
				"verify_oidc":       c.VerifyOIDC,
				"oidc_email_set":    strings.TrimSpace(c.OIDCEmail) != "",
				"oidc_audience_set": strings.TrimSpace(c.OIDCAudience) != "",
				"shared_token_set":  sharedToken != "",
			},
			"hook": map[string]any{
				"source":       hookSource,
				"url_set":      dryRunHook != nil,
				"token_set":    hookTokenSet,
				"include_body": includeBody,
				"max_bytes":    maxBodyBytes,
				"save":         c.SaveHook,
			},
			"fetch_delay_seconds": fetchDelay.Seconds(),
			"timezone":            loc.String(),
			"history_types":       historyTypes,
			"exclude_labels":      splitCommaList(c.ExcludeLabels),
		})
	}

	store, err := loadGmailWatchStore(ctx, account)
	if err != nil {
		return err
	}
	state := store.Get()

	hook, err := resolveWatchHookFromFlags(kctx, state, watchHookFlagValues{
		URL:           c.HookURL,
		Token:         hookToken,
		TokenProvided: c.HookTokenEnv != "",
		IncludeBody:   c.IncludeBody,
		MaxBytes:      c.MaxBytes,
	}, true)
	if err != nil {
		if !errors.Is(err, errNoHookConfigured) {
			return err
		}
		hook = nil
	}
	if c.SaveHook && hook != nil {
		if updateErr := store.SetHook(hook, time.Now()); updateErr != nil {
			return updateErr
		}
	}

	validator := (*idtoken.Validator)(nil)
	if c.VerifyOIDC {
		validator, err = newOIDCValidator(ctx)
		if err != nil {
			return err
		}
	}

	cfg := gmailWatchServeConfig{
		Account:       account,
		Bind:          c.Bind,
		Port:          c.Port,
		Path:          c.Path,
		VerifyOIDC:    c.VerifyOIDC,
		OIDCEmail:     c.OIDCEmail,
		OIDCAudience:  c.OIDCAudience,
		SharedToken:   sharedToken,
		HookTimeout:   defaultHookRequestTimeoutSec * time.Second,
		HistoryMax:    defaultHistoryMaxResults,
		ResyncMax:     defaultHistoryResyncMax,
		FetchDelay:    fetchDelay,
		HistoryTypes:  historyTypes,
		AllowNoHook:   hook == nil,
		IncludeBody:   c.IncludeBody,
		MaxBodyBytes:  c.MaxBytes,
		DateLocation:  loc,
		ExcludeLabels: splitCommaList(c.ExcludeLabels),
		VerboseOutput: flags.Verbose,
	}
	if hook != nil {
		cfg.HookURL = hook.URL
		cfg.HookToken = hook.Token
		cfg.IncludeBody = hook.IncludeBody
		cfg.MaxBodyBytes = hook.MaxBytes
	}

	if cfg.MaxBodyBytes <= 0 {
		cfg.MaxBodyBytes = defaultHookMaxBytes
	}

	quotaProject := authclient.QuotaProjectFromContext(ctx)
	selectedClient := strings.TrimSpace(flags.Client)
	directToken := authclient.AccessTokenFromContext(ctx)
	commandCtx := ctx
	gmailFactory, err := gmailServiceFactory(ctx)
	if err != nil {
		return err
	}
	serviceFactory := func(ctx context.Context, account string) (*gmail.Service, error) {
		if directToken != "" {
			ctx = authclient.WithAccessToken(ctx, directToken)
		}
		if selectedClient != "" {
			ctx = authclient.WithClient(ctx, selectedClient)
		}
		if quotaProject != "" {
			ctx = authclient.WithQuotaProject(ctx, quotaProject)
		}
		ctx = googleapi.WithAPIBaseURLFrom(ctx, commandCtx)
		return gmailFactory(ctx, account)
	}

	hookClient := &http.Client{Timeout: cfg.HookTimeout}
	server := &gmailWatchServer{
		cfg:             cfg,
		store:           store,
		validator:       validator,
		newService:      serviceFactory,
		hookClient:      hookClient,
		excludeLabelIDs: stringSet(cfg.ExcludeLabels),
		logf:            u.Err().Linef,
		warnf:           u.Err().Linef,
	}

	addr := net.JoinHostPort(c.Bind, strconv.Itoa(c.Port))
	u.Err().Linef("watch: listening on %s%s", addr, c.Path)

	httpServer := &http.Server{
		Addr:              addr,
		Handler:           server,
		ReadTimeout:       defaultGmailWatchReadTimeout,
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       30 * time.Second,
		MaxHeaderBytes:    64 << 10,
	}
	return listenAndServe(httpServer)
}

func writeWatchState(ctx context.Context, state gmailWatchState, showSecrets bool) error {
	if outfmt.IsJSON(ctx) {
		if !showSecrets && state.Hook != nil {
			redacted := state
			h := *state.Hook
			if h.Token != "" {
				h.Token = "[REDACTED]"
			}
			h.URL = redactHookURL(h.URL)
			redacted.Hook = &h
			return outfmt.WriteJSON(ctx, stdoutWriter(ctx), map[string]any{"watch": redacted})
		}
		return outfmt.WriteJSON(ctx, stdoutWriter(ctx), map[string]any{"watch": state})
	}
	u := ui.FromContext(ctx)
	u.Out().Linef("account\t%s", state.Account)
	u.Out().Linef("topic\t%s", state.Topic)
	if len(state.Labels) > 0 {
		u.Out().Linef("labels\t%s", strings.Join(state.Labels, ","))
	}
	u.Out().Linef("history_id\t%s", state.HistoryID)
	if state.ExpirationMs > 0 {
		u.Out().Linef("expiration\t%s", formatUnixMillis(state.ExpirationMs))
	}
	if state.ProviderExpirationMs > 0 {
		u.Out().Linef("provider_expiration\t%s", formatUnixMillis(state.ProviderExpirationMs))
	}
	if state.RenewAfterMs > 0 {
		u.Out().Linef("renew_after\t%s", formatUnixMillis(state.RenewAfterMs))
	}
	if state.UpdatedAtMs > 0 {
		u.Out().Linef("updated_at\t%s", formatUnixMillis(state.UpdatedAtMs))
	}
	if state.Hook != nil {
		hookURL := state.Hook.URL
		if !showSecrets {
			hookURL = redactHookURL(hookURL)
		}
		u.Out().Linef("hook_url\t%s", hookURL)
		if state.Hook.IncludeBody {
			u.Out().Linef("hook_include_body\ttrue")
		}
		if state.Hook.MaxBytes > 0 {
			u.Out().Linef("hook_max_bytes\t%d", state.Hook.MaxBytes)
		}
		if state.Hook.Token != "" {
			switch {
			case showSecrets:
				u.Out().Linef("hook_token\t%s", state.Hook.Token)
			case len(state.Hook.Token) > 4:
				u.Out().Linef("hook_token\t%s...(%d chars)", state.Hook.Token[:4], len(state.Hook.Token))
			default:
				u.Out().Linef("hook_token\t[REDACTED]")
			}
		}
	}
	if state.LastDeliveryStatus != "" {
		u.Out().Linef("last_delivery_status\t%s", state.LastDeliveryStatus)
	}
	if state.LastDeliveryAtMs > 0 {
		u.Out().Linef("last_delivery_at\t%s", formatUnixMillis(state.LastDeliveryAtMs))
	}
	if state.LastDeliveryStatusNote != "" {
		u.Out().Linef("last_delivery_note\t%s", state.LastDeliveryStatusNote)
	}
	if state.LastPushMessageID != "" {
		u.Out().Linef("last_push_message_id\t%s", state.LastPushMessageID)
	}
	if state.RateLimitedUntilMs > 0 {
		u.Out().Linef("rate_limited_until\t%s", formatUnixMillis(state.RateLimitedUntilMs))
	}
	if state.AuthRecoveryPending {
		u.Out().Linef("auth_recovery_pending\ttrue")
	}
	if state.AuthFailureAtMs > 0 {
		u.Out().Linef("auth_failure_at\t%s", formatUnixMillis(state.AuthFailureAtMs))
	}
	if state.AuthFailureReason != "" {
		u.Out().Linef("auth_failure_reason\t%s", state.AuthFailureReason)
	}
	return nil
}

// redactHookURL keeps only the origin of a webhook URL. Webhook providers place
// credentials in userinfo, paths, queries, and fragments, so preserving any of
// those components would make the default status output unsafe to share.
func redactHookURL(raw string) string {
	if strings.TrimSpace(raw) == "" {
		return raw
	}
	parsed, err := neturl.Parse(raw)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return "[REDACTED]"
	}

	if parsed.User == nil && parsed.Path == "" && parsed.RawQuery == "" && parsed.Fragment == "" {
		return raw
	}
	return parsed.Scheme + "://" + parsed.Host + "/[REDACTED]"
}

func buildWatchState(account, topic string, labels []string, resp *gmail.WatchResponse, ttl time.Duration, hook *gmailWatchHook) (gmailWatchState, error) {
	if resp == nil {
		return gmailWatchState{}, errors.New("watch response missing")
	}
	historyID := formatHistoryID(resp.HistoryId)
	if historyID == "" {
		return gmailWatchState{}, errors.New("watch response missing historyId")
	}
	now := time.Now()
	state := gmailWatchState{
		Account:              account,
		Topic:                topic,
		Labels:               labels,
		HistoryID:            historyID,
		ExpirationMs:         resp.Expiration,
		ProviderExpirationMs: resp.Expiration,
		UpdatedAtMs:          now.UnixMilli(),
		Hook:                 hook,
	}
	if ttl > 0 {
		state.RenewAfterMs = now.Add(ttl).UnixMilli()
	}
	return state, nil
}

func requestGmailWatch(ctx context.Context, svc *gmail.Service, topic string, labelIDs []string) (*gmail.WatchResponse, error) {
	req := &gmail.WatchRequest{TopicName: topic}
	if len(labelIDs) > 0 {
		req.LabelIds = labelIDs
	}
	return svc.Users.Watch("me", req).Context(ctx).Do()
}

func hookFromFlags(url, token string, includeBody bool, maxBytes int, maxBytesChanged bool, allowNoHook bool) (*gmailWatchHook, error) {
	if strings.TrimSpace(url) == "" {
		if token != "" {
			return nil, usage("--hook-url required when using --hook-token")
		}
		if !allowNoHook && (includeBody || maxBytesChanged) {
			return nil, usage("--hook-url required when setting hook options")
		}
		return nil, errNoHookConfigured
	}
	if maxBytes <= 0 {
		if includeBody {
			maxBytes = defaultHookMaxBytes
		} else if maxBytesChanged {
			return nil, usage("--max-bytes must be > 0")
		}
	}
	return &gmailWatchHook{
		URL:         url,
		Token:       token,
		IncludeBody: includeBody,
		MaxBytes:    maxBytes,
	}, nil
}

func resolveWatchToken(kctx *kong.Context, literal, envName, flagName string) (string, error) {
	envFlag := flagName + "-env"
	if envName == "" && !flagProvided(kctx, envFlag) {
		return literal, nil
	}
	if literal != "" || flagProvided(kctx, flagName) {
		return "", usagef("--%s and --%s are mutually exclusive", flagName, envFlag)
	}
	envName = strings.TrimSpace(envName)
	if envName == "" {
		return "", usagef("--%s requires a non-empty environment variable name", envFlag)
	}
	token, ok := os.LookupEnv(envName)
	if !ok || strings.TrimSpace(token) == "" {
		return "", usagef("--%s requires a non-empty environment variable", envFlag)
	}
	return token, nil
}

type watchHookFlagValues struct {
	URL           string
	Token         string
	TokenProvided bool
	IncludeBody   bool
	MaxBytes      int
}

func resolveWatchHookFromFlags(kctx *kong.Context, state gmailWatchState, values watchHookFlagValues, allowNoHook bool) (*gmailWatchHook, error) {
	hookURL := values.URL
	hookToken := values.Token
	includeBody := values.IncludeBody
	maxBytes := values.MaxBytes

	if hookURL == "" && state.Hook != nil {
		hookURL = state.Hook.URL
		if !values.TokenProvided && !flagProvided(kctx, "hook-token") {
			hookToken = state.Hook.Token
		}
		if !flagProvided(kctx, "include-body") {
			includeBody = state.Hook.IncludeBody
		}
		if !flagProvided(kctx, "max-bytes") && state.Hook.MaxBytes > 0 {
			maxBytes = state.Hook.MaxBytes
		}
	}

	hook, err := hookFromFlags(hookURL, hookToken, includeBody, maxBytes, flagProvided(kctx, "max-bytes"), allowNoHook)
	if err == nil {
		return hook, nil
	}
	return nil, err
}

func isLoopbackHost(host string) bool {
	trimmed := strings.TrimSpace(host)
	if trimmed == "" {
		return true
	}
	if strings.EqualFold(trimmed, "localhost") {
		return true
	}
	trimmed = strings.TrimPrefix(trimmed, "[")
	trimmed = strings.TrimSuffix(trimmed, "]")
	ip := net.ParseIP(trimmed)
	if ip == nil {
		return false
	}
	return ip.IsLoopback()
}
