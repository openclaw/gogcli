package cmd

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/mark3labs/mcp-go/mcp"
	"google.golang.org/api/calendar/v3"
)

func TestMCPCalendarReadArgsAndSchemas(t *testing.T) {
	tools := mcpCalendarReadTools()
	if len(tools) != 4 {
		t.Fatal(len(tools))
	}
	for _, row := range []struct {
		name      string
		arguments map[string]any
		fragment  string
	}{
		{"calendar_list_calendars", map[string]any{"max": 25, "page": "opaque"}, "--page=opaque"},
		{"calendar_get_event", map[string]any{"event_id": "--literal", "timezone": "UTC"}, "-- primary --literal"},
		{"calendar_search_events", map[string]any{"query": "--literal @file", "page": "opaque"}, "--page=opaque"},
		{"calendar_search_events", map[string]any{"query": "meeting", "from": "2026-10-01", "to": "2026-10-01"}, "--to=2026-10-01"},
		{"calendar_freebusy", map[string]any{"calendars": []any{"work,calendar@example.invalid"}, "from": "2026-01-01T00:00:00Z", "to": "2026-01-02T00:00:00Z"}, `--cal=work\,calendar@example.invalid`},
	} {
		tool := findMCPTool(t, row.name)
		req := mcp.CallToolRequest{}
		req.Params.Arguments = row.arguments
		args, err := tool.BuildArgs(req)
		if err != nil || !strings.Contains(strings.Join(args, " "), row.fragment) {
			t.Fatal(row.name, args, err)
		}
	}
	tool := findMCPTool(t, "calendar_freebusy")
	req := mcp.CallToolRequest{}
	req.Params.Arguments = map[string]any{"from": "2026-01-02T00:00:00Z", "to": "2026-01-01T00:00:00Z"}
	if _, err := tool.BuildArgs(req); err == nil {
		t.Fatal("reversed window accepted")
	}
}

func TestMCPCalendarReadRPCAndPaging(t *testing.T) {
	var lookups atomic.Int32
	requests := make(chan url.Values, 3)
	svc, closeServer := newGoogleTestService(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/events") {
			zone := "UTC"
			if lookups.Add(1) > 1 {
				zone = "America/New_York"
			}
			_ = json.NewEncoder(w).Encode(map[string]string{"timeZone": zone})
			return
		}
		fields := r.URL.Query().Get("fields")
		if !strings.Contains(fields, "nextPageToken") || !strings.Contains(fields, "summary") || strings.Contains(fields, "attendees") {
			t.Error("search should only request event summaries")
		}
		requests <- r.URL.Query()
		token := "opaque"
		if r.URL.Query().Get("pageToken") != "" {
			token = ""
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{}, "nextPageToken": token})
	}), calendar.NewService)
	defer closeServer()
	args := make([]string, 0, 10)
	args = append(args, "--json", "--account", "fixture@example.invalid", "--mcp-bounded-read", "calendar", "search", "fixture", "--from=today", "--to=tomorrow")
	first := executeMCPSearchTest(t, args, svc)
	if first.err != nil {
		t.Fatal(first.err)
	}
	var payload struct{ NextPageToken string }
	if err := json.Unmarshal([]byte(first.stdout), &payload); err != nil || payload.NextPageToken == "" {
		t.Fatal(err, first.stdout)
	}
	args = append(args, "--page="+payload.NextPageToken)
	second := executeMCPSearchTest(t, args, svc)
	if second.err != nil || len(requests) != 2 {
		t.Fatal(second.err, len(requests))
	}
	a, b := <-requests, <-requests
	if a.Get("pageToken") != "" || b.Get("pageToken") != "opaque" || a.Get("timeMin") == "" || b.Get("timeMin") != a.Get("timeMin") || b.Get("timeMax") != a.Get("timeMax") {
		t.Fatalf("window changed: %v -> %v", a, b)
	}
	if direct := executeWithCalendarTestService(t, args, svc); direct.err == nil || len(requests) > 0 {
		t.Fatal("CLI used untrusted Calendar continuation")
	}
	args[5] = "different"
	if mismatch := executeMCPSearchTest(t, args, svc); mismatch.err == nil || len(requests) > 0 {
		t.Fatal("cursor accepted for different query")
	}
}

func TestMCPCalendarSmallerContinuation(t *testing.T) {
	svc, stop := newGoogleTestService(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/events") {
			_, _ = io.WriteString(w, `{"timeZone":"UTC"}`)
			return
		}
		if r.URL.Query().Get("maxResults") != "2" {
			t.Error("changed provider page size")
		}
		if r.URL.Query().Get("pageToken") == "" {
			_, _ = io.WriteString(w, `{"items":[{"id":"one"}],"nextPageToken":"next"}`)
			return
		}
		_, _ = io.WriteString(w, `{"items":[{"id":"two","extendedProperties":{"shared":{"id":"external note"}}},{"id":"three"}]}`)
	}), calendar.NewService)
	defer stop()
	cursor := ""
	for i, id := range []string{"one", "two", "three"} {
		maxFlag := "--max=1"
		if i == 0 {
			maxFlag = "--max=2"
		}
		args := make([]string, 0, 10)
		args = append(args, "--json", "--wrap-untrusted", "--account", "fixture@example.invalid", "--mcp-bounded-read", "calendar", "search", "fixture", maxFlag)
		if cursor != "" {
			args = append(args, "--page="+cursor)
		}
		result := executeMCPSearchTest(t, args, svc)
		if result.err != nil {
			t.Fatal(result.err)
		}
		var page struct {
			Events        []*calendar.Event
			NextPageToken string
		}
		if err := json.Unmarshal([]byte(result.stdout), &page); err != nil || len(page.Events) != 1 || page.Events[0].Id != id || page.Events[0].ExtendedProperties != nil || (page.NextPageToken == "") != (i == 2) {
			t.Fatal(err, result.stdout)
		}
		cursor = page.NextPageToken
	}
}

func TestMCPCalendarGetOmitsExtendedProperties(t *testing.T) {
	svc, stop := newGoogleTestService(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"id":"one","summary":"event","conferenceData":{"entryPoints":[{"meetingCode":"secret-code","accessCode":"secret-code","password":"secret-code"}]},"workingLocationProperties":{"officeLocation":{"label":"desk","deskId":"foo","floorId":"bar","floorSectionId":"A","buildingId":"B"}},"outOfOfficeProperties":{"declineMessage":"away"},"extendedProperties":{"shared":{"id":"external note"}}}`)
	}), calendar.NewService)
	defer stop()
	got := executeWithCalendarTestService(t, []string{"--json", "--wrap-untrusted", "--account", "fixture@example.invalid", "--mcp-bounded-read", "calendar", "event", "primary", "one", "--timezone=UTC"}, svc)
	if got.err != nil || strings.Contains(got.stdout, "secret-code") || strings.Contains(got.stdout, "external note") || strings.Count(got.stdout, "Source: google_api") != 7 {
		t.Fatal(got.err, got.stdout)
	}
}

func TestMCPCalendarContinuationRequiresServerToken(t *testing.T) {
	calls := 0
	rt := &mcpToolRuntime{partition: "server", budget: 4096, calls: make(chan struct{}, 1), runChild: func(_ context.Context, tool mcpToolSpec, args []string) (mcpCommandResult, error) {
		calls++
		return mcpCommandResult{Tool: tool.Name, Stdout: map[string]any{"nextPageToken": "provider"}}, nil
	}}
	tool := mcpCalendarSearchEventsTool()
	run := func(token string) *mcp.CallToolResult {
		return rt.runSpecial(t.Context(), tool, mcpGmailRequest(tool.Name, map[string]any{"query": "fixture", "page": token}))
	}
	first := run("")
	token := first.StructuredContent.(mcpCommandResult).Stdout.(map[string]any)["nextPageToken"].(string)
	if run(token).IsError || !run("altered"+token).IsError || calls != 2 {
		t.Fatal("accepted forged cursor or rejected a signed one")
	}
	rt.partition = "another"
	if !run(token).IsError || calls != 2 {
		t.Fatal("cross-server cursor reached provider")
	}
}

func executeMCPSearchTest(t *testing.T, args []string, svc *calendar.Service) executeTestResult {
	t.Helper()
	ctx, buf := newCalendarTestJSONContext(t, svc)
	rt := mcpToolRuntime{ctx: ctx, flags: RootFlags{Account: "fixture@example.invalid"}}
	if !slices.Contains(args, "--wrap-untrusted") {
		args = append([]string{"--wrap-untrusted"}, args...)
	}
	err := rt.runCalendarSearch(t.Context(), args, buf)
	return executeTestResult{stdout: buf.String(), err: err}
}

func TestMCPCalendarSearchRejectsNull(t *testing.T) {
	svc, stop := newGoogleTestService(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/events") {
			_, _ = io.WriteString(w, "null")
			return
		}
		_, _ = io.WriteString(w, `{"timeZone":"UTC"}`)
	}), calendar.NewService)
	defer stop()
	got := executeMCPSearchTest(t, []string{"--json", "--account", "fixture@example.invalid", "calendar", "search", "fixture"}, svc)
	if got.err == nil {
		t.Fatal("null events page accepted")
	}
}

func TestMCPCalendarChildReportsProviderCap(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "13500000")
		w.WriteHeader(200)
	}))
	defer srv.Close()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	rt := &mcpToolRuntime{flags: RootFlags{Account: "fixture@example.invalid", Home: t.TempDir()}, self: self, budget: 4096, env: append(os.Environ(), "GOG_TEST_MCP_RUNTIME=1", "GOG_GOOGLE_API_BASE_URL="+srv.URL)}
	_, err = rt.runBoundedRead(t.Context(), mcpCalendarListCalendarsTool(), []string{"calendar", "calendars"})
	if mcpReadErrorCode(err) != "provider_response_too_large" {
		t.Fatal("lost provider limit in subprocess", err)
	}
}

func TestMCPFreeBusyKeepsGroupErrors(t *testing.T) {
	svc, stop := newGoogleTestService(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"timeMin":"2027-01-03T00:00:00.000Z","timeMax":"2027-01-04T00:00:00Z","groups":{"empty@example.invalid":{"calendars":[]},"team@example.invalid":{"errors":[{"reason":"groupTooBig"}]}},"calendars":{"work@example.invalid":{"busy":[]}}}`)
	}), calendar.NewService)
	defer stop()
	result := executeWithCalendarTestService(t, []string{"--account", "fixture@example.invalid", "--json", "--mcp-bounded-read", "calendar", "freebusy", "--from=2027-01-03T00:00:00Z", "--to=2027-01-04T00:00:00Z", "--cal=team@example.invalid", "--cal=empty@example.invalid", "--cal=work@example.invalid"}, svc)
	if result.err == nil || !strings.Contains(result.stdout, "incomplete") || !strings.Contains(result.stdout, "groupTooBig") || !strings.Contains(result.stdout, "work@example.invalid") || !strings.Contains(result.stdout, `"busy": []`) || !strings.Contains(result.stdout, `"calendars": []`) {
		t.Fatal(result.err, result.stdout)
	}
}

func TestMCPRejectsMismatchedEventOrIncompleteGroup(t *testing.T) {
	svc, stop := newGoogleTestService(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/events/") {
			_, _ = io.WriteString(w, `{"id":"another"}`)
			return
		}
		_, _ = io.WriteString(w, `{"timeMin":"2027-01-03T00:00:00.000Z","timeMax":"2027-01-04T00:00:00Z","groups":{"team@example.invalid":{"calendars":["missing@example.invalid"]}},"calendars":{}}`)
	}), calendar.NewService)
	defer stop()
	for _, args := range [][]string{{"event", "primary", "one", "--timezone=UTC"}, {"freebusy", "--from=2027-01-03T00:00:00Z", "--to=2027-01-04T00:00:00Z", "--cal=team@example.invalid"}} {
		got := executeWithCalendarTestService(t, append([]string{"--account", "fixture@example.invalid", "--json", "--mcp-bounded-read", "calendar"}, args...), svc)
		if got.err == nil {
			t.Errorf("%s accepted incorrect response: %s", args[0], got.stdout)
		}
	}
}

func TestMCPCalendarReadRequiresProviderPage(t *testing.T) {
	for _, reply := range []string{"", "{}"} {
		svc, stop := newGoogleTestService(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasSuffix(r.URL.Path, "/primary") {
				_, _ = io.WriteString(w, `{"timeZone":"UTC"}`)
				return
			}
			if reply == "" {
				w.WriteHeader(http.StatusNoContent)
				return
			}
			_, _ = io.WriteString(w, reply)
		}), calendar.NewService)
		args := []string{"--mcp-bounded-read", "--json", "--account=fixture@example.invalid", "calendar"}
		if got := executeMCPSearchTest(t, append(args, "search", "fixture"), svc); got.err == nil {
			t.Error("missing events page accepted")
		}
		if got := executeWithCalendarTestService(t, append(args, "calendars"), svc); got.err == nil {
			t.Error("missing calendar list accepted")
		}
		stop()
	}
}

func TestMCPFreeBusyRejectsShorterResponse(t *testing.T) {
	svc, stop := newGoogleTestService(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"timeMin":"2027-01-03T00:00:00Z","timeMax":"2027-01-03T12:00:00Z","calendars":{"primary":{"busy":[]}}}`)
	}), calendar.NewService)
	defer stop()
	result := executeWithCalendarTestService(t, []string{"--account", "fixture@example.invalid", "--json", "--mcp-bounded-read", "calendar", "freebusy", "--from=2027-01-03T00:00:00Z", "--to=2027-01-04T00:00:00Z"}, svc)
	if result.err == nil {
		t.Fatal("shorter window reported free")
	}
}

func TestMCPRejectsRepeatedCalendarProviderToken(t *testing.T) {
	page := calendarReadPage{ProviderMax: 2, Token: "current"}
	rows := []*calendar.Event{{Id: "one"}, {Id: "two"}}
	if _, _, err := takeCalendarPage(page, rows, "current", 2, func(e *calendar.Event) string { return e.Id }); err == nil {
		t.Fatal("calendar page did not advance")
	}
}

func TestMCPFreeBusyCanonicalPrimary(t *testing.T) {
	svc, stop := newGoogleTestService(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || !strings.HasSuffix(r.URL.Path, "/freeBusy") {
			t.Errorf("unexpected metadata lookup %s", r.URL)
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		_, _ = io.WriteString(w, `{"timeMin":"2027-01-03T00:00:00Z","timeMax":"2027-01-04T00:00:00Z","calendars":{"owner@example.invalid":{"busy":[]}}}`)
	}), calendar.NewService)
	defer stop()
	result := executeWithCalendarTestService(t, []string{"--account", "fixture@example.invalid", "--json", "--mcp-bounded-read", "calendar", "freebusy", "--from=2027-01-03T00:00:00Z", "--to=2027-01-04T00:00:00Z"}, svc)
	if result.err != nil || !strings.Contains(result.stdout, "owner@example.invalid") {
		t.Fatal(result.err, result.stdout)
	}
}

func TestMCPFreeBusyOverlappingPrimary(t *testing.T) {
	svc, stop := newGoogleTestService(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req calendar.FreeBusyRequest
		if r.Method != http.MethodPost || json.NewDecoder(r.Body).Decode(&req) != nil {
			t.Error("expected free/busy request")
			return
		}
		if len(req.Items) == 1 {
			_, _ = io.WriteString(w, `{"timeMin":"2027-01-03T00:00:00Z","timeMax":"2027-01-04T00:00:00Z","calendars":{"owner@example.invalid":{"busy":[]}}}`)
			return
		}
		_, _ = io.WriteString(w, `{"timeMin":"2027-01-03T00:00:00Z","timeMax":"2027-01-04T00:00:00Z","calendars":{"owner@example.invalid":{"busy":[]}},"groups":{"team@example.invalid":{"calendars":["owner@example.invalid"]}}}`)
	}), calendar.NewService)
	defer stop()
	result := executeWithCalendarTestService(t, []string{"--account", "fixture@example.invalid", "--json", "--mcp-bounded-read", "calendar", "freebusy", "--from=2027-01-03T00:00:00Z", "--to=2027-01-04T00:00:00Z", "--cal=primary", "--cal=team@example.invalid"}, svc)
	if result.err != nil || !strings.Contains(result.stdout, "owner@example.invalid") {
		t.Fatal(result.err)
	}
}

func TestMCPFreeBusyPartialSubprocess(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"timeMin":"2027-01-03T00:00:00Z","timeMax":"2027-01-04T00:00:00Z","calendars":{"one@example.invalid":{"busy":[{"start":"2027-01-03T01:00:00Z","end":"2027-01-03T02:00:00Z"}]}}}`)
	}))
	defer srv.Close()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	rt := &mcpToolRuntime{flags: RootFlags{Account: "fixture@example.invalid", Home: t.TempDir()}, self: self, budget: 4096, env: append(os.Environ(), "GOG_TEST_MCP_RUNTIME=1", "GOG_GOOGLE_API_BASE_URL="+srv.URL)}
	rt.runChild = rt.runBoundedRead
	req := mcp.CallToolRequest{}
	req.Params.Arguments = map[string]any{"calendars": []any{"one@example.invalid", "two@example.invalid"}, "from": "2027-01-03T00:00:00Z", "to": "2027-01-04T00:00:00Z"}
	result := rt.runTyped(t.Context(), mcpCalendarFreeBusyTool(), req)
	data, err := json.Marshal(result)
	if err != nil || !result.IsError || !strings.Contains(string(data), `"incomplete":true`) || !strings.Contains(string(data), "two@example.invalid") || !strings.Contains(string(data), "01:00:00Z") {
		t.Fatal(err, string(data))
	}
	rt.budget = 80
	_, err = rt.runBoundedRead(t.Context(), mcpCalendarFreeBusyTool(), []string{"calendar", "freebusy", "--cal=one@example.invalid", "--cal=two@example.invalid", "--from=2027-01-03T00:00:00Z", "--to=2027-01-04T00:00:00Z"})
	if mcpReadErrorCode(err) != "response_too_large" {
		t.Fatal("wrong partial error", err)
	}
}
