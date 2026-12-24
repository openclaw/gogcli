//go:build !safety_profile

package cmd

import (
	"strings"
	"testing"
)

const deniedValuesProfile = `
name: denied
denied-values:
  gmail.thread.modify:
    add: [TRASH, SPAM]
    add-label: [TRASH, SPAM]
  gmail.messages.modify:
    add: [TRASH]
  calendar.create:
    send-updates: [all, externalOnly]
gmail:
  thread:
    modify: true
  messages:
    modify: true
  batch:
    modify: true
calendar:
  create: true
`

func threadModify(extra ...string) []string {
	return append([]string{"--json", "--dry-run", "--account", "a@b.com", "gmail", "thread", "modify", "t1"}, extra...)
}

func calendarCreate(extra ...string) []string {
	return append([]string{
		"--json", "--account", "a@b.com", "calendar", "create", "primary",
		"--summary", "x", "--from", "2026-11-01T10:00:00Z", "--to", "2026-11-01T11:00:00Z",
	}, extra...)
}

func requireDenied(t *testing.T, args []string, want string) {
	t.Helper()
	withBakedSafetyProfile(t, deniedValuesProfile)
	result := executeWithTestRuntime(t, args, nil)
	if result.err == nil {
		t.Fatalf("%v must be refused, got stdout=%q", args, result.stdout)
	}
	if got := result.err.Error(); !strings.Contains(got, want) {
		t.Fatalf("err = %q, want it to contain %q", got, want)
	}
	if code := ExitCode(result.err); code != 2 {
		t.Fatalf("exit code = %d, want 2 (err=%v)", code, result.err)
	}
}

func requireNotDenied(t *testing.T, args []string) {
	t.Helper()
	withBakedSafetyProfile(t, deniedValuesProfile)
	result := executeWithTestRuntime(t, args, nil)
	if result.err != nil && strings.Contains(result.err.Error(), "is denied") {
		t.Fatalf("%v must not be refused: %v", args, result.err)
	}
}

func TestDeniedValues_RefusesEverySpellingOfADeniedValue(t *testing.T) {
	for name, extra := range map[string][]string{
		"upper":       {"--add", "TRASH"},
		"lower":       {"--add", "trash"},
		"padded":      {"--add", " Trash "},
		"equals form": {"--add=trash"},
		"csv":         {"--add", "TRASH,INBOX"},
		"csv later":   {"--add", "INBOX, trash"},
		"repeated":    {"--add", "INBOX", "--add", "SPAM"},
		"add-label":   {"--add-label", "trash"},
	} {
		t.Run(name, func(t *testing.T) {
			requireDenied(t, threadModify(extra...), `is denied for "gmail thread modify" by baked safety profile "denied"`)
		})
	}
}

func TestDeniedValues_MessageNamesTheFlag(t *testing.T) {
	requireDenied(t, threadModify("--add", "  Trash  "), `flag --add is denied for "gmail thread modify" by baked safety profile "denied"`)
	requireDenied(t, threadModify("--add-label", "SPAM"), `flag --add-label is denied for "gmail thread modify" by baked safety profile "denied"`)
}

func TestDeniedValues_RefusesThroughCommandAliases(t *testing.T) {
	requireDenied(t, []string{"--json", "--dry-run", "--account", "a@b.com", "gmail", "thread", "edit", "t1", "--add", "TRASH"}, `for "gmail thread modify"`)
	requireDenied(t, []string{"--json", "--dry-run", "--account", "a@b.com", "gmail", "messages", "set", "m1", "--add", "TRASH"}, `for "gmail messages modify"`)
}

func TestDeniedValues_RefusesCalendarSendUpdates(t *testing.T) {
	for _, value := range []string{"all", "ALL", "externalOnly", "externalonly"} {
		t.Run(value, func(t *testing.T) {
			requireDenied(t, calendarCreate("--send-updates", value), `flag --send-updates is denied for "calendar create"`)
		})
	}
	requireDenied(t, calendarCreate("--send-updates", "all"), `is denied for "calendar create"`)
}

func TestDeniedValues_AllowsOtherValues(t *testing.T) {
	requireNotDenied(t, threadModify("--add", "INBOX"))
	requireNotDenied(t, threadModify("--add", "INBOX", "--remove", "TRASH"))
	requireNotDenied(t, threadModify("--remove", "TRASH"))
	requireNotDenied(t, threadModify("--add-label", "Label_1"))
	requireNotDenied(t, calendarCreate("--send-updates", "none"))
	requireNotDenied(t, calendarCreate())
}

func TestDeniedValues_MatchesWholeValuesOnly(t *testing.T) {
	requireNotDenied(t, threadModify("--add", "TRASHCAN"))
	requireNotDenied(t, threadModify("--add", "NOT-SPAM"))
}

func TestDeniedValues_MatchesADeniedValueContainingAComma(t *testing.T) {
	withBakedSafetyProfile(t, `
name: denied
denied-values:
  gmail.thread.modify:
    add-label: ["Archive, Old"]
gmail:
  thread:
    modify: true
`)
	result := executeWithTestRuntime(t, threadModify("--add-label", "archive, old"), nil)
	if result.err == nil || !strings.Contains(result.err.Error(), `flag --add-label is denied`) {
		t.Fatalf("a denied value containing a comma must be refused, got err=%v stdout=%q", result.err, result.stdout)
	}
}

func TestDeniedValues_InertOnOtherCommands(t *testing.T) {
	requireNotDenied(t, []string{
		"--json", "--account", "a@b.com", "gmail", "batch", "modify", "m1", "--add", "TRASH",
	})
}

func TestDeniedValues_IgnoredWithoutBakedProfile(t *testing.T) {
	result := executeWithTestRuntime(t, threadModify("--add", "TRASH"), nil)
	if result.err != nil && strings.Contains(result.err.Error(), "is denied") {
		t.Fatalf("denied value applied without a baked profile: %v", result.err)
	}
}

func TestDeniedValues_NonexistentPathRefusesToRun(t *testing.T) {
	withBakedSafetyProfile(t, `
name: denied
denied-values:
  gmail.thread.mdoify:
    add: [TRASH]
gmail:
  thread:
    modify: true
`)
	result := executeWithTestRuntime(t, threadModify("--add", "INBOX"), nil)
	if result.err == nil {
		t.Fatalf("a misspelled command path must fail, got stdout=%q", result.stdout)
	}
	if !strings.Contains(result.err.Error(), "denies values for 1 flag(s) but only 0 exist") {
		t.Fatalf("err = %v", result.err)
	}
	if code := ExitCode(result.err); code != 2 {
		t.Fatalf("exit code = %d, want 2", code)
	}
}

func TestDeniedValues_NonexistentFlagRefusesToRun(t *testing.T) {
	withBakedSafetyProfile(t, `
name: denied
denied-values:
  gmail.thread.modify:
    ad: [TRASH]
gmail:
  thread:
    modify: true
`)
	result := executeWithTestRuntime(t, threadModify("--add", "INBOX"), nil)
	if result.err == nil {
		t.Fatalf("a misspelled flag must fail, got stdout=%q", result.stdout)
	}
	if !strings.Contains(result.err.Error(), "denies values for 1 flag(s) but only 0 exist") {
		t.Fatalf("err = %v", result.err)
	}
}

func TestDeniedValues_RootFlagRefusesToRun(t *testing.T) {
	withBakedSafetyProfile(t, `
name: denied
denied-values:
  gmail.thread.modify:
    account: [a@b.com]
gmail:
  thread:
    modify: true
`)
	result := executeWithTestRuntime(t, threadModify("--add", "INBOX"), nil)
	if result.err == nil {
		t.Fatalf("a rule on a flag the command does not declare must fail, got stdout=%q", result.stdout)
	}
	if !strings.Contains(result.err.Error(), "denies values for 1 flag(s) but only 0 exist") {
		t.Fatalf("err = %v", result.err)
	}
}

func TestDeniedValues_BooleanFlagRefusesToRun(t *testing.T) {
	// Quoted: an unquoted YAML boolean is rejected at parse time, and the failure
	// under test is the flag type rather than the value type.
	withBakedSafetyProfile(t, `
name: denied
denied-values:
  calendar.create:
    all-day: ["true"]
calendar:
  create: true
`)
	result := executeWithTestRuntime(t, calendarCreate(), nil)
	if result.err == nil {
		t.Fatalf("a boolean flag cannot be denied by value, got stdout=%q", result.stdout)
	}
	if !strings.Contains(result.err.Error(), "only string and list flags can have denied values") {
		t.Fatalf("err = %v", result.err)
	}
}

func TestDeniedValues_ProfileWithoutRulesIsUnaffected(t *testing.T) {
	withBakedSafetyProfile(t, "name: plain\ngmail:\n  thread:\n    modify: true\n")
	result := executeWithTestRuntime(t, threadModify("--add", "TRASH"), nil)
	if result.err != nil && strings.Contains(result.err.Error(), "denied") {
		t.Fatalf("profile without denied-values refused a value: %v", result.err)
	}
}

func TestDeniedValues_AnyValueRefusesNonEmptyValues(t *testing.T) {
	const profile = `
name: denied
denied-values:
  gmail.thread.modify:
    add: ["*"]
gmail:
  thread:
    modify: true
`
	for _, extra := range [][]string{{"--add", "x"}, {"--add", " x "}, {"--add", ","}, {"--add", "INBOX", "--add", "x"}} {
		withBakedSafetyProfile(t, profile)
		result := executeWithTestRuntime(t, threadModify(extra...), nil)
		if result.err == nil || !strings.Contains(result.err.Error(), "is denied for \"gmail thread modify\"") {
			t.Fatalf("%v must be refused, got err=%v", extra, result.err)
		}
		if code := ExitCode(result.err); code != 2 {
			t.Fatalf("%v exit code = %d, want 2", extra, code)
		}
	}
	for _, extra := range [][]string{{"--add", ""}, {"--add", "  "}, {"--add="}} {
		withBakedSafetyProfile(t, profile)
		result := executeWithTestRuntime(t, threadModify(extra...), nil)
		if result.err == nil || ExitCode(result.err) != 2 {
			t.Fatalf("%v must be refused, got err=%v", extra, result.err)
		}
	}
	for _, extra := range [][]string{{"--remove", "x"}, nil} {
		withBakedSafetyProfile(t, profile)
		result := executeWithTestRuntime(t, threadModify(extra...), nil)
		if result.err != nil && strings.Contains(result.err.Error(), "is denied") {
			t.Fatalf("%v must not be refused: %v", extra, result.err)
		}
	}
}

func TestDeniedValues_AnyValueRefusesANonEmptyDefault(t *testing.T) {
	withBakedSafetyProfile(t, `
name: denied
denied-values:
  calendar.focus-time:
    auto-decline: ["*"]
calendar:
  focus-time: true
`)
	args := []string{"--json", "--dry-run", "--account", "a@b.com", "calendar", "focus-time", "--from", "2026-11-01T10:00:00Z", "--to", "2026-11-01T11:00:00Z"}
	result := executeWithTestRuntime(t, args, nil)
	if result.err == nil || !strings.Contains(result.err.Error(), `flag --auto-decline is denied for "calendar focus-time"`) {
		t.Fatalf("omitted --auto-decline defaults to all and must be refused, got err=%v stdout=%q", result.err, result.stdout)
	}
}
