package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/openclaw/gogcli/internal/config"
	"github.com/openclaw/gogcli/internal/googleauth"
	"github.com/openclaw/gogcli/internal/outfmt"
	"github.com/openclaw/gogcli/internal/ui"
)

type AuthServiceAccountCmd struct {
	Set    AuthServiceAccountSetCmd    `cmd:"" name:"set" help:"Store a service account key for impersonation"`
	Unset  AuthServiceAccountUnsetCmd  `cmd:"" name:"unset" help:"Remove stored service account key"`
	Status AuthServiceAccountStatusCmd `cmd:"" name:"status" help:"Show stored service account key status"`
}

type serviceAccountJSONInfo struct {
	ClientEmail string
	ClientID    string
}

func parseServiceAccountJSON(data []byte) (serviceAccountJSONInfo, error) {
	var saJSON map[string]any
	if err := json.Unmarshal(data, &saJSON); err != nil {
		return serviceAccountJSONInfo{}, usagef("invalid service account JSON: %v", err)
	}
	if saJSON["type"] != "service_account" {
		return serviceAccountJSONInfo{}, usage("invalid service account JSON: expected type=service_account")
	}

	info := serviceAccountJSONInfo{}
	if v, ok := saJSON["client_email"].(string); ok {
		info.ClientEmail = strings.TrimSpace(v)
	}
	if v, ok := saJSON["client_id"].(string); ok {
		info.ClientID = strings.TrimSpace(v)
	}
	return info, nil
}

type AuthServiceAccountSetCmd struct {
	GmailScope string `name:"gmail-scope" help:"Persist a Gmail scope preset: full|readonly|send|read-send|modify"`
	DWDScopes  string `name:"dwd-scopes" help:"Validate Gmail preset against this comma-separated Admin console DWD scope list (offline)"`
	Email      string `arg:"" name:"email" help:"Email to impersonate (Workspace user email)" required:""`
	Key        string `name:"key" help:"Path to service account JSON key file, or '-' for stdin"`
	KeyStdin   bool   `name:"key-stdin" help:"Read service account JSON key from stdin"`
	KeyEnv     string `name:"key-env" help:"Read service account JSON key from the named environment variable"`
	Keyring    bool   `name:"keyring" help:"Store the key in gog's keyring; the service account file keeps only a reference to it"`
}

func (c *AuthServiceAccountSetCmd) Run(ctx context.Context, flags *RootFlags) error {
	u := ui.FromContext(ctx)

	email := strings.TrimSpace(c.Email)
	if email == "" {
		return usage("empty email")
	}

	data, keySource, err := c.resolveServiceAccountKey(ctx)
	if err != nil {
		return err
	}

	info, err := parseServiceAccountJSON(data)
	if err != nil {
		return err
	}

	if c.GmailScope != "" {
		data, err = googleauth.WithServiceAccountGmailScope(data, googleauth.GmailScopeMode(c.GmailScope))
		if err != nil {
			return usage(err.Error())
		}
	}
	mode, scopes, err := googleauth.ServiceAccountGmailScopes(data)
	if err != nil {
		return usage(err.Error())
	}
	if c.DWDScopes != "" {
		if mode == "" {
			return usage("--dwd-scopes requires an explicit --gmail-scope preset")
		}
		granted := make(map[string]bool)
		for _, scope := range strings.Split(c.DWDScopes, ",") {
			granted[strings.TrimSpace(scope)] = true
		}
		for _, scope := range scopes {
			if !granted[scope] {
				return usagef("DWD scope list is missing %s required by Gmail preset %s", scope, mode)
			}
		}
	}

	store, err := commandServiceAccountStore(ctx)
	if err != nil {
		return err
	}
	destPath := store.Path(email)

	if dryRunErr := dryRunExit(ctx, flags, "auth.service-account.set", map[string]any{
		"email":        email,
		"key_source":   keySource,
		"keyring":      c.Keyring,
		"gmail_scope":  mode,
		"gmail_scopes": scopes,
		"dest_path":    destPath,
		"client_email": info.ClientEmail,
		"client_id":    info.ClientID,
	}); dryRunErr != nil {
		return dryRunErr
	}

	if c.Keyring {
		_, err = store.WriteKeyring(email, data)
	} else {
		_, err = store.Write(email, data)
	}

	if err != nil {
		return err
	}

	if outfmt.IsJSON(ctx) {
		return outfmt.WriteJSON(ctx, stdoutWriter(ctx), map[string]any{
			"gmail_scope":  mode,
			"gmail_scopes": scopes,
			"stored":       true,
			"email":        email,
			"path":         destPath,
			"client_email": info.ClientEmail,
			"client_id":    info.ClientID,
		})
	}
	u.Out().Linef("email\t%s", email)
	u.Out().Linef("path\t%s", destPath)
	if info.ClientEmail != "" {
		u.Out().Linef("client_email\t%s", info.ClientEmail)
	}
	if info.ClientID != "" {
		u.Out().Linef("client_id\t%s", info.ClientID)
	}
	if mode != "" {
		u.Out().Linef("gmail_scope\t%s", mode)
		u.Out().Linef("gmail_scopes\t%s", strings.Join(scopes, ","))
	}
	u.Out().Println("Service account configured. Use: gog <cmd> --account " + email)
	return nil
}

func (c *AuthServiceAccountSetCmd) resolveServiceAccountKey(ctx context.Context) ([]byte, string, error) {
	keyPath := strings.TrimSpace(c.Key)
	keyEnv := strings.TrimSpace(c.KeyEnv)

	sources := 0
	if keyPath != "" {
		sources++
	}
	if c.KeyStdin {
		sources++
	}
	if keyEnv != "" {
		sources++
	}
	if sources == 0 {
		return nil, "", usage("provide service account key with --key, --key=-, --key-stdin, or --key-env")
	}
	if sources > 1 {
		return nil, "", usage("provide exactly one service account key source")
	}

	switch {
	case c.KeyStdin || keyPath == "-":
		data, err := io.ReadAll(stdinReader(ctx))
		if err != nil {
			return nil, "", fmt.Errorf("read service account key from stdin: %w", err)
		}

		return data, "stdin", nil
	case keyEnv != "":
		value, ok := os.LookupEnv(keyEnv)
		if !ok {
			return nil, "", usagef("environment variable %s is not set", keyEnv)
		}

		return []byte(value), "env:" + keyEnv, nil
	default:
		expanded, err := config.ExpandPath(keyPath)
		if err != nil {
			return nil, "", err
		}

		data, err := os.ReadFile(expanded) //nolint:gosec // user-provided path
		if err != nil {
			return nil, "", fmt.Errorf("read service account key: %w", err)
		}

		return data, expanded, nil
	}
}

type AuthServiceAccountUnsetCmd struct {
	Email string `arg:"" name:"email" help:"Email (impersonated user)" required:""`
}

func (c *AuthServiceAccountUnsetCmd) Run(ctx context.Context, flags *RootFlags) error {
	u := ui.FromContext(ctx)

	email := strings.TrimSpace(c.Email)
	if email == "" {
		return usage("empty email")
	}

	if err := dryRunAndConfirmDestructive(ctx, flags, "auth.service-account.unset", map[string]any{
		"email": email,
	}, fmt.Sprintf("remove stored service account for %s", email)); err != nil {
		return err
	}

	store, err := commandServiceAccountStore(ctx)
	if err != nil {
		return err
	}
	path := store.Path(email)

	removed, err := store.Remove(email)
	if err != nil {
		return fmt.Errorf("remove service account: %w", err)
	}

	return writeResult(ctx, u,
		kv("deleted", removed),
		kv("email", email),
		kv("path", path),
	)
}

type AuthServiceAccountStatusCmd struct {
	Email string `arg:"" name:"email" help:"Email (impersonated user)" required:""`
}

func (c *AuthServiceAccountStatusCmd) Run(ctx context.Context) error {
	u := ui.FromContext(ctx)

	email := strings.TrimSpace(c.Email)
	if email == "" {
		return usage("empty email")
	}

	store, err := commandServiceAccountStore(ctx)
	if err != nil {
		return err
	}
	file, exists, err := store.Read(email, false)
	if err != nil {
		return err
	}
	path := file.Path

	if !exists {
		if outfmt.IsJSON(ctx) {
			return outfmt.WriteJSON(ctx, stdoutWriter(ctx), map[string]any{
				"email":   email,
				"path":    path,
				"exists":  false,
				"stored":  false,
				"message": "no service account configured",
				"hint":    fmt.Sprintf("configure with: gog auth service-account set %s --key <service-account.json>", email),
			})
		}
		return writeResult(ctx, u,
			kv("email", email),
			kv("path", path),
			kv("exists", false),
			kv("stored", false),
			kv("message", "no service account configured"),
			kv("hint", fmt.Sprintf("gog auth service-account set %s --key <service-account.json>", email)),
		)
	}

	info, parseErr := parseServiceAccountJSON(file.Data)
	if parseErr != nil {
		return parseErr
	}

	mode, scopes, err := googleauth.ServiceAccountGmailScopes(file.Data)
	if err != nil {
		return err
	}

	if outfmt.IsJSON(ctx) {
		return outfmt.WriteJSON(ctx, stdoutWriter(ctx), map[string]any{
			"email":        email,
			"path":         path,
			"gmail_scope":  mode,
			"gmail_scopes": scopes,
			"exists":       true,
			"stored":       true,
			"client_email": info.ClientEmail,
			"client_id":    info.ClientID,
		})
	}
	kvs := []resultKV{
		kv("gmail_scope", mode),
		kv("gmail_scopes", strings.Join(scopes, ",")),
		kv("email", email),
		kv("path", path),
		kv("exists", true),
		kv("stored", true),
	}
	if info.ClientEmail != "" {
		kvs = append(kvs, kv("client_email", info.ClientEmail))
	}
	if info.ClientID != "" {
		kvs = append(kvs, kv("client_id", info.ClientID))
	}
	return writeResult(ctx, u, kvs...)
}
