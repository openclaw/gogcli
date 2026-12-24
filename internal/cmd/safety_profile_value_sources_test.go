//go:build !safety_profile

package cmd

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"google.golang.org/api/calendar/v3"
)

func TestDeniedValuesEffectiveInput(t *testing.T) {
	const profile = `
name: selective
allow: ["*"]
denied-values:
  gmail.thread.modify:
    add: [TRASH,"ΟΣ"]
  gmail.send:
    subject: [private]
  gmail.search:
    timezone: [UTC]
  calendar.create:
    timezone: [UTC]
  gmail.filters.create:
    subject: [private]
  time.now:
    timezone: [UTC]
`
	for _, tc := range []struct {
		name string
		args []string
	}{
		{"short", []string{"gmail", "search", "msg", "-z", "UTC"}},
		{"flag alias", calendarCreate("--tz=UTC")},
		{"root shortcut", []string{"send", "--subject=private", "--body=x", "--to=test@example.invalid"}},
		{"settings", []string{"gmail", "settings", "filters", "create", "--subject=private", "--star"}},
		{"long s", threadModify("--add=INBOX,TRAſH")},
		{"final sigma", threadModify("--add", "ος")},
		{"label entry", threadModify("--add-label=trash")},
		{"environment", []string{"time", "now"}},
		{"config", []string{"time", "now"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("GOG_CONFIG_DIR", home)
			t.Setenv("GOG_TIMEZONE", "")
			if tc.name == "config" {
				if err := os.WriteFile(filepath.Join(home, "config.json"), []byte(`{"default_timezone":"UTC"}`), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if tc.name == "environment" {
				t.Setenv("GOG_TIMEZONE", "UTC")
			}
			withBakedSafetyProfile(t, profile)
			result := executeWithTestRuntime(t, append([]string{"--dry-run"}, tc.args...), nil)
			if result.err == nil || ExitCode(result.err) != 2 || !strings.Contains(result.err.Error(), "is denied") || strings.Contains(result.err.Error(), "private") {
				t.Fatalf("expected a redacted denial, got %v", result.err)
			}
		})
	}
}

func TestDeniedValuesRawAPI(t *testing.T) {
	withBakedSafetyProfile(t, "allow: ['*']\ndenied-values:\n  gmail.thread.modify: {add: [TRASH]}\n")
	t.Setenv("GOG_DISCOVERY_BASE_URL", "http://127.0.0.1:1")
	result := executeWithTestRuntime(t, []string{"api", "call", "gmail", "v1", "gmail.users.threads.modify", "--dry-run", "--allow-write"}, nil)
	if result.err == nil || ExitCode(result.err) != 2 || !strings.Contains(result.err.Error(), "api call is unavailable") {
		t.Fatal(result.err)
	}
}

func TestDeniedValuesTimezoneLocal(t *testing.T) {
	t.Setenv("GOG_TIMEZONE", "Local")
	withBakedSafetyProfile(t, "allow: ['*']\ndenied-values:\n  time.now: {timezone: [local]}\n")
	result := executeWithTestRuntime(t, []string{"time", "now"}, nil)
	if result.err == nil || !strings.Contains(result.err.Error(), "is denied") {
		t.Fatalf("expected a denial, got %v", result.err)
	}
}

func TestDeniedValuesMCPFreeBusy(t *testing.T) {
	setTestConfigHome(t)
	withBakedSafetyProfile(t, `
name: selective
allow: ["*"]
denied-values:
  calendar.freebusy:
    cal: ["blocked@example.invalid"]
`)
	tool := mcpCalendarFreeBusyTool()
	args, err := tool.BuildArgs(mcpGmailRequest(tool.Name, map[string]any{"from": "today", "to": "tomorrow", "calendars": []any{"blocked@example.invalid"}}))
	if err != nil {
		t.Fatal(err)
	}
	got := executeWithTestRuntime(t, append([]string{"--dry-run", "--mcp-bounded-read"}, args...), nil)
	if got.err == nil || !strings.Contains(got.err.Error(), "is denied") {
		t.Fatalf("missing calendar selector denial: %v", got.err)
	}
}

func TestDeniedValuesMCPDefaultWindowKeepsPaging(t *testing.T) {
	setTestConfigHome(t)
	withBakedSafetyProfile(t, `
name: selective
allow: ["*"]
denied-values:
  calendar.search:
    from: ["*"]
    to: ["*"]
`)
	svc, stop := newGoogleTestService(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/events") {
			if r.URL.Query().Get("pageToken") != "" {
				_, _ = io.WriteString(w, `{"items":[]}`)
				return
			}
			_, _ = io.WriteString(w, `{"items":[],"nextPageToken":"next"}`)
			return
		}
		_, _ = io.WriteString(w, `{"timeZone":"UTC"}`)
	}), calendar.NewService)
	defer stop()
	args := []string{"--mcp-bounded-read", "--json", "--account", "fixture@example.invalid", "calendar", "search", "fixture"}
	first := executeMCPSearchTest(t, args, svc)
	var page struct{ NextPageToken string }
	if first.err != nil || json.Unmarshal([]byte(first.stdout), &page) != nil || page.NextPageToken == "" {
		t.Fatal(first.err, first.stdout)
	}
	if got := executeMCPSearchTest(t, append(args, "--page="+page.NextPageToken), svc); got.err != nil {
		t.Fatal(got.err)
	}
	if got := executeMCPSearchTest(t, append(args, "--from=today"), svc); got.err == nil || !strings.Contains(got.err.Error(), "is denied") {
		t.Fatal("explicit bound accepted", got.err)
	}
}
