//go:build !safety_profile

package cmd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openclaw/gogcli/internal/safetyprofile"
)

func withBakedSafetyProfile(t *testing.T, raw string) {
	t.Helper()
	profile, err := safetyprofile.Parse(raw)
	if err != nil {
		t.Fatalf("safetyprofile.Parse: %v", err)
	}
	allow := make(map[string]bool, len(profile.AllowRules))
	for _, r := range profile.AllowRules {
		allow[r] = true
	}
	deny := make(map[string]bool, len(profile.DenyRules))
	for _, r := range profile.DenyRules {
		deny[r] = true
	}
	prev := bakedSafetyTestProfile
	bakedSafetyTestProfile.enabled = true
	bakedSafetyTestProfile.name = profile.Name
	bakedSafetyTestProfile.allowAll = profile.AllowAll
	bakedSafetyTestProfile.hasAllowRules = profile.AllowAll || len(profile.AllowRules) > 0
	bakedSafetyTestProfile.allow = allow
	bakedSafetyTestProfile.deny = deny
	locked := make(map[string]string, len(profile.LockedFlags))
	for _, f := range profile.LockedFlags {
		locked[f.Name] = f.Value
	}
	bakedSafetyTestProfile.lockedFlags = locked
	denied := make(map[string]map[string][]string, len(profile.DeniedValues))
	for _, rule := range profile.DeniedValues {
		if denied[rule.Path] == nil {
			denied[rule.Path] = map[string][]string{}
		}
		denied[rule.Path][rule.Flag] = rule.Values
	}
	bakedSafetyTestProfile.deniedValues = denied
	t.Cleanup(func() { bakedSafetyTestProfile = prev })
}

func TestSafetyProfileHashAgreement(t *testing.T) {
	cases := []struct {
		path []string
		rule string
	}{
		{[]string{"version"}, "version"},
		{[]string{"gmail", "send"}, "gmail.send"},
		{[]string{"gmail", "drafts", "send"}, "gmail.drafts.send"},
		{[]string{"gmail", "drafts", "create"}, "gmail.drafts.create"},
		{[]string{"calendar", "alias", "set"}, "calendar.alias.set"},
		{[]string{"a"}, "a"},
	}
	for _, c := range cases {
		runtime := bakedSafetyHashPath(c.path)
		codegen := safetyprofile.HashRule(c.rule)
		if runtime != codegen {
			t.Fatalf("hash mismatch for %v / %q: runtime=%#x codegen=%#x", c.path, c.rule, runtime, codegen)
		}
	}
}

// The generated denied-value switch is keyed by DeniedValueKey hashes, and the runtime
// looks values up with bakedSafetyDeniedValueHash, so the two must agree exactly.
func TestSafetyProfileDeniedValueHashAgreement(t *testing.T) {
	cases := []struct {
		path        []string
		flag, value string
	}{
		{[]string{"gmail", "thread", "modify"}, "add", "trash"},
		{[]string{"calendar", "create"}, "send-updates", "all"},
		{[]string{"drive", "upload"}, "name", "private,report.txt"},
		{[]string{"drive", "upload"}, "name", "a.b"},
	}
	for _, c := range cases {
		runtime := bakedSafetyDeniedValueHash(c.path, c.flag, c.value)
		codegen := safetyprofile.HashRule(safetyprofile.DeniedValueKey(strings.Join(c.path, "."), c.flag, c.value))
		if runtime != codegen {
			t.Fatalf("hash mismatch for %v %s %q: runtime=%#x codegen=%#x", c.path, c.flag, c.value, runtime, codegen)
		}
	}
	// The value is set apart from the flag, so a rule for one flag cannot collide
	// with a rule for a dotted flag-and-value spelling of another.
	if bakedSafetyDeniedValueHash([]string{"a"}, "b", "c.d") == bakedSafetyDeniedValueHash([]string{"a", "b"}, "c", "d") {
		t.Fatalf("denied value keys for distinct rules must differ")
	}
}

func TestBakedSafetyProfileBlocksBeforeRuntimeAllowlist(t *testing.T) {
	setTestConfigHome(t)
	withBakedSafetyProfile(t, `
name: test
allow:
  - version
deny:
  - gmail.send
  - send
`)

	err := Execute([]string{"--enable-commands", "gmail.send", "gmail", "send", "--to", "a@example.com", "--subject", "S", "--body", "B"})
	if err == nil {
		t.Fatalf("expected baked safety profile block")
	}
	if got := err.Error(); !strings.Contains(got, "baked safety profile") || !strings.Contains(got, "gmail send") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestBakedSafetyProfileFailsClosed(t *testing.T) {
	setTestConfigHome(t)
	withBakedSafetyProfile(t, `
name: readonly
allow:
  - version
`)

	err := Execute([]string{"tasks", "list", "task-list-1"})
	if err == nil {
		t.Fatalf("expected fail-closed safety profile block")
	}
	if got := err.Error(); !strings.Contains(got, "not included") || !strings.Contains(got, "tasks list") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestBakedSafetyProfileAllowsListedCommand(t *testing.T) {
	setTestConfigHome(t)
	withBakedSafetyProfile(t, `
name: test
allow:
  - version
`)

	if err := Execute([]string{"version"}); err != nil {
		t.Fatalf("expected allowed command, got %v", err)
	}
}

func TestBakedSheetsBatchRequestRequiresExplicitPermission(t *testing.T) {
	setTestConfigHome(t)
	for _, test := range []struct {
		name    string
		profile string
		allow   bool
	}{
		{name: "parent", profile: "allow: [sheets]"},
		{name: "parent with deny", profile: "allow: [sheets]\ndeny: [sheets.delete-tab]"},
		{name: "deny only", profile: "deny: [sheets.delete-tab]"},
		{name: "wildcard with deny", profile: "allow: ['*']\ndeny: [sheets.delete-tab]"},
		{name: "unrestricted wildcard", profile: "allow: ['*']", allow: true},
		{name: "explicit", profile: "allow: [sheets.batch-request]\ndeny: [sheets.delete-tab]", allow: true},
		{name: "denied", profile: "allow: [sheets.batch-request]\ndeny: [sheets]"},
	} {
		t.Run(test.name, func(t *testing.T) {
			withBakedSafetyProfile(t, "name: batch-test\n"+test.profile+"\n")
			result := executeWithTestRuntime(t, []string{
				"--enable-commands", "sheets.batch-request", "--dry-run", "--force", "sheets", "batch-request", "sheet-1", "--requests-json", `[{"deleteSheet":{"sheetId":0}}]`,
			}, nil)
			if test.allow {
				if result.err != nil {
					t.Fatal(result.err)
				}
			} else if ExitCode(result.err) != 2 || !strings.Contains(result.err.Error(), "baked safety profile") {
				t.Fatalf("expected baked refusal despite runtime grant: %v", result.err)
			}
			profile, err := loadBakedSafetyProfile()
			if err != nil {
				t.Fatal(err)
			}
			if got := profile.allowsCommandPath([]string{"sheets", "batch-request"}); got != test.allow {
				t.Fatalf("visibility decision = %v, want %v", got, test.allow)
			}
		})
	}
}

func TestBundledSafetyProfilesClassifyCalendarUpdateCalendar(t *testing.T) {
	setTestConfigHome(t)

	// Unlisted leaves fail closed, so a new mutating command that is missing
	// from a bundled profile silently disappears from that shipped binary.
	// Calendar settings are recoverable (patch the previous values back), which
	// is the line agent-safe draws for create-calendar.
	cases := []struct {
		profile string
		allow   bool
	}{
		{profile: "agent-safe.yaml", allow: true},
		{profile: "readonly.yaml", allow: false},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.profile, func(t *testing.T) {
			raw, err := os.ReadFile(filepath.Join("..", "..", "safety-profiles", tc.profile))
			if err != nil {
				t.Fatalf("read %s: %v", tc.profile, err)
			}
			withBakedSafetyProfile(t, string(raw))
			profile, err := loadBakedSafetyProfile()
			if err != nil {
				t.Fatalf("loadBakedSafetyProfile: %v", err)
			}
			if got := profile.allowsCommandPath([]string{"calendar", "update-calendar"}); got != tc.allow {
				t.Fatalf("%s allows calendar update-calendar = %v, want %v", tc.profile, got, tc.allow)
			}
		})
	}
}

func TestReadonlySafetyProfileBlocksNestedMutations(t *testing.T) {
	setTestConfigHome(t)
	raw, err := os.ReadFile(filepath.Join("..", "..", "safety-profiles", "readonly.yaml"))
	if err != nil {
		t.Fatalf("read readonly profile: %v", err)
	}
	withBakedSafetyProfile(t, string(raw))

	tests := [][]string{
		{"gmail", "messages", "modify", "msg-1", "--add", "Label_1"},
		{"calendar", "alias", "set", "work", "abc123@group.calendar.google.com"},
		{"calendar", "alias", "unset", "work"},
	}
	for _, args := range tests {
		err := Execute(args)
		if err == nil {
			t.Fatalf("expected readonly profile block for %v", args)
		}
		if got := err.Error(); !strings.Contains(got, "baked safety profile") {
			t.Fatalf("unexpected error for %v: %v", args, err)
		}
	}
}

func TestBundledSafetyProfilesExposeAutomationSchema(t *testing.T) {
	setTestConfigHome(t)

	for _, profile := range []string{"agent-safe.yaml", "readonly.yaml"} {
		profile := profile
		t.Run(profile, func(t *testing.T) {
			raw, err := os.ReadFile(filepath.Join("..", "..", "safety-profiles", profile))
			if err != nil {
				t.Fatalf("read %s: %v", profile, err)
			}
			withBakedSafetyProfile(t, string(raw))

			out := captureStdout(t, func() {
				_ = captureStderr(t, func() {
					if err := Execute([]string{"schema"}); err != nil {
						t.Fatalf("Execute(schema): %v", err)
					}
				})
			})
			var doc schemaDoc
			if err := json.Unmarshal([]byte(out), &doc); err != nil {
				t.Fatalf("unmarshal schema: %v", err)
			}
			if !doc.Automation.Safety.BakedProfile.Enabled {
				t.Fatalf("expected baked profile metadata: %#v", doc.Automation.Safety.BakedProfile)
			}
			if doc.Automation.Safety.BakedProfile.Name != strings.TrimSuffix(profile, ".yaml") {
				t.Fatalf("profile name = %q", doc.Automation.Safety.BakedProfile.Name)
			}
		})
	}
}

func TestBundledSafetyProfilesAllowReadingButNotCreatingDocsSuggestions(t *testing.T) {
	setTestConfigHome(t)

	for _, profile := range []string{"agent-safe.yaml", "readonly.yaml"} {
		profile := profile
		t.Run(profile, func(t *testing.T) {
			raw, err := os.ReadFile(filepath.Join("..", "..", "safety-profiles", profile))
			if err != nil {
				t.Fatalf("read %s: %v", profile, err)
			}
			withBakedSafetyProfile(t, string(raw))

			out := captureStdout(t, func() {
				_ = captureStderr(t, func() {
					if err := Execute([]string{"docs", "suggestions", "list", "--help"}); err != nil {
						t.Fatalf("Execute: %v", err)
					}
				})
			})
			if !strings.Contains(out, "List pending text insertions and deletions") {
				t.Fatalf("expected docs suggestions help in %s profile, got: %q", profile, out)
			}
			if strings.Contains(out, "blocked by baked safety profile") {
				t.Fatalf("expected docs suggestions to be allowed by %s profile, got: %q", profile, out)
			}

			blockedErr := Execute([]string{"docs", "suggestions", "insert", "doc1", "text", "--index=1", "--revision=r1", "--dry-run"})
			if blockedErr == nil || !strings.Contains(blockedErr.Error(), `command "docs suggestions insert" is not included in baked safety profile`) {
				t.Fatalf("expected suggesting text to be blocked by %s profile, got: %v", profile, blockedErr)
			}
		})
	}
}

func TestReadonlySafetyProfileFiltersHelp(t *testing.T) {
	setTestConfigHome(t)
	raw, err := os.ReadFile(filepath.Join("..", "..", "safety-profiles", "readonly.yaml"))
	if err != nil {
		t.Fatalf("read readonly profile: %v", err)
	}
	withBakedSafetyProfile(t, string(raw))

	out := captureStdout(t, func() {
		_ = captureStderr(t, func() {
			if err := Execute([]string{"gmail", "messages", "--help"}); err != nil {
				t.Fatalf("Execute: %v", err)
			}
		})
	})
	if !strings.Contains(out, "\n  search") {
		t.Fatalf("expected search in filtered help, got: %q", out)
	}
	if strings.Contains(out, "\n  modify") {
		t.Fatalf("expected modify to be hidden from readonly help, got: %q", out)
	}
	if strings.Contains(out, "\nOrganize\n") {
		t.Fatalf("expected empty command group to be hidden from readonly help, got: %q", out)
	}

	out = captureStdout(t, func() {
		_ = captureStderr(t, func() {
			if err := Execute([]string{"calendar", "alias", "--help"}); err != nil {
				t.Fatalf("Execute: %v", err)
			}
		})
	})
	if !strings.Contains(out, "\n  list") {
		t.Fatalf("expected list in filtered help, got: %q", out)
	}
	if strings.Contains(out, "\n  set ") || strings.Contains(out, "\n  unset ") {
		t.Fatalf("expected alias writes to be hidden from readonly help, got: %q", out)
	}
}

func TestAgentSafeProfileFiltersHelp(t *testing.T) {
	setTestConfigHome(t)
	raw, err := os.ReadFile(filepath.Join("..", "..", "safety-profiles", "agent-safe.yaml"))
	if err != nil {
		t.Fatalf("read agent-safe profile: %v", err)
	}
	withBakedSafetyProfile(t, string(raw))

	out := captureStdout(t, func() {
		_ = captureStderr(t, func() {
			if err := Execute([]string{"gmail", "drafts", "--help"}); err != nil {
				t.Fatalf("Execute: %v", err)
			}
		})
	})
	// The drafts compose leaves must all be allowed: an unlisted leaf fails
	// closed, which would reject drafts reply/reply-all/forward in the
	// agent-safe build — the exact audience of those commands.
	for _, want := range []string{"\n  create", "\n  reply", "\n  reply-all", "\n  forward"} {
		if !strings.Contains(out, want) {
			t.Fatalf("expected %q in filtered agent-safe help, got: %q", want, out)
		}
	}
	if strings.Contains(out, "\n  send ") {
		t.Fatalf("expected send to be hidden from agent-safe help, got: %q", out)
	}

	blocked := captureStdout(t, func() {
		_ = captureStderr(t, func() {
			if err := Execute([]string{"gmail", "drafts", "send", "--help"}); err != nil {
				t.Fatalf("Execute: %v", err)
			}
		})
	})
	if !strings.Contains(blocked, `command "gmail drafts send" is blocked by baked safety profile "agent-safe"`) {
		t.Fatalf("expected blocked help message, got: %q", blocked)
	}
	if strings.Contains(blocked, "Send a draft") {
		t.Fatalf("expected blocked command docs to be hidden, got: %q", blocked)
	}
}

func TestSafetyProfileFiltersSchema(t *testing.T) {
	setTestConfigHome(t)
	raw, err := os.ReadFile(filepath.Join("..", "..", "safety-profiles", "agent-safe.yaml"))
	if err != nil {
		t.Fatalf("read agent-safe profile: %v", err)
	}
	withBakedSafetyProfile(t, string(raw))

	out := captureStdout(t, func() {
		_ = captureStderr(t, func() {
			if err := Execute([]string{"schema", "gmail drafts"}); err != nil {
				t.Fatalf("Execute: %v", err)
			}
		})
	})
	if !strings.Contains(out, `"name": "create"`) {
		t.Fatalf("expected create in filtered schema, got: %q", out)
	}
	if strings.Contains(out, `"name": "send"`) {
		t.Fatalf("expected send to be hidden from filtered schema, got: %q", out)
	}
}
