package cmd

import (
	"context"
	"fmt"
	"strings"
	"text/tabwriter"
	"time"

	"google.golang.org/api/calendar/v3"

	"github.com/openclaw/gogcli/internal/outfmt"
	"github.com/openclaw/gogcli/internal/ui"
)

type conflict struct {
	Start     string   `json:"start"`
	End       string   `json:"end"`
	Calendars []string `json:"calendars"`
}

type CalendarConflictsCmd struct {
	From      string   `name:"from" help:"Start time (RFC3339, date, or relative: today, tomorrow, monday)"`
	To        string   `name:"to" help:"End time (RFC3339, date, or relative)"`
	Today     bool     `name:"today" help:"Today only (timezone-aware)"`
	Week      bool     `name:"week" help:"This week (uses --week-start, default Mon)"`
	Days      int      `name:"days" help:"Window length in days, measured from --from when given, otherwise from today (timezone-aware)" default:"0"`
	WeekStart string   `name:"week-start" help:"Week start day for --week (sun, mon, ...)" default:""`
	Cal       []string `name:"cal" help:"Calendar ID, name, or index (can be repeated)"`
	Calendars string   `name:"calendars" help:"Comma-separated calendar IDs, names, or indices from 'calendar calendars'"`
	All       bool     `name:"all" help:"Query all calendars"`
}

func (c *CalendarConflictsCmd) Run(ctx context.Context, flags *RootFlags) error {
	u := ui.FromContext(ctx)
	_, svc, err := requireCalendarService(ctx, flags)
	if err != nil {
		return err
	}
	store, err := commandConfigStore(ctx)
	if err != nil {
		return err
	}

	allCalendars := c.All
	if !allCalendars && len(collectCalendarInputs(c.Cal, c.Calendars)) == 0 {
		allCalendars = true
	}

	calendarIDs, err := resolveSelectedCalendarIDs(ctx, store, svc, c.Cal, c.Calendars, allCalendars, false)
	if err != nil {
		return err
	}
	if len(calendarIDs) < 2 {
		return usage("calendar conflicts requires at least two calendars; pass --all or multiple --cal/--calendars values")
	}

	// Use timezone-aware time resolution
	timeRange, err := ResolveTimeRange(ctx, svc, TimeRangeFlags{
		From:      c.From,
		To:        c.To,
		Today:     c.Today,
		Week:      c.Week,
		Days:      c.Days,
		WeekStart: c.WeekStart,
	})
	if err != nil {
		return err
	}

	from, to := timeRange.FormatRFC3339()

	items := make([]*calendar.FreeBusyRequestItem, 0, len(calendarIDs))
	for _, id := range calendarIDs {
		items = append(items, &calendar.FreeBusyRequestItem{Id: id})
	}

	resp, err := svc.Freebusy.Query(&calendar.FreeBusyRequest{
		TimeMin: from,
		TimeMax: to,
		Items:   items,
	}).Context(ctx).Do()
	if err != nil {
		return err
	}

	calendars := map[string]calendar.FreeBusyCalendar{}
	var groups map[string]calendar.FreeBusyGroup
	if resp != nil {
		calendars = resp.Calendars
		groups = resp.Groups
	}
	conflicts := detectConflicts(calendars)
	readErrors := calendarConflictReadErrors(calendars, groups, calendarIDs)
	warnCalendarFreeBusyReadErrors(u, readErrors)

	if outfmt.IsJSON(ctx) {
		payload := map[string]any{
			"conflicts": conflicts,
			"count":     len(conflicts),
		}
		if len(readErrors) > 0 {
			payload["incomplete"] = true
			payload["calendarErrors"] = readErrors
		}
		if err := outfmt.WriteJSON(ctx, stdoutWriter(ctx), payload); err != nil {
			return err
		}
		return incompleteCalendarConflictsError(readErrors)
	}

	if len(conflicts) == 0 {
		if len(readErrors) == 0 {
			u.Out().Println("No conflicts found")
		}
		return incompleteCalendarConflictsError(readErrors)
	}

	stdout := stdoutWriter(ctx)
	fmt.Fprintf(stdout, "CONFLICTS FOUND: %d\n\n", len(conflicts))
	tw := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "START\tEND\tCALENDARS")
	for _, c := range conflicts {
		fmt.Fprintf(tw, "%s\t%s\t%s\n", c.Start, c.End, strings.Join(c.Calendars, ", "))
	}
	_ = tw.Flush()
	return incompleteCalendarConflictsError(readErrors)
}

type calendarConflictReadError struct {
	Calendar string   `json:"calendar"`
	Reasons  []string `json:"reasons"`
}

func calendarConflictReadErrors(calendars map[string]calendar.FreeBusyCalendar, groups map[string]calendar.FreeBusyGroup, requested []string) []calendarConflictReadError {
	if calendars == nil {
		calendars = map[string]calendar.FreeBusyCalendar{}
	}
	seen := make(map[string]bool, len(requested)+len(calendars)+len(groups))
	var out []calendarConflictReadError
	var consider func(calendarID string)
	consider = func(calendarID string) {
		calendarID = strings.TrimSpace(calendarID)
		if calendarID == "" || seen[calendarID] {
			return
		}
		seen[calendarID] = true
		data, ok := calendars[calendarID]
		if !ok {
			if group, groupOK := groups[calendarID]; groupOK {
				reasons := calendarFreeBusyErrorReasons(calendar.FreeBusyCalendar{Errors: group.Errors})
				if len(reasons) > 0 {
					out = append(out, calendarConflictReadError{Calendar: calendarID, Reasons: reasons})
					return
				}
				for _, memberID := range group.Calendars {
					consider(memberID)
				}

				return
			}
			out = append(out, calendarConflictReadError{Calendar: calendarID, Reasons: []string{"missing"}})

			return
		}
		reasons := calendarFreeBusyErrorReasons(data)
		if len(reasons) == 0 {
			return
		}
		out = append(out, calendarConflictReadError{Calendar: calendarID, Reasons: reasons})
	}
	for _, calendarID := range calendarFreeBusyOrder(calendars, requested) {
		consider(calendarID)
	}
	for _, calendarID := range requested {
		consider(calendarID)
	}
	return out
}

func warnCalendarFreeBusyReadErrors(u *ui.UI, readErrors []calendarConflictReadError) {
	if u == nil {
		return
	}
	for _, item := range readErrors {
		u.Err().Linef("Warning: no free/busy data for %s (%s); its busy times are unknown, not free. %s", item.Calendar, strings.Join(item.Reasons, ", "), calendarFreeBusyErrorHint(item.Reasons))
	}
}

func incompleteCalendarConflictsError(readErrors []calendarConflictReadError) error {
	if len(readErrors) == 0 {
		return nil
	}
	names := make([]string, 0, len(readErrors))
	for _, item := range readErrors {
		names = append(names, item.Calendar)
	}
	return fmt.Errorf("calendar conflicts incomplete: %s; overlaps that were read are still on stdout", strings.Join(names, ", "))
}

// detectConflicts finds overlapping busy periods across calendars
func detectConflicts(calendars map[string]calendar.FreeBusyCalendar) []conflict {
	if len(calendars) < 2 {
		return []conflict{}
	}

	type busyPeriod struct {
		start      time.Time
		end        time.Time
		calendarID string
	}

	var allBusy []busyPeriod
	for calID, cal := range calendars {
		for _, b := range cal.Busy {
			start, err := time.Parse(time.RFC3339, b.Start)
			if err != nil {
				continue
			}
			end, err := time.Parse(time.RFC3339, b.End)
			if err != nil {
				continue
			}
			allBusy = append(allBusy, busyPeriod{
				start:      start,
				end:        end,
				calendarID: calID,
			})
		}
	}

	conflicts := make([]conflict, 0)
	seen := make(map[string]bool)

	for i := 0; i < len(allBusy); i++ {
		for j := i + 1; j < len(allBusy); j++ {
			a := allBusy[i]
			b := allBusy[j]

			if a.calendarID == b.calendarID {
				continue
			}

			if a.start.Before(b.end) && a.end.After(b.start) {
				overlapStart := a.start
				if b.start.After(a.start) {
					overlapStart = b.start
				}
				overlapEnd := a.end
				if b.end.Before(a.end) {
					overlapEnd = b.end
				}

				calendarsInvolved := []string{a.calendarID, b.calendarID}
				if a.calendarID > b.calendarID {
					calendarsInvolved = []string{b.calendarID, a.calendarID}
				}
				// Stable key to avoid duplicates.
				key := fmt.Sprintf("%s|%s|%s", overlapStart.Format(time.RFC3339), overlapEnd.Format(time.RFC3339), strings.Join(calendarsInvolved, ","))

				if !seen[key] {
					seen[key] = true
					conflicts = append(conflicts, conflict{
						Start:     overlapStart.Format(time.RFC3339),
						End:       overlapEnd.Format(time.RFC3339),
						Calendars: calendarsInvolved,
					})
				}
			}
		}
	}

	return conflicts
}
