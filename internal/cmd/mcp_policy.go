package cmd

import (
	"context"
	"fmt"
	"strings"

	"github.com/openclaw/gogcli/internal/config"
	"github.com/openclaw/gogcli/internal/googleapi"
)

func mcpEnabledToolsForRun(ctx context.Context, cmd McpCmd, flags *RootFlags) ([]mcpToolSpec, string, error) {
	if (cmd.AllowCalendarNotify || cmd.AllowCalendarDelete || cmd.AllowGmailSettingsDelete) && !cmd.AllowWrite {
		return nil, "", usage("Calendar and Gmail settings grants require --allow-write")
	}
	if cmd.AllowTool != nil && len(splitCommaValues(cmd.AllowTool)) == 0 {
		return nil, "", usage("--allow-tool must contain at least one selector")
	}
	store, err := commandConfigStore(ctx)
	if err != nil {
		return nil, "", err
	}
	cfg, err := store.Read()
	if err != nil {
		return nil, "", err
	}
	if cfg.MCP == nil {
		if (cmd.AllowGmailSend || cmd.AllowGmailDelete) && !cmd.AllowWrite {
			return nil, "", usage("--allow-gmail-send and --allow-gmail-delete require --allow-write")
		}
		return mcpEnabledTools(cmd, flags), "", nil
	}

	account := ""
	if len(cfg.MCP.Accounts) > 0 {
		account, err = resolveMCPPolicyAccount(ctx, flags)
		if err != nil {
			return nil, "", fmt.Errorf("resolve account for MCP policy: %w", err)
		}
	}
	policy, err := selectMCPPolicy(*cfg.MCP, account)
	if err != nil {
		return nil, "", err
	}
	tools, err := mcpEnabledToolsWithPolicy(cmd, flags, policy)
	return tools, account, err
}

func resolveMCPPolicyAccount(ctx context.Context, flags *RootFlags) (string, error) {
	if hasDirectAccessToken(flags) || isADCAuthMode(flags) || googleapi.APIBaseURLEnabled(ctx) {
		// Account values are only labels in these modes, so they must never select
		// a per-account authorization policy. The global policy still applies.
		return "", nil
	}
	return requireAccount(flags)
}

func selectMCPPolicy(cfg config.MCPConfig, account string) (config.MCPPolicy, error) {
	policy, err := normalizeMCPPolicy(cfg.MCPPolicy)
	if err != nil {
		return config.MCPPolicy{}, fmt.Errorf("global MCP policy: %w", err)
	}
	normalizedAccount := normalizeMCPAccount(account)
	seen := make(map[string]string, len(cfg.Accounts))
	for configuredAccount, accountPolicy := range cfg.Accounts {
		normalized := normalizeMCPAccount(configuredAccount)
		if normalized == "" {
			return config.MCPPolicy{}, usage("MCP policy account must not be empty")
		}
		if previous, ok := seen[normalized]; ok {
			return config.MCPPolicy{}, usagef("duplicate MCP policy accounts %q and %q", previous, configuredAccount)
		}
		seen[normalized] = configuredAccount
		normalizedPolicy, err := normalizeMCPPolicy(accountPolicy)
		if err != nil {
			return config.MCPPolicy{}, fmt.Errorf("MCP policy account %q: %w", configuredAccount, err)
		}
		if normalized == normalizedAccount {
			// Account entries are complete policies, not inherited patches.
			policy = normalizedPolicy
		}
	}
	return policy, nil
}

func normalizeMCPPolicy(policy config.MCPPolicy) (config.MCPPolicy, error) {
	if (policy.AllowNamedActions || policy.AllowCalendarNotify || policy.AllowCalendarDelete || policy.AllowGmailSettingsDelete) && !policy.AllowWrite {
		return config.MCPPolicy{}, usage("MCP named actions require allow_write")
	}
	explicitSelectors := splitCommaValues(policy.AllowTools)
	selectorsProvided := policy.AllowTools != nil
	if selectorsProvided && len(explicitSelectors) == 0 {
		return config.MCPPolicy{}, usage("MCP policy allow_tools must contain at least one selector")
	}
	if policy.AllowWrite && !selectorsProvided {
		return config.MCPPolicy{}, usage("MCP policy allow_write requires an explicit allow_tools list")
	}
	if (policy.AllowGmailSend || policy.AllowGmailDelete) && !policy.AllowWrite {
		return config.MCPPolicy{}, usage("MCP policy allow_gmail_send and allow_gmail_delete require allow_write")
	}
	if !selectorsProvided {
		explicitSelectors = []string{string(mcpRiskRead)}
	}
	for _, selector := range explicitSelectors {
		if !mcpSelectorMatchesAnyTool(selector) {
			return config.MCPPolicy{}, usagef("MCP policy allow_tools selector %q matches no tool", selector)
		}
	}
	policy.AllowTools = explicitSelectors
	return policy, nil
}

func mcpEnabledToolsWithPolicy(cmd McpCmd, flags *RootFlags, policy config.MCPPolicy) ([]mcpToolSpec, error) {
	if cmd.AllowCalendarNotify && !policy.AllowCalendarNotify || cmd.AllowCalendarDelete && !policy.AllowCalendarDelete || cmd.AllowGmailSettingsDelete && !policy.AllowGmailSettingsDelete {
		return nil, usage("Calendar and Gmail settings grants cannot widen the configured MCP policy")
	}
	if cmd.AllowWrite && !policy.AllowWrite {
		return nil, usage("--allow-write cannot widen the configured MCP policy")
	}
	if cmd.AllowGmailSend && !policy.AllowGmailSend {
		return nil, usage("--allow-gmail-send cannot widen the configured MCP policy")
	}
	if cmd.AllowGmailDelete && !policy.AllowGmailDelete {
		return nil, usage("--allow-gmail-delete cannot widen the configured MCP policy")
	}
	return mcpFilterTools(policy, true, cmd, flags), nil
}

func mcpEnabledTools(cmd McpCmd, flags *RootFlags) []mcpToolSpec {
	return mcpFilterTools(config.MCPPolicy{
		AllowWrite:       cmd.AllowWrite,
		AllowGmailSend:   cmd.AllowGmailSend,
		AllowGmailDelete: cmd.AllowGmailDelete,
	}, false, cmd, flags)
}

func mcpFilterTools(policy config.MCPPolicy, saved bool, cmd McpCmd, flags *RootFlags) []mcpToolSpec {
	runtimeAllow := splitCommaValues(cmd.AllowTool)
	if flags != nil && flags.ReadOnly {
		policy.AllowWrite = false
	}
	tools := make([]mcpToolSpec, 0, len(mcpAllTools()))
	for _, tool := range mcpAllTools() {
		if tool.NamedAction {
			if cmd.permitsAction(tool, policy, saved, runtimeAllow, flags) {
				configured := cmd.configureAction(tool, policy, saved, flags)
				if mcpRequiredInputsAvailable(configured) {
					tools = append(tools, configured)
				}
			}
			continue
		}
		if tool.Bounded {
			if !saved && len(runtimeAllow) == 0 ||
				saved && !containsExactMCPTool(policy.AllowTools, tool.Name) ||
				len(runtimeAllow) > 0 && !containsExactMCPTool(runtimeAllow, tool.Name) {
				continue
			}
		}
		if tool.Name == "drive_download" && !containsExactMCPTool(policy.AllowTools, tool.Name) && !containsExactMCPTool(runtimeAllow, tool.Name) {
			continue
		}

		if tool.Risk != mcpRiskRead && !policy.AllowWrite {
			continue
		}
		switch tool.Capability {
		case "":
		case mcpCapabilityGmailSend:
			if !policy.AllowWrite || !policy.AllowGmailSend {
				continue
			}
		case mcpCapabilityGmailDelete:
			if !policy.AllowWrite || !policy.AllowGmailDelete {
				continue
			}
		default:
			continue
		}
		if len(policy.AllowTools) > 0 && !mcpToolAllowed(tool, policy.AllowTools) {
			continue
		}
		if len(runtimeAllow) > 0 && !mcpToolAllowed(tool, runtimeAllow) {
			continue
		}
		tools = append(tools, tool)
	}
	return tools
}

func mcpSelectorMatchesAnyTool(selector string) bool {
	for _, tool := range mcpAllTools() {
		if mcpToolAllowed(tool, []string{selector}) {
			return true
		}
	}
	return false
}

func normalizeMCPAccount(account string) string {
	return strings.ToLower(strings.TrimSpace(account))
}

func containsExactMCPTool(selectors []string, name string) bool {
	for _, selector := range selectors {
		if selector == name {
			return true
		}
	}
	return false
}

// Locks and config defaults can restrict a grant, but cannot stand in for
// the operator explicitly giving it on this invocation.
func (c McpCmd) granted(name string, enabled bool) bool {
	return enabled && (c.supplied == nil || c.supplied(name))
}

func (c McpCmd) permitsAction(tool mcpToolSpec, policy config.MCPPolicy, saved bool, runtimeAllow []string, flags *RootFlags) bool {
	if !policy.AllowWrite || !c.granted("allow-write", c.AllowWrite) || !c.granted("allow-tool", containsExactMCPTool(runtimeAllow, tool.Name)) {
		return false
	}
	if saved && (!policy.AllowNamedActions || !containsExactMCPTool(policy.AllowTools, tool.Name)) {
		return false
	}
	if flags == nil {
		flags = &RootFlags{}
	}
	if flags.ReadOnly || flags.ResultsOnly || flags.Select != "" || checkCommandPathPolicy(flags, tool.CommandPath) != nil {
		return false
	}
	if mcpActionHasExtraWrites(tool.Name) || tool.Service == "calendar" && mcpNotificationDenied(tool, "none") {
		return false
	}
	switch tool.Capability {
	case "":
		return true
	case mcpCapabilityCalendarNotify:
		return c.canNotify(policy, saved)
	case mcpCapabilityCalendarDelete:
		return c.granted("force", flags.Force) && c.granted("allow-calendar-delete", c.AllowCalendarDelete) && (!saved || policy.AllowCalendarDelete)
	case mcpCapabilityGmailSettingsDelete:
		return c.granted("force", flags.Force) && c.granted("allow-gmail-settings-delete", c.AllowGmailSettingsDelete) && (!saved || policy.AllowGmailSettingsDelete)
	default:
		return false
	}
}

func (c McpCmd) canNotify(policy config.MCPPolicy, saved bool) bool {
	return c.granted("allow-calendar-notify", c.AllowCalendarNotify) && (!saved || policy.AllowCalendarNotify)
}

// A profile can add effective flags the caller never supplied. Do not
// register a single-write action that would also manage a conference or
// add a destructive filter action outside the tool schema.
func mcpActionHasExtraWrites(name string) bool {
	var keys []string
	switch name {
	case "calendar_create_event":
		keys = []string{"with-zoom", "with-meet"}
	case "calendar_update_event":
		keys = []string{"with-zoom", "regenerate-zoom", "remove-zoom", "with-meet", "regenerate-meet"}
	case "gmail_create_filter":
		keys = []string{"trash", "never-spam"}
	}
	for _, key := range keys {
		// Calendar updates treat conference flags as present even when locked false.
		if value, locked := bakedSafetyLockedFlag(key); locked && (name == "calendar_update_event" || value == boolTrue) {
			return true
		}
	}
	return false
}
