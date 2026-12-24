package cmd

import (
	"context"
	"strings"
	"testing"

	"google.golang.org/api/calendar/v3"
)

func TestFutureBoundaryRejectsUnverifiedSeries(t *testing.T) {
	for _, rules := range [][]string{nil, {"RDATE:20250101"}, {"RRULE:FREQ=DAILY", "EXDATE:20250103"}} {
		r := recurringScopeResolution{
			Parent:   &calendar.Event{Id: "series", Etag: "v1", Recurrence: rules, Start: &calendar.EventDateTime{Date: "2025-01-01"}},
			Instance: &calendar.Event{OriginalStartTime: &calendar.EventDateTime{Date: "2025-01-03"}},
		}
		if _, _, err := futureBoundary(r); err == nil {
			t.Fatalf("accepted rules %v", rules)
		}
	}
}

func TestFutureDeleteFirstRequiresWholeSeriesScope(t *testing.T) {
	ev := &calendar.Event{Id: "series", Etag: "v1", Recurrence: []string{"RRULE:FREQ=DAILY"}, Start: &calendar.EventDateTime{Date: "2025-01-01"}}
	m := calendarMutationContext{}
	err := m.endFuture(context.Background(), recurringScopeResolution{Parent: ev, Instance: &calendar.Event{OriginalStartTime: ev.Start}}, "none")
	if err == nil || !strings.Contains(err.Error(), "--scope all") {
		t.Fatalf("err=%v", err)
	}
}
