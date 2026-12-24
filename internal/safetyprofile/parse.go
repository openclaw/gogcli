package safetyprofile

import (
	"fmt"
	"sort"
	"strings"

	"go.yaml.in/yaml/v3"
)

const literalAll = "all"

// anyValue as the sole entry of a denied-values list refuses every non-empty value.
const anyValue = "*"

// Parse validates the YAML form of a safety profile and returns the Profile
// the generator emits as code. Allow and deny lists are sorted and
// deduplicated; "all" / "*" entries on the allow side collapse into the
// AllowAll flag. Wildcards on the deny side or as a parent of a nested rule
// are rejected because they would be silent no-ops in the hashed runtime
// switch.
func Parse(raw string) (*Profile, error) {
	parsed, err := parseRaw(raw)
	if err != nil {
		return nil, err
	}
	out := &Profile{
		Name:     parsed.name,
		AllowAll: parsed.allow[literalAll] || parsed.allow["*"],
	}
	for name, value := range parsed.lockedFlags {
		out.LockedFlags = append(out.LockedFlags, LockedFlag{Name: name, Value: value})
	}
	sort.Slice(out.LockedFlags, func(i, j int) bool { return out.LockedFlags[i].Name < out.LockedFlags[j].Name })
	for path, flags := range parsed.deniedValues {
		for flag, values := range flags {
			rule := DeniedValue{Path: path, Flag: flag}
			for value := range values {
				rule.Values = append(rule.Values, value)
			}
			sort.Strings(rule.Values)
			out.DeniedValues = append(out.DeniedValues, rule)
		}
	}
	sort.Slice(out.DeniedValues, func(i, j int) bool {
		a, b := out.DeniedValues[i], out.DeniedValues[j]
		if a.Path != b.Path {
			return a.Path < b.Path
		}
		return a.Flag < b.Flag
	})
	for k := range parsed.allow {
		if k == literalAll || k == "*" {
			continue
		}
		out.AllowRules = append(out.AllowRules, k)
	}
	for k := range parsed.deny {
		out.DenyRules = append(out.DenyRules, k)
	}
	sort.Strings(out.AllowRules)
	sort.Strings(out.DenyRules)
	return out, nil
}

type rawProfile struct {
	name        string
	allow       map[string]bool
	deny        map[string]bool
	lockedFlags map[string]string
	// deniedValues maps a command path to a flag name to the set of refused values.
	deniedValues map[string]map[string]map[string]bool
}

func parseRaw(raw string) (*rawProfile, error) {
	var root map[string]any
	if err := yaml.Unmarshal([]byte(raw), &root); err != nil {
		return nil, err
	}

	profile := &rawProfile{
		name:         "unnamed",
		allow:        map[string]bool{},
		deny:         map[string]bool{},
		lockedFlags:  map[string]string{},
		deniedValues: map[string]map[string]map[string]bool{},
	}

	if rawName, present := root["name"]; present {
		name, ok := rawName.(string)
		if !ok || strings.TrimSpace(name) == "" {
			return nil, fmt.Errorf("name: expected non-empty string, got %T", rawName)
		}
		profile.name = strings.TrimSpace(name)
	}
	if err := addList(profile.allow, root["allow"]); err != nil {
		return nil, fmt.Errorf("allow: %w", err)
	}
	if err := addList(profile.deny, root["deny"]); err != nil {
		return nil, fmt.Errorf("deny: %w", err)
	}
	if err := addLockedFlags(profile.lockedFlags, root["locked-flags"]); err != nil {
		return nil, fmt.Errorf("locked-flags: %w", err)
	}
	if err := addDeniedValues(profile.deniedValues, root["denied-values"]); err != nil {
		return nil, fmt.Errorf("denied-values: %w", err)
	}

	for key, value := range root {
		switch key {
		case "name", "description", "allow", "deny", "locked-flags", "denied-values":
			continue
		}
		prefix := []string{key}
		if key == "aliases" {
			prefix = nil
		}
		if err := flatten(profile, prefix, value); err != nil {
			return nil, err
		}
	}

	if profile.deny[literalAll] || profile.deny["*"] {
		return nil, fmt.Errorf("deny: wildcards %q and %q are not allowed; list specific commands or remove the entry", literalAll, "*")
	}

	if len(profile.allow) == 0 && len(profile.deny) == 0 {
		return nil, fmt.Errorf("profile has no allow or deny entries")
	}
	return profile, nil
}

func addList(out map[string]bool, value any) error {
	if value == nil {
		return nil
	}
	items, ok := value.([]any)
	if !ok {
		return fmt.Errorf("expected list")
	}
	for _, item := range items {
		s, ok := item.(string)
		if !ok {
			return fmt.Errorf("expected string item")
		}
		rule := normalize(s)
		if rule != "" {
			out[rule] = true
		}
	}
	return nil
}

// addLockedFlags reads the locked-flags mapping of flag name to locked value. Values
// are rendered as the literal a flag parses, matching how Kong reads an envar.
func addLockedFlags(out map[string]string, value any) error {
	if value == nil {
		return nil
	}
	entries, ok := value.(map[string]any)
	if !ok {
		return fmt.Errorf("expected mapping of flag name to value")
	}
	for name, raw := range entries {
		flag := strings.TrimSpace(strings.ToLower(name))
		if flag == "" {
			return fmt.Errorf("empty flag name")
		}
		value, ok := raw.(bool)
		if !ok {
			return fmt.Errorf("%s: expected boolean value, got %T", flag, raw)
		}
		out[flag] = fmt.Sprintf("%t", value)
	}
	return nil
}

// addDeniedValues reads the denied-values mapping of command path to flag name to a
// list of refused values. Paths are normalized like command rules, flag names and
// values are lowercased and trimmed so the runtime compares case-insensitively.
// A list holding only "*" refuses any non-empty value of the flag.
func addDeniedValues(out map[string]map[string]map[string]bool, value any) error {
	if value == nil {
		return nil
	}
	commands, ok := value.(map[string]any)
	if !ok {
		return fmt.Errorf("expected mapping of command path to flags")
	}
	for rawPath, rawFlags := range commands {
		path := normalize(rawPath)
		if path == "" {
			return fmt.Errorf("empty command path")
		}
		if path == literalAll || path == "*" {
			return fmt.Errorf("%s: wildcard paths are not allowed; list specific commands", rawPath)
		}
		flags, ok := rawFlags.(map[string]any)
		if !ok {
			return fmt.Errorf("%s: expected mapping of flag name to list of values, got %T", path, rawFlags)
		}
		if len(flags) == 0 {
			return fmt.Errorf("%s: expected at least one flag", path)
		}
		for rawFlag, rawValues := range flags {
			flag := strings.TrimSpace(strings.ToLower(rawFlag))
			if flag == "" {
				return fmt.Errorf("%s: empty flag name", path)
			}
			items, ok := rawValues.([]any)
			if !ok {
				return fmt.Errorf("%s.%s: expected list of values, got %T", path, flag, rawValues)
			}
			if len(items) == 0 {
				return fmt.Errorf("%s.%s: expected at least one value", path, flag)
			}
			if out[path] == nil {
				out[path] = map[string]map[string]bool{}
			}
			if out[path][flag] == nil {
				out[path][flag] = map[string]bool{}
			}
			for _, item := range items {
				s, ok := item.(string)
				if !ok {
					return fmt.Errorf("%s.%s: expected string value, got %T", path, flag, item)
				}
				s = FoldValue(s)
				if s == "" {
					return fmt.Errorf("%s.%s: empty value", path, flag)
				}
				out[path][flag][s] = true
			}
			if out[path][flag][anyValue] && len(out[path][flag]) > 1 {
				return fmt.Errorf("%s.%s: %q denies every value and cannot be combined with others", path, flag, anyValue)
			}
		}
	}
	return nil
}

func flatten(profile *rawProfile, prefix []string, value any) error {
	switch typed := value.(type) {
	case bool:
		rule := normalize(strings.Join(prefix, "."))
		if rule == "" {
			return fmt.Errorf("empty safety profile command path")
		}
		if typed {
			profile.allow[rule] = true
		} else {
			profile.deny[rule] = true
		}
		return nil
	case map[string]any:
		if len(prefix) > 0 {
			root := normalize(prefix[0])
			if root == literalAll || root == "*" {
				return fmt.Errorf("safety profile rules cannot be nested under wildcard %q at %q; list specific commands", prefix[0], strings.Join(prefix, "."))
			}
		}
		for key, child := range typed {
			next := append(append([]string{}, prefix...), key)
			if err := flatten(profile, next, child); err != nil {
				return err
			}
		}
		return nil
	default:
		return fmt.Errorf("unsupported safety profile value at %q", strings.Join(prefix, "."))
	}
}

func normalize(rule string) string {
	rule = strings.TrimSpace(strings.ToLower(rule))
	rule = strings.ReplaceAll(rule, " ", ".")
	rule = strings.Trim(rule, ".")
	return rule
}
