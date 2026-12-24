package cmd

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"google.golang.org/api/calendar/v3"

	"github.com/openclaw/gogcli/internal/app"
)

const (
	testDeepWorkLabelID  = "6B2C1E0A-0000-4000-8000-000000000001"
	testLightWorkLabelID = "6B2C1E0A-0000-4000-8000-000000000002"
)

func testEventLabels() []*calendar.EventLabel {
	return []*calendar.EventLabel{
		{Id: testDeepWorkLabelID, Name: "Deep Work", BackgroundColor: "#039be5"},
		{Id: testLightWorkLabelID, Name: "Light Work", BackgroundColor: "#7986cb"},
	}
}

type labelRequest struct {
	method       string
	labelVersion string
	body         map[string]any
}

// newCalendarLabelServer serves the calendar's labels on Calendars.get and
// records every event write it receives.
func newCalendarLabelServer(t *testing.T, labels []*calendar.EventLabel) (*httptest.Server, *[]labelRequest) {
	t.Helper()
	var writes []labelRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := strings.TrimPrefix(r.URL.Path, "/calendar/v3")
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && path == "/calendars/cal@example.com":
			_ = json.NewEncoder(w).Encode(&calendar.Calendar{
				Id:              "cal@example.com",
				LabelProperties: &calendar.LabelProperties{EventLabels: labels},
			})
		case (r.Method == http.MethodPost && path == "/calendars/cal@example.com/events") ||
			(r.Method == http.MethodPatch && path == "/calendars/cal@example.com/events/ev"):
			body := map[string]any{}
			_ = json.NewDecoder(r.Body).Decode(&body)
			writes = append(writes, labelRequest{
				method:       r.Method,
				labelVersion: r.URL.Query().Get("eventLabelVersion"),
				body:         body,
			})
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "ev", "eventLabelId": body["eventLabelId"]})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, &writes
}

func TestResolveEventLabelID(t *testing.T) {
	labels := testEventLabels()
	tests := []struct {
		name  string
		input string
		want  string
	}{
		{name: "exact name", input: "Light Work", want: testLightWorkLabelID},
		{name: "name ignores case and spaces", input: "  deep work ", want: testDeepWorkLabelID},
		{name: "id", input: testLightWorkLabelID, want: testLightWorkLabelID},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := resolveEventLabelID(labels, tc.input)
			if err != nil {
				t.Fatalf("resolveEventLabelID: %v", err)
			}
			if got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestResolveEventLabelID_Errors(t *testing.T) {
	labels := append(testEventLabels(), &calendar.EventLabel{Id: "dup", Name: "light work"})
	tests := []struct {
		name    string
		labels  []*calendar.EventLabel
		input   string
		wantErr string
	}{
		{name: "unknown lists valid names", labels: testEventLabels(), input: "Training", wantErr: `valid labels: "Deep Work", "Light Work"`},
		{name: "ambiguous name lists ids", labels: labels, input: "Light Work", wantErr: testLightWorkLabelID + ", dup"},
		{name: "calendar without labels", labels: nil, input: "Light Work", wantErr: "this calendar has no event labels"},
		{name: "id is case-sensitive", labels: testEventLabels(), input: strings.ToLower(testLightWorkLabelID), wantErr: "unknown label"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := resolveEventLabelID(tc.labels, tc.input)
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("got error %v, want it to contain %q", err, tc.wantErr)
			}
		})
	}
}

func TestCalendarLabelsCmd_JSON(t *testing.T) {
	srv, _ := newCalendarLabelServer(t, testEventLabels())
	svc := newCalendarServiceFromServer(t, srv)

	result := executeWithTestRuntime(t, []string{"--json", "--account", "a@b.com", "calendar", "labels", "cal@example.com"}, &app.Runtime{Services: app.Services{
		Calendar: func(context.Context, string) (*calendar.Service, error) { return svc, nil },
	}})
	if result.err != nil {
		t.Fatalf("Execute: %v", result.err)
	}
	var parsed struct {
		CalendarID string                 `json:"calendarId"`
		Labels     []*calendar.EventLabel `json:"labels"`
	}
	if err := json.Unmarshal([]byte(result.stdout), &parsed); err != nil {
		t.Fatalf("json parse: %v\nout=%q", err, result.stdout)
	}
	if parsed.CalendarID != "cal@example.com" || len(parsed.Labels) != 2 {
		t.Fatalf("unexpected output: %+v", parsed)
	}
	if parsed.Labels[1].Name != "Light Work" || parsed.Labels[1].Id != testLightWorkLabelID || parsed.Labels[1].BackgroundColor != "#7986cb" {
		t.Fatalf("unexpected label: %+v", parsed.Labels[1])
	}
}

func TestCalendarCreateCmd_LabelSendsLabelIDWithLabelVersion(t *testing.T) {
	srv, writes := newCalendarLabelServer(t, testEventLabels())
	ctx := withCalendarTestService(newCmdRuntimeJSONOutputContext(t, io.Discard, io.Discard), newCalendarServiceFromServer(t, srv))

	if err := runKong(t, &CalendarCreateCmd{}, []string{
		"cal@example.com",
		"--summary", "Swim",
		"--from", "2025-01-02T10:00:00Z",
		"--to", "2025-01-02T11:00:00Z",
		"--label", "light work",
	}, ctx, &RootFlags{Account: "a@b.com"}); err != nil {
		t.Fatalf("runKong: %v", err)
	}
	if len(*writes) != 1 {
		t.Fatalf("expected one insert, got %d", len(*writes))
	}
	got := (*writes)[0]
	if got.labelVersion != "1" || got.body["eventLabelId"] != testLightWorkLabelID {
		t.Fatalf("unexpected insert: version=%q body=%v", got.labelVersion, got.body)
	}
}

func TestCalendarUpdateCmd_Label(t *testing.T) {
	tests := []struct {
		name        string
		args        []string
		wantVersion string
		wantLabel   any
		wantSent    bool
	}{
		{name: "sets label by name", args: []string{"--label", "Deep Work"}, wantVersion: "1", wantLabel: testDeepWorkLabelID, wantSent: true},
		{name: "empty value clears label", args: []string{"--label", ""}, wantVersion: "1", wantLabel: "", wantSent: true},
		{name: "other fields leave label alone", args: []string{"--summary", "Renamed"}, wantVersion: "", wantSent: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			srv, writes := newCalendarLabelServer(t, testEventLabels())
			ctx := withCalendarTestService(newCmdRuntimeJSONOutputContext(t, io.Discard, io.Discard), newCalendarServiceFromServer(t, srv))

			args := append([]string{"cal@example.com", "ev"}, tc.args...)
			if err := runKong(t, &CalendarUpdateCmd{}, args, ctx, &RootFlags{Account: "a@b.com"}); err != nil {
				t.Fatalf("runKong: %v", err)
			}
			if len(*writes) != 1 {
				t.Fatalf("expected one patch, got %d", len(*writes))
			}
			got := (*writes)[0]
			label, sent := got.body["eventLabelId"]
			if got.labelVersion != tc.wantVersion || sent != tc.wantSent || (sent && label != tc.wantLabel) {
				t.Fatalf("unexpected patch: version=%q body=%v", got.labelVersion, got.body)
			}
		})
	}
}

func TestCalendarUpdateCmd_UnknownLabelWritesNothing(t *testing.T) {
	srv, writes := newCalendarLabelServer(t, testEventLabels())
	ctx := withCalendarTestService(newCmdRuntimeJSONOutputContext(t, io.Discard, io.Discard), newCalendarServiceFromServer(t, srv))

	err := runKong(t, &CalendarUpdateCmd{}, []string{"cal@example.com", "ev", "--label", "Training"}, ctx, &RootFlags{Account: "a@b.com"})
	if err == nil || !strings.Contains(err.Error(), `valid labels: "Deep Work", "Light Work"`) {
		t.Fatalf("expected unknown label error, got %v", err)
	}
	if len(*writes) != 0 {
		t.Fatalf("expected no writes, got %d", len(*writes))
	}
}

func TestCalendarLabelRejectsEventColor(t *testing.T) {
	srv, writes := newCalendarLabelServer(t, testEventLabels())
	ctx := withCalendarTestService(newCmdRuntimeJSONOutputContext(t, io.Discard, io.Discard), newCalendarServiceFromServer(t, srv))

	err := runKong(t, &CalendarUpdateCmd{}, []string{"cal@example.com", "ev", "--label", "Deep Work", "--event-color", "5"}, ctx, &RootFlags{Account: "a@b.com"})
	if err == nil || !strings.Contains(err.Error(), "use only one of --label or --event-color") {
		t.Fatalf("expected conflict error, got %v", err)
	}
	if len(*writes) != 0 {
		t.Fatalf("expected no writes, got %d", len(*writes))
	}
}
