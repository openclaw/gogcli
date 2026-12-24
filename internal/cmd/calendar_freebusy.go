package cmd

import (
	"context"
	"fmt"
	"strings"
	"time"

	"google.golang.org/api/calendar/v3"

	"github.com/openclaw/gogcli/internal/outfmt"
	"github.com/openclaw/gogcli/internal/ui"
)

type CalendarFreeBusyCmd struct {
	CalendarIDs string   `arg:"" optional:"" name:"calendarIds" help:"Comma-separated calendar IDs, names, or indices from 'calendar calendars'"`
	Cal         []string `name:"cal" help:"Calendar ID, name, or index (can be repeated)"`
	All         bool     `name:"all" help:"Query all calendars"`
	From        string   `name:"from" help:"Start time (RFC3339 with timezone, date, or relative: now, today, tomorrow, monday)"`
	To          string   `name:"to" help:"End time (RFC3339 with timezone, date, or relative: now, today, tomorrow, monday)"`
}

func (c *CalendarFreeBusyCmd) Run(ctx context.Context, flags *RootFlags) error {
	if strings.TrimSpace(c.From) == "" || strings.TrimSpace(c.To) == "" {
		return usage("required: --from and --to")
	}

	_, svc, err := requireCalendarService(ctx, flags)
	if err != nil {
		return err
	}
	store, err := commandConfigStore(ctx)
	if err != nil {
		return err
	}

	calendarIDs, err := resolveSelectedCalendarIDs(ctx, store, svc, c.Cal, c.CalendarIDs, c.All, true)
	if err != nil {
		return err
	}

	from, to, err := c.resolveFreeBusyRange(ctx, svc)
	if err != nil {
		return err
	}

	bounded := flags != nil && flags.MCPBoundedRead
	resp, issues, err := queryCalendarFreeBusy(ctx, svc, calendarIDs, from, to, bounded)
	if err != nil {
		return err
	}
	if outfmt.IsJSON(ctx) {
		result := map[string]any{"calendars": resp.Calendars}
		if bounded {
			result["timeMin"], result["timeMax"] = resp.TimeMin, resp.TimeMax
			for id, cal := range resp.Calendars {
				if cal.Busy != nil && len(cal.Busy) == 0 && len(cal.Errors) == 0 {
					cal.ForceSendFields = []string{"Busy"}
					resp.Calendars[id] = cal
				}
			}
			if len(resp.Groups) > 0 {
				result["groups"] = resp.Groups
			}
		}
		return issues.writeJSON(ctx, result)
	}
	if len(resp.Calendars) == 0 && len(issues) == 0 {
		ui.FromContext(ctx).Err().Println("No free/busy data")
		return nil
	}
	if err := outfmt.WriteTable(ctx, stdoutWriter(ctx), calendarFreeBusyRows(resp.Calendars, calendarIDs), calendarFreeBusyColumns()); err != nil {
		return err
	}
	return issues.err()
}

type calendarReadError struct {
	Calendar string   `json:"calendar"`
	Reasons  []string `json:"reasons"`
}
type calendarReadErrors []calendarReadError

func (issues calendarReadErrors) err() error {
	if len(issues) == 0 {
		return nil
	}
	return &ExitError{Code: 1, Err: fmt.Errorf("calendar results incomplete (%d unread). Any known results are still on stdout", len(issues))}
}

func (issues calendarReadErrors) writeJSON(ctx context.Context, result map[string]any) error {
	if len(issues) > 0 {
		result["incomplete"] = true
		result["calendarErrors"] = issues
	}
	if err := outfmt.WriteJSON(ctx, stdoutWriter(ctx), result); err != nil {
		return err
	}
	return issues.err()
}

func queryCalendarFreeBusy(ctx context.Context, svc *calendar.Service, ids []string, from, to string, bounded bool) (*calendar.FreeBusyResponse, calendarReadErrors, error) {
	req := &calendar.FreeBusyRequest{TimeMin: from, TimeMax: to}
	for _, id := range ids {
		req.Items = append(req.Items, &calendar.FreeBusyRequestItem{Id: id})
	}
	resp, err := svc.Freebusy.Query(req).Context(ctx).Do()
	if err != nil {
		return nil, nil, err
	}
	if resp == nil {
		return nil, nil, fmt.Errorf("missing free/busy response")
	}
	if bounded || resp.TimeMin != "" || resp.TimeMax != "" {
		if err = checkFreeBusyWindow(resp, from, to); err != nil {
			return nil, nil, err
		}
	}
	// If identity resolution fails, leave "primary" in the request list.
	// The missing entry will mark the result partial without losing other reads.
	matchPrimaryCalendar(ctx, svc, req, resp, ids)
	issues := checkCalendarAvailability(resp, ids)
	for _, item := range issues {
		ui.FromContext(ctx).Err().Linef("Warning: no reliable free/busy data for %s (%s); its busy times are unknown, not free. %s", item.Calendar, strings.Join(item.Reasons, ", "), calendarFreeBusyErrorHint(item.Reasons))
	}
	return resp, issues, nil
}

// Group members must have their own calendar entries. A group entry alone
// cannot stand in for a member, even when the IDs coincide.
func checkCalendarAvailability(resp *calendar.FreeBusyResponse, ids []string) calendarReadErrors {
	var issues calendarReadErrors
	seen := make(map[string]bool)
	check := func(id string) {
		if seen[id] {
			return
		}
		seen[id] = true
		cal, ok := resp.Calendars[id]
		if !ok || strings.TrimSpace(id) == "" {
			issues = append(issues, calendarReadError{id, []string{"missing"}})
			return
		}
		reasons := checkBusyIntervals(&cal)
		resp.Calendars[id] = cal
		if len(reasons) > 0 {
			issues = append(issues, calendarReadError{id, reasons})
		}
	}
	for _, id := range ids {
		group, ok := resp.Groups[id]
		if !ok {
			check(id)
			continue
		}
		reasons := calendarFreeBusyErrorReasons(group.Errors)
		if len(reasons) == 0 && group.Calendars == nil {
			reasons = []string{"missing members"}
		}
		if len(reasons) > 0 {
			issues = append(issues, calendarReadError{id, reasons})
		}
		if group.Calendars != nil && len(group.Calendars) == 0 {
			group.ForceSendFields = []string{"Calendars"}
			resp.Groups[id] = group
		}
		for _, member := range group.Calendars {
			check(member)
		}
	}
	for _, id := range calendarFreeBusyOrder(resp.Calendars, ids) {
		check(id)
	}
	return issues
}

func checkBusyIntervals(cal *calendar.FreeBusyCalendar) []string {
	reasons := calendarFreeBusyErrorReasons(cal.Errors)
	if cal.Busy == nil && len(reasons) == 0 {
		return []string{"missing busy intervals"}
	}
	valid := cal.Busy[:0]
	for _, period := range cal.Busy {
		if period == nil {
			continue
		}
		start, e1 := time.Parse(time.RFC3339Nano, period.Start)
		end, e2 := time.Parse(time.RFC3339Nano, period.End)
		if e1 == nil && e2 == nil && start.Before(end) {
			valid = append(valid, period)
		}
	}
	if len(valid) != len(cal.Busy) {
		reasons = append(reasons, "invalid busy interval")
		cal.Busy = valid
	}
	return reasons
}

// calendarFreeBusyErrorHint suggests a next step for the reasons Google
// documents for freeBusy calendar errors.
func calendarFreeBusyErrorHint(reasons []string) string {
	for _, reason := range reasons {
		switch reason {
		case "notFound":
			return "Check the calendar ID and that the calendar is shared with this account."
		case "groupTooBig":
			return "Choose a smaller group or query member calendars directly in batches."
		case "tooManyCalendarsRequested":
			return "Query fewer calendars at a time."
		}
	}
	return "Retry before relying on its availability."
}

func calendarFreeBusyErrorReasons(errors []*calendar.Error) []string {
	reasons := make([]string, 0, len(errors))
	for _, e := range errors {
		var reason string
		if e != nil {
			reason = strings.TrimSpace(e.Reason)
		}
		if reason == "" {
			reason = "error"
		}
		reasons = append(reasons, reason)
	}
	return reasons
}

func (c *CalendarFreeBusyCmd) resolveFreeBusyRange(ctx context.Context, svc *calendar.Service) (string, string, error) {
	if isRFC3339Instant(c.From) && isRFC3339Instant(c.To) {
		from, _ := time.Parse(time.RFC3339Nano, strings.TrimSpace(c.From))
		to, _ := time.Parse(time.RFC3339Nano, strings.TrimSpace(c.To))
		if !from.Before(to) {
			return "", "", usagef("--from (%s) must be before --to (%s)", c.From, c.To)
		}
		return c.From, c.To, nil
	}

	timeRange, err := ResolveTimeRange(ctx, svc, TimeRangeFlags{
		From: c.From,
		To:   c.To,
	})
	if err != nil {
		return "", "", err
	}
	from, to := timeRange.FormatRFC3339()
	return from, to, nil
}

func isRFC3339Instant(value string) bool {
	_, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(value))
	return err == nil
}

func checkFreeBusyWindow(resp *calendar.FreeBusyResponse, from, to string) error {
	start, e1 := time.Parse(time.RFC3339Nano, strings.TrimSpace(from))
	end, e2 := time.Parse(time.RFC3339Nano, strings.TrimSpace(to))
	lower, e3 := time.Parse(time.RFC3339Nano, resp.TimeMin)
	upper, e4 := time.Parse(time.RFC3339Nano, resp.TimeMax)
	if e1 != nil || e2 != nil || e3 != nil || e4 != nil || !lower.Before(upper) || start.UnixMilli() != lower.UnixMilli() || end.UnixMilli() != upper.UnixMilli() {
		return fmt.Errorf("free/busy response window mismatch")
	}
	return nil
}

func matchPrimaryCalendar(ctx context.Context, svc *calendar.Service, req *calendar.FreeBusyRequest, resp *calendar.FreeBusyResponse, ids []string) {
	for i, id := range ids {
		if !strings.EqualFold(id, primaryCalendarID) {
			continue
		}
		if _, ok := resp.Calendars[id]; ok {
			return
		}
		primary := resp
		if len(ids) > 1 {
			var err error
			primary, err = svc.Freebusy.Query(&calendar.FreeBusyRequest{TimeMin: req.TimeMin, TimeMax: req.TimeMax, Items: []*calendar.FreeBusyRequestItem{{Id: primaryCalendarID}}}).Context(ctx).Do()
			if err != nil {
				return
			}
		}
		if primary == nil || len(primary.Calendars) != 1 || len(primary.Groups) != 0 {
			return
		}
		for key := range primary.Calendars {
			if key == "" {
				return
			}
			ids[i] = key
		}
	}
}
