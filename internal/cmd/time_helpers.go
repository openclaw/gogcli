package cmd

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"google.golang.org/api/calendar/v3"
	"google.golang.org/api/googleapi"

	"github.com/openclaw/gogcli/internal/timeparse"
)

// TimeRangeFlags provides common time range options for calendar commands.
// Embed this struct in commands that need time range support.
type TimeRangeFlags struct {
	From      string `name:"from" help:"Start time (RFC3339, date, or relative: now, today, tomorrow, monday)"`
	To        string `name:"to" help:"End time (RFC3339, date, or relative: now, today, tomorrow, monday)"`
	Today     bool   `name:"today" help:"Today only"`
	Tomorrow  bool   `name:"tomorrow" help:"Tomorrow only"`
	Week      bool   `name:"week" help:"This week (uses --week-start, default Mon)"`
	Days      int    `name:"days" help:"Window length in days, measured from --from when given, otherwise from today" default:"0"`
	WeekStart string `name:"week-start" help:"Week start day for --week (sun, mon, ...)" default:""`
}

// TimeRange represents a resolved time range with timezone.
type TimeRange struct {
	From     time.Time
	To       time.Time
	Location *time.Location
}

const (
	calendarExprToday     = "today"
	calendarExprTomorrow  = "tomorrow"
	calendarExprYesterday = "yesterday"
)

// getCalendarLocation fetches a calendar's timezone and returns it as a location.
// Uses Calendars.Get (not CalendarList.Get) so it works for service accounts
// whose "primary" calendar may not appear in their CalendarList.
func getCalendarLocation(ctx context.Context, svc *calendar.Service, calendarID string) (string, *time.Location, error) {
	calendarID = strings.TrimSpace(calendarID)
	if calendarID == "" {
		return "", nil, fmt.Errorf("calendarId required")
	}

	cal, err := svc.Calendars.Get(calendarID).Context(ctx).Do()
	if err != nil {
		return "", nil, fmt.Errorf("failed to get calendar %q: %w", calendarID, err)
	}
	if cal == nil || cal.TimeZone == "" {
		return "", nil, fmt.Errorf("calendar %q has no timezone set", calendarID)
	}
	loc, err := loadTimezoneLocation(cal.TimeZone)
	if err != nil {
		return "", nil, fmt.Errorf("invalid calendar timezone %q: %w", cal.TimeZone, err)
	}
	return cal.TimeZone, loc, nil
}

// getUserTimezone fetches the user's timezone.
// It first tries calendarList/primary, then Calendars.Get("primary") for
// service-account compatibility, then falls back to calendar-list entries
// because some Workspace accounts return 404 for the primary alias.
func getUserTimezone(ctx context.Context, svc *calendar.Service) (*time.Location, error) {
	calEntry, listAliasErr := svc.CalendarList.Get(primaryCalendarID).Context(ctx).Do()
	if listAliasErr == nil {
		if calEntry == nil {
			return nil, fmt.Errorf("missing primary calendar entry")
		}
		return loadTimezoneOrUTC(calEntry.TimeZone)
	}
	if !isGoogleNotFound(listAliasErr) {
		return nil, fmt.Errorf("failed to get primary calendar: %w", listAliasErr)
	}

	cal, directErr := svc.Calendars.Get(primaryCalendarID).Context(ctx).Do()
	if directErr == nil {
		if cal == nil {
			return nil, fmt.Errorf("missing primary calendar")
		}
		return loadTimezoneOrUTC(cal.TimeZone)
	}
	if !isGoogleNotFound(directErr) {
		return nil, fmt.Errorf("failed to get primary calendar via calendar list and direct lookup: %w", errors.Join(listAliasErr, directErr))
	}

	calendars, listErr := listCalendarList(ctx, svc)
	if listErr != nil {
		return nil, fmt.Errorf("failed to get primary calendar via alias, direct lookup, and fallback calendar list lookup: %w", errors.Join(listAliasErr, directErr, listErr))
	}

	return timezoneFromCalendarList(calendars)
}

func timezoneFromCalendarList(calendars []*calendar.CalendarListEntry) (*time.Location, error) {
	var fallback *time.Location
	var firstInvalid error
	for _, cal := range calendars {
		if cal == nil {
			continue
		}
		tz := strings.TrimSpace(cal.TimeZone)
		if tz == "" {
			continue
		}
		loc, err := loadTimezoneLocation(tz)
		if err != nil {
			if firstInvalid == nil {
				firstInvalid = fmt.Errorf("invalid calendar timezone %q on calendar %q: %w", tz, cal.Id, err)
			}
			continue
		}
		if cal.Primary {
			return loc, nil
		}
		if fallback == nil {
			fallback = loc
		}
	}
	if fallback != nil {
		return fallback, nil
	}
	if firstInvalid != nil {
		return nil, firstInvalid
	}

	return time.UTC, nil
}

func loadTimezoneOrUTC(timezone string) (*time.Location, error) {
	if strings.TrimSpace(timezone) == "" {
		return time.UTC, nil
	}
	loc, err := loadTimezoneLocation(timezone)
	if err != nil {
		return nil, fmt.Errorf("invalid calendar timezone %q: %w", timezone, err)
	}
	return loc, nil
}

func isGoogleNotFound(err error) bool {
	var gerr *googleapi.Error
	return errors.As(err, &gerr) && gerr.Code == http.StatusNotFound
}

// ResolveTimeRange resolves the time range flags into absolute times.
// If no flags are provided, defaults to "next 7 days" from now.
func ResolveTimeRange(ctx context.Context, svc *calendar.Service, flags TimeRangeFlags) (*TimeRange, error) {
	defaults := TimeRangeDefaults{
		FromOffset:   0,
		ToOffset:     7 * 24 * time.Hour,
		ToFromOffset: 7 * 24 * time.Hour,
	}
	return ResolveTimeRangeWithDefaults(ctx, svc, flags, defaults)
}

// TimeRangeDefaults controls the default window when flags are missing.
type TimeRangeDefaults struct {
	FromOffset            time.Duration
	ToOffset              time.Duration
	ToFromOffset          time.Duration
	ToFromOffsetIfInvalid time.Duration
}

// validateTimeRangeFlags rejects window-flag combinations that have no single
// honest reading, so that a discarded flag is a non-zero exit and a message on
// stderr rather than a plausible, well-formed answer to a question the caller
// did not ask.
func validateTimeRangeFlags(flags TimeRangeFlags) error {
	fixed := []struct {
		name string
		set  bool
	}{
		{"--today", flags.Today},
		{"--tomorrow", flags.Tomorrow},
		{"--week", flags.Week},
	}

	var active []string
	for _, f := range fixed {
		if f.set {
			active = append(active, f.name)
		}
	}
	if len(active) > 1 {
		return usagef("%s and %s select different fixed windows; pass only one", active[0], active[1])
	}

	if len(active) == 1 {
		preset := active[0]
		for _, other := range []struct {
			name string
			set  bool
		}{
			{"--from", strings.TrimSpace(flags.From) != ""},
			{"--to", strings.TrimSpace(flags.To) != ""},
			{"--days", flags.Days != 0},
		} {
			if other.set {
				return usagef("%s selects a fixed window and cannot be combined with %s; use --from/--to (or --from with --days) to describe an arbitrary window", preset, other.name)
			}
		}
	}

	if flags.Days < 0 {
		return usagef("--days must be a positive number of days, got %d", flags.Days)
	}
	if flags.Days > 0 && strings.TrimSpace(flags.To) != "" {
		return usagef("--days and --to both set the end of the window; pass --from with --days, or --from with --to, but not --days with --to")
	}

	return nil
}

// ResolveTimeRangeWithDefaults resolves the time range flags into absolute times,
// using provided defaults when --from/--to are not set.
func ResolveTimeRangeWithDefaults(ctx context.Context, svc *calendar.Service, flags TimeRangeFlags, defaults TimeRangeDefaults) (*TimeRange, error) {
	if err := validateTimeRangeFlags(flags); err != nil {
		return nil, err
	}

	loc, err := getUserTimezone(ctx, svc)
	if err != nil {
		return nil, err
	}

	now := time.Now().In(loc)
	var from, to time.Time

	weekStart, err := resolveWeekStart(flags.WeekStart)
	if err != nil {
		return nil, newUsageError(err)
	}

	// The fixed-window presets describe a whole window on their own, so they
	// are mutually exclusive with --from/--to/--days (enforced above).
	switch {
	case flags.Today:
		from = startOfDay(now)
		to = endOfDay(now)
	case flags.Tomorrow:
		tomorrow := now.AddDate(0, 0, 1)
		from = startOfDay(tomorrow)
		to = endOfDay(tomorrow)
	case flags.Week:
		from = startOfWeek(now, weekStart)
		to = endOfWeek(now, weekStart)
	default:
		// Parse --from and --to, or use defaults. --days is a window LENGTH,
		// so it is measured from --from when one is given and from today
		// otherwise. It must never silently replace an explicit --from: that
		// returned a today-anchored window for a future request, at exit 0,
		// with no way for the caller to notice.
		switch {
		case flags.From != "":
			from, err = parseTimeExpr(flags.From, now, loc)
			if err != nil {
				return nil, usagef("invalid --from: %v", err)
			}
		case flags.Days > 0:
			from = startOfDay(now)
		default:
			from = now.Add(defaults.FromOffset)
		}

		switch {
		case flags.Days > 0:
			to = endOfDay(from.AddDate(0, 0, flags.Days-1))
		case flags.To != "":
			to, err = parseTimeExprEndOfDay(flags.To, now, loc)
			if err != nil {
				return nil, usagef("invalid --to: %v", err)
			}
		case flags.From != "" && defaults.ToFromOffset != 0:
			to = from.Add(defaults.ToFromOffset)
		default:
			to = now.Add(defaults.ToOffset)
			if flags.From != "" && defaults.ToFromOffsetIfInvalid > 0 && !from.Truncate(time.Second).Before(to.Truncate(time.Second)) {
				to = from.Add(defaults.ToFromOffsetIfInvalid)
			}
		}
	}

	// Calendar requests serialize both bounds at second precision.
	if !from.Truncate(time.Second).Before(to.Truncate(time.Second)) {
		return nil, usagef("--from (%s) must be before --to (%s)", formatCalendarRequestTime(from), formatCalendarRequestTime(to))
	}

	return &TimeRange{
		From:     from,
		To:       to,
		Location: loc,
	}, nil
}

func parseTimeExprEndOfDay(expr string, now time.Time, loc *time.Location) (time.Time, error) {
	t, err := parseTimeExpr(expr, now, loc)
	if err != nil {
		return t, err
	}
	if isDayExpr(expr, now, loc) {
		return endOfDay(t), nil
	}
	return t, nil
}

func isDayExpr(expr string, now time.Time, loc *time.Location) bool {
	expr = strings.TrimSpace(expr)
	if expr == "" {
		return false
	}
	exprLower := strings.ToLower(expr)
	switch exprLower {
	case calendarExprToday, calendarExprTomorrow, calendarExprYesterday:
		return true
	case "now":
		return false
	}
	if _, ok := parseWeekday(exprLower, now); ok {
		return true
	}
	if _, err := time.ParseInLocation("2006-01-02", expr, loc); err == nil {
		return true
	}
	return false
}

// parseTimeExpr parses a time expression which can be:
// - RFC3339: 2026-01-05T14:00:00-08:00
// - ISO 8601 with numeric timezone: 2026-01-05T14:00:00-0800 (no colon)
// - Date only: 2026-01-05 (interpreted as start of day in user's timezone)
// - Relative: today, tomorrow, monday, next tuesday
func parseTimeExpr(expr string, now time.Time, loc *time.Location) (time.Time, error) {
	return timeparse.ParseRangeExpr(expr, now, loc)
}

// parseWeekday parses weekday expressions like "monday", "next tuesday"
func parseWeekday(expr string, now time.Time) (time.Time, bool) {
	return timeparse.ParseWeekdayExpr(expr, now)
}

// startOfDay returns the start of the day (00:00:00) in the given time's location.
func startOfDay(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, t.Location())
}

// endOfDay returns the start of the next day so that when formatted as
// RFC3339 (second precision) and used as an exclusive timeMax, the entire
// target day is included. Previously, 23:59:59.999999999 was truncated to
// 23:59:59 by time.RFC3339, which excluded events starting at that second.
func endOfDay(t time.Time) time.Time {
	return startOfDay(t.AddDate(0, 0, 1))
}

// startOfWeek returns the start of the week for the given time.
func startOfWeek(t time.Time, weekStart time.Weekday) time.Time {
	weekday := int(t.Weekday())
	start := int(weekStart)
	daysBack := weekday - start
	if daysBack < 0 {
		daysBack += 7
	}
	return startOfDay(t.AddDate(0, 0, -daysBack))
}

// endOfWeek returns the end of the week for the given time.
func endOfWeek(t time.Time, weekStart time.Weekday) time.Time {
	start := startOfWeek(t, weekStart)
	return endOfDay(start.AddDate(0, 0, 6))
}

// FormatRFC3339 formats a time as RFC3339 for API calls.
func (tr *TimeRange) FormatRFC3339() (from, to string) {
	return formatCalendarRequestTime(tr.From), formatCalendarRequestTime(tr.To)
}

func formatCalendarRequestTime(t time.Time) string {
	// RFC3339 cannot represent a zone offset with a seconds component.
	if _, offset := t.Zone(); offset%60 != 0 {
		t = t.UTC()
	}
	return t.Format(time.RFC3339)
}

// FormatHuman returns a human-readable description of the time range.
func (tr *TimeRange) FormatHuman() string {
	fromDate := tr.From.Format("Mon Jan 2")
	toDate := tr.To.Format("Mon Jan 2")

	if fromDate == toDate {
		return fromDate
	}
	return fmt.Sprintf("%s to %s", fromDate, toDate)
}

func resolveWeekStart(value string) (time.Weekday, error) {
	if value == "" {
		return time.Monday, nil
	}
	if wd, ok := parseWeekStart(value); ok {
		return wd, nil
	}
	return time.Monday, fmt.Errorf("invalid --week-start %q (use sun, mon, ...)", value)
}

func parseWeekStart(value string) (time.Weekday, bool) {
	return timeparse.ParseWeekdayName(value)
}
