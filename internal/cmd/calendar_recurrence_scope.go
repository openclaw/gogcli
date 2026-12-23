package cmd

import (
	"context"

	"google.golang.org/api/calendar/v3"
)

type recurringScopeResolution struct {
	TargetEventID string
	Parent        *calendar.Event
	Instance      *calendar.Event
}

func resolveRecurringScopeResolution(ctx context.Context, svc *calendar.Service, calendarID, eventID, scope, originalStart string) (recurringScopeResolution, error) {
	r := recurringScopeResolution{TargetEventID: eventID}
	if scope != scopeFuture && scope != scopeSingle {
		return r, nil
	}
	seriesID, err := resolveRecurringSeriesID(ctx, svc, calendarID, eventID)
	if err != nil {
		return r, err
	}
	if scope == scopeSingle {
		r.TargetEventID, err = resolveRecurringInstanceID(ctx, svc, calendarID, seriesID, originalStart)
		return r, err
	}
	r.Parent, err = svc.Events.Get(calendarID, seriesID).Context(ctx).Do()
	if err != nil {
		return r, err
	}
	r.Instance, err = recurringInstance(ctx, svc, calendarID, seriesID, originalStart, true)
	if err == nil {
		r.TargetEventID = r.Instance.Id
	}
	return r, err
}
