package cmd

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	mcpclient "github.com/mark3labs/mcp-go/client"
	"github.com/mark3labs/mcp-go/mcp"
)

func namedActionClient(t *testing.T, relay, policy string, args ...string) *mcpclient.Client {
	t.Helper()
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, "config"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "config", "config.json"), []byte(`{"mcp":`+policy+`}`), 0o600); err != nil {
		t.Fatal(err)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := []string{"--account=fixture@example.invalid", "--home=" + home, "--no-input", "--gmail-no-send", "mcp", "--max-output-bytes=4096"}
	client, err := mcpclient.NewStdioMCPClient(self, []string{"GOG_TEST_MCP_RUNTIME=1", "GOG_GOOGLE_API_BASE_URL=" + relay}, append(cmd, args...)...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	init := mcp.InitializeRequest{}
	init.Params.ProtocolVersion = mcp.LATEST_PROTOCOL_VERSION
	init.Params.ClientInfo = mcp.Implementation{Name: "test", Version: "1"}
	if _, err = client.Initialize(ctx, init); err != nil {
		t.Fatal(err)
	}
	return client
}

func namedCreateInput() map[string]any {
	return map[string]any{"summary": "fixture", "start": "2027-01-01T12:00:00Z", "end": "2027-01-01T13:00:00Z", "no_reminders": true}
}

func TestMCPNamedSavedPolicyStdio(t *testing.T) {
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Method != "POST" || !strings.HasSuffix(r.URL.Path, "/calendars/primary/events") || r.URL.Query().Get("sendUpdates") != "none" {
			t.Errorf("unexpected %s %s", r.Method, r.URL)
		}
		_, _ = io.WriteString(w, `{"id":"created","summary":"sensitive provider text"}`)
	}))
	defer srv.Close()
	const names = "--allow-tool=calendar_create_event,calendar_cancel_event,calendar_respond,gmail_delete_filter,gmail_list_labels"
	const policy = `{"allow_write":true,"allow_named_actions":true,"allow_tools":["*","calendar_create_event","calendar_cancel_event","calendar_respond","gmail_delete_filter","gmail_list_labels"]}`
	for _, tc := range []struct {
		label, relay, policy string
		args                 []string
		allowed              bool
	}{
		{"legacy", srv.URL, `{"allow_write":true,"allow_tools":["*"]}`, []string{"--allow-write", names}, false},
		{"saved wildcard", srv.URL, `{"allow_write":true,"allow_named_actions":true,"allow_tools":["*"]}`, []string{"--allow-write", names}, false},
		{"missing startup", srv.URL, policy, []string{names}, false},
		{"runtime broad", srv.URL, policy, []string{"--allow-write", "--allow-tool=all"}, false},
		{"account override", "", `{"allow_tools":["*","calendar_create_event"],"allow_write":true,"allow_named_actions":true,"accounts":{"fixture@example.invalid":{"allow_tools":["gmail_list_labels"],"allow_write":true}}}`, []string{"--allow-write", names, "--dry-run"}, false},
		{"allowed", srv.URL, policy, []string{"--allow-write", names}, true},
	} {
		t.Run(tc.label, func(t *testing.T) {
			before := requests.Load()
			client := namedActionClient(t, tc.relay, tc.policy, tc.args...)
			ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
			defer cancel()
			tools, err := client.ListTools(ctx, mcp.ListToolsRequest{})
			if err != nil {
				t.Fatal(err)
			}
			found := false
			for _, tool := range tools.Tools {
				switch tool.Name {
				case "calendar_create_event":
					found = true
				case "calendar_cancel_event", "calendar_respond", "gmail_delete_filter":
					t.Errorf("disallowed %s listed", tool.Name)
				}
			}
			if found != tc.allowed {
				t.Fatalf("listed %v want %v", found, tc.allowed)
			}
			notify := namedCreateInput()
			notify["send_updates"] = "all"
			for name, fields := range map[string]map[string]any{
				"calendar_create_event": notify, "calendar_cancel_event": {"event_id": "e"}, "calendar_respond": {"event_id": "e", "status": "accepted"}, "gmail_delete_filter": {"filter_id": "f"},
			} {
				if denied, e := client.CallTool(ctx, mcpGmailRequest(name, fields)); e == nil && !denied.IsError {
					t.Fatalf("permitted %s", name)
				}
			}
			if requests.Load() != before {
				t.Fatal("denied calls reached provider")
			}
			res, err := client.CallTool(ctx, mcpGmailRequest("calendar_create_event", namedCreateInput()))
			if !tc.allowed {
				if err == nil && !res.IsError || requests.Load() != before {
					t.Fatal("call not blocked")
				}
				return
			}
			if err != nil || res.IsError || requests.Load() != before+1 {
				t.Fatalf("calls %d result=%v err=%v", requests.Load(), res, err)
			}
			data, _ := json.Marshal(res)
			if !strings.Contains(string(data), `"outcome":"committed"`) || !strings.Contains(string(data), `"known_steps":1`) || !strings.Contains(string(data), "created") || strings.Contains(string(data), "sensitive provider text") {
				t.Fatal(string(data))
			}
		})
	}
}

func TestMCPNamedReceiptsAndRequestCounts(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		label         string
		status        int
		body, outcome string
	}{
		{"success", 200, `{"id":"saved"}`, "committed"},
		{"missing id", 200, `{}`, "outcome_unknown"},
		{"malformed", 200, `{"id":`, "outcome_unknown"},
		{"server", 503, `{"error":{"code":503}}`, "outcome_unknown"},
		{"rejected", 403, `{"error":{"code":403}}`, "failed"},
		{"rate", 429, `{"error":{"code":429}}`, "failed"},
		{"redirect", 307, "", "outcome_unknown"},
		{"timeout", 408, "", "outcome_unknown"},
		{"cancelled", 499, "", "outcome_unknown"},
		{"multi-status", 207, `{"id":"pending"}`, "outcome_unknown"},
		{"async", 202, `{"id":"pending"}`, "outcome_unknown"},
	} {
		t.Run(tc.label, func(t *testing.T) {
			var calls atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				if tc.status == 307 {
					w.Header().Set("Location", "/again")
				}
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			}))
			defer srv.Close()
			rt := &mcpToolRuntime{flags: RootFlags{Account: "fixture@example.invalid", Home: t.TempDir()}, self: self, budget: 4096, env: append(os.Environ(), "GOG_TEST_MCP_RUNTIME=1", "GOG_GOOGLE_API_BASE_URL="+srv.URL)}
			tool := mcpGmailCreateFilterTool()
			req := mcpGmailRequest(tool.Name, map[string]any{"subject": "fixture", "star": true})
			res := rt.runMutation(t.Context(), tool, req)
			data, _ := json.Marshal(res)
			if calls.Load() != 1 || res.IsError == (tc.outcome == "committed") || !strings.Contains(string(data), `"outcome":"`+tc.outcome+`"`) || !strings.Contains(string(data), `"attempted_steps":1`) || !strings.Contains(string(data), `"retry_safe":false`) {
				t.Fatalf("calls=%d %s", calls.Load(), data)
			}
		})
	}
}

func TestMCPNamedLaunchFailure(t *testing.T) {
	rt := &mcpToolRuntime{self: filepath.Join(t.TempDir(), "missing")}
	receipt, code := rt.dispatchMutation(t.Context(), nil)
	if code != "launch_failed" || receipt.Outcome != "not_attempted" || receipt.AttemptedSteps != 0 || receipt.RetrySafe {
		t.Fatal(code, receipt)
	}
}

func TestMCPNamedDryRuns(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls.Add(1); http.Error(w, "unexpected request", 400) }))
	defer srv.Close()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	rt := &mcpToolRuntime{flags: RootFlags{Account: "fixture@example.invalid", Home: t.TempDir(), DryRun: true, Force: true}, budget: 4096, self: self, calls: make(chan struct{}, 1), env: append(os.Environ(), "GOG_TEST_MCP_RUNTIME=1", "GOG_GOOGLE_API_BASE_URL="+srv.URL)}
	cases := map[string]map[string]any{
		"calendar_create_event": namedCreateInput(),
		"calendar_update_event": {"event_id": "e1", "summary": "--send-updates=all"},
		"calendar_move_event":   {"event_id": "e1", "destination_calendar_id": "other@example.invalid"},
		"calendar_cancel_event": {"event_id": "e1"},
		"calendar_respond":      {"event_id": "e1", "status": "tentative"},
		"gmail_rename_label":    {"label": "Label_1", "new_name": "--force"},
		"gmail_delete_label":    {"label": "Label_1"},
		"gmail_create_filter":   {"subject": "fixture", "star": true},
		"gmail_delete_filter":   {"filter_id": "f1"},
	}
	for name, fields := range cases {
		cmd, _ := allMCPActionGrants(name)
		tools := mcpEnabledTools(cmd, &rt.flags)
		if len(tools) != 1 {
			t.Fatal(name)
		}
		res := rt.runSpecial(t.Context(), tools[0], mcpGmailRequest(name, fields))
		data, _ := json.Marshal(res)
		if res.IsError || !strings.Contains(string(data), `"outcome":"not_attempted"`) || !strings.Contains(string(data), `"dry_run":true`) || calls.Load() != 0 {
			t.Errorf("%s: calls=%d %s", name, calls.Load(), data)
		}
	}
}

func TestMCPNamedExplicitNotificationsAndFilterRead(t *testing.T) {
	var writes atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/settings/filters"):
			_, _ = io.WriteString(w, `{"filter":[{"id":"filter1"}]}`)
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/events/event1"):
			_, _ = io.WriteString(w, `{"id":"event1","attendees":[{"email":"other@example.invalid"},{"email":"fixture@example.invalid","self":true}]}`)
		case r.Method == http.MethodPatch && strings.HasSuffix(r.URL.Path, "/events/event1"):
			writes.Add(1)
			body, _ := io.ReadAll(r.Body)
			if r.URL.Query().Get("sendUpdates") != "none" || !strings.Contains(string(body), "tentative") || strings.Contains(string(body), "other@example.invalid") || !strings.Contains(string(body), `"attendeesOmitted":true`) {
				t.Errorf("unexpected RSVP %s %s", r.URL, body)
			}
			_, _ = io.WriteString(w, `{"id":"event1"}`)
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/events"):
			writes.Add(1)
			if r.URL.Query().Get("sendUpdates") != "externalOnly" {
				t.Error("notification mode missing")
			}
			_, _ = io.WriteString(w, `{"id":"event2"}`)
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL)
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	client := namedActionClient(t, srv.URL, `{"allow_tools":["calendar_respond","calendar_create_event","gmail_list_filters"],"allow_write":true,"allow_named_actions":true,"allow_calendar_notify":true}`, "--allow-write", "--allow-calendar-notify", "--allow-tool=calendar_respond,calendar_create_event,gmail_list_filters")
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	create := namedCreateInput()
	create["send_updates"] = "externalOnly"
	create["attendees"] = []string{"test@example.invalid"}
	for name, args := range map[string]map[string]any{
		"calendar_create_event": create,
		"calendar_respond":      {"status": "tentative", "event_id": "event1"},
		"gmail_list_filters":    {},
	} {
		res, err := client.CallTool(ctx, mcpGmailRequest(name, args))
		if err != nil || res.IsError {
			t.Fatalf("%s %v %v", name, res, err)
		}
		if name == "gmail_list_filters" && !strings.Contains(mcpResultText(res), "filter1") {
			t.Fatal("filter ID missing")
		}
	}
	if writes.Load() != 2 {
		t.Fatal("wrong write count", writes.Load())
	}
}

func TestMCPNamedFilterChecksResolvedLabel(t *testing.T) {
	var writes atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == "GET" && strings.HasSuffix(r.URL.Path, "/labels"):
			_, _ = io.WriteString(w, `{"labels":[{"id":"CATEGORY_SOCIAL","name":"Block","type":"system"},{"id":"Label_1","name":"Permit","type":"user"}]}`)
		case r.Method == "GET" && strings.HasSuffix(r.URL.Path, "/labels/CATEGORY_SOCIAL"):
			_, _ = io.WriteString(w, `{"id":"CATEGORY_SOCIAL","type":"system"}`)
		case r.Method == "GET" && strings.HasSuffix(r.URL.Path, "/labels/Label_1"):
			_, _ = io.WriteString(w, `{"id":"Label_1","type":"user"}`)
		case r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/filters"):
			writes.Add(1)
			_, _ = io.WriteString(w, `{"id":"filter1"}`)
		default:
			t.Error("unexpected request", r.URL)
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	client := namedActionClient(t, srv.URL, `{"allow_tools":["gmail_create_filter"],"allow_write":true,"allow_named_actions":true}`, "--allow-write", "--allow-tool=gmail_create_filter")
	for _, label := range []string{"Block", "Permit"} {
		result, err := client.CallTool(t.Context(), mcpGmailRequest("gmail_create_filter", map[string]any{"subject": "fixture", "add_labels": []string{label}, "star": true}))
		if err != nil || result.IsError != (label == "Block") || (label == "Block" && writes.Load() != 0) {
			t.Fatal(label, result, err)
		}
	}
	if writes.Load() != 1 {
		t.Fatal("wrong filter request count")
	}
}

func TestMCPNamedUpdatePresenceOnWire(t *testing.T) {
	for _, tc := range []struct {
		label  string
		fields map[string]any
		want   string
	}{
		{"restore defaults", map[string]any{"no_reminders": false}, `"useDefault":true`},
		{"disable", map[string]any{"no_reminders": true}, `"useDefault":false`},
		{"clear guests", map[string]any{"attendees": []string{}}, `"attendees":[]`},
		{"clear description", map[string]any{"description": ""}, `"description":""`},
		{"timed", map[string]any{"all_day": false, "start": "2027-01-01T10:00:00Z", "end": "2027-01-01T11:00:00Z"}, `"dateTime":"2027-01-01T10:00:00Z"`},
	} {
		t.Run(tc.label, func(t *testing.T) {
			var writes atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodPatch {
					writes.Add(1)
					data, _ := io.ReadAll(r.Body)
					if !strings.Contains(string(data), tc.want) || r.URL.Query().Get("sendUpdates") != "none" {
						t.Errorf("PATCH=%s query=%s", data, r.URL.RawQuery)
					}
				}
				_, _ = io.WriteString(w, `{"id":"event1"}`)
			}))
			defer srv.Close()
			client := namedActionClient(t, srv.URL, `{"allow_tools":["calendar_update_event"],"allow_write":true,"allow_named_actions":true,"allow_calendar_notify":true}`, "--allow-write", "--allow-calendar-notify", "--allow-tool=calendar_update_event")
			tc.fields["event_id"] = "event1"
			tc.fields["summary"] = "new title"
			result, err := client.CallTool(t.Context(), mcpGmailRequest("calendar_update_event", tc.fields))
			if err != nil || result.IsError || writes.Load() != 1 {
				t.Fatal(result, err, writes.Load())
			}
		})
	}
}
