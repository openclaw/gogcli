package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"google.golang.org/api/calendar/v3"
)

func TestCalendarDeleteCmd_ScopeSingle(t *testing.T) {
	svc, closeSvc := newCalendarServiceForTest(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := strings.TrimPrefix(r.URL.Path, "/calendar/v3")
		switch {
		case r.Method == http.MethodGet && path == "/calendars/cal@example.com/events/ev":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":         "ev",
				"recurrence": []string{"RRULE:FREQ=DAILY"},
			})
			return
		case r.Method == http.MethodGet && strings.HasPrefix(path, "/calendars/cal@example.com/events/ev/instances"):
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []map[string]any{
					{
						"id": "ev_1",
						"originalStartTime": map[string]any{
							"dateTime": "2025-01-02T10:00:00Z",
						},
					},
				},
			})
			return
		case r.Method == http.MethodDelete && path == "/calendars/cal@example.com/events/ev_1":
			w.WriteHeader(http.StatusNoContent)
			return
		default:
			http.NotFound(w, r)
			return
		}
	}))
	defer closeSvc()
	ctx, output := newCalendarTestJSONContext(t, svc)

	cmd := CalendarDeleteCmd{
		CalendarID:        "cal@example.com",
		EventID:           "ev",
		Scope:             scopeSingle,
		OriginalStartTime: "2025-01-02T10:00:00Z",
	}
	flags := &RootFlags{Account: "a@b.com", Force: true}
	if err := cmd.Run(ctx, flags); err != nil {
		t.Fatalf("CalendarDeleteCmd: %v", err)
	}
	var payload struct {
		Deleted bool   `json:"deleted"`
		EventID string `json:"eventId"`
	}
	if err := json.Unmarshal(output.Bytes(), &payload); err != nil {
		t.Fatalf("decode output: %v", err)
	}
	if !payload.Deleted || payload.EventID != "ev_1" {
		t.Fatalf("unexpected output: %#v", payload)
	}
}

func TestCalendarDeleteCmd_ScopeSingleRejectsRepeatedPageToken(t *testing.T) {
	var instanceCalls atomic.Int32
	var deleted bool
	svc, closeSvc := newCalendarServiceForTest(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := strings.TrimPrefix(r.URL.Path, "/calendar/v3")
		switch {
		case r.Method == http.MethodGet && path == "/calendars/cal@example.com/events/ev":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":         "ev",
				"recurrence": []string{"RRULE:FREQ=DAILY"},
			})
			return
		case r.Method == http.MethodGet && strings.HasPrefix(path, "/calendars/cal@example.com/events/ev/instances"):
			if instanceCalls.Add(1) > 2 {
				http.Error(w, "unexpected extra page request", http.StatusBadRequest)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []map[string]any{
					{
						"id": "ev_other",
						"originalStartTime": map[string]any{
							"dateTime": "2025-01-03T10:00:00Z",
						},
					},
				},
				"nextPageToken": "stuck",
			})
			return
		case r.Method == http.MethodDelete:
			deleted = true
			w.WriteHeader(http.StatusNoContent)
			return
		default:
			http.NotFound(w, r)
			return
		}
	}))
	defer closeSvc()
	ctx, output := newCalendarTestJSONContext(t, svc)

	cmd := CalendarDeleteCmd{
		CalendarID:        "cal@example.com",
		EventID:           "ev",
		Scope:             scopeSingle,
		OriginalStartTime: "2025-01-02T10:00:00Z",
	}
	err := cmd.Run(ctx, &RootFlags{Account: "a@b.com", Force: true})
	if err == nil || !strings.Contains(err.Error(), "repeated page token") {
		t.Fatalf("err = %v after %d instance calls", err, instanceCalls.Load())
	}
	if instanceCalls.Load() != 2 {
		t.Fatalf("instance calls = %d, want 2", instanceCalls.Load())
	}
	if deleted {
		t.Fatalf("delete must not run after a pagination loop")
	}
	if output.Len() != 0 {
		t.Fatalf("unexpected output: %s", output.Bytes())
	}
}

func TestCalendarDeleteCmd_SendUpdates(t *testing.T) {
	var gotSendUpdates string
	svc, closeSvc := newCalendarServiceForTest(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := strings.TrimPrefix(r.URL.Path, "/calendar/v3")
		switch {
		case r.Method == http.MethodGet && path == "/users/me/calendarList":
			// resolveCalendarID() lists calendars and matches by Summary.
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []map[string]any{
					{
						"id":       "cal",
						"summary":  "cal",
						"timeZone": "UTC",
					},
				},
			})
			return
		case r.Method == http.MethodGet && strings.HasPrefix(path, "/calendars/") && !strings.Contains(path, "/events"):
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":       "cal",
				"timeZone": "UTC",
			})
			return
		case r.Method == http.MethodDelete && path == "/calendars/cal/events/ev":
			gotSendUpdates = r.URL.Query().Get("sendUpdates")
			w.WriteHeader(http.StatusNoContent)
			return
		}
		http.NotFound(w, r)
	}))
	defer closeSvc()
	ctx, _ := newCalendarTestJSONContext(t, svc)

	cmd := CalendarDeleteCmd{
		CalendarID:  "cal",
		EventID:     "ev",
		SendUpdates: "all",
	}
	flags := &RootFlags{Account: "a@b.com", Force: true}
	if err := cmd.Run(ctx, flags); err != nil {
		t.Fatalf("CalendarDeleteCmd: %v", err)
	}
	if gotSendUpdates != "all" {
		t.Fatalf("expected sendUpdates=all, got %q", gotSendUpdates)
	}
}

func TestCalendarDeleteCmd_ScopeFuture(t *testing.T) {
	var patchedRecurrence []string
	svc, closeSvc := newCalendarServiceForTest(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := strings.TrimPrefix(r.URL.Path, "/calendar/v3")
		switch {
		case r.Method == http.MethodGet && path == "/calendars/cal@example.com/events/ev":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":         "ev",
				"recurrence": []string{"RRULE:FREQ=DAILY"},
				"etag":       "series-etag",
				"start":      map[string]string{"dateTime": "2025-01-01T10:00:00Z"},
			})
			return
		case r.Method == http.MethodGet && strings.HasPrefix(path, "/calendars/cal@example.com/events/ev/instances"):
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []map[string]any{
					{
						"id": "ev_2",
						"originalStartTime": map[string]any{
							"dateTime": "2025-01-02T10:00:00Z",
						},
					},
				},
			})
			return
		case r.Method == http.MethodDelete && path == "/calendars/cal@example.com/events/ev_2":
			t.Error("must not delete a single instance before truncating the series")
			return
		case r.Method == http.MethodPatch && path == "/calendars/cal@example.com/events/ev":
			var body calendar.Event
			_ = json.NewDecoder(r.Body).Decode(&body)
			patchedRecurrence = append([]string{}, body.Recurrence...)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(body)
			return
		default:
			http.NotFound(w, r)
			return
		}
	}))
	defer closeSvc()
	ctx, output := newCalendarTestJSONContext(t, svc)

	cmd := CalendarDeleteCmd{
		CalendarID:        "cal@example.com",
		EventID:           "ev",
		Scope:             scopeFuture,
		OriginalStartTime: "2025-01-02T10:00:00Z",
	}
	flags := &RootFlags{Account: "a@b.com", Force: true}
	if err := cmd.Run(ctx, flags); err != nil {
		t.Fatalf("CalendarDeleteCmd: %v", err)
	}
	var payload struct {
		Deleted bool   `json:"deleted"`
		EventID string `json:"eventId"`
	}
	if err := json.Unmarshal(output.Bytes(), &payload); err != nil {
		t.Fatalf("decode output: %v", err)
	}
	if !payload.Deleted || payload.EventID != "ev_2" || len(patchedRecurrence) == 0 {
		t.Fatalf("unexpected output: %#v", payload)
	}
}

func TestCalendarDeleteCmd_DryRunSkipsService(t *testing.T) {
	called := false
	factory := func(context.Context, string) (*calendar.Service, error) {
		called = true
		return nil, errors.New("unexpected service creation")
	}

	var output bytes.Buffer
	ctx := withCalendarTestServiceFactory(newCmdRuntimeJSONOutputContext(t, &output, io.Discard), factory)

	cmd := CalendarDeleteCmd{CalendarID: "cal@example.com", EventID: "ev"}
	err := cmd.Run(ctx, &RootFlags{Account: "a@b.com", DryRun: true, NoInput: true})
	if ExitCode(err) != 0 {
		t.Fatalf("expected dry-run exit, got %v", err)
	}
	if called {
		t.Fatalf("expected no service creation during dry-run")
	}
	var payload struct {
		Op      string         `json:"op"`
		Request map[string]any `json:"request"`
	}
	if err := json.Unmarshal(output.Bytes(), &payload); err != nil {
		t.Fatalf("decode output: %v", err)
	}
	if payload.Op != "calendar.delete" || payload.Request["event_id"] != "ev" {
		t.Fatalf("unexpected dry-run output: %#v", payload)
	}
}

func TestCalendarDeleteCmd_ScopeFuture_InstanceEventID(t *testing.T) {
	var patchedRecurrence []string
	svc, closeSvc := newCalendarServiceForTest(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := strings.TrimPrefix(r.URL.Path, "/calendar/v3")
		switch {
		case r.Method == http.MethodGet && path == "/calendars/cal@example.com/events/ev_instance":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":               "ev_instance",
				"recurringEventId": "ev_master",
			})
			return
		case r.Method == http.MethodGet && path == "/calendars/cal@example.com/events/ev_master":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":         "ev_master",
				"recurrence": []string{"RRULE:FREQ=DAILY"},
				"etag":       "series-etag",
				"start":      map[string]string{"dateTime": "2025-01-01T10:00:00Z"},
			})
			return
		case r.Method == http.MethodGet && strings.HasPrefix(path, "/calendars/cal@example.com/events/ev_master/instances"):
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []map[string]any{
					{
						"id": "ev_2",
						"originalStartTime": map[string]any{
							"dateTime": "2025-01-02T10:00:00Z",
						},
					},
				},
			})
			return
		case r.Method == http.MethodDelete && path == "/calendars/cal@example.com/events/ev_2":
			t.Error("must not delete a single instance before truncating the series")
			return
		case r.Method == http.MethodPatch && path == "/calendars/cal@example.com/events/ev_master":
			var body calendar.Event
			_ = json.NewDecoder(r.Body).Decode(&body)
			patchedRecurrence = append([]string{}, body.Recurrence...)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(body)
			return
		default:
			http.NotFound(w, r)
			return
		}
	}))
	defer closeSvc()
	ctx, output := newCalendarTestJSONContext(t, svc)

	cmd := CalendarDeleteCmd{
		CalendarID:        "cal@example.com",
		EventID:           "ev_instance",
		Scope:             scopeFuture,
		OriginalStartTime: "2025-01-02T10:00:00Z",
	}
	flags := &RootFlags{Account: "a@b.com", Force: true}
	if err := cmd.Run(ctx, flags); err != nil {
		t.Fatalf("CalendarDeleteCmd: %v", err)
	}
	var payload struct {
		Deleted bool   `json:"deleted"`
		EventID string `json:"eventId"`
	}
	if err := json.Unmarshal(output.Bytes(), &payload); err != nil {
		t.Fatalf("decode output: %v", err)
	}
	if !payload.Deleted || payload.EventID != "ev_2" || len(patchedRecurrence) == 0 {
		t.Fatalf("unexpected output: %#v", payload)
	}
}
