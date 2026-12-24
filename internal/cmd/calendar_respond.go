package cmd

import (
	"context"
	"strings"

	"google.golang.org/api/calendar/v3"

	"github.com/openclaw/gogcli/internal/outfmt"
	"github.com/openclaw/gogcli/internal/ui"
)

type CalendarRespondCmd struct {
	CalendarID  string `arg:"" name:"calendarId" help:"Calendar ID"`
	EventID     string `arg:"" name:"eventId" help:"Event ID"`
	Status      string `name:"status" help:"Response status (accepted, declined, tentative, needsAction)"`
	SendUpdates string `name:"send-updates" help:"Notification mode: all, externalOnly, none"`
	Comment     string `name:"comment" help:"Optional comment/note to include with response"`
}

func (c *CalendarRespondCmd) Run(ctx context.Context, flags *RootFlags) error {
	u := ui.FromContext(ctx)
	store, err := commandConfigStore(ctx)
	if err != nil {
		return err
	}
	calendarID, err := prepareCalendarID(store, c.CalendarID, false)
	if err != nil {
		return err
	}
	if mcpMutationFromContext(ctx) != nil && calendarID != primaryCalendarID {
		return usage("MCP RSVP requires the primary calendar")
	}
	eventID := normalizeCalendarEventID(c.EventID)
	if eventID == "" {
		return usage("empty eventId")
	}

	status := strings.TrimSpace(c.Status)
	if status == "" {
		return usage("required: --status")
	}
	validStatuses := []string{"accepted", "declined", "tentative", "needsAction"}
	isValid := false
	for _, v := range validStatuses {
		if status == v {
			isValid = true
			break
		}
	}
	if !isValid {
		return usagef("invalid status %q; must be one of: %s", status, strings.Join(validStatuses, ", "))
	}

	sendUpdates, err := validateSendUpdates(c.SendUpdates)
	if err != nil {
		return err
	}
	if dryRunErr := dryRunExit(ctx, flags, "calendar.respond", map[string]any{
		"calendar_id":  calendarID,
		"event_id":     eventID,
		"status":       status,
		"comment":      strings.TrimSpace(c.Comment),
		"send_updates": sendUpdates,
	}); dryRunErr != nil {
		return dryRunErr
	}

	mutation, err := newCalendarMutationContext(ctx, flags, calendarID)
	if err != nil {
		return err
	}

	event, err := mutation.svc.Events.Get(mutation.calendarID, eventID).Do()
	if err != nil {
		return err
	}

	if len(event.Attendees) == 0 {
		return usage("event has no attendees")
	}

	var selfAttendee *int
	for i, a := range event.Attendees {
		if a != nil && a.Self {
			selfAttendee = &i
			break
		}
	}

	if selfAttendee == nil {
		return usage("you are not an attendee of this event")
	}

	if event.Attendees[*selfAttendee].Organizer {
		return usage("cannot respond to your own event (you are the organizer)")
	}

	event.Attendees[*selfAttendee].ResponseStatus = status
	if strings.TrimSpace(c.Comment) != "" {
		event.Attendees[*selfAttendee].Comment = strings.TrimSpace(c.Comment)
	}

	// Only patch the Attendees field to avoid issues with reminders validation
	patch := &calendar.Event{
		Attendees: event.Attendees,
	}
	// RSVP must not replace another guest's entry, even if the event read
	// contained only a subset of the attendees.
	if mcpMutationFromContext(ctx) != nil || event.AttendeesOmitted {
		self := event.Attendees[*selfAttendee]
		if self.Email == "" {
			return usage("missing attendee email")
		}
		patch.AttendeesOmitted = true
		patch.Attendees = []*calendar.EventAttendee{{Email: self.Email, ResponseStatus: status, Comment: self.Comment}}
	}
	updated, err := mutation.patchEvent(ctx, eventID, patch, sendUpdates)
	if err != nil {
		return err
	}

	if outfmt.IsJSON(ctx) {
		return mutation.writeEvent(ctx, updated)
	}

	u.Out().Linef("id\t%s", updated.Id)
	u.Out().Linef("summary\t%s", orEmpty(updated.Summary, "(no title)"))
	u.Out().Linef("response_status\t%s", status)
	if strings.TrimSpace(c.Comment) != "" {
		u.Out().Linef("comment\t%s", strings.TrimSpace(c.Comment))
	}
	if updated.HtmlLink != "" {
		u.Out().Linef("link\t%s", updated.HtmlLink)
	}
	return nil
}
