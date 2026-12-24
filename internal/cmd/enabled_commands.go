package cmd

import (
	"strings"

	"github.com/alecthomas/kong"
)

func enforceEnabledCommands(kctx *kong.Context, enabled string, enabledExact string) error {
	return checkEnabledPath(commandPath(kctx.Command()), enabled, enabledExact)
}

func checkEnabledPath(path []string, enabled, enabledExact string) error {
	enabled = strings.TrimSpace(enabled)
	enabledExact = strings.TrimSpace(enabledExact)
	if enabled == "" && enabledExact == "" {
		return nil
	}

	allow := parseEnabledCommands(enabled)
	exactAllow := parseEnabledCommands(enabledExact)
	if enabled != "" && len(allow) == 0 {
		return usage("--enable-commands must contain at least one command or be empty")
	}
	if enabledExact != "" && len(exactAllow) == 0 {
		return usage("--enable-commands-exact must contain at least one command or be empty")
	}
	if allow["*"] || allow["all"] || exactAllow["*"] || exactAllow["all"] {
		return nil
	}

	if len(path) == 0 {
		return nil
	}
	if commandPathMatches(allow, path) || commandPathMatchesExact(exactAllow, path) {
		return nil
	}

	return usagef("command %q is not enabled (set --enable-commands or --enable-commands-exact to allow it)", strings.Join(path, " "))
}

func enforceDisabledCommands(kctx *kong.Context, disabled string) error {
	return checkDisabledPath(commandPath(kctx.Command()), disabled)
}

func checkDisabledPath(path []string, disabled string) error {
	disabled = strings.TrimSpace(disabled)
	if disabled == "" {
		return nil
	}
	deny := parseEnabledCommands(disabled)
	if len(deny) == 0 {
		return usage("--disable-commands must contain at least one command or be empty")
	}
	if len(path) == 0 {
		return nil
	}
	if commandPathMatches(deny, path) {
		return usagef("command %q is disabled (blocked by --disable-commands)", strings.Join(path, " "))
	}
	return nil
}

func parseEnabledCommands(value string) map[string]bool {
	out := map[string]bool{}
	for _, part := range strings.Split(value, ",") {
		part = strings.TrimSpace(strings.ToLower(part))
		if part == "" {
			continue
		}
		out[part] = true
	}
	return out
}

func commandPath(command string) []string {
	fields := strings.Fields(command)
	path := make([]string, 0, len(fields))
	for _, field := range fields {
		if strings.HasPrefix(field, "<") {
			break
		}
		path = append(path, strings.ToLower(field))
	}
	return path
}

func commandPathMatches(rules map[string]bool, path []string) bool {
	return matchCommandRules(rules, path, false)
}

func commandPathMatchesExact(rules map[string]bool, path []string) bool {
	return matchCommandRules(rules, path, true)
}

func matchCommandRules(rules map[string]bool, path []string, exact bool) bool {
	if rules["*"] || rules["all"] {
		return true
	}

	matches := func(parts []string) bool {
		if exact {
			return rules[strings.Join(parts, ".")]
		}
		for i := range parts {
			if rules[strings.Join(parts[:i+1], ".")] {
				return true
			}
		}
		return false
	}

	if matches(path) {
		return true
	}
	if alias := gmailSettingsAlias(path); alias != nil {
		return matches(alias)
	}
	if len(path) == 2 {
		for _, alias := range commandPathAliases(strings.Join(path, ".")) {
			if rules[alias] {
				return true
			}
		}
	}
	return false
}

func gmailSettingsAlias(path []string) []string {
	if len(path) < 2 || path[0] != "gmail" {
		return nil
	}
	rest := path[1:]
	if rest[0] == "settings" {
		if len(rest) == 1 {
			return nil
		}
		rest = rest[1:]
	}
	switch rest[0] {
	case "watch", "autoforward", "delegates", "filters", "forwarding", "sendas", "vacation":
		if path[1] == "settings" {
			return append([]string{"gmail"}, rest...)
		}
		return append([]string{"gmail", "settings"}, rest...)
	default:
		return nil
	}
}

func commandPathAliases(path string) []string {
	switch path {
	case "docs.page-layout":
		return []string{"docs.set-page-layout", "docs.page-setup"}
	default:
		return nil
	}
}
