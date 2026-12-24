//go:build !safety_profile

package cmd

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func TestMCPNamedMutationsApplyBakedProfile(t *testing.T) {
	withBakedSafetyProfile(t, deniedValuesProfile)
	cmd, _ := allMCPActionGrants("calendar_move_event")
	if len(mcpEnabledTools(cmd, &RootFlags{})) > 0 {
		t.Fatal("profile-denied tool listed")
	}
	cmd, _ = allMCPActionGrants("calendar_create_event")
	tools := mcpEnabledTools(cmd, &RootFlags{})
	if len(tools) != 1 {
		t.Fatal("allowed tool missing")
	}
	schema, err := json.Marshal(newMCPTool(tools[0]).InputSchema)
	if err != nil || strings.Contains(string(schema), "externalOnly") || strings.Contains(string(schema), `"all"`) {
		t.Fatal("denied notification modes advertised", string(schema))
	}
	fields := namedCreateInput()
	fields["send_updates"] = "all"
	command, err := tools[0].BuildArgs(mcpGmailRequest(tools[0].Name, fields))
	if err != nil {
		t.Fatal(err)
	}
	result := executeWithTestRuntime(t, append([]string{"--mcp-mutation", "--json", "--dry-run", "--account", "fixture@example.invalid"}, command...), nil)
	if result.err == nil || !strings.Contains(result.err.Error(), "is denied") || !strings.Contains(result.stdout, `"outcome":"not_attempted"`) {
		t.Fatalf("%v %s", result.err, result.stdout)
	}
}

func TestMCPNamedActionsRejectLockedSideEffects(t *testing.T) {
	for _, tc := range []struct{ flag, action string }{
		{"with-zoom", "calendar_create_event"}, {"regenerate-zoom", "calendar_update_event"}, {"remove-zoom", "calendar_update_event"}, {"with-meet", "calendar_create_event"}, {"trash", "gmail_create_filter"},
	} {
		t.Run(tc.flag, func(t *testing.T) {
			withBakedSafetyProfile(t, "name: test\nlocked-flags:\n  "+tc.flag+": true\ncalendar:\n  create: true\n  update: true\ngmail:\n  settings:\n    filters:\n      create: true\n")
			cmd, _ := allMCPActionGrants(tc.action)
			if hasMCPTool(mcpEnabledTools(cmd, &RootFlags{}), tc.action) {
				t.Fatal("locked side effect enabled")
			}
		})
	}
}

func TestMCPNamedExplicitFalseCannotOverrideLocks(t *testing.T) {
	withBakedSafetyProfile(t, `name: locks
locked-flags:
  archive: true
  no-reminders: true
  mark-read: false
gmail:
  settings:
    filters:
      create: true
calendar:
  update: true
`)
	tool := mcpGmailCreateFilterTool()
	schema, err := json.Marshal(newMCPTool(tool).InputSchema.Properties["archive"])
	if err != nil || !strings.Contains(string(schema), `"enum":[true]`) {
		t.Fatal(string(schema), err)
	}
	for key, value := range map[string]bool{"archive": false, "mark_read": true} {
		fields := map[string]any{"subject": "fixture", "star": true, key: value}
		if _, err = tool.BuildArgs(mcpGmailRequest(tool.Name, fields)); err == nil {
			t.Fatal("conflicting value accepted", key)
		}
	}
	cmd, _ := allMCPActionGrants("calendar_update_event")
	tool = mcpEnabledTools(cmd, &RootFlags{})[0]
	fields := map[string]any{"event_id": "e1", "summary": "fixture", "no_reminders": false}
	if _, err = tool.BuildArgs(mcpGmailRequest(tool.Name, fields)); err == nil {
		t.Fatal("conflicting reminder change accepted")
	}
}

func TestMCPNamedEffectiveBooleanDefaults(t *testing.T) {
	withBakedSafetyProfile(t, `name: locked
locked-flags:
  all-day: true
  archive: true
  with-zoom: false
calendar:
  create: true
  update: true
gmail:
  settings:
    filters:
      create: true
`)
	for _, tc := range []struct {
		name, flag string
		fields     map[string]any
	}{
		{"calendar_create_event", "--all-day", map[string]any{"summary": "fixture", "start": "2027-01-01", "end": "2027-01-02"}},
		{"gmail_create_filter", "--archive", map[string]any{"subject": "fixture"}},
	} {
		cmd, _ := allMCPActionGrants(tc.name)
		tool := mcpEnabledTools(cmd, &RootFlags{})[0]
		args, err := tool.BuildArgs(mcpGmailRequest(tool.Name, tc.fields))
		if err != nil || !strings.Contains(strings.Join(args, " "), tc.flag) {
			t.Fatal(tc.name, args, err)
		}
	}
	cmd, _ := allMCPActionGrants("calendar_update_event")
	if len(mcpEnabledTools(cmd, &RootFlags{})) != 0 {
		t.Fatal("presence-based conference mutation enabled by a lock")
	}
}

func TestMCPNamedDiscoveryExcludesBlockedInputs(t *testing.T) {
	withBakedSafetyProfile(t, `name: restricted
locked-flags:
  no-reminders: false
denied-values:
  calendar.create:
    attendees: ["*"]
    summary: ["*"]
  calendar.update:
    attendees: ["*"]
    event-color: ["2"]
  gmail.filters.create:
    add-label: ["*"]
calendar:
  create: true
  update: true
gmail:
  settings:
    filters:
      create: true
`)
	cmd, _ := allMCPActionGrants("calendar_create_event")
	if len(mcpEnabledTools(cmd, &RootFlags{})) != 0 {
		t.Fatal("required summary denied, but tool listed")
	}
	for name, keys := range map[string][]string{"calendar_update_event": {"no_reminders", "attendees"}, "gmail_create_filter": {"add_labels"}} {
		cmd, _ = allMCPActionGrants(name)
		tool := mcpEnabledTools(cmd, &RootFlags{})[0]
		props := newMCPTool(tool).InputSchema.Properties
		for _, key := range keys {
			if _, ok := props[key]; ok {
				t.Error("advertised blocked field", key)
			}
			if mcpCheckKnownArguments(mcpGmailRequest(name, map[string]any{key: false}), tool) == nil {
				t.Error("admitted blocked field", key)
			}
		}
		if name == "calendar_update_event" {
			color, _ := json.Marshal(props["color"])
			if strings.Contains(string(color), `"2"`) {
				t.Error("advertised denied color", string(color))
			}
		}
	}
}

func TestMCPNamedLockedAllDayRequiresBothTimes(t *testing.T) {
	for _, value := range []string{"true", "false"} {
		t.Run(value, func(t *testing.T) {
			withBakedSafetyProfile(t, "name: locked\nlocked-flags:\n  all-day: "+value+"\ncalendar:\n  update: true\n")
			cmd, _ := allMCPActionGrants("calendar_update_event")
			tool := mcpEnabledTools(cmd, &RootFlags{})[0]
			required := newMCPTool(tool).InputSchema.Required
			if !slices.Contains(required, "start") || !slices.Contains(required, "end") {
				t.Fatal(required)
			}
			if _, err := tool.BuildArgs(mcpGmailRequest(tool.Name, map[string]any{"event_id": "fixture", "summary": "changed"})); err == nil {
				t.Fatal("omitted locked times accepted")
			}
		})
	}
}
