package cmd

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestCalendarMoreCommands_Text(t *testing.T) {
	svc, closeCalendar := newCalendarServiceForTest(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := strings.TrimPrefix(r.URL.Path, "/calendar/v3")
		switch {
		case path == "/users/me/calendarList" && r.Method == http.MethodGet:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []map[string]any{
					{"id": "cal1", "summary": "Primary", "accessRole": "owner"},
				},
			})
			return
		case strings.Contains(path, "/calendars/cal1/acl") && r.Method == http.MethodGet:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []map[string]any{
					{"role": "reader", "scope": map[string]any{"type": "user", "value": "a@b.com"}},
				},
			})
			return
		case strings.Contains(path, "/calendars/cal1/events/evt1") && r.Method == http.MethodGet:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":       "evt1",
				"summary":  "Old",
				"start":    map[string]any{"dateTime": "2025-01-01T10:00:00Z"},
				"end":      map[string]any{"dateTime": "2025-01-01T11:00:00Z"},
				"htmlLink": "http://example.com/event",
			})
			return
		case strings.Contains(path, "/calendars/cal1/events/evt1") && (r.Method == http.MethodPut || r.Method == http.MethodPatch):
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":       "evt1",
				"summary":  "Updated",
				"htmlLink": "http://example.com/event",
			})
			return
		case strings.Contains(path, "/calendars/cal1/events/evt1") && r.Method == http.MethodDelete:
			w.WriteHeader(http.StatusNoContent)
			return
		case strings.Contains(path, "/calendars/cal1/events") && r.Method == http.MethodPost:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":       "evt2",
				"summary":  "Created",
				"htmlLink": "http://example.com/created",
			})
			return
		case strings.Contains(strings.ToLower(path), "freebusy") && r.Method == http.MethodPost:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"calendars": map[string]any{
					"cal1": map[string]any{
						"busy": []map[string]any{{"start": "2025-01-01T10:00:00Z", "end": "2025-01-01T11:00:00Z"}},
					},
				},
			})
			return
		default:
			http.NotFound(w, r)
			return
		}
	}))
	defer closeCalendar()

	flags := &RootFlags{Account: "a@b.com", Force: true}
	var out bytes.Buffer
	ctx := withCalendarTestService(newCmdRuntimeOutputContext(t, &out, io.Discard), svc)

	if err := runKong(t, &CalendarCalendarsCmd{}, []string{}, ctx, flags); err != nil {
		t.Fatalf("calendars: %v", err)
	}

	if err := runKong(t, &CalendarAclCmd{}, []string{"cal1"}, ctx, flags); err != nil {
		t.Fatalf("acl: %v", err)
	}

	if err := runKong(t, &CalendarEventCmd{}, []string{"cal1", "evt1"}, ctx, flags); err != nil {
		t.Fatalf("event: %v", err)
	}

	if err := runKong(t, &CalendarCreateCmd{}, []string{"cal1", "--summary", "Created", "--from", "2025-01-01T12:00:00Z", "--to", "2025-01-01T13:00:00Z"}, ctx, flags); err != nil {
		t.Fatalf("create: %v", err)
	}

	if err := runKong(t, &CalendarUpdateCmd{}, []string{"cal1", "evt1", "--summary", "Updated"}, ctx, flags); err != nil {
		t.Fatalf("update: %v", err)
	}

	if err := runKong(t, &CalendarDeleteCmd{}, []string{"cal1", "evt1"}, ctx, flags); err != nil {
		t.Fatalf("delete: %v", err)
	}

	if err := runKong(t, &CalendarFreeBusyCmd{}, []string{"cal1", "--from", "2025-01-01T00:00:00Z", "--to", "2025-01-02T00:00:00Z"}, ctx, flags); err != nil {
		t.Fatalf("freebusy: %v", err)
	}
	if !strings.Contains(out.String(), "CALENDAR") || !strings.Contains(out.String(), "evt1") {
		t.Fatalf("unexpected output: %q", out.String())
	}
}
