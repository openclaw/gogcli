package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/openclaw/gogcli/internal/config"
	"github.com/openclaw/gogcli/internal/discoveryapi"
	"github.com/openclaw/gogcli/internal/googleapi"
	"github.com/openclaw/gogcli/internal/outfmt"
)

const maxDiscoveryResponseBytes = 64 << 20

var errDiscoveryResponseTooLarge = errors.New("discovery API response exceeds output limit")

type APICmd struct {
	List     APIListCmd     `cmd:"" help:"List Google Discovery APIs"`
	Describe APIDescribeCmd `cmd:"" help:"Describe a Discovery API or method"`
	Call     APICallCmd     `cmd:"" help:"Call a Discovery-described API method"`
}

type APIListCmd struct {
	All bool `name:"all" help:"Include non-preferred API versions"`
}

type APIDescribeCmd struct {
	API     string `arg:"" name:"api" help:"Discovery API name (for example gmail)"`
	Version string `arg:"" name:"version" help:"Discovery API version (for example v1)"`
	Method  string `arg:"" optional:"" name:"method" help:"Optional Discovery method ID"`
	NoCache bool   `name:"no-cache" help:"Fetch the Discovery document without reading or writing the 24-hour disk cache"`
}

type APICallCmd struct {
	API        string `arg:"" name:"api" help:"Discovery API name"`
	Version    string `arg:"" name:"version" help:"Discovery API version"`
	Method     string `arg:"" name:"method" help:"Discovery method ID"`
	ParamsJSON string `name:"params" help:"JSON object of path and query parameters" default:"{}"`
	BodyJSON   string `name:"body" help:"JSON request body or @file"`
	Scope      string `name:"scope" help:"OAuth scope override (default: narrowest Discovery-listed scope)"`
	AllowWrite bool   `name:"allow-write" help:"Allow non-read HTTP methods (also requires confirmation or --force)"`
	NoCache    bool   `name:"no-cache" help:"Fetch the Discovery document without reading or writing the 24-hour disk cache"`
}

func discoveryClient() discoveryapi.Client {
	return discoveryapi.Client{BaseURL: os.Getenv("GOG_DISCOVERY_BASE_URL")}
}

func discoveryDescriptionClient(ctx context.Context, noCache bool) discoveryapi.Client {
	client := discoveryClient()
	if !noCache {
		if layout, err := commandLayout(ctx, config.PathKindCache); err == nil && layout.CacheDir != "" {
			client.CacheDir = filepath.Join(layout.CacheDir, "discovery")
		}
	}
	return client
}

func (c *APIListCmd) Run(ctx context.Context) error {
	raw, err := discoveryClient().List(ctx, !c.All)
	if err != nil {
		return err
	}

	if outfmt.IsPlain(ctx) {
		return writeAPIListPlain(ctx, raw)
	}

	return writeDiscoveryRaw(ctx, raw)
}

type apiDirectoryList struct {
	Items []apiDirectoryItem `json:"items"`
}

type apiDirectoryItem struct {
	Name        string `json:"name"`
	Version     string `json:"version"`
	Title       string `json:"title"`
	Description string `json:"description"`
	Preferred   bool   `json:"preferred"`
}

func writeAPIListPlain(ctx context.Context, raw json.RawMessage) error {
	var directory apiDirectoryList
	if err := json.Unmarshal(raw, &directory); err != nil {
		return fmt.Errorf("decode Discovery API list: %w", err)
	}

	return outfmt.WriteTable(ctx, stdoutWriter(ctx), directory.Items, []outfmt.Column[apiDirectoryItem]{
		{Header: "NAME", Value: func(item apiDirectoryItem) string { return escapeTerminalControls(oneLine(item.Name)) }},
		{Header: "VERSION", Value: func(item apiDirectoryItem) string { return escapeTerminalControls(oneLine(item.Version)) }},
		{Header: "TITLE", Value: func(item apiDirectoryItem) string { return escapeTerminalControls(oneLine(item.Title)) }},
		{Header: "DESCRIPTION", Value: func(item apiDirectoryItem) string { return escapeTerminalControls(oneLine(item.Description)) }},
		{Header: "PREFERRED", Value: func(item apiDirectoryItem) string { return strconv.FormatBool(item.Preferred) }},
	})
}

func (c *APIDescribeCmd) Run(ctx context.Context) error {
	description, err := discoveryDescriptionClient(ctx, c.NoCache).Description(ctx, c.API, c.Version)
	if err != nil {
		return err
	}
	if strings.TrimSpace(c.Method) == "" {
		return outfmt.WriteJSON(ctx, stdoutWriter(ctx), map[string]any{
			"name": description.Name, "version": description.Version, "title": description.Title,
			"documentation_link": description.DocumentationLink, "methods": discoveryapi.Methods(description),
		})
	}

	method, err := discoveryapi.FindMethod(description, c.Method)
	if err != nil {
		return usage(err.Error())
	}

	return outfmt.WriteJSON(ctx, stdoutWriter(ctx), method)
}

func (c *APICallCmd) Run(ctx context.Context, flags *RootFlags) error {
	description, err := discoveryDescriptionClient(ctx, c.NoCache).Description(ctx, c.API, c.Version)
	if err != nil {
		return err
	}
	method, err := discoveryapi.FindMethod(description, c.Method)
	if err != nil {
		return usage(err.Error())
	}
	if policyErr := enforceDiscoveryMethodPolicy(flags, method.ID); policyErr != nil {
		return policyErr
	}

	params := map[string]any{}
	paramsJSON := strings.TrimSpace(c.ParamsJSON)
	if paramsJSON == "" {
		paramsJSON = "{}"
	}
	if decodeErr := json.Unmarshal([]byte(paramsJSON), &params); decodeErr != nil {
		return usagef("invalid --params JSON: %v", decodeErr)
	}
	requestURL, err := discoveryapi.BuildURL(description, method, params)
	if err != nil {
		return usage(err.Error())
	}
	body, err := readDiscoveryBody(c.BodyJSON)
	if err != nil {
		return err
	}
	requestCtx := ctx
	if isDiscoveryGmailDeliveryMethod(method.ID) {
		requestCtx = googleapi.WithoutServerErrorRetries(ctx)
	}
	request, err := discoveryapi.NewRequest(requestCtx, method.Spec.HttpMethod, requestURL, body)
	if err != nil {
		return fmt.Errorf("build API request: %w", err)
	}

	read := googleapi.ReadOnlyRequestAllowed(request)
	if !read && !c.AllowWrite {
		return usagef("method %s uses %s; pass --allow-write to opt in", method.ID, method.Spec.HttpMethod)
	}
	// Gmail send guards run before the dry-run exit so --dry-run reports
	// the block, matching the first-class Gmail send commands.
	if guardErr := checkDiscoveryGmailNoSend(ctx, flags, method.ID); guardErr != nil {
		return guardErr
	}
	plan := map[string]any{"api": c.API, "version": c.Version, "method": method.ID, "http_method": method.Spec.HttpMethod, "url": requestURL, "has_body": len(body) > 0}
	if dryRunErr := dryRunExit(ctx, flags, "api.call", plan); dryRunErr != nil {
		return dryRunErr
	}
	if targetErr := discoveryapi.ValidateGoogleAPIURL(requestURL); targetErr != nil {
		return usage(targetErr.Error())
	}
	if !read && googleapi.ReadOnly(ctx) {
		return fmt.Errorf("%w: Discovery method %s uses %s", googleapi.ErrReadOnly, method.ID, method.Spec.HttpMethod)
	}
	if !read {
		if confirmErr := confirmDestructiveChecked(ctx, flags, "invoke Discovery method "+method.ID); confirmErr != nil {
			return confirmErr
		}
	}

	account, err := requireAccount(flags)
	if err != nil {
		return err
	}
	// Defense-in-depth for the auth-resolved account, mirroring the
	// first-class send commands.
	if isDiscoveryGmailSendMethod(method.ID) {
		if guardErr := checkAccountNoSend(ctx, account); guardErr != nil {
			return guardErr
		}
	}
	scopes, err := discoveryScopes(method.Spec.Scopes, c.Scope)
	if err != nil {
		return usage(err.Error())
	}
	httpClient, err := googleapi.NewHTTPClientForScopes(ctx, "discovery:"+c.API, account, scopes)
	if err != nil {
		return err
	}
	httpClient.CheckRedirect = validateDiscoveryRedirect
	response, err := httpClient.Do(request)
	if err != nil {
		return fmt.Errorf("call %s: %w", method.ID, err)
	}
	defer response.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(response.Body, maxDiscoveryResponseBytes+1))
	if err != nil {
		return fmt.Errorf("read API response: %w", err)
	}
	if len(raw) > maxDiscoveryResponseBytes {
		return fmt.Errorf("%w (%d bytes)", errDiscoveryResponseTooLarge, maxDiscoveryResponseBytes)
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return &googleapi.HTTPStatusError{Code: response.StatusCode, Status: response.Status, Err: fmt.Errorf("%s: %s", method.ID, strings.TrimSpace(string(raw)))}
	}

	return writeDiscoveryResponse(ctx, response.Header.Get("Content-Type"), raw)
}

func enforceDiscoveryMethodPolicy(flags *RootFlags, methodID string) error {
	profile, err := loadBakedSafetyProfile()
	if err != nil {
		return usagef("invalid baked safety profile: %v", err)
	}
	if profile.enabled {
		return usage("api call is unavailable under a baked safety profile; use a first-class command")
	}
	if flags == nil {
		return nil
	}

	allow := parseEnabledCommands(flags.EnableCommands)
	exactAllow := parseEnabledCommands(flags.EnableCommandsExact)
	deny := parseEnabledCommands(flags.DisableCommands)
	if len(allow) == 0 && len(exactAllow) == 0 && len(deny) == 0 {
		return nil
	}

	path := strings.Split("api."+strings.ToLower(strings.TrimSpace(methodID)), ".")
	if commandPathMatches(deny, path) {
		return usagef("Discovery method %q is disabled by command policy", methodID)
	}
	rule := strings.Join(path, ".")
	if allow[rule] || exactAllow[rule] {
		return nil
	}
	if len(deny) == 0 && (allow["*"] || allow["all"] || exactAllow["*"] || exactAllow["all"]) {
		return nil
	}

	return usagef("Discovery method %q requires explicit command-policy permission; add %q to --enable-commands", methodID, rule)
}

func validateDiscoveryRedirect(req *http.Request, _ []*http.Request) error {
	if err := discoveryapi.ValidateGoogleAPIURL(req.URL.String()); err != nil {
		return fmt.Errorf("refuse API redirect: %w", err)
	}
	return nil
}

func discoveryScopes(available []string, override string) ([]string, error) {
	override = strings.TrimSpace(override)
	if override != "" {
		for _, scope := range available {
			if scope == override {
				return []string{override}, nil
			}
		}

		return nil, fmt.Errorf("scope %q is not listed for this Discovery method", override)
	}
	if len(available) == 0 {
		return nil, nil
	}

	best := available[0]
	for _, scope := range available[1:] {
		if discoveryScopeScore(scope) < discoveryScopeScore(best) {
			best = scope
		}
	}

	return []string{best}, nil
}

func discoveryScopeScore(scope string) int {
	normalized := strings.ToLower(scope)
	score := len(scope)
	switch {
	case strings.Contains(normalized, "readonly"):
		return score
	case strings.HasSuffix(normalized, ".file"):
		return 1000 + score
	default:
		return 2000 + score
	}
}

func isDiscoveryGmailSendMethod(methodID string) bool {
	return methodID == "gmail.users.messages.send" || methodID == "gmail.users.drafts.send"
}

// isDiscoveryGmailDeliveryMethod reports methods that deliver or store a
// message. A 5xx does not prove such a write was not applied, so they must not
// be replayed after one.
func isDiscoveryGmailDeliveryMethod(methodID string) bool {
	switch methodID {
	case "gmail.users.messages.import", "gmail.users.messages.insert", "gmail.users.drafts.create":
		return true
	}

	return isDiscoveryGmailSendMethod(methodID)
}

func checkDiscoveryGmailNoSend(ctx context.Context, flags *RootFlags, methodID string) error {
	if !isDiscoveryGmailSendMethod(methodID) {
		return nil
	}
	if flags != nil && flags.GmailNoSend {
		return usage("Gmail sending is blocked by --gmail-no-send")
	}

	store, err := commandConfigStore(ctx)
	if err != nil {
		return err
	}
	cfg, err := store.Read()
	if err != nil {
		return err
	}
	if cfg.GmailNoSend {
		return usage("Gmail sending is blocked by config gmail_no_send")
	}

	// Same rules as enforceGmailNoSend: only resolve an account when a
	// per-account guard could match (default-account inference reads the
	// keyring), and leave resolution failures to the command itself.
	if !hasActiveNoSendAccount(cfg.NoSendAccounts) {
		return nil
	}
	if account, accountErr := requireAccount(flags); accountErr == nil {
		return checkAccountNoSend(ctx, account)
	}
	return nil
}

func readDiscoveryBody(value string) (json.RawMessage, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil, nil
	}
	if strings.HasPrefix(value, "@") {
		raw, err := os.ReadFile(strings.TrimPrefix(value, "@"))
		if err != nil {
			return nil, err
		}
		value = string(raw)
	}
	if !json.Valid([]byte(value)) {
		return nil, usage("--body must be valid JSON or @file")
	}

	return json.RawMessage(value), nil
}

func writeDiscoveryRaw(ctx context.Context, raw json.RawMessage) error {
	if len(bytes.TrimSpace(raw)) == 0 {
		raw = json.RawMessage(`{}`)
	}
	var value any
	if err := json.Unmarshal(raw, &value); err != nil {
		return fmt.Errorf("decode JSON response: %w", err)
	}

	return outfmt.WriteJSON(ctx, stdoutWriter(ctx), value)
}

func writeDiscoveryResponse(ctx context.Context, contentType string, raw []byte) error {
	if discoveryJSONResponse(contentType) || (strings.TrimSpace(contentType) == "" && json.Valid(raw)) {
		return writeDiscoveryRaw(ctx, raw)
	}
	if options, ok := outfmt.UntrustedWrapperFromContext(ctx); ok && discoveryTextResponse(contentType, raw) {
		raw = []byte(outfmt.WrapUntrustedContent(string(raw), options))
	}

	if _, err := stdoutWriter(ctx).Write(raw); err != nil {
		return fmt.Errorf("write API response: %w", err)
	}

	return nil
}

func discoveryJSONResponse(contentType string) bool {
	contentType = strings.ToLower(strings.TrimSpace(strings.SplitN(contentType, ";", 2)[0]))
	return contentType == "application/json" || strings.HasSuffix(contentType, "+json")
}

func discoveryTextResponse(contentType string, raw []byte) bool {
	contentType = strings.ToLower(strings.TrimSpace(strings.SplitN(contentType, ";", 2)[0]))
	if strings.HasPrefix(contentType, "text/") || strings.Contains(contentType, "xml") || strings.Contains(contentType, "csv") || strings.Contains(contentType, "html") {
		return true
	}

	return contentType == "" && utf8.Valid(raw)
}
