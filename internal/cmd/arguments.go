package cmd

import (
	"regexp"
	"slices"
	"strings"

	"github.com/alecthomas/kong"
)

var emptyFlagValues = map[string][]string{
	"":                      {"enable-commands", "enable-commands-exact", "disable-commands"},
	"admin orgunits update": {"description"},
	"calendar update": {
		"summary", "from", "to", "description", "location", "attendees", "attachment",
		"rrule", "reminder", "event-color", "label", "focus-decline-message", "ooo-decline-message",
	},
	"calendar update-calendar": {"description", "location"},
	"chat messages send":       {"attach"},
	"contacts update": {
		"given", "family", "email", "phone", "org", "title", "url", "note", "address",
		"gender", "custom", "relation", "birthday", "notes",
	},
	"docs cell-update":            {"content"},
	"docs named-range replace":    {"text"},
	"gmail drafts create":         {"attach"},
	"gmail drafts reply":          {"attach"},
	"gmail drafts reply-all":      {"attach"},
	"gmail drafts update":         {"to", "cc", "bcc", "attach"},
	"gmail reply":                 {"attach"},
	"gmail reply-all":             {"attach"},
	"gmail send":                  {"attach", "body"},
	"gmail settings watch pull":   {"exclude-labels", "hook-token"},
	"gmail settings watch serve":  {"exclude-labels", "hook-token"},
	"gmail watch pull":            {"exclude-labels", "hook-token"},
	"gmail watch serve":           {"exclude-labels", "hook-token"},
	"send":                        {"attach", "body"},
	"sheets update-note":          {"note"},
	"slides create-from-markdown": {"mmdc"},
	"slides element alt-text":     {"title", "description"},
	"slides replace-slide":        {"notes"},
	"slides update-notes":         {"notes"},
	"tasks update":                {"title", "notes", "due"},
}

type argumentScan struct {
	args        []string
	globalErr   error
	node        *kong.Node
	help        bool
	home        string
	json, plain *bool
	err         error
}

func scanArguments(root *kong.Node, args []string) argumentScan {
	s := argumentScan{node: root}
	authIndex, addAuth := -1, false
	literal, position := false, 0
	for i := 0; i < len(args); i++ {
		arg := args[i]
		s.args = append(s.args, arg)
		if !literal {
			switch arg {
			case "--":
				literal = true
				continue
			case "--help", "-h":
				s.help = true
				continue
			case "help":
				if s.node == root && position == 0 {
					s.help = true
					continue
				}
			}
			if isOption(arg) {
				i += s.scanFlag(args[i:])
				continue
			}
			if child := commandChild(s.node, arg); child != nil {
				if s.node == root && child.Name == "auth" {
					authIndex = len(s.args) - 1
				}
				s.node = child
				position = 0
				continue
			}
			if authIndex >= 0 && s.node.Name == "auth" && position == 0 && strings.Contains(arg, "@") {
				s.node = commandChild(s.node, "add")
				addAuth = true
			}
		}
		if def := s.node.DefaultCmd; def != nil && def.Tag.Default == "withargs" {
			s.node = def
		}
		if strings.TrimSpace(arg) == "" && s.err == nil && s.node.Name != "__complete" {
			name := "argument"
			if n := len(s.node.Positional); n > 0 {
				name = s.node.Positional[min(position, n-1)].Name
			}
			s.err = usagef("empty %s: provide a nonblank value", name)
		}
		position++
	}
	if addAuth {
		s.args = slices.Insert(s.args, authIndex+1, "add")
	}
	switch {
	case s.help:
		s.err = nil
	case s.globalErr != nil:
		s.err = s.globalErr
	case s.err == nil && position < len(s.node.Positional):
		if arg := s.node.Positional[position]; arg.Required && !arg.HasDefault {
			s.err = usagef("missing <%s>: provide a value, using -- before positional arguments beginning with a dash", arg.Name)
		}
	}
	return s
}

func isOption(arg string) bool {
	return len(arg) > 1 && arg[0] == '-'
}

var longFlagName = regexp.MustCompile(`^--[A-Za-z][A-Za-z0-9-]*$`)

func startsFlag(node *kong.Node, arg string) bool {
	if !isOption(arg) {
		return false
	}
	name, _, _ := strings.Cut(arg, "=")
	if arg == "--" || longFlagName.MatchString(name) {
		return true
	}
	_, flag := commandFlag(node, name)
	return flag != nil
}

func (s *argumentScan) scanFlag(args []string) int {
	node := s.node
	if def := node.DefaultCmd; def != nil && def.Tag.Default == "withargs" {
		node = def
	}
	last := len(s.args) - 1
	name, value, attached := strings.Cut(args[0], "=")
	if !strings.HasPrefix(name, "--") {
		for len(name) > 2 {
			_, f := commandFlag(node, name[:2])
			if f == nil {
				return 0
			}
			if !f.IsBool() && !f.IsCounter() {
				name, value, attached = name[:2], name[2:], true
				break
			}
			s.recordOutputFlag(f.Name, true)
			name = "-" + name[2:]
		}
	}
	owner, flag := commandFlag(node, name)
	if flag == nil && name == "--fields" {
		s.args[last] = "--select" + strings.TrimPrefix(args[0], name)
		owner, flag = commandFlag(node, "--select")
	}
	if flag == nil {
		return 0
	}
	if flag.IsBool() || flag.IsCounter() {
		enabled := !attached || value == "1" || strings.EqualFold(value, boolTrue) || strings.EqualFold(value, "yes")
		s.recordOutputFlag(flag.Name, enabled)
		return 0
	}
	problem := &s.err
	if owner.Parent == nil {
		problem = &s.globalErr
	}
	missing := !attached && (len(args) < 2 || startsFlag(node, args[1]))
	if missing || (attached && !strings.HasPrefix(name, "--") && startsFlag(node, value)) {
		if *problem == nil {
			*problem = usagef("%s needs a value; use --%s=VALUE if the value looks like a flag", name, flag.Name)
		}
		return 0
	}
	consumed := 0
	if !attached {
		value, consumed = args[1], 1
		if isOption(value) {
			if strings.HasPrefix(name, "--") {
				s.args[last] += "="
			}
			s.args[last] += value
		} else {
			s.args = append(s.args, value)
		}
	}
	if flag.Name == "home" {
		s.home = value
	}
	if strings.TrimSpace(value) == "" && *problem == nil {
		allowed := emptyFlagValues[strings.Join(commandNodePath(owner), " ")]
		if !slices.Contains(allowed, flag.Name) {
			*problem = emptyOptionError(name, flag)
		}
	}
	return consumed
}

func (s *argumentScan) recordOutputFlag(name string, enabled bool) {
	switch name {
	case "json":
		s.json = &enabled
	case "plain":
		s.plain = &enabled
	}
}

func emptyOptionError(name string, flag *kong.Flag) error {
	switch flag.Name {
	case "batch":
		return usage("--batch requires a non-empty batch ID; omit --batch to submit immediately")
	case "account":
		return usagef("empty %s: specify an account or omit %s to use the default account", name, name)
	case "home":
		return usagef("empty %s: specify an absolute path or omit %s to use the default paths", name, name)
	}
	if flag.Required {
		return usagef("empty %s: provide a nonblank value", name)
	}
	return usagef("empty %s: provide a nonblank value or omit %s", name, name)
}
