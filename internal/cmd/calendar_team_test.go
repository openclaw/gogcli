package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/openclaw/gogcli/internal/outfmt"
	"github.com/openclaw/gogcli/internal/ui"
)

func TestCalendarTeamRunFreeBusy(t *testing.T) {
	svc, closeCalendar := newCalendarServiceForTest(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := strings.TrimPrefix(r.URL.Path, "/calendar/v3")
		if r.Method == http.MethodPost && path == "/freeBusy" {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"calendars": map[string]any{
					"a@example.com": map[string]any{
						"busy": []map[string]any{
							{"start": "2025-01-02T10:00:00Z", "end": "2025-01-02T11:00:00Z"},
						},
					},
					"b@example.com": map[string]any{
						"errors": []map[string]any{
							{"reason": "notFound"},
						},
						"busy": []map[string]any{},
					},
				},
			})
			return
		}
		http.NotFound(w, r)
	}))
	defer closeCalendar()

	tr := &TimeRange{
		From:     time.Date(2025, 1, 2, 9, 0, 0, 0, time.UTC),
		To:       time.Date(2025, 1, 2, 18, 0, 0, 0, time.UTC),
		Location: time.UTC,
	}

	cmd := &CalendarTeamCmd{GroupEmail: "group@example.com"}
	u, err := ui.New(ui.Options{Stdout: os.Stdout, Stderr: os.Stderr, Color: "never"})
	if err != nil {
		t.Fatalf("ui.New: %v", err)
	}
	ctx := outfmt.WithMode(ui.WithUI(context.Background(), u), outfmt.Mode{JSON: true})

	out := captureStdout(t, func() {
		if err := cmd.runFreeBusy(ctx, svc, []string{"a@example.com", "b@example.com", "c@example.com"}, tr); err == nil {
			t.Fatal("unread member accepted")
		}
	})
	if !strings.Contains(out, "\"freebusy\"") || !strings.Contains(out, "missing") || !strings.Contains(out, "notFound") || !strings.Contains(out, "incomplete") {
		t.Fatalf("unexpected output: %q", out)
	}
}

func TestCalendarTeamRunEvents_Dedupe(t *testing.T) {
	svc, closeCalendar := newCalendarServiceForTest(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := strings.TrimPrefix(r.URL.Path, "/calendar/v3")
		if r.Method == http.MethodGet && strings.HasPrefix(path, "/calendars/") && strings.HasSuffix(path, "/events") {
			email := strings.TrimPrefix(path, "/calendars/")
			email = strings.TrimSuffix(email, "/events")

			items := []map[string]any{
				{
					"id":      "ev1",
					"iCalUID": "uid1",
					"summary": "Meeting",
					"status":  "confirmed",
					"start":   map[string]any{"dateTime": "2025-01-02T10:00:00Z"},
					"end":     map[string]any{"dateTime": "2025-01-02T11:00:00Z"},
					"attendees": []map[string]any{
						{"self": true, "responseStatus": "accepted"},
					},
				},
			}

			// Add a declined event for the first email to exercise skip.
			if email == "a@example.com" {
				items = append(items, map[string]any{
					"id":      "ev2",
					"summary": "Declined",
					"start":   map[string]any{"dateTime": "2025-01-02T12:00:00Z"},
					"end":     map[string]any{"dateTime": "2025-01-02T13:00:00Z"},
					"attendees": []map[string]any{
						{"self": true, "responseStatus": "declined"},
					},
				})
			}

			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": items,
			})
			return
		}
		http.NotFound(w, r)
	}))
	defer closeCalendar()

	tr := &TimeRange{
		From:     time.Date(2025, 1, 2, 9, 0, 0, 0, time.UTC),
		To:       time.Date(2025, 1, 2, 18, 0, 0, 0, time.UTC),
		Location: time.UTC,
	}

	cmd := &CalendarTeamCmd{GroupEmail: "group@example.com"}
	u, err := ui.New(ui.Options{Stdout: os.Stdout, Stderr: os.Stderr, Color: "never"})
	if err != nil {
		t.Fatalf("ui.New: %v", err)
	}
	ctx := outfmt.WithMode(ui.WithUI(context.Background(), u), outfmt.Mode{JSON: true})

	out := captureStdout(t, func() {
		if err := cmd.runEvents(ctx, svc, u, []string{"a@example.com", "b@example.com"}, tr); err != nil {
			t.Fatalf("runEvents: %v", err)
		}
	})
	if !strings.Contains(out, "\"events\"") {
		t.Fatalf("unexpected output: %q", out)
	}
}

func TestCalendarTeamUnreadMember(t *testing.T) {
	svc, stop := newCalendarServiceForTest(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/freeBusy") {
			_, _ = w.Write([]byte(`{"calendars":{}}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer stop()
	tr := &TimeRange{From: time.Date(2027, 1, 2, 9, 0, 0, 0, time.UTC), To: time.Date(2027, 1, 2, 18, 0, 0, 0, time.UTC), Location: time.UTC}
	for _, freebusy := range []bool{false, true} {
		for _, asJSON := range []bool{false, true} {
			var stdout, stderr bytes.Buffer
			ctx := outfmt.WithMode(newCmdRuntimeOutputContext(t, &stdout, &stderr), outfmt.Mode{JSON: asJSON})
			cmd := CalendarTeamCmd{Max: 10, GroupEmail: "group@example.invalid"}
			members := []string{"unknown@example.invalid"}
			var err error
			if freebusy {
				err = cmd.runFreeBusy(ctx, svc, members, tr)
			} else {
				err = cmd.runEvents(ctx, svc, ui.FromContext(ctx), members, tr)
			}
			if err == nil || strings.Contains(stdout.String(), "(free)") || strings.Contains(stderr.String(), "No events found") || !strings.Contains(stderr.String(), members[0]) || (asJSON && !strings.Contains(stdout.String(), `"incomplete": true`)) {
				t.Fatal(freebusy, err, stdout.String(), stderr.String())
			}
		}
	}
}

func TestCalendarTeamFreeBusyExpandedGroup(t *testing.T) {
	for _, partial := range []bool{false, true} {
		svc, stop := newCalendarServiceForTest(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			members := []string{"one@example.invalid"}
			if partial {
				members = append(members, "two@example.invalid")
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"groups":    map[string]any{"group@example.invalid": map[string]any{"calendars": members}},
				"calendars": map[string]any{"one@example.invalid": map[string]any{"busy": []map[string]string{{"start": "2027-01-02T10:00:00Z", "end": "2027-01-02T11:00:00Z"}}}},
			})
		}))
		tr := &TimeRange{From: time.Date(2027, 1, 2, 9, 0, 0, 0, time.UTC), To: time.Date(2027, 1, 2, 18, 0, 0, 0, time.UTC), Location: time.UTC}
		var stdout, stderr bytes.Buffer
		ctx := outfmt.WithMode(newCmdRuntimeOutputContext(t, &stdout, &stderr), outfmt.Mode{JSON: true})
		cmd := CalendarTeamCmd{GroupEmail: "group@example.invalid"}
		err := cmd.runFreeBusy(ctx, svc, []string{cmd.GroupEmail, "one@example.invalid"}, tr)
		stop()
		if (err != nil) != partial || strings.Count(stdout.String(), "10:00-11:00") != 1 || strings.Contains(stdout.String(), "two@example.invalid") != partial {
			t.Fatal(err, stdout.String(), stderr.String())
		}
	}
}

func TestCalendarTeamBusyPartialCell(t *testing.T) {
	cell := calendarTeamBusyColumns()[1].Value(calendarTeamBusyResult{Busy: []string{"09:00-10:00"}, Errors: []string{"invalid busy interval"}})
	if cell != "09:00-10:00, error: invalid busy interval" {
		t.Fatal(cell)
	}
}

func TestCalendarTeamRetainsPagesOnError(t *testing.T) {
	svc, stop := newCalendarServiceForTest(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("pageToken") != "" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`{"items":[{"id":"event","summary":"known meeting","start":{"date":"2027-01-02"}}],"nextPageToken":"more"}`))
	}))
	defer stop()
	tr := &TimeRange{From: time.Date(2027, 1, 2, 9, 0, 0, 0, time.UTC), To: time.Date(2027, 1, 2, 18, 0, 0, 0, time.UTC), Location: time.UTC}
	var stdout, stderr bytes.Buffer
	ctx := outfmt.WithMode(newCmdRuntimeOutputContext(t, &stdout, &stderr), outfmt.Mode{JSON: true})
	cmd := CalendarTeamCmd{GroupEmail: "group@example.invalid", Max: 10}
	err := cmd.runEvents(ctx, svc, ui.FromContext(ctx), []string{"member@example.invalid"}, tr)
	if err == nil || !strings.Contains(stdout.String(), "known meeting") || !strings.Contains(stdout.String(), `"incomplete": true`) {
		t.Fatal(err, stdout.String())
	}
}

func TestCalendarTeamEmptyEventsKeepsNull(t *testing.T) {
	svc, stop := newCalendarServiceForTest(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(`{"items":[]}`)) }))
	defer stop()
	tr := &TimeRange{From: time.Date(2027, 1, 2, 9, 0, 0, 0, time.UTC), To: time.Date(2027, 1, 2, 18, 0, 0, 0, time.UTC), Location: time.UTC}
	for _, noDedup := range []bool{true, false} {
		var stdout, stderr bytes.Buffer
		ctx := outfmt.WithMode(newCmdRuntimeOutputContext(t, &stdout, &stderr), outfmt.Mode{JSON: true})
		cmd := CalendarTeamCmd{GroupEmail: "team@example.invalid", Max: 10, NoDedup: noDedup}
		if err := cmd.runEvents(ctx, svc, ui.FromContext(ctx), []string{"one@example.invalid"}, tr); err != nil || !strings.Contains(stdout.String(), `"events": null`) {
			t.Fatal(err, stdout.String())
		}
	}
}
