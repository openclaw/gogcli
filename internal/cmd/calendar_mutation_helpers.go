package cmd

import (
	"context"
	"fmt"

	"google.golang.org/api/calendar/v3"

	"github.com/openclaw/gogcli/internal/outfmt"
	"github.com/openclaw/gogcli/internal/ui"
)

type calendarMutationContext struct {
	u          *ui.UI
	svc        *calendar.Service
	calendarID string
	account    string
}

type calendarInsertOptions struct {
	sendUpdates         string
	conferenceVersion1  bool
	supportsAttachments bool
}

func newCalendarMutationContext(ctx context.Context, flags *RootFlags, calendarID string) (*calendarMutationContext, error) {
	account, svc, err := requireCalendarService(ctx, flags)
	if err != nil {
		return nil, err
	}
	resolvedCalendarID, err := resolveCalendarID(ctx, svc, calendarID)
	if err != nil {
		return nil, err
	}
	return &calendarMutationContext{
		u:          ui.FromContext(ctx),
		svc:        svc,
		calendarID: resolvedCalendarID,
		account:    account,
	}, nil
}

func (m *calendarMutationContext) insertEvent(ctx context.Context, event *calendar.Event, opts calendarInsertOptions) (*calendar.Event, error) {
	call := m.svc.Events.Insert(m.calendarID, event).Context(ctx)
	if opts.sendUpdates != "" {
		call = call.SendUpdates(opts.sendUpdates)
	}
	if opts.conferenceVersion1 {
		call = call.ConferenceDataVersion(1)
	}
	if opts.supportsAttachments {
		call = call.SupportsAttachments(true)
	}
	if eventHasLabelMutation(event) {
		call = call.EventLabelVersion(eventLabelVersion)
	}
	return call.Do()
}

func (m *calendarMutationContext) patchEvent(ctx context.Context, eventID string, patch *calendar.Event, sendUpdates string) (*calendar.Event, error) {
	call := m.svc.Events.Patch(m.calendarID, eventID, patch).Context(ctx)
	if sendUpdates != "" {
		call = call.SendUpdates(sendUpdates)
	}
	if patchHasConferenceDataMutation(patch) {
		call = call.ConferenceDataVersion(1)
	}
	if patchHasAttachmentsMutation(patch) {
		call = call.SupportsAttachments(true)
	}
	if eventHasLabelMutation(patch) {
		call = call.EventLabelVersion(eventLabelVersion)
	}
	return call.Do()
}

func patchHasAttachmentsMutation(patch *calendar.Event) bool {
	if patch == nil {
		return false
	}
	if len(patch.Attachments) > 0 {
		return true
	}
	for _, field := range patch.ForceSendFields {
		if field == "Attachments" {
			return true
		}
	}
	return false
}

func (m *calendarMutationContext) deleteEvent(ctx context.Context, eventID, sendUpdates string) error {
	call := m.svc.Events.Delete(m.calendarID, eventID).Context(ctx)
	if sendUpdates != "" {
		call = call.SendUpdates(sendUpdates)
	}
	return call.Do()
}

func (m *calendarMutationContext) moveEvent(ctx context.Context, eventID, destinationCalendarID, sendUpdates string) (*calendar.Event, error) {
	call := m.svc.Events.Move(m.calendarID, eventID, destinationCalendarID).Context(ctx)
	if sendUpdates != "" {
		call = call.SendUpdates(sendUpdates)
	}
	return call.Do()
}

func (m *calendarMutationContext) writeEvent(ctx context.Context, event *calendar.Event) error {
	return m.writeEventWithAllDayReminders(ctx, event, nil)
}

// writeEventWithAllDayReminders reports allDay alongside the event; nil means unknown.
func (m *calendarMutationContext) writeEventWithAllDayReminders(ctx context.Context, event *calendar.Event, allDay []allDayReminder) error {
	redactCalendarEventForOutput(ctx, event)
	tz, loc, _ := getCalendarLocation(ctx, m.svc, m.calendarID)
	if outfmt.IsJSON(ctx) {
		wrapped := wrapEventWithDaysWithTimezone(event, tz, loc)
		wrapped.AllDayReminders = allDay
		return outfmt.WriteJSON(ctx, stdoutWriter(ctx), map[string]any{"event": wrapped})
	}
	printCalendarEventWithTimezone(m.u, event, tz, loc)
	printAllDayReminders(m.u, allDay)
	return nil
}

// checkedAlarms returns a CalDAV alarm writer that is known to be usable, so
// a command can fail before it changes the event.
func (m *calendarMutationContext) checkedAlarms(ctx context.Context) (*calendarAlarms, error) {
	alarms, err := newCalendarAlarms(ctx, m.svc, m.account, m.calendarID)
	if err != nil {
		return nil, err
	}
	if err := alarms.check(ctx); err != nil {
		return nil, err
	}
	return alarms, nil
}

// alarmsForUpdate validates that the event being patched is (or becomes)
// all-day, then returns a usable alarm writer.
func (m *calendarMutationContext) alarmsForUpdate(ctx context.Context, plan *calendarUpdatePlan, patch *calendar.Event) (*calendarAlarms, error) {
	allDay := patch.Start != nil && patch.Start.Date != ""
	if patch.Start == nil {
		resolution, err := resolveRecurringScopeResolution(ctx, m.svc, m.calendarID, plan.EventID, plan.Scope, plan.OriginalStartTime)
		if err != nil {
			return nil, err
		}
		existing, err := m.svc.Events.Get(m.calendarID, resolution.TargetEventID).Context(ctx).Do()
		if err != nil {
			return nil, fmt.Errorf("failed to fetch current event for reminders: %w", err)
		}
		allDay = isAllDayEvent(existing)
	}
	if !allDay {
		return nil, errTimeOfDayReminderNeedsAllDay
	}
	return m.checkedAlarms(ctx)
}

// applyAllDayReminders finishes a reminder change on a saved event: it writes
// the planned time-of-day reminders, or, for --no-reminders, clears the ones
// the REST API cannot see. It returns what the event now has; nil is unknown.
func (m *calendarMutationContext) applyAllDayReminders(ctx context.Context, alarms *calendarAlarms, reminders reminderPlan, noReminders bool, event *calendar.Event) ([]allDayReminder, error) {
	if alarms != nil {
		if err := alarms.replace(ctx, event, reminders.AllDay); err != nil {
			return nil, allDayRemindersNotApplied(event.Id, err)
		}
		return reminders.allDayReminders(), nil
	}
	if noReminders && isAllDayEvent(event) && m.clearAllDayReminders(ctx, event) {
		return []allDayReminder{}, nil
	}
	return nil, nil
}

// clearAllDayReminders is best effort and reports whether the event is now
// known to have none: without CalDAV, --no-reminders behaves as it always has.
func (m *calendarMutationContext) clearAllDayReminders(ctx context.Context, event *calendar.Event) bool {
	alarms, err := newCalendarAlarms(ctx, m.svc, m.account, m.calendarID)
	if err != nil {
		return false
	}
	if err := alarms.replace(ctx, event, nil); err != nil {
		logAllDayRemindersSkipped("cleared", err)
		return false
	}
	return true
}
