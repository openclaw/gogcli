package cmd

import (
	"context"
	"fmt"
	"strings"

	"google.golang.org/api/calendar/v3"

	"github.com/openclaw/gogcli/internal/outfmt"
	"github.com/openclaw/gogcli/internal/ui"
)

// eventLabelVersion is sent on every event write that sets or clears a label;
// without it Google ignores eventLabelId.
const eventLabelVersion = 1

type CalendarLabelsCmd struct {
	CalendarID string `arg:"" name:"calendarId" optional:"" default:"primary" help:"Calendar ID (default: primary)"`
}

func (c *CalendarLabelsCmd) Run(ctx context.Context, flags *RootFlags) error {
	u := ui.FromContext(ctx)
	account, err := requireAccount(flags)
	if err != nil {
		return err
	}
	store, err := commandConfigStore(ctx)
	if err != nil {
		return err
	}
	svc, err := calendarService(ctx, account)
	if err != nil {
		return err
	}
	calendarID, err := resolveCalendarSelector(ctx, store, svc, c.CalendarID, false)
	if err != nil {
		return err
	}

	labels, err := listCalendarEventLabels(ctx, svc, calendarID)
	if err != nil {
		return err
	}
	if outfmt.IsJSON(ctx) {
		return outfmt.WriteJSON(ctx, stdoutWriter(ctx), map[string]any{
			"calendarId": calendarID,
			"labels":     labels,
		})
	}
	if len(labels) == 0 {
		u.Err().Println("No event labels")
		return nil
	}
	return outfmt.WriteTable(ctx, stdoutWriter(ctx), labels, []outfmt.Column[*calendar.EventLabel]{
		{Header: "ID", Value: func(label *calendar.EventLabel) string { return label.Id }},
		{Header: "NAME", Value: func(label *calendar.EventLabel) string { return label.Name }},
		{Header: "COLOR", Value: func(label *calendar.EventLabel) string { return label.BackgroundColor }},
	})
}

func listCalendarEventLabels(ctx context.Context, svc *calendar.Service, calendarID string) ([]*calendar.EventLabel, error) {
	cal, err := svc.Calendars.Get(calendarID).Context(ctx).Do()
	if err != nil {
		return nil, err
	}
	if cal.LabelProperties == nil {
		return []*calendar.EventLabel{}, nil
	}
	return compactCalendarRows(cal.LabelProperties.EventLabels), nil
}

// resolveEventLabelID matches an exact label ID first, then a label name
// case-insensitively. Label IDs are opaque and compared case-sensitively.
func resolveEventLabelID(labels []*calendar.EventLabel, input string) (string, error) {
	want := strings.TrimSpace(input)
	for _, label := range labels {
		if label.Id == want {
			return label.Id, nil
		}
	}
	var matches []*calendar.EventLabel
	for _, label := range labels {
		if strings.EqualFold(strings.TrimSpace(label.Name), want) {
			matches = append(matches, label)
		}
	}
	switch len(matches) {
	case 1:
		return matches[0].Id, nil
	case 0:
		if len(labels) == 0 {
			return "", usagef("unknown label %q: this calendar has no event labels", want)
		}
		return "", usagef("unknown label %q; valid labels: %s", want, eventLabelNames(labels))
	default:
		ids := make([]string, 0, len(matches))
		for _, label := range matches {
			ids = append(ids, label.Id)
		}
		return "", usagef("label %q matches several labels; use an ID: %s", want, strings.Join(ids, ", "))
	}
}

func eventLabelNames(labels []*calendar.EventLabel) string {
	names := make([]string, 0, len(labels))
	for _, label := range labels {
		names = append(names, fmt.Sprintf("%q", label.Name))
	}
	return strings.Join(names, ", ")
}

// applyEventLabel resolves label against the calendar and sets it on event.
// An empty label clears the event's label.
func (m *calendarMutationContext) applyEventLabel(ctx context.Context, event *calendar.Event, label string) error {
	if strings.TrimSpace(label) == "" {
		event.EventLabelId = ""
		event.ForceSendFields = appendForceSendField(event.ForceSendFields, "EventLabelId")
		return nil
	}
	labels, err := listCalendarEventLabels(ctx, m.svc, m.calendarID)
	if err != nil {
		return fmt.Errorf("failed to read calendar labels: %w", err)
	}
	id, err := resolveEventLabelID(labels, label)
	if err != nil {
		return err
	}
	event.EventLabelId = id
	return nil
}

func eventHasLabelMutation(event *calendar.Event) bool {
	if event == nil {
		return false
	}
	if event.EventLabelId != "" {
		return true
	}
	for _, field := range event.ForceSendFields {
		if field == "EventLabelId" {
			return true
		}
	}
	return false
}
