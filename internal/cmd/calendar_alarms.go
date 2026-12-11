package cmd

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"google.golang.org/api/calendar/v3"

	"github.com/openclaw/gogcli/internal/caldav"
)

const caldavEnableURL = "https://console.cloud.google.com/apis/library/caldav.googleapis.com"

var errCalDAVUnavailable = errors.New("the CalDAV API refused the request; time-of-day reminders on all-day events need it enabled " +
	"in your OAuth client's Google Cloud project (" + caldavEnableURL + ") and write access to the calendar")

// calendarAlarms reads and writes event alarms through CalDAV, which is the
// only API that exposes an all-day event's time-of-day reminders.
type calendarAlarms struct {
	client     *caldav.Client
	calendarID string
	account    string
}

// newCalendarAlarms resolves the REST-only "primary" alias first: CalDAV
// addresses every calendar by its real ID.
func newCalendarAlarms(ctx context.Context, svc *calendar.Service, account, calendarID string) (*calendarAlarms, error) {
	if strings.EqualFold(calendarID, primaryCalendarID) {
		primary, err := svc.Calendars.Get(primaryCalendarID).Fields("id").Context(ctx).Do()
		if err != nil {
			return nil, fmt.Errorf("failed to resolve the primary calendar ID: %w", err)
		}

		calendarID = primary.Id
	}

	httpClient, err := calendarHTTPClient(ctx, account)
	if err != nil {
		return nil, err
	}

	return &calendarAlarms{
		client:     &caldav.Client{HTTP: httpClient},
		calendarID: calendarID,
		account:    account,
	}, nil
}

// emailAttendee is the mailbox written into EMAIL alarms. Google replaces it
// with the signed-in user's address, so a non-address account label (direct
// access tokens have one) is left out rather than sent.
func (a *calendarAlarms) emailAttendee() string {
	if !strings.Contains(a.account, "@") {
		return ""
	}

	return a.account
}

func caldavError(err error) error {
	if errors.Is(err, caldav.ErrForbidden) {
		return errCalDAVUnavailable
	}
	return err
}

var errCalDAVNoCalendar = errors.New("this calendar is not available through CalDAV, so time-of-day reminders cannot be set on it")

// check fails before any event is changed when CalDAV cannot be used.
func (a *calendarAlarms) check(ctx context.Context) error {
	err := a.client.Check(ctx, a.calendarID)
	if errors.Is(err, caldav.ErrNotFound) {
		return errCalDAVNoCalendar
	}

	return caldavError(err)
}

// recurrenceID is the RECURRENCE-ID of an all-day instance, or "" for a
// single event or series master.
func recurrenceID(event *calendar.Event) string {
	if event.RecurringEventId == "" || event.OriginalStartTime == nil {
		return ""
	}
	return strings.ReplaceAll(event.OriginalStartTime.Date, "-", "")
}

// replace sets the event's complete alarm list.
func (a *calendarAlarms) replace(ctx context.Context, event *calendar.Event, alarms []caldav.Alarm) error {
	if event.ICalUID == "" {
		return errors.New("event has no iCalUID")
	}
	ics, err := a.client.GetEvent(ctx, a.calendarID, event.ICalUID)
	if err != nil {
		return caldavError(err)
	}
	updated, err := caldav.ReplaceAlarms(ics, recurrenceID(event), alarms, a.emailAttendee())
	if err != nil {
		return err
	}
	if updated == ics {
		return nil
	}
	return caldavError(a.client.PutEvent(ctx, a.calendarID, event.ICalUID, updated))
}

// eventAlarms picks an event's alarms out of its calendar object. An
// unedited instance of a series has no VEVENT of its own and uses the master's.
func eventAlarms(ics string, event *calendar.Event) []allDayReminder {
	id := recurrenceID(event)
	if !caldav.HasEvent(ics, id) {
		id = ""
	}
	return allDayRemindersFromAlarms(caldav.Alarms(ics, id))
}

func (a *calendarAlarms) read(ctx context.Context, event *calendar.Event) ([]allDayReminder, error) {
	ics, err := a.client.GetEvent(ctx, a.calendarID, event.ICalUID)
	if err != nil {
		return nil, err
	}
	return eventAlarms(ics, event), nil
}

// readMany returns the reminders of every all-day event in events with one
// request. Events it cannot resolve are absent from the result.
func (a *calendarAlarms) readMany(ctx context.Context, events []*calendar.Event) (map[*calendar.Event][]allDayReminder, error) {
	var start, end time.Time
	wanted := []*calendar.Event{}
	for _, event := range events {
		if !isAllDayEvent(event) || event.ICalUID == "" || event.End == nil {
			continue
		}
		first, startErr := time.Parse(time.DateOnly, event.Start.Date)
		last, endErr := time.Parse(time.DateOnly, event.End.Date)
		if startErr != nil || endErr != nil {
			continue
		}
		if start.IsZero() || first.Before(start) {
			start = first
		}
		if last.After(end) {
			end = last
		}
		wanted = append(wanted, event)
	}
	if len(wanted) == 0 {
		return map[*calendar.Event][]allDayReminder{}, nil
	}
	// All-day events float; pad a day each side so no time zone drops one.
	objects, err := a.client.Query(ctx, a.calendarID, start.AddDate(0, 0, -1), end.AddDate(0, 0, 1))
	if err != nil {
		return nil, err
	}
	byUID := make(map[string]string, len(objects))
	for _, ics := range objects {
		byUID[caldav.UID(ics)] = ics
	}
	out := make(map[*calendar.Event][]allDayReminder, len(wanted))
	for _, event := range wanted {
		ics, ok := byUID[event.ICalUID]
		if !ok {
			continue
		}
		if reminders := eventAlarms(ics, event); reminders != nil {
			out[event] = reminders
		}
	}
	return out, nil
}

// allDayRemindersFor is the best-effort read behind `calendar event`: any
// failure means "unknown", never an error, so the command works unchanged
// where CalDAV is unavailable.
func allDayRemindersFor(ctx context.Context, svc *calendar.Service, account, calendarID string, event *calendar.Event) []allDayReminder {
	if !isAllDayEvent(event) || event.ICalUID == "" {
		return nil
	}
	alarms, err := newCalendarAlarms(ctx, svc, account, calendarID)
	if err != nil {
		logAllDayRemindersSkipped("shown", err)
		return nil
	}
	reminders, err := alarms.read(ctx, event)
	if err != nil {
		logAllDayRemindersSkipped("shown", err)
		return nil
	}
	return reminders
}

type allDayReminderAccountKey struct{}

// withAllDayReminderAccount lets the event listing helpers, which only carry
// a calendar service, look up all-day reminders for account.
func withAllDayReminderAccount(ctx context.Context, account string) context.Context {
	return context.WithValue(ctx, allDayReminderAccountKey{}, account)
}

// allDayRemindersForList is the best-effort read behind `calendar events`.
func allDayRemindersForList(ctx context.Context, svc *calendar.Service, calendarID string, events []*calendar.Event) map[*calendar.Event][]allDayReminder {
	account, _ := ctx.Value(allDayReminderAccountKey{}).(string)
	if account == "" || !slices.ContainsFunc(events, isAllDayEvent) {
		return nil
	}
	alarms, err := newCalendarAlarms(ctx, svc, account, calendarID)
	if err != nil {
		logAllDayRemindersSkipped("shown", err)
		return nil
	}
	reminders, err := alarms.readMany(ctx, events)
	if err != nil {
		logAllDayRemindersSkipped("shown", err)
		return nil
	}
	return reminders
}

func logAllDayRemindersSkipped(what string, err error) {
	if errors.Is(err, caldav.ErrForbidden) || errors.Is(err, errCalDAVUnavailable) {
		slog.Debug("all-day reminders not "+what+": CalDAV API is not enabled", "enable", caldavEnableURL)
		return
	}

	slog.Debug("all-day reminders not "+what, "error", err)
}

func allDayRemindersNotApplied(eventID string, err error) error {
	return fmt.Errorf("event %s was saved, but its all-day reminders were not applied: %w", eventID, err)
}
