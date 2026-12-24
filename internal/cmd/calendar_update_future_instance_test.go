package cmd

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"google.golang.org/api/calendar/v3"
)

func TestCalendarUpdateCmd_ScopeFuture(t *testing.T) {
	for _, mode := range []string{"partial cancellation", "restorable", "ignored trim", "missing until cancellation", "missing cancellation", "clear", "guests", "count-first", "series", "instance", "insert failure", "bad successor", "exception failure", "concurrent edit", "truncate failure"} {
		t.Run(mode, func(t *testing.T) {
			start := &calendar.EventDateTime{DateTime: "2027-03-13T18:00:00Z", TimeZone: "America/Los_Angeles"}
			end := &calendar.EventDateTime{DateTime: "2027-03-13T18:30:00Z"}
			parent := &calendar.Event{Creator: &calendar.EventCreator{Email: "a@b.com"}, Organizer: &calendar.EventOrganizer{Email: "a@b.com", Self: true}, Id: "s", Etag: "v1", ICalUID: "uid", Summary: "old", Location: "office", Recurrence: []string{"RRULE:FREQ=DAILY;COUNT=3"}, Start: &calendar.EventDateTime{DateTime: "2027-03-12T18:00:00Z"}, End: &calendar.EventDateTime{DateTime: "2027-03-12T18:30:00Z", TimeZone: start.TimeZone}}
			if mode == "missing until cancellation" {
				parent.Recurrence = []string{"RRULE:FREQ=DAILY;UNTIL=20270314T170000Z"}
			}
			if mode == "count-first" {
				parent.Recurrence = []string{"RRULE:COUNT=3;FREQ=DAILY"}
			}
			target := &calendar.Event{Id: "i", RecurringEventId: "s", Start: start, End: end, OriginalStartTime: start}
			cancelled := &calendar.Event{Id: "c", RecurringEventId: "s", Status: "cancelled", OriginalStartTime: &calendar.EventDateTime{DateTime: "2027-03-14T17:00:00Z"}}
			if mode == "restorable" {
				cancelled.Summary = "retained"
				cancelled.Start = &calendar.EventDateTime{DateTime: "2027-03-14T20:00:00Z"}
				cancelled.End = &calendar.EventDateTime{DateTime: "2027-03-14T20:45:00Z"}
			}
			var inserted calendar.Event
			var writes []string
			reads := 0
			svc, closeSvc := newCalendarServiceForTest(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				path := strings.TrimPrefix(r.URL.Path, "/calendar/v3/calendars/cal/events")
				path = strings.TrimPrefix(path, "/calendars/cal/events")
				q := r.URL.Query()
				w.Header().Set("Content-Type", "application/json")
				send := func(v any) { _ = json.NewEncoder(w).Encode(v) }
				if r.Method != http.MethodGet {
					writes = append(writes, r.Method+path)
					if q.Get("sendUpdates") != "all" {
						t.Error("missing sendUpdates")
					}
				}
				switch {
				case r.Method == http.MethodGet && strings.HasSuffix(path, "/users/me/calendarList"):
					send(map[string]any{"items": []map[string]string{{"id": "cal", "timeZone": "UTC"}}})
				case r.Method == http.MethodGet && path == "/c":
					if mode == "partial cancellation" {
						cancelled.Location = "moved"
					}
					send(cancelled)
				case r.Method == http.MethodGet && path == "/i":
					send(target)
				case r.Method == http.MethodGet && path == "/s":
					send(parent)
				case r.Method == http.MethodGet && path == "":
					if q.Get("iCalUID") != "uid" || q.Get("showDeleted") != "true" {
						t.Error("unscoped exceptions")
					}
					reads++
					if mode == "concurrent edit" && reads == 2 {
						cancelled.OriginalStartTime = &calendar.EventDateTime{DateTime: "2027-03-15T17:00:00Z"}
					}
					if strings.HasPrefix(mode, "missing ") {
						send(&calendar.Events{Items: []*calendar.Event{parent}})
						return
					}
					send(&calendar.Events{Items: []*calendar.Event{parent, cancelled}})
				case path == "/s/instances" && q.Get("originalStart") != "":
					send(&calendar.Events{Items: []*calendar.Event{target}})
				case path == "/s/instances":
					if q.Get("pageToken") == "" {
						send(&calendar.Events{Items: []*calendar.Event{{OriginalStartTime: parent.Start}}, NextPageToken: "next"})
					} else {
						send(&calendar.Events{Items: []*calendar.Event{cancelled, target}})
					}
				case r.Method == http.MethodPost && path == "":
					if mode == "insert failure" {
						http.Error(w, "insert failed", http.StatusBadRequest)
						return
					}
					if err := json.NewDecoder(r.Body).Decode(&inserted); err != nil {
						t.Error(err)
					}
					expectedRule := "RRULE:FREQ=DAILY;COUNT=2"
					if mode == "missing until cancellation" {
						expectedRule = parent.Recurrence[0]
					}
					if inserted.Id == "" || inserted.Id == "s" || inserted.Summary != "new" || inserted.Location != "office" || inserted.Start.DateTime != start.DateTime || inserted.Start.TimeZone != start.TimeZone || inserted.End.TimeZone != start.TimeZone || !sameFutureRule(inserted.Recurrence, expectedRule) {
						t.Errorf("wrong successor %+v", inserted)
					}
					if mode == "bad successor" {
						inserted.RecurringEventId = "s"
					}
					send(inserted)
				case path == "/"+inserted.Id+"/instances":
					send(&calendar.Events{Items: []*calendar.Event{{Id: "new-c", Etag: "n1", OriginalStartTime: cancelled.OriginalStartTime, RecurringEventId: inserted.Id}}})
				case r.Method == http.MethodPut && path == "/new-c":
					var body calendar.Event
					if decodeErr := json.NewDecoder(r.Body).Decode(&body); decodeErr != nil || body.Summary != "retained" || body.Status != "cancelled" || body.Start == nil || body.Start.DateTime != cancelled.Start.DateTime || r.Header.Get("If-Match") != "n1" {
						t.Errorf("lost cancellation details: %v", decodeErr)
					}
					body.RecurringEventId = inserted.Id
					send(body)
				case r.Method == http.MethodDelete && path == "/new-c":
					if r.Header.Get("If-Match") != "n1" {
						t.Error("missing instance precondition")
					}
					if mode == "exception failure" {
						http.Error(w, "precondition failed", http.StatusPreconditionFailed)
						return
					}
					w.WriteHeader(http.StatusNoContent)
				case r.Method == http.MethodPatch && path == "/s":
					body, _ := io.ReadAll(r.Body)
					if r.Header.Get("If-Match") != "v1" || !strings.Contains(string(body), "UNTIL=20270313T175959Z") {
						t.Errorf("unsafe trim %s", body)
					}
					if mode == "truncate failure" {
						http.Error(w, "precondition failed", http.StatusPreconditionFailed)
						return
					}
					if mode == "ignored trim" {
						send(parent)
						return
					}
					_, _ = w.Write(body)
				case r.Method == http.MethodGet && strings.HasSuffix(path, "/calendars/cal"):
					send(map[string]string{"id": "cal", "timeZone": "UTC"})
				default:
					t.Errorf("unexpected %s %s", r.Method, r.URL)
					http.NotFound(w, r)
				}
			}))
			defer closeSvc()
			ctx := withCalendarTestService(newCmdRuntimeJSONOutputContext(t, io.Discard, io.Discard), svc)
			id := "s"
			if mode == "instance" {
				id = "i"
			}
			if mode == "clear" || mode == "guests" {
				field := "Recurrence"
				if mode == "guests" {
					field = "Attendees"
				}
				m := calendarMutationContext{svc: svc, calendarID: "cal", account: "a@b.com"}
				_, err := m.updateFuture(ctx, recurringScopeResolution{Parent: parent, Instance: target}, &calendar.Event{ForceSendFields: []string{field}}, "all")
				if err == nil || len(writes) != 0 {
					t.Fatalf("unrepresentable %s change: writes=%v, err=%v", field, writes, err)
				}
				return
			}
			err := runKong(t, &CalendarUpdateCmd{}, []string{"cal", id, "--summary", "new", "--scope", "future", "--original-start", start.DateTime, "--send-updates", "all"}, ctx, &RootFlags{Account: "a@b.com"})
			if mode == "partial cancellation" {
				if err == nil || len(writes) != 0 || !strings.Contains(err.Error(), "without its times") {
					t.Fatalf("lost metadata: %v %v", err, writes)
				}
				return
			}
			want := "POST,DELETE/new-c,PATCH/s"
			switch mode {
			case "restorable":
				want = "POST,PUT/new-c,PATCH/s"
			case "insert failure", "bad successor":
				want = "POST"
			case "exception failure", "concurrent edit":
				want = "POST,DELETE/new-c"
			}
			if strings.Join(writes, ",") != want {
				t.Fatalf("writes=%v want %s err=%v", writes, want, err)
			}
			if strings.HasPrefix(mode, "missing ") || mode == "restorable" || mode == "series" || mode == "instance" || mode == "count-first" {
				if err != nil {
					t.Fatal(err)
				}
			} else if err == nil || !strings.Contains(err.Error(), "successor") || !strings.Contains(err.Error(), "retrying") {
				t.Fatalf("missing recovery context: %v", err)
			}
		})
	}
}

func TestCalendarFutureCopy(t *testing.T) {
	parent := &calendar.Event{Summary: "old", Location: "office"}
	exception := &calendar.Event{Summary: "old", Location: "cafe", Reminders: &calendar.EventReminders{Overrides: []*calendar.EventReminder{{Method: "popup"}}}}
	body, err := futureCopy(exception, parent, &calendar.Event{Summary: "new", Location: "park"})
	if err != nil || body.Summary != "old" || body.Location != "cafe" {
		t.Fatalf("body=%v err=%v", body, err)
	}
	b, err := json.Marshal(body)
	if err != nil || !strings.Contains(string(b), `"minutes":0`) {
		t.Fatalf("reminder: %s %v", b, err)
	}
	exception.EventLabelId = "special"
	body, err = futureCopy(exception, parent, &calendar.Event{ColorId: "3"})
	if err != nil || body.EventLabelId != "special" || body.ColorId != "" {
		t.Fatal("lost exception label")
	}
	exception.ConferenceData = &calendar.ConferenceData{}
	if _, err = futureCopy(exception, parent, &calendar.Event{}); err == nil {
		t.Fatal("shared conference")
	}
	parent.EndTimeUnspecified = true
	if _, err = futureCopy(parent, parent, &calendar.Event{}); err == nil {
		t.Fatal("unspecified end converted to fixed time")
	}
	parent.EndTimeUnspecified = false
	parent.Attendees = []*calendar.EventAttendee{{Email: "a@example.com"}}
	if _, err = futureCopy(parent, parent, &calendar.Event{}); err == nil {
		t.Fatal("silent guest split")
	}
	parent.Attendees[0].Resource = true
	if _, err = futureCopy(parent, parent, &calendar.Event{}); err == nil {
		t.Fatal("competing resource booking")
	}
}
