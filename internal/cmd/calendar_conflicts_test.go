package cmd

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestCalendarConflictsCmd_WithConflicts_JSON(t *testing.T) {
	svc, closeCalendar := newCalendarServiceForTest(t, withPrimaryCalendar(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/freeBusy") && r.Method == http.MethodPost {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"calendars": map[string]any{
					"primary": map[string]any{
						"busy": []map[string]any{
							{
								"start": "2024-12-13T10:00:00Z",
								"end":   "2024-12-13T11:00:00Z",
							},
						},
					},
					"work@example.com": map[string]any{
						"busy": []map[string]any{
							{
								"start": "2024-12-13T10:30:00Z",
								"end":   "2024-12-13T11:30:00Z",
							},
						},
					},
				},
			})
			return
		}
		http.NotFound(w, r)
	})))
	defer closeCalendar()
	result := executeWithCalendarTestService(t, []string{
		"--json",
		"--account", "a@b.com",
		"calendar", "conflicts",
		"--from", "2024-12-13T09:00:00Z",
		"--to", "2024-12-13T12:00:00Z",
		"--calendars", "primary,work@example.com",
	}, svc)
	if result.err != nil {
		t.Fatalf("Execute: %v", result.err)
	}
	out := result.stdout

	var parsed struct {
		Conflicts []struct {
			Start     string   `json:"start"`
			End       string   `json:"end"`
			Calendars []string `json:"calendars"`
		} `json:"conflicts"`
		Count int `json:"count"`
	}
	if err := json.Unmarshal([]byte(out), &parsed); err != nil {
		t.Fatalf("json parse: %v\nout=%q", err, out)
	}
	if parsed.Count != 1 {
		t.Errorf("expected count 1, got %d", parsed.Count)
	}
	if len(parsed.Conflicts) != 1 {
		t.Fatalf("expected 1 conflict, got %d", len(parsed.Conflicts))
	}
	// Overlap is from 10:30 to 11:00
	if parsed.Conflicts[0].Start != "2024-12-13T10:30:00Z" {
		t.Errorf("unexpected conflict start: %q", parsed.Conflicts[0].Start)
	}
	if parsed.Conflicts[0].End != "2024-12-13T11:00:00Z" {
		t.Errorf("unexpected conflict end: %q", parsed.Conflicts[0].End)
	}
	if len(parsed.Conflicts[0].Calendars) != 2 {
		t.Fatalf("expected 2 calendars in conflict, got %d", len(parsed.Conflicts[0].Calendars))
	}
}

func TestCalendarConflictsCmd_NoConflicts_JSON(t *testing.T) {
	svc, closeCalendar := newCalendarServiceForTest(t, withPrimaryCalendar(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/freeBusy") && r.Method == http.MethodPost {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"calendars": map[string]any{
					"primary": map[string]any{
						"busy": []map[string]any{
							{
								"start": "2024-12-13T10:00:00Z",
								"end":   "2024-12-13T11:00:00Z",
							},
						},
					},
					"work@example.com": map[string]any{
						"busy": []map[string]any{
							{
								"start": "2024-12-13T12:00:00Z",
								"end":   "2024-12-13T13:00:00Z",
							},
						},
					},
				},
			})
			return
		}
		http.NotFound(w, r)
	})))
	defer closeCalendar()
	result := executeWithCalendarTestService(t, []string{
		"--json",
		"--account", "a@b.com",
		"calendar", "conflicts",
		"--from", "2024-12-13T09:00:00Z",
		"--to", "2024-12-13T14:00:00Z",
		"--calendars", "primary,work@example.com",
	}, svc)
	if result.err != nil {
		t.Fatalf("Execute: %v", result.err)
	}
	out := result.stdout

	var parsed struct {
		Conflicts *[]map[string]any `json:"conflicts"`
		Count     int               `json:"count"`
	}
	if err := json.Unmarshal([]byte(out), &parsed); err != nil {
		t.Fatalf("json parse: %v\nout=%q", err, out)
	}
	if parsed.Count != 0 {
		t.Errorf("expected count 0, got %d", parsed.Count)
	}
	if parsed.Conflicts == nil {
		t.Fatal("expected conflicts to be an empty array, got null")
	}
	if len(*parsed.Conflicts) != 0 {
		t.Errorf("expected 0 conflicts, got %d", len(*parsed.Conflicts))
	}
}

func TestCalendarConflictsCmd_TableOutput(t *testing.T) {
	svc, closeCalendar := newCalendarServiceForTest(t, withPrimaryCalendar(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/freeBusy") && r.Method == http.MethodPost {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"calendars": map[string]any{
					"primary": map[string]any{
						"busy": []map[string]any{
							{
								"start": "2024-12-13T10:00:00Z",
								"end":   "2024-12-13T11:00:00Z",
							},
						},
					},
					"work@example.com": map[string]any{
						"busy": []map[string]any{
							{
								"start": "2024-12-13T10:30:00Z",
								"end":   "2024-12-13T11:30:00Z",
							},
						},
					},
				},
			})
			return
		}
		http.NotFound(w, r)
	})))
	defer closeCalendar()
	result := executeWithCalendarTestService(t, []string{
		"--account", "a@b.com",
		"calendar", "conflicts",
		"--from", "2024-12-13T09:00:00Z",
		"--to", "2024-12-13T12:00:00Z",
		"--calendars", "primary,work@example.com",
	}, svc)
	if result.err != nil {
		t.Fatalf("Execute: %v", result.err)
	}
	out := result.stdout

	// Verify table output contains expected elements
	if !strings.Contains(out, "CONFLICTS FOUND: 1") {
		t.Errorf("output missing conflict count: %q", out)
	}
	if !strings.Contains(out, "2024-12-13T10:30:00Z") {
		t.Errorf("output missing conflict start time: %q", out)
	}
	if !strings.Contains(out, "2024-12-13T11:00:00Z") {
		t.Errorf("output missing conflict end time: %q", out)
	}
	if !strings.Contains(out, "primary") || !strings.Contains(out, "work@example.com") {
		t.Errorf("output missing calendar IDs: %q", out)
	}
	if !strings.Contains(out, "START") || !strings.Contains(out, "END") || !strings.Contains(out, "CALENDARS") {
		t.Errorf("output missing table headers: %q", out)
	}
}

func TestCalendarConflictsCmd_MultiCalendar(t *testing.T) {
	svc, closeCalendar := newCalendarServiceForTest(t, withPrimaryCalendar(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/freeBusy") && r.Method == http.MethodPost {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"calendars": map[string]any{
					"primary": map[string]any{
						"busy": []map[string]any{
							{
								"start": "2024-12-13T10:00:00Z",
								"end":   "2024-12-13T11:00:00Z",
							},
						},
					},
					"work@example.com": map[string]any{
						"busy": []map[string]any{
							{
								"start": "2024-12-13T10:30:00Z",
								"end":   "2024-12-13T11:30:00Z",
							},
						},
					},
					"personal@example.com": map[string]any{
						"busy": []map[string]any{
							{
								"start": "2024-12-13T10:45:00Z",
								"end":   "2024-12-13T11:15:00Z",
							},
						},
					},
				},
			})
			return
		}
		http.NotFound(w, r)
	})))
	defer closeCalendar()
	result := executeWithCalendarTestService(t, []string{
		"--json",
		"--account", "a@b.com",
		"calendar", "conflicts",
		"--from", "2024-12-13T09:00:00Z",
		"--to", "2024-12-13T12:00:00Z",
		"--calendars", "primary,work@example.com,personal@example.com",
	}, svc)
	if result.err != nil {
		t.Fatalf("Execute: %v", result.err)
	}
	out := result.stdout

	var parsed struct {
		Conflicts []struct {
			Start     string   `json:"start"`
			End       string   `json:"end"`
			Calendars []string `json:"calendars"`
		} `json:"conflicts"`
		Count int `json:"count"`
	}
	if err := json.Unmarshal([]byte(out), &parsed); err != nil {
		t.Fatalf("json parse: %v\nout=%q", err, out)
	}

	// Should have 3 conflicts:
	// 1. primary vs work (10:30-11:00)
	// 2. primary vs personal (10:45-11:00)
	// 3. work vs personal (10:45-11:15)
	if parsed.Count != 3 {
		t.Errorf("expected count 3, got %d", parsed.Count)
	}
	if len(parsed.Conflicts) != 3 {
		t.Fatalf("expected 3 conflicts, got %d", len(parsed.Conflicts))
	}

	// Verify all conflicts have exactly 2 calendars involved
	for i, c := range parsed.Conflicts {
		if len(c.Calendars) != 2 {
			t.Errorf("conflict %d: expected 2 calendars, got %d", i, len(c.Calendars))
		}
	}
}

func TestCalendarConflictsCmd_NoConflicts_TableOutput(t *testing.T) {
	svc, closeCalendar := newCalendarServiceForTest(t, withPrimaryCalendar(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/freeBusy") && r.Method == http.MethodPost {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"calendars": map[string]any{
					"primary": map[string]any{
						"busy": []map[string]any{},
					},
					"work@example.com": map[string]any{
						"busy": []map[string]any{},
					},
				},
			})
			return
		}
		http.NotFound(w, r)
	})))
	defer closeCalendar()
	result := executeWithCalendarTestService(t, []string{
		"--account", "a@b.com",
		"calendar", "conflicts",
		"--from", "2024-12-13T09:00:00Z",
		"--to", "2024-12-13T14:00:00Z",
		"--calendars", "primary,work@example.com",
	}, svc)
	if result.err != nil {
		t.Fatalf("Execute: %v", result.err)
	}
	out := result.stdout

	if !strings.Contains(out, "No conflicts found") {
		t.Errorf("expected 'No conflicts found' message, got: %q", out)
	}
}

func TestCalendarConflictsCmd_UnreadCalendarIsNotACleanResult(t *testing.T) {
	svc, closeCalendar := newCalendarServiceForTest(t, withPrimaryCalendar(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/freeBusy") && r.Method == http.MethodPost {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
				"calendars": {
					"primary": {"busy": [{"start": "2024-12-13T10:00:00Z", "end": "2024-12-13T11:00:00Z"}]},
					"missing@example.com": {"errors": [{"domain": "global", "reason": "notFound"}], "busy": []}
				}
			}`))
			return
		}
		http.NotFound(w, r)
	})))
	defer closeCalendar()

	text := executeWithCalendarTestService(t, []string{
		"--account", "a@b.com",
		"calendar", "conflicts",
		"--from", "2024-12-13T09:00:00Z",
		"--to", "2024-12-13T12:00:00Z",
		"--calendars", "primary,missing@example.com",
	}, svc)
	if text.err == nil {
		t.Fatal("expected a non-zero result when a calendar could not be read")
	}
	if strings.Contains(text.stdout, "No conflicts found") {
		t.Fatalf("stdout = %q, reported a clean empty result", text.stdout)
	}
	if !strings.Contains(text.stderr, "missing@example.com") || !strings.Contains(text.stderr, "notFound") {
		t.Fatalf("stderr = %q, want a warning naming missing@example.com and notFound", text.stderr)
	}
	if !strings.Contains(text.stderr, "shared with this account") {
		t.Fatalf("stderr = %q, want the notFound next step", text.stderr)
	}

	jsonResult := executeWithCalendarTestService(t, []string{
		"--json",
		"--account", "a@b.com",
		"calendar", "conflicts",
		"--from", "2024-12-13T09:00:00Z",
		"--to", "2024-12-13T12:00:00Z",
		"--calendars", "primary,missing@example.com",
	}, svc)
	if jsonResult.err == nil {
		t.Fatal("expected JSON mode to fail closed when a calendar could not be read")
	}
	var parsed struct {
		Count      int  `json:"count"`
		Incomplete bool `json:"incomplete"`
		Errors     []struct {
			Calendar string   `json:"calendar"`
			Reasons  []string `json:"reasons"`
		} `json:"calendarErrors"`
	}
	if err := json.Unmarshal([]byte(jsonResult.stdout), &parsed); err != nil {
		t.Fatalf("json parse: %v\nout=%q", err, jsonResult.stdout)
	}
	if parsed.Count != 0 || !parsed.Incomplete || len(parsed.Errors) != 1 || parsed.Errors[0].Calendar != "missing@example.com" || len(parsed.Errors[0].Reasons) != 1 || parsed.Errors[0].Reasons[0] != "notFound" {
		t.Fatalf("parsed = %#v", parsed)
	}
}

func TestCalendarConflictsCmd_KeepsKnownOverlapsWhenAnotherCalendarIsUnread(t *testing.T) {
	svc, closeCalendar := newCalendarServiceForTest(t, withPrimaryCalendar(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/freeBusy") && r.Method == http.MethodPost {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
				"calendars": {
					"primary": {"busy": [{"start": "2024-12-13T10:00:00Z", "end": "2024-12-13T11:00:00Z"}]},
					"work@example.com": {"busy": [{"start": "2024-12-13T10:30:00Z", "end": "2024-12-13T11:30:00Z"}]},
					"missing@example.com": {"errors": [{"domain": "global", "reason": "notFound"}], "busy": []}
				}
			}`))
			return
		}
		http.NotFound(w, r)
	})))
	defer closeCalendar()

	result := executeWithCalendarTestService(t, []string{
		"--json",
		"--account", "a@b.com",
		"calendar", "conflicts",
		"--from", "2024-12-13T09:00:00Z",
		"--to", "2024-12-13T12:00:00Z",
		"--calendars", "primary,work@example.com,missing@example.com",
	}, svc)
	if result.err == nil {
		t.Fatal("expected a non-zero result when one calendar could not be read")
	}
	var parsed struct {
		Count      int  `json:"count"`
		Incomplete bool `json:"incomplete"`
		Conflicts  []struct {
			Start string `json:"start"`
		} `json:"conflicts"`
	}
	if err := json.Unmarshal([]byte(result.stdout), &parsed); err != nil {
		t.Fatalf("json parse: %v\nout=%q", err, result.stdout)
	}
	if !parsed.Incomplete || parsed.Count != 1 || len(parsed.Conflicts) != 1 || parsed.Conflicts[0].Start != "2024-12-13T10:30:00Z" {
		t.Fatalf("parsed = %#v", parsed)
	}
	if !strings.Contains(result.stderr, "missing@example.com") {
		t.Fatalf("stderr = %q, want the unread calendar warning", result.stderr)
	}
	if !strings.Contains(result.err.Error(), "still on stdout") {
		t.Fatalf("err = %v, want stdout called out for script callers", result.err)
	}
}

func TestCalendarConflictsCmd_ExpandedGroupIsNotMissing(t *testing.T) {
	svc, closeCalendar := newCalendarServiceForTest(t, withPrimaryCalendar(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/freeBusy") && r.Method == http.MethodPost {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
				"calendars": {
					"primary": {"busy": [{"start": "2024-12-13T10:00:00Z", "end": "2024-12-13T11:00:00Z"}]},
					"member@example.com": {"busy": [{"start": "2024-12-13T10:30:00Z", "end": "2024-12-13T11:30:00Z"}]}
				},
				"groups": {
					"team@example.com": {"calendars": ["primary", "member@example.com"]}
				}
			}`))
			return
		}
		http.NotFound(w, r)
	})))
	defer closeCalendar()

	result := executeWithCalendarTestService(t, []string{
		"--json",
		"--account", "a@b.com",
		"calendar", "conflicts",
		"--from", "2024-12-13T09:00:00Z",
		"--to", "2024-12-13T12:00:00Z",
		"--calendars", "primary,team@example.com",
	}, svc)
	if result.err != nil {
		t.Fatalf("expanded group treated as unread: %v\nstderr=%s", result.err, result.stderr)
	}
	if strings.Contains(result.stderr, "unknown, not free") || strings.Contains(result.stdout, "incomplete") {
		t.Fatalf("stdout=%q stderr=%q, group expansion was reported incomplete", result.stdout, result.stderr)
	}
	if !strings.Contains(result.stdout, "2024-12-13T10:30:00Z") {
		t.Fatalf("stdout = %q, want the member overlap", result.stdout)
	}
}

func TestCalendarConflictsCmd_GroupExpansionErrorIsNotMissing(t *testing.T) {
	svc, closeCalendar := newCalendarServiceForTest(t, withPrimaryCalendar(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/freeBusy") && r.Method == http.MethodPost {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
				"calendars": {
					"primary": {"busy": [{"start": "2024-12-13T10:00:00Z", "end": "2024-12-13T11:00:00Z"}]}
				},
				"groups": {
					"team@example.com": {"errors": [{"domain": "global", "reason": "groupTooBig"}]}
				}
			}`))
			return
		}
		http.NotFound(w, r)
	})))
	defer closeCalendar()

	result := executeWithCalendarTestService(t, []string{
		"--account", "a@b.com",
		"calendar", "conflicts",
		"--from", "2024-12-13T09:00:00Z",
		"--to", "2024-12-13T12:00:00Z",
		"--calendars", "primary,team@example.com",
	}, svc)
	if result.err == nil {
		t.Fatal("expected a non-zero result when the group could not be expanded")
	}
	if strings.Contains(result.stderr, "(missing)") || !strings.Contains(result.stderr, "groupTooBig") || !strings.Contains(result.stderr, "team@example.com") {
		t.Fatalf("stderr = %q, want groupTooBig for team@example.com", result.stderr)
	}
	if strings.Contains(result.stdout, "No conflicts found") {
		t.Fatalf("stdout = %q, reported a clean empty result", result.stdout)
	}
}

func TestCalendarConflictsCmd_ResultsOnlyKeepsOverlapsWhenAnotherCalendarIsUnread(t *testing.T) {
	svc, closeCalendar := newCalendarServiceForTest(t, withPrimaryCalendar(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/freeBusy") && r.Method == http.MethodPost {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
				"calendars": {
					"primary": {"busy": [{"start": "2024-12-13T10:00:00Z", "end": "2024-12-13T11:00:00Z"}]},
					"work@example.com": {"busy": [{"start": "2024-12-13T10:30:00Z", "end": "2024-12-13T11:30:00Z"}]},
					"missing@example.com": {"errors": [{"domain": "global", "reason": "notFound"}], "busy": []}
				}
			}`))
			return
		}
		http.NotFound(w, r)
	})))
	defer closeCalendar()

	result := executeWithCalendarTestService(t, []string{
		"--json", "--results-only",
		"--account", "a@b.com",
		"calendar", "conflicts",
		"--from", "2024-12-13T09:00:00Z",
		"--to", "2024-12-13T12:00:00Z",
		"--calendars", "primary,work@example.com,missing@example.com",
	}, svc)
	if result.err == nil {
		t.Fatal("expected a non-zero result when one calendar could not be read")
	}
	if strings.Contains(result.stdout, "calendarErrors") || strings.Contains(result.stdout, "incomplete") {
		t.Fatalf("stdout = %q, results-only included the error envelope", result.stdout)
	}
	var overlaps []struct {
		Start string `json:"start"`
	}
	if err := json.Unmarshal([]byte(result.stdout), &overlaps); err != nil {
		t.Fatalf("json parse: %v\nout=%q", err, result.stdout)
	}
	if len(overlaps) != 1 || overlaps[0].Start != "2024-12-13T10:30:00Z" {
		t.Fatalf("overlaps = %#v", overlaps)
	}
}
