package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openclaw/gogcli/internal/caldav"
	"github.com/openclaw/gogcli/internal/ui"
)

const (
	alarmTestCalendar = "cal@example.com"
	alarmTestUID      = "ev1@google.com"
)

func alarmTestICS(alarms string) string {
	return "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nBEGIN:VEVENT\r\n" +
		"DTSTART;VALUE=DATE:20270601\r\nDTEND;VALUE=DATE:20270602\r\n" +
		"UID:" + alarmTestUID + "\r\nSUMMARY:Birthday\r\n" + alarms +
		"END:VEVENT\r\nEND:VCALENDAR\r\n"
}

const alarmTestNineAM = "BEGIN:VALARM\r\nACTION:DISPLAY\r\nDESCRIPTION:This is an event reminder\r\nTRIGGER:P0DT9H0M0S\r\nEND:VALARM\r\n"

// alarmTestServer fakes the Calendar REST API and the CalDAV endpoint for one event.
type alarmTestServer struct {
	t *testing.T

	mu           sync.Mutex
	event        map[string]any
	ics          string
	caldavStatus int
	requests     []string
	restBody     map[string]any
	putICS       string
}

func newAlarmTestServer(t *testing.T, allDay bool, ics string) (*alarmTestServer, *httptest.Server) {
	t.Helper()
	event := map[string]any{"id": "ev1", "iCalUID": alarmTestUID, "summary": "Birthday"}
	if allDay {
		event["start"] = map[string]any{"date": "2027-06-01"}
		event["end"] = map[string]any{"date": "2027-06-02"}
	} else {
		event["start"] = map[string]any{"dateTime": "2027-06-01T10:00:00Z"}
		event["end"] = map[string]any{"dateTime": "2027-06-01T11:00:00Z"}
	}
	fake := &alarmTestServer{t: t, event: event, ics: ics}
	srv := httptest.NewServer(http.HandlerFunc(fake.serve))
	t.Cleanup(srv.Close)
	return fake, srv
}

func (s *alarmTestServer) serve(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.requests = append(s.requests, r.Method+" "+r.URL.Path)

	if strings.HasPrefix(r.URL.Path, "/caldav/v2/") {
		s.serveCalDAV(w, r)
		return
	}
	// REST accepts the "primary" alias for the test calendar; CalDAV does not.
	path := strings.TrimPrefix(r.URL.Path, "/calendar/v3")
	path = strings.Replace(path, "/calendars/primary/events", "/calendars/"+alarmTestCalendar+"/events", 1)
	events := "/calendars/" + alarmTestCalendar + "/events"
	switch {
	case r.Method == http.MethodPost && path == events, r.Method == http.MethodPatch && path == events+"/ev1":
		s.restBody = map[string]any{}
		_ = json.NewDecoder(r.Body).Decode(&s.restBody)
		s.writeJSON(w, s.event)
	case r.Method == http.MethodGet && path == events+"/ev1":
		s.writeJSON(w, s.event)
	case r.Method == http.MethodGet && path == events:
		s.writeJSON(w, map[string]any{"items": []any{s.event}})
	case r.Method == http.MethodGet && (path == "/calendars/primary" || path == "/users/me/calendarList/primary"):
		s.writeJSON(w, map[string]any{"id": alarmTestCalendar, "timeZone": "UTC"})
	default:
		http.NotFound(w, r)
	}
}

func (s *alarmTestServer) serveCalDAV(w http.ResponseWriter, r *http.Request) {
	if s.caldavStatus != 0 {
		w.WriteHeader(s.caldavStatus)
		return
	}
	collection := "/caldav/v2/" + alarmTestCalendar + "/events/"
	object := collection + alarmTestUID + ".ics"
	switch {
	case r.Method == "PROPFIND" && r.URL.Path == collection:
		w.WriteHeader(http.StatusMultiStatus)
	case r.Method == "REPORT" && r.URL.Path == collection:
		w.WriteHeader(http.StatusMultiStatus)
		_, _ = io.WriteString(w, `<D:multistatus xmlns:D="DAV:" xmlns:c="urn:ietf:params:xml:ns:caldav"><D:response><D:propstat><D:prop><c:calendar-data>`+
			s.ics+`</c:calendar-data></D:prop></D:propstat></D:response></D:multistatus>`)
	case r.Method == http.MethodGet && r.URL.Path == object:
		_, _ = io.WriteString(w, s.ics)
	case r.Method == http.MethodPut && r.URL.Path == object:
		data, _ := io.ReadAll(r.Body)
		s.putICS = string(data)
		s.ics = s.putICS
		w.WriteHeader(http.StatusNoContent)
	default:
		http.NotFound(w, r)
	}
}

func (s *alarmTestServer) writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func (s *alarmTestServer) saw(prefix string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, request := range s.requests {
		if strings.HasPrefix(request, prefix) {
			return true
		}
	}
	return false
}

func (s *alarmTestServer) sawCalDAV() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, request := range s.requests {
		if strings.Contains(request, " /caldav/") {
			return true
		}
	}
	return false
}

func alarmTestContext(t *testing.T, srv *httptest.Server) (context.Context, *bytes.Buffer) {
	t.Helper()
	ctx, output := newCalendarTestJSONContext(t, newCalendarServiceFromServer(t, srv))
	return withRawTestHTTP(t, ctx, srv.URL), output
}

func alarmTestFlags() *RootFlags {
	return &RootFlags{Account: "a@b.com"}
}

// allDayFromOutput returns reminders.allDay of the first event in JSON output
// and whether the field was present.
func allDayFromOutput(t *testing.T, output string) ([]allDayReminder, bool) {
	t.Helper()
	var parsed struct {
		Event  json.RawMessage   `json:"event"`
		Events []json.RawMessage `json:"events"`
	}
	if err := json.Unmarshal([]byte(output), &parsed); err != nil {
		t.Fatalf("output is not JSON: %v\n%s", err, output)
	}
	raw := parsed.Event
	if raw == nil && len(parsed.Events) > 0 {
		raw = parsed.Events[0]
	}
	var event struct {
		Reminders map[string]json.RawMessage `json:"reminders"`
	}
	if err := json.Unmarshal(raw, &event); err != nil {
		t.Fatalf("event is not JSON: %v\n%s", err, output)
	}
	field, ok := event.Reminders["allDay"]
	if !ok {
		return nil, false
	}
	var reminders []allDayReminder
	if err := json.Unmarshal(field, &reminders); err != nil {
		t.Fatalf("allDay is not a reminder list: %v", err)
	}
	return reminders, true
}

func TestCalendarCreateAllDayTimeOfDayReminders(t *testing.T) {
	fake, srv := newAlarmTestServer(t, true, alarmTestICS(""))
	ctx, output := alarmTestContext(t, srv)

	err := runKong(t, &CalendarCreateCmd{}, []string{
		alarmTestCalendar, "--summary", "Birthday", "--from", "2027-06-01", "--to", "2027-06-02", "--all-day",
		"--reminder", "popup:0d@9am", "--reminder", "email:1d@6pm",
	}, ctx, alarmTestFlags())
	if err != nil {
		t.Fatalf("runKong: %v", err)
	}

	if !strings.Contains(fake.putICS, "ACTION:DISPLAY\r\nDESCRIPTION:This is an event reminder\r\nTRIGGER:PT9H\r\n") {
		t.Errorf("9am alarm missing from PUT:\n%s", fake.putICS)
	}
	if !strings.Contains(fake.putICS, "ATTENDEE:mailto:a@b.com\r\nTRIGGER:-PT6H\r\n") {
		t.Errorf("day-before email alarm missing from PUT:\n%s", fake.putICS)
	}
	if !strings.Contains(fake.putICS, "SUMMARY:Birthday\r\n") {
		t.Errorf("PUT dropped event content:\n%s", fake.putICS)
	}

	reminders, _ := fake.restBody["reminders"].(map[string]any)
	overrides, _ := reminders["overrides"].([]any)
	if reminders["useDefault"] != false || len(overrides) != 1 {
		t.Errorf("REST reminders = %v", fake.restBody["reminders"])
	}

	got, ok := allDayFromOutput(t, output.String())
	if !ok || len(got) != 2 || got[0] != (allDayReminder{"email", 1, "18:00"}) || got[1] != (allDayReminder{"popup", 0, "09:00"}) {
		t.Errorf("output allDay = %+v (present %v)", got, ok)
	}

	wantOrder := []string{"PROPFIND /caldav", "POST /calendar", "GET /caldav", "PUT /caldav"}
	next := 0
	for _, request := range fake.requests {
		if next < len(wantOrder) && strings.HasPrefix(request, wantOrder[next]) {
			next++
		}
	}
	if next != len(wantOrder) {
		t.Errorf("requests out of order: %v", fake.requests)
	}
}

func TestCalendarCreateTimeOfDayReminderRequiresAllDay(t *testing.T) {
	fake, srv := newAlarmTestServer(t, false, "")
	ctx, _ := alarmTestContext(t, srv)

	err := runKong(t, &CalendarCreateCmd{}, []string{
		alarmTestCalendar, "--summary", "Meeting", "--from", "2027-06-01T10:00:00Z", "--to", "2027-06-01T11:00:00Z",
		"--reminder", "popup:0d@9am",
	}, ctx, alarmTestFlags())
	if err == nil || !strings.Contains(err.Error(), "only apply to all-day events") {
		t.Fatalf("error = %v", err)
	}
	if len(fake.requests) != 0 {
		t.Errorf("unexpected requests: %v", fake.requests)
	}
}

func TestCalendarCreateFailsBeforeInsertWhenCalDAVUnavailable(t *testing.T) {
	fake, srv := newAlarmTestServer(t, true, alarmTestICS(""))
	fake.caldavStatus = http.StatusForbidden
	ctx, _ := alarmTestContext(t, srv)

	err := runKong(t, &CalendarCreateCmd{}, []string{
		alarmTestCalendar, "--summary", "Birthday", "--from", "2027-06-01", "--to", "2027-06-02", "--all-day",
		"--reminder", "popup:0d@9am",
	}, ctx, alarmTestFlags())
	if err == nil || !strings.Contains(err.Error(), "caldav.googleapis.com") {
		t.Fatalf("error = %v", err)
	}
	if fake.saw("POST ") {
		t.Errorf("event was created despite CalDAV being unavailable: %v", fake.requests)
	}
}

func TestCalendarCreateDryRunShowsAllDayReminders(t *testing.T) {
	fake, srv := newAlarmTestServer(t, true, alarmTestICS(""))
	ctx, output := alarmTestContext(t, srv)

	flags := alarmTestFlags()
	flags.DryRun = true
	err := runKong(t, &CalendarCreateCmd{}, []string{
		alarmTestCalendar, "--summary", "Birthday", "--from", "2027-06-01", "--to", "2027-06-02", "--all-day",
		"--reminder", "popup:0d@9am",
	}, ctx, flags)
	if err != nil && ExitCode(err) != 0 {
		t.Fatalf("runKong: %v", err)
	}
	if !strings.Contains(output.String(), `"all_day_reminders"`) || !strings.Contains(output.String(), `"09:00"`) {
		t.Errorf("dry-run output missing all-day reminders: %s", output.String())
	}
	if len(fake.requests) != 0 {
		t.Errorf("dry run made requests: %v", fake.requests)
	}
}

func TestCalendarUpdateAllDayTimeOfDayReminders(t *testing.T) {
	fake, srv := newAlarmTestServer(t, true, alarmTestICS(alarmTestNineAM))
	ctx, output := alarmTestContext(t, srv)

	err := runKong(t, &CalendarUpdateCmd{}, []string{
		alarmTestCalendar, "ev1", "--reminder", "popup:0d@18:00",
	}, ctx, alarmTestFlags())
	if err != nil {
		t.Fatalf("runKong: %v", err)
	}
	if strings.Contains(fake.putICS, "TRIGGER:P0DT9H0M0S") || !strings.Contains(fake.putICS, "TRIGGER:PT18H\r\n") {
		t.Errorf("alarms were not replaced:\n%s", fake.putICS)
	}
	if !fake.saw("PATCH ") {
		t.Errorf("event was not patched: %v", fake.requests)
	}
	got, ok := allDayFromOutput(t, output.String())
	if !ok || len(got) != 1 || got[0] != (allDayReminder{"popup", 0, "18:00"}) {
		t.Errorf("output allDay = %+v (present %v)", got, ok)
	}
}

func TestCalendarUpdateTimeOfDayReminderRejectsTimedEvent(t *testing.T) {
	fake, srv := newAlarmTestServer(t, false, "")
	ctx, _ := alarmTestContext(t, srv)

	err := runKong(t, &CalendarUpdateCmd{}, []string{
		alarmTestCalendar, "ev1", "--reminder", "popup:0d@9am",
	}, ctx, alarmTestFlags())
	if err == nil || !strings.Contains(err.Error(), "only apply to all-day events") {
		t.Fatalf("error = %v", err)
	}
	if fake.saw("PATCH ") || fake.sawCalDAV() {
		t.Errorf("event was changed: %v", fake.requests)
	}
}

func TestCalendarUpdateTimeOfDayReminderRejectsFutureScope(t *testing.T) {
	fake, srv := newAlarmTestServer(t, true, alarmTestICS(""))
	ctx, _ := alarmTestContext(t, srv)

	err := runKong(t, &CalendarUpdateCmd{}, []string{
		alarmTestCalendar, "ev1", "--scope", "future", "--original-start", "2027-06-01", "--reminder", "popup:0d@9am",
	}, ctx, alarmTestFlags())
	if err == nil || !strings.Contains(err.Error(), "--scope all or single") {
		t.Fatalf("error = %v", err)
	}
	if len(fake.requests) != 0 {
		t.Errorf("unexpected requests: %v", fake.requests)
	}
}

func TestCalendarUpdateFailsBeforePatchWhenCalDAVUnavailable(t *testing.T) {
	fake, srv := newAlarmTestServer(t, true, alarmTestICS(""))
	fake.caldavStatus = http.StatusForbidden
	ctx, _ := alarmTestContext(t, srv)

	err := runKong(t, &CalendarUpdateCmd{}, []string{
		alarmTestCalendar, "ev1", "--reminder", "popup:0d@9am",
	}, ctx, alarmTestFlags())
	if err == nil || !strings.Contains(err.Error(), "caldav.googleapis.com") {
		t.Fatalf("error = %v", err)
	}
	if fake.saw("PATCH ") {
		t.Errorf("event was patched despite CalDAV being unavailable: %v", fake.requests)
	}
}

func TestCalendarUpdatePlainReminderDoesNotUseCalDAV(t *testing.T) {
	fake, srv := newAlarmTestServer(t, true, alarmTestICS(alarmTestNineAM))
	ctx, output := alarmTestContext(t, srv)

	err := runKong(t, &CalendarUpdateCmd{}, []string{
		alarmTestCalendar, "ev1", "--reminder", "popup:1d",
	}, ctx, alarmTestFlags())
	if err != nil {
		t.Fatalf("runKong: %v", err)
	}
	if fake.sawCalDAV() {
		t.Errorf("plain reminder used CalDAV: %v", fake.requests)
	}
	if _, ok := allDayFromOutput(t, output.String()); ok {
		t.Errorf("output reported allDay without checking: %s", output.String())
	}
}

func TestCalendarUpdateNoRemindersClearsAllDayAlarms(t *testing.T) {
	fake, srv := newAlarmTestServer(t, true, alarmTestICS(alarmTestNineAM))
	ctx, output := alarmTestContext(t, srv)

	err := runKong(t, &CalendarUpdateCmd{}, []string{alarmTestCalendar, "ev1", "--no-reminders"}, ctx, alarmTestFlags())
	if err != nil {
		t.Fatalf("runKong: %v", err)
	}
	if fake.putICS == "" || strings.Contains(fake.putICS, "BEGIN:VALARM") {
		t.Errorf("alarms were not cleared:\n%s", fake.putICS)
	}
	got, ok := allDayFromOutput(t, output.String())
	if !ok || len(got) != 0 {
		t.Errorf("output allDay = %+v (present %v), want present and empty", got, ok)
	}
}

func TestCalendarUpdateNoRemindersSucceedsWithoutCalDAV(t *testing.T) {
	fake, srv := newAlarmTestServer(t, true, alarmTestICS(alarmTestNineAM))
	fake.caldavStatus = http.StatusForbidden
	ctx, output := alarmTestContext(t, srv)

	err := runKong(t, &CalendarUpdateCmd{}, []string{alarmTestCalendar, "ev1", "--no-reminders"}, ctx, alarmTestFlags())
	if err != nil {
		t.Fatalf("runKong: %v", err)
	}
	if !fake.saw("PATCH ") {
		t.Errorf("event was not patched: %v", fake.requests)
	}
	if _, ok := allDayFromOutput(t, output.String()); ok {
		t.Errorf("output reported allDay although CalDAV was unavailable: %s", output.String())
	}
}

func TestCalendarUpdateNoRemindersSkipsCalDAVForTimedEvent(t *testing.T) {
	fake, srv := newAlarmTestServer(t, false, "")
	ctx, _ := alarmTestContext(t, srv)

	if err := runKong(t, &CalendarUpdateCmd{}, []string{alarmTestCalendar, "ev1", "--no-reminders"}, ctx, alarmTestFlags()); err != nil {
		t.Fatalf("runKong: %v", err)
	}
	if fake.sawCalDAV() {
		t.Errorf("timed event used CalDAV: %v", fake.requests)
	}
}

func TestCalendarEventShowsAllDayReminders(t *testing.T) {
	cases := []struct {
		name         string
		allDay       bool
		ics          string
		caldavStatus int
		wantPresent  bool
		want         []allDayReminder
		wantCalDAV   bool
	}{
		{"with reminders", true, alarmTestICS(alarmTestNineAM), 0, true, []allDayReminder{{"popup", 0, "09:00"}}, true},
		{"checked and none", true, alarmTestICS(""), 0, true, []allDayReminder{}, true},
		{"caldav unavailable", true, alarmTestICS(alarmTestNineAM), http.StatusForbidden, false, nil, true},
		{"caldav error", true, alarmTestICS(alarmTestNineAM), http.StatusInternalServerError, false, nil, true},
		{"timed event", false, "", 0, false, nil, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fake, srv := newAlarmTestServer(t, tc.allDay, tc.ics)
			fake.caldavStatus = tc.caldavStatus
			ctx, output := alarmTestContext(t, srv)

			if err := runKong(t, &CalendarEventCmd{}, []string{alarmTestCalendar, "ev1"}, ctx, alarmTestFlags()); err != nil {
				t.Fatalf("runKong: %v", err)
			}
			got, present := allDayFromOutput(t, output.String())
			if present != tc.wantPresent || len(got) != len(tc.want) {
				t.Fatalf("allDay = %+v (present %v), want %+v (present %v)", got, present, tc.want, tc.wantPresent)
			}
			for i := range tc.want {
				if got[i] != tc.want[i] {
					t.Errorf("allDay[%d] = %+v, want %+v", i, got[i], tc.want[i])
				}
			}
			if fake.sawCalDAV() != tc.wantCalDAV {
				t.Errorf("CalDAV used = %v, want %v: %v", fake.sawCalDAV(), tc.wantCalDAV, fake.requests)
			}
		})
	}
}

func TestCalendarEventTextShowsAllDayReminders(t *testing.T) {
	_, srv := newAlarmTestServer(t, true, alarmTestICS(alarmTestNineAM))
	var out bytes.Buffer
	u, err := ui.New(ui.Options{Stdout: &out, Stderr: io.Discard, Color: "never"})
	if err != nil {
		t.Fatal(err)
	}
	ctx := withCalendarTestService(ui.WithUI(newCmdRuntimeOutputContext(t, &out, io.Discard), u), newCalendarServiceFromServer(t, srv))
	ctx = withRawTestHTTP(t, ctx, srv.URL)

	if err := runKong(t, &CalendarEventCmd{}, []string{alarmTestCalendar, "ev1"}, ctx, alarmTestFlags()); err != nil {
		t.Fatalf("runKong: %v", err)
	}
	if !strings.Contains(out.String(), "all-day-reminders\tpopup:0d@09:00") {
		t.Errorf("text output missing all-day reminders:\n%s", out.String())
	}
}

func TestCalendarEventsListShowsAllDayReminders(t *testing.T) {
	fake, srv := newAlarmTestServer(t, true, alarmTestICS(alarmTestNineAM))
	ctx, output := alarmTestContext(t, srv)

	err := runKong(t, &CalendarEventsCmd{}, []string{
		alarmTestCalendar, "--from", "2027-06-01T00:00:00Z", "--to", "2027-06-03T00:00:00Z",
	}, ctx, alarmTestFlags())
	if err != nil {
		t.Fatalf("runKong: %v", err)
	}
	got, ok := allDayFromOutput(t, output.String())
	if !ok || len(got) != 1 || got[0] != (allDayReminder{"popup", 0, "09:00"}) {
		t.Errorf("output allDay = %+v (present %v)", got, ok)
	}
	if !fake.saw("REPORT /caldav") {
		t.Errorf("list did not query CalDAV: %v", fake.requests)
	}
}

func TestCalendarEventsListSkipsCalDAVWithoutAllDayEvents(t *testing.T) {
	fake, srv := newAlarmTestServer(t, false, "")
	ctx, output := alarmTestContext(t, srv)

	err := runKong(t, &CalendarEventsCmd{}, []string{
		alarmTestCalendar, "--from", "2027-06-01T00:00:00Z", "--to", "2027-06-03T00:00:00Z",
	}, ctx, alarmTestFlags())
	if err != nil {
		t.Fatalf("runKong: %v", err)
	}
	if fake.sawCalDAV() {
		t.Errorf("list of timed events used CalDAV: %v", fake.requests)
	}
	if _, ok := allDayFromOutput(t, output.String()); ok {
		t.Errorf("timed event reported allDay: %s", output.String())
	}
}

func TestCalendarPrimaryAliasResolvesCalDAVCalendar(t *testing.T) {
	cases := []struct {
		name string
		cmd  any
		args []string
		want allDayReminder
	}{
		{"update", &CalendarUpdateCmd{}, []string{"primary", "ev1", "--reminder", "popup:0d@18:00"}, allDayReminder{"popup", 0, "18:00"}},
		{"event", &CalendarEventCmd{}, []string{"primary", "ev1"}, allDayReminder{"popup", 0, "09:00"}},
		{"events", &CalendarEventsCmd{}, []string{"primary", "--from", "2027-06-01T00:00:00Z", "--to", "2027-06-03T00:00:00Z"}, allDayReminder{"popup", 0, "09:00"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fake, srv := newAlarmTestServer(t, true, alarmTestICS(alarmTestNineAM))
			ctx, output := alarmTestContext(t, srv)

			if err := runKong(t, tc.cmd, tc.args, ctx, alarmTestFlags()); err != nil {
				t.Fatalf("runKong: %v", err)
			}

			got, ok := allDayFromOutput(t, output.String())
			if !ok || len(got) != 1 || got[0] != tc.want {
				t.Errorf("output allDay = %+v (present %v)", got, ok)
			}

			if fake.saw("PROPFIND /caldav/v2/primary") || fake.saw("GET /caldav/v2/primary") || fake.saw("REPORT /caldav/v2/primary") {
				t.Errorf("CalDAV was addressed by the primary alias: %v", fake.requests)
			}

			if !fake.saw("GET /caldav/v2/"+alarmTestCalendar) && !fake.saw("REPORT /caldav/v2/"+alarmTestCalendar) {
				t.Errorf("CalDAV was not addressed by the resolved calendar ID: %v", fake.requests)
			}
		})
	}
}

func TestCalendarEmailAlarmAttendeeNeedsRealMailbox(t *testing.T) {
	cases := map[string]string{
		"a@b.com":                     "a@b.com",
		accessTokenPlaceholderAccount: "",
		adcPlaceholderAccount:         "",
	}
	for account, want := range cases {
		alarms := &calendarAlarms{account: account}
		if got := alarms.emailAttendee(); got != want {
			t.Errorf("emailAttendee(%q) = %q, want %q", account, got, want)
		}
	}

	// Without an address the alarm is still written; Google fills in the mailbox.
	updated, err := caldav.ReplaceAlarms(alarmTestICS(""), "", []caldav.Alarm{{Action: caldav.ActionEmail, Offset: 9 * time.Hour}}, "")
	if err != nil {
		t.Fatalf("ReplaceAlarms: %v", err)
	}

	if !strings.Contains(updated, "ACTION:EMAIL\r\n") || strings.Contains(updated, "ATTENDEE:") {
		t.Errorf("unexpected alarm:\n%s", updated)
	}
}

func TestCalendarUpdateFailsBeforePatchWhenCalendarNotInCalDAV(t *testing.T) {
	fake, srv := newAlarmTestServer(t, true, alarmTestICS(""))
	fake.caldavStatus = http.StatusNotFound
	ctx, _ := alarmTestContext(t, srv)

	err := runKong(t, &CalendarUpdateCmd{}, []string{
		alarmTestCalendar, "ev1", "--reminder", "popup:0d@9am",
	}, ctx, alarmTestFlags())
	if err == nil || !strings.Contains(err.Error(), "not available through CalDAV") {
		t.Fatalf("error = %v", err)
	}

	if fake.saw("PATCH ") {
		t.Errorf("event was patched: %v", fake.requests)
	}
}
