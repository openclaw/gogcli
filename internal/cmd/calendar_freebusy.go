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
	u := ui.FromContext(ctx)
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

	req := &calendar.FreeBusyRequest{
		TimeMin: from,
		TimeMax: to,
		Items:   make([]*calendar.FreeBusyRequestItem, 0, len(calendarIDs)),
	}
	for _, id := range calendarIDs {
		req.Items = append(req.Items, &calendar.FreeBusyRequestItem{Id: id})
	}

	resp, err := svc.Freebusy.Query(req).Do()
	if err != nil {
		return err
	}

	if resp == nil {
		return fmt.Errorf("missing free/busy response")
	}
	if outfmt.IsJSON(ctx) {
		result := map[string]any{"calendars": resp.Calendars}
		if flags != nil && flags.MCPBoundedRead {
			result["timeMin"], result["timeMax"] = resp.TimeMin, resp.TimeMax
			if len(resp.Groups) > 0 {
				result["groups"] = resp.Groups
			}
			if err = matchMCPPrimaryCalendar(ctx, svc, req, resp, calendarIDs); err != nil {
				return err
			}
			if err = checkMCPFreeBusy(resp, calendarIDs, from, to); err != nil {
				return err
			}
			for id, cal := range resp.Calendars {
				if cal.Busy != nil && len(cal.Busy) == 0 {
					cal.ForceSendFields = []string{"Busy"}
					resp.Calendars[id] = cal
				}
			}
			for id, group := range resp.Groups {
				if group.Calendars != nil && len(group.Calendars) == 0 {
					group.ForceSendFields = []string{"Calendars"}
					resp.Groups[id] = group
				}
			}
		}
		return outfmt.WriteJSON(ctx, stdoutWriter(ctx), result)
	}

	if len(resp.Calendars) == 0 {
		u.Err().Println("No free/busy data")
		return nil
	}

	// A calendar Google could not read comes back with errors and no busy
	// periods, which a table of busy rows would show as free.
	for _, calendarID := range calendarFreeBusyOrder(resp.Calendars, calendarIDs) {
		if reasons := calendarFreeBusyErrorReasons(resp.Calendars[calendarID]); len(reasons) > 0 {
			u.Err().Linef("Warning: no free/busy data for %s (%s); its busy times are unknown, not free. %s", calendarID, strings.Join(reasons, ", "), calendarFreeBusyErrorHint(reasons))
		}
	}

	return outfmt.WriteTable(ctx, stdoutWriter(ctx), calendarFreeBusyRows(resp.Calendars, calendarIDs), calendarFreeBusyColumns())
}

// calendarFreeBusyErrorHint suggests a next step for the reasons Google
// documents for freeBusy calendar errors.
func calendarFreeBusyErrorHint(reasons []string) string {
	for _, reason := range reasons {
		switch reason {
		case "notFound":
			return "Check the calendar ID and that the calendar is shared with this account."
		case "tooManyCalendarsRequested", "groupTooBig":
			return "Query fewer calendars at a time."
		}
	}
	return "Retry before relying on its availability."
}

func calendarFreeBusyErrorReasons(data calendar.FreeBusyCalendar) []string {
	reasons := make([]string, 0, len(data.Errors))
	for _, e := range data.Errors {
		if e == nil {
			continue
		}
		reason := strings.TrimSpace(e.Reason)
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

func checkMCPFreeBusy(resp *calendar.FreeBusyResponse, ids []string, from, to string) error {
	start, e1 := time.Parse(time.RFC3339Nano, strings.TrimSpace(from))
	end, e2 := time.Parse(time.RFC3339Nano, strings.TrimSpace(to))
	lower, e3 := time.Parse(time.RFC3339Nano, resp.TimeMin)
	upper, e4 := time.Parse(time.RFC3339Nano, resp.TimeMax)
	if e1 != nil || e2 != nil || e3 != nil || e4 != nil || !lower.Before(upper) || start.UnixMilli() != lower.UnixMilli() || end.UnixMilli() != upper.UnixMilli() {
		return fmt.Errorf("free/busy response window mismatch")
	}
	for _, id := range ids {
		group, isGroup := resp.Groups[id]
		if isGroup {
			if len(group.Errors) > 0 {
				continue
			}
			if group.Calendars == nil {
				return fmt.Errorf("missing free/busy group members")
			}
			for _, member := range group.Calendars {
				if _, ok := resp.Calendars[member]; !ok {
					return fmt.Errorf("incomplete free/busy group response")
				}
			}
		} else if _, ok := resp.Calendars[id]; !ok {
			return fmt.Errorf("incomplete free/busy response")
		}
	}
	for _, cal := range resp.Calendars {
		if len(cal.Errors) == 0 && cal.Busy == nil {
			return fmt.Errorf("missing busy intervals")
		}
		for _, period := range cal.Busy {
			if period == nil {
				return fmt.Errorf("missing busy interval")
			}
			begin, beginErr := time.Parse(time.RFC3339Nano, period.Start)
			finish, finishErr := time.Parse(time.RFC3339Nano, period.End)
			if beginErr != nil || finishErr != nil || !begin.Before(finish) {
				return fmt.Errorf("invalid busy interval")
			}
		}
	}
	return nil
}

func matchMCPPrimaryCalendar(ctx context.Context, svc *calendar.Service, req *calendar.FreeBusyRequest, resp *calendar.FreeBusyResponse, ids []string) error {
	for i, id := range ids {
		if !strings.EqualFold(id, primaryCalendarID) {
			continue
		}
		if _, ok := resp.Calendars[id]; ok {
			return nil
		}
		primary := resp
		if len(ids) > 1 {
			var err error
			primary, err = svc.Freebusy.Query(&calendar.FreeBusyRequest{TimeMin: req.TimeMin, TimeMax: req.TimeMax, Items: []*calendar.FreeBusyRequestItem{{Id: primaryCalendarID}}}).Context(ctx).Do()
			if err != nil {
				return err
			}
		}
		if primary == nil || len(primary.Calendars) != 1 || len(primary.Groups) != 0 {
			return fmt.Errorf("cannot identify primary free/busy result")
		}
		for key := range primary.Calendars {
			if key == "" {
				return fmt.Errorf("invalid primary calendar identity")
			}
			ids[i] = key
		}
	}
	return nil
}
