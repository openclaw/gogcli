package cmd

import (
	"bytes"
	"io"
	"strings"
	"testing"

	"github.com/alecthomas/kong"
	"github.com/muesli/termenv"
)

func TestHelpColorMode(t *testing.T) {
	for _, tc := range []struct {
		env  string
		args []string
		want string
	}{
		{"always", []string{"--plain"}, "always"},
		{"", []string{"--json"}, "never"},
		{"", []string{"--color", "always"}, "always"},
		{"", []string{"--color=never"}, "never"},
		{"", nil, "auto"},
	} {
		t.Setenv("GOG_COLOR", tc.env)
		if got := helpColorMode(tc.args); got != tc.want {
			t.Errorf("GOG_COLOR=%q args=%v: got %q, want %q", tc.env, tc.args, got, tc.want)
		}
	}
}

func TestInjectBuildLine(t *testing.T) {
	setTestVersion(t, "1.2.3", "abc", "")
	in := "Usage: gog\nFlags:\n"
	out := injectBuildLine(in)
	if !bytes.Contains([]byte(out), []byte("Build: 1.2.3 (abc)")) {
		t.Fatalf("build line missing: %q", out)
	}

	again := injectBuildLine(out)
	if again != out {
		t.Fatalf("injectBuildLine should be idempotent")
	}
}

func TestInjectAutomationHelp(t *testing.T) {
	type rootCmd struct {
		Foo struct{} `cmd:"" help:"foo"`
	}
	parser, err := kong.New(&rootCmd{}, kong.Writers(io.Discard, io.Discard))
	if err != nil {
		t.Fatalf("kong.New: %v", err)
	}

	in := "Usage: gog\nFlags:\n\nCommands:\n  foo\n"
	out := injectAutomationHelp(in, parser.Model.Node)
	if !strings.Contains(out, "\nAutomation:\n") ||
		!strings.Contains(out, `gog schema --json`) ||
		!strings.Contains(out, `gog gmail labels list --json --results-only`) ||
		!strings.Contains(out, `add --raw-query to drive search`) {
		t.Fatalf("automation help missing: %q", out)
	}
	if again := injectAutomationHelp(out, parser.Model.Node); again != out {
		t.Fatalf("injectAutomationHelp should be idempotent")
	}
}

func TestCompactAgentHelp(t *testing.T) {
	in := "Usage: gog <command>\nBuild: dev\n\nFlags:\n  --help\n\nAutomation:\n  recipe\n\nCommands:\n  gmail\n"
	out := compactAgentHelp(in)
	if !strings.Contains(out, "Usage: gog <command>") || !strings.Contains(out, "Automation:\n  recipe") {
		t.Fatalf("compact help missing contract: %q", out)
	}
	if strings.Contains(out, "Flags:") || strings.Contains(out, "Commands:") {
		t.Fatalf("compact help retained verbose sections: %q", out)
	}
}

func TestRewriteCommandSummaries(t *testing.T) {
	type fooCmd struct {
		Bar struct{} `cmd:"" help:"bar"`
	}
	root := &fooCmd{}
	parser, err := kong.New(root, kong.Writers(io.Discard, io.Discard))
	if err != nil {
		t.Fatalf("kong.New: %v", err)
	}
	ctx, err := parser.Parse([]string{"bar"})
	if err != nil {
		t.Fatalf("parse: %v", err)
	}

	in := "Commands:\n  bar do-thing\n"
	out := rewriteCommandSummaries(in, ctx.Selected())
	if out == in || !bytes.Contains([]byte(out), []byte("  do-thing")) {
		t.Fatalf("unexpected rewrite: %q", out)
	}
}

func TestColorizeCommandSummaryLine(t *testing.T) {
	line := "  foo [flags]"
	out := colorizeCommandSummaryLine(line, func(s string) string { return "<" + s + ">" }, func(s string) string { return "[" + s + "]" })
	if out == line {
		t.Fatalf("expected colorized output")
	}
}

func TestGuessColumnsEnv(t *testing.T) {
	t.Setenv("COLUMNS", "123")
	if got := guessColumns(&bytes.Buffer{}); got != 123 {
		t.Fatalf("expected 123, got %d", got)
	}
}

func TestHelpProfile(t *testing.T) {
	if got := helpProfile(io.Discard, "never"); got != termenv.Ascii {
		t.Fatalf("expected ascii profile")
	}
}

func TestHelpProfileNoColorEnv(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	if got := helpProfile(io.Discard, "always"); got != termenv.Ascii {
		t.Fatalf("expected ascii profile with NO_COLOR")
	}
}

func TestHelpProfileAlways(t *testing.T) {
	unsetEnv(t, "NO_COLOR")
	unsetEnv(t, "CLICOLOR")
	unsetEnv(t, "CLICOLOR_FORCE")
	if got := helpProfile(io.Discard, "always"); got != termenv.TrueColor {
		t.Fatalf("expected truecolor profile")
	}
}

func TestHelpOptionsEnv(t *testing.T) {
	t.Setenv("GOG_HELP", "full")
	if opts := helpOptions(); opts.NoExpandSubcommands {
		t.Fatalf("expected full help to expand subcommands")
	}
}

func TestHelpProfileAutoDefault(t *testing.T) {
	t.Setenv("NO_COLOR", "")

	if got := helpProfile(io.Discard, ""); got != termenv.Ascii {
		t.Fatalf("expected ascii profile for auto, got %v", got)
	}
}

func TestColorizeHelp(t *testing.T) {
	in := "Usage: gog\nFlags:\nArguments:\nAutomation:\nBuild: dev\nConfig:\nRead\nCommands:\n  foo [flags]\n    does thing\n"
	if out := colorizeHelp(in, termenv.Ascii); out != in {
		t.Fatalf("unexpected ASCII help: %q", out)
	}
	if out := colorizeHelp(in, termenv.TrueColor); out == in {
		t.Fatal("expected colorized output")
	}
}

func TestColorizeCommandSummaryLineEdges(t *testing.T) {
	mark := func(s string) string { return "[" + s + "]" }
	for _, line := range []string{"foo [flags]", "  ", "   arg"} {
		if got := colorizeCommandSummaryLine(line, mark, mark); got != line {
			t.Errorf("changed %q to %q", line, got)
		}
	}
}

func TestRemoveEmptyCommandGroups(t *testing.T) {
	in := "Read\n  search [flags]\n    Search\n\nOrganize\n"
	out := removeEmptyCommandGroups(in)
	if strings.Contains(out, "Organize") {
		t.Fatalf("expected empty group removed, got: %q", out)
	}
	if !strings.Contains(out, "Read") || !strings.Contains(out, "search") {
		t.Fatalf("expected non-empty group retained, got: %q", out)
	}
}
