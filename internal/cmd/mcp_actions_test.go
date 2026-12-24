package cmd

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/openclaw/gogcli/internal/config"
)

func allMCPActionGrants(name string) (McpCmd, config.MCPPolicy) {
	return McpCmd{AllowTool: []string{name}, AllowWrite: true, AllowCalendarNotify: true, AllowCalendarDelete: true, AllowGmailSettingsDelete: true}, config.MCPPolicy{AllowTools: []string{name}, AllowWrite: true, AllowNamedActions: true, AllowCalendarNotify: true, AllowCalendarDelete: true, AllowGmailSettingsDelete: true}
}

func TestMCPNamedActionsRequireIndependentExactGrants(t *testing.T) {
	flags := &RootFlags{Force: true}
	for _, tool := range mcpNamedActions() {
		name := tool.Name
		t.Run(name, func(t *testing.T) {
			cmd, policy := allMCPActionGrants(name)
			check := func(c McpCmd, p config.MCPPolicy, f *RootFlags, want bool) {
				t.Helper()
				tools, err := mcpEnabledToolsWithPolicy(c, f, p)
				if hasMCPTool(tools, name) != want || (want && (err != nil || len(tools) != 1)) {
					t.Fatalf("tools=%v err=%v cmd=%+v policy=%+v", toolNames(tools), err, c, p)
				}
			}
			check(cmd, policy, flags, true)
			if tools := mcpEnabledTools(cmd, flags); len(tools) != 1 || tools[0].Name != name {
				t.Fatalf("expected exactly %s", name)
			}
			check(cmd, policy, &RootFlags{Force: true, ReadOnly: true}, false)
			check(cmd, policy, &RootFlags{Force: true, DisableCommands: strings.Join(tool.CommandPath, ".")}, false)
			for _, sel := range []string{"", "*", "all", "read", "write", tool.Service, tool.Service + ".*", tool.Service + "_*", strings.ToUpper(name), name[:len(name)-1]} {
				c, p := cmd, policy
				c.AllowTool = []string{sel}
				if sel == "" {
					c.AllowTool = nil
				}
				p.AllowTools = c.AllowTool
				check(c, policy, flags, false)
				check(cmd, p, flags, false)
				if hasMCPTool(mcpEnabledTools(c, flags), name) {
					t.Errorf("runtime %q exposed action", sel)
				}
			}
			c := cmd
			c.AllowWrite = false
			check(c, policy, flags, false)
			p := policy
			p.AllowNamedActions = false
			check(cmd, p, flags, false)
			p = policy
			p.AllowWrite = false
			check(cmd, p, flags, false)
			c = cmd
			c.supplied = func(key string) bool { return key != "allow-write" }
			check(c, policy, flags, false)
			c = cmd
			p = policy
			switch tool.Capability {
			case mcpCapabilityCalendarNotify:
				c.AllowCalendarNotify = false
				p.AllowCalendarNotify = false
			case mcpCapabilityCalendarDelete:
				c.AllowCalendarDelete = false
				p.AllowCalendarDelete = false
			case mcpCapabilityGmailSettingsDelete:
				c.AllowGmailSettingsDelete = false
				p.AllowGmailSettingsDelete = false
			default:
				return
			}
			check(c, policy, flags, false)
			check(cmd, p, flags, false)
			c = cmd
			c.AllowCalendarNotify = false
			c.AllowGmailSettingsDelete = false
			c.AllowCalendarDelete = false
			check(c, p, flags, false)
			if tool.Capability != mcpCapabilityCalendarNotify {
				check(cmd, policy, &RootFlags{DryRun: true}, false)
				c = cmd
				c.supplied = func(key string) bool { return key != "force" }
				check(c, policy, flags, false)
			}
		})
	}
}

func TestMCPNamedActionsPolicyFiles(t *testing.T) {
	for _, accountPolicy := range []bool{false, true} {
		for _, tc := range []struct {
			selector, extra string
			enabled         bool
		}{
			{"*", "", false},
			{"all", "", false},
			{"gmail.*", "", false},
			{"gmail", "", false},
			{"write", "", false},
			{"gmail_rename_label", "", false},
			{"*", `,"allow_named_actions":true`, false},
			{"gmail_rename_label", `,"allow_named_actions":true`, true},
		} {
			home := t.TempDir()
			layout, err := config.NewResolver(config.Env{HomeOverride: home}, config.UserDirs{}).Resolve(config.PathKindConfig)
			if err != nil {
				t.Fatal(err)
			}
			policy := fmt.Sprintf(`{"allow_tools":["gmail_create_label",%q],"allow_write":true,"allow_gmail_send":true,"allow_gmail_delete":true%s}`, tc.selector, tc.extra)
			if accountPolicy {
				policy = `{"allow_tools":["*"],"allow_write":true,"accounts":{"legacy@example.com":` + policy + `}}`
			}
			if err = os.MkdirAll(layout.ConfigDir, 0o700); err != nil {
				t.Fatal(err)
			}
			if err = os.WriteFile(layout.ConfigPath(), []byte(`{"mcp":`+policy+`}`), 0o600); err != nil {
				t.Fatal(err)
			}
			args := []string{"--home", home, "--account", "legacy@example.com", "mcp", "--list-tools", "--allow-tool=gmail_create_label,gmail_rename_label"}
			for _, write := range []bool{false, true} {
				if write {
					args = append(args, "--allow-write")
				}
				got := executeWithTestRuntime(t, args, nil)
				if got.err != nil || !strings.Contains(got.stdout, "gmail_create_label") || strings.Contains(got.stdout, "gmail_rename_label") != (write && tc.enabled) {
					t.Fatalf("%s: %v %s", policy, got.err, got.stdout)
				}
			}
		}
	}
}

func TestMCPNamedCalendarNotificationSchema(t *testing.T) {
	for _, granted := range []bool{false, true} {
		c, p := allMCPActionGrants("calendar_create_event")
		c.AllowCalendarNotify = granted
		tools, err := mcpEnabledToolsWithPolicy(c, &RootFlags{DryRun: true}, p)
		if err != nil || len(tools) != 1 {
			t.Fatal(err)
		}
		spec := tools[0]
		schema, err := json.Marshal(newMCPTool(spec).InputSchema)
		if err != nil || !strings.Contains(spec.Description, "Dry run only") || strings.Contains(string(schema), "externalOnly") != granted || strings.Contains(string(schema), "attendees") != granted {
			t.Fatal(err, string(schema))
		}
		if !granted {
			rt := &mcpToolRuntime{budget: 4096, calls: make(chan struct{}, 1)}
			for _, args := range []map[string]any{{"send_updates": "all"}, {"send_updates": "externalOnly"}, {"attendees": []string{"guest@example.invalid"}}, {"force": true}, {"send_updates": " ALL "}} {
				got := rt.runSpecial(t.Context(), spec, mcpGmailRequest(spec.Name, args))
				if !got.IsError || strings.Contains(mcpResultText(got), "launch_failed") {
					t.Fatal(got)
				}
			}
		}
	}
}

func TestMCPNamedFilterLabelAndCalendarGuestLimits(t *testing.T) {
	filter := mcpGmailCreateFilterTool()
	for _, labels := range [][]string{{"Label_1", "Label_2"}, {"one,two"}, {"TRASH"}} {
		if _, err := filter.BuildArgs(mcpGmailRequest(filter.Name, map[string]any{"subject": "fixture", "add_labels": labels})); err == nil {
			t.Errorf("accepted %v", labels)
		}
	}
	if _, err := filter.BuildArgs(mcpGmailRequest(filter.Name, map[string]any{"subject": "fixture", "add_labels": []string{"Label_1"}, "star": true})); err != nil {
		t.Fatal(err)
	}
	cmd, _ := allMCPActionGrants("calendar_update_event")
	tool := mcpEnabledTools(cmd, &RootFlags{})[0]
	for _, clearGuests := range []bool{false, true} {
		fields := map[string]any{"event_id": "fixture", "summary": "hello"}
		if clearGuests {
			fields["attendees"] = []any{}
		}
		args, err := tool.BuildArgs(mcpGmailRequest(tool.Name, fields))
		if err != nil || strings.Contains(strings.Join(args, " "), "--attendees=") != clearGuests {
			t.Fatalf("clearGuests=%v args=%q err=%v", clearGuests, args, err)
		}
	}
}

func TestMCPNamedUpdateClearFields(t *testing.T) {
	cmd, _ := allMCPActionGrants("calendar_update_event")
	tool := mcpEnabledTools(cmd, &RootFlags{})[0]
	fields := map[string]any{"event_id": "fixture", "summary": "", "location": "", "description": ""}
	args, err := tool.BuildArgs(mcpGmailRequest(tool.Name, fields))
	if err != nil {
		t.Fatal(err)
	}
	fields["color"] = ""
	if _, e := tool.BuildArgs(mcpGmailRequest(tool.Name, fields)); e == nil {
		t.Fatal("accepted an unsupported color reset")
	}
	for _, key := range []string{"summary", "location", "description"} {
		if !strings.Contains(strings.Join(args, " "), "--"+key+"= ") {
			t.Fatalf("lost clear %s: %q", key, args)
		}
	}
}

func TestMCPNamedAllDayChangeNeedsBothTimes(t *testing.T) {
	cmd, _ := allMCPActionGrants("calendar_update_event")
	tool := mcpEnabledTools(cmd, &RootFlags{})[0]
	for _, allDay := range []bool{false, true} {
		fields := map[string]any{"event_id": "e1", "summary": "New title", "all_day": allDay}
		start, end := "2027-01-01", "2027-01-02"
		if !allDay {
			start += "T09:00:00Z"
			end += "T09:00:00Z"
		}
		for _, key := range []string{"start", "end"} {
			if _, err := tool.BuildArgs(mcpGmailRequest(tool.Name, fields)); err == nil {
				t.Fatal("accepted missing", key)
			}
			if key == "start" {
				fields[key] = start
			} else {
				fields[key] = end
			}
		}
		args, err := tool.BuildArgs(mcpGmailRequest(tool.Name, fields))
		if err != nil || !strings.Contains(strings.Join(args, " "), "--all-day") {
			t.Fatalf("missing all-day change: %v %v", args, err)
		}
	}
}

func TestMCPNamedRespondRequiresPrimary(t *testing.T) {
	cmd, _ := allMCPActionGrants("calendar_respond")
	tool := mcpEnabledTools(cmd, &RootFlags{})[0]
	if _, err := tool.BuildArgs(mcpGmailRequest(tool.Name, map[string]any{"event_id": "e1", "status": "accepted", "calendar_id": "other@example.invalid"})); err == nil {
		t.Fatal("delegated RSVP permitted")
	}
	cmd, _ = allMCPActionGrants("calendar_create_event")
	if !strings.Contains(mcpEnabledTools(cmd, &RootFlags{})[0].Description, "external guests") {
		t.Fatal("delivery limitation missing")
	}
}
