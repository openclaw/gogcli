package cmd

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"google.golang.org/api/calendar/v3"

	gogapi "github.com/openclaw/gogcli/internal/googleapi"
)

func futureBoundary(r recurringScopeResolution) (time.Time, bool, error) {
	p := r.Parent
	if p == nil || p.Id == "" || p.Etag == "" || r.Instance == nil || r.Instance.OriginalStartTime == nil ||
		(r.Instance.RecurringEventId != "" && r.Instance.RecurringEventId != p.Id) {
		return time.Time{}, false, fmt.Errorf("cannot verify recurring series and original start")
	}
	first := eventDatePointInstant(p.Start, "UTC")
	at := eventDatePointInstant(r.Instance.OriginalStartTime, "UTC")
	if first.IsZero() || at.IsZero() || at.Before(first) || (p.Start.Date == "") != (r.Instance.OriginalStartTime.Date == "") {
		return time.Time{}, false, fmt.Errorf("invalid recurring series boundary")
	}
	if len(p.Recurrence) != 1 || !strings.HasPrefix(p.Recurrence[0], "RRULE:") {
		return time.Time{}, false, usage("future scope requires a single RRULE without additional recurrence dates or exclusions")
	}
	return at, at.Equal(first), nil
}

func (m *calendarMutationContext) endFuture(ctx context.Context, r recurringScopeResolution, send string) error {
	_, first, err := futureBoundary(r)
	if err != nil {
		return err
	}
	p := r.Parent
	ctx = gogapi.WithoutRetries(ctx)
	if first {
		return usage("the first occurrence would delete the whole series and may affect linked series; inspect the series and use --scope all for whole-series deletion")
	}
	rules, err := truncateRecurrence(p.Recurrence, slotValue(r.Instance.OriginalStartTime))
	if err != nil {
		return err
	}
	call := m.svc.Events.Patch(m.calendarID, p.Id, &calendar.Event{Recurrence: rules}).Context(ctx)
	if send != "" {
		call = call.SendUpdates(send)
	}
	call.Header().Set("If-Match", p.Etag)
	updated, err := call.Do()
	if err != nil {
		return fmt.Errorf("check series %s before retrying the cutoff at %s: %w", p.Id, slotValue(r.Instance.OriginalStartTime), err)
	}
	if updated == nil || !sameFutureRule(updated.Recurrence, rules[0]) {
		return fmt.Errorf("calendar did not confirm the requested cutoff on %s; inspect its recurrence before retrying", p.Id)
	}
	return nil
}

func slotValue(dt *calendar.EventDateTime) string {
	if dt.Date != "" {
		return dt.Date
	}
	return dt.DateTime
}

func (m *calendarMutationContext) remainingRule(ctx context.Context, p *calendar.Event, at time.Time, versions map[string]string, exceptions *[]*calendar.Event) (string, error) {
	const calendarSlotCap = 730
	slots := make(map[time.Time]bool)
	left := 0
	call := m.svc.Events.Instances(m.calendarID, p.Id).ShowDeleted(true).MaxResults(2500).Fields("nextPageToken,items(id,etag,status,originalStartTime)")
	var guard pageTokenGuard
	err := call.Pages(ctx, func(page *calendar.Events) error {
		if pageErr := guard.check(page.NextPageToken); pageErr != nil {
			return pageErr
		}
		for _, instance := range page.Items {
			when := eventDatePointInstant(instance.OriginalStartTime, "UTC").UTC()
			if when.IsZero() || slots[when] || len(slots) >= calendarSlotCap {
				return fmt.Errorf("ambiguous recurrence or unsupported series length")
			}
			slots[when] = true
			if !when.Before(at) {
				if instance.Status == "cancelled" {
					version := "cancelled:" + slotValue(instance.OriginalStartTime) + ":" + instance.Etag
					if instance.Id == "" || versions[instance.Id] != "" && versions[instance.Id] != version {
						return fmt.Errorf("conflicting cancellation at %s", slotValue(instance.OriginalStartTime))
					}
					if versions[instance.Id] == "" {
						versions[instance.Id] = version
						*exceptions = append(*exceptions, instance)
					}
				}
				left++
			}
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	if !slots[at.UTC()] {
		return "", fmt.Errorf("missing original recurrence boundary")
	}
	if verifyErr := m.verifyCancellations(ctx, p.Id, *exceptions, versions); verifyErr != nil {
		return "", verifyErr
	}
	parts := strings.Split(strings.TrimPrefix(p.Recurrence[0], "RRULE:"), ";")
	countPart := "COUNT=" + strconv.Itoa(left)
	for i, part := range parts {
		if raw, ok := strings.CutPrefix(part, "COUNT="); ok {
			count, parseErr := strconv.Atoi(raw)
			if parseErr != nil || min(count, calendarSlotCap) != len(slots) {
				return "", fmt.Errorf("could not verify all original recurrence slots")
			}
			parts[i] = countPart
			return "RRULE:" + strings.Join(parts, ";"), nil
		}
		if strings.HasPrefix(part, "UNTIL=") {
			if len(slots) == calendarSlotCap {
				parts[i] = countPart
			}
			return "RRULE:" + strings.Join(parts, ";"), nil
		}
	}
	if len(slots) != calendarSlotCap {
		return "", fmt.Errorf("could not verify Calendar's open-ended series cutoff")
	}
	return p.Recurrence[0] + ";" + countPart, nil
}

func (m *calendarMutationContext) futureExceptions(ctx context.Context, p *calendar.Event, at time.Time) ([]*calendar.Event, map[string]string, error) {
	if p.ICalUID == "" {
		return nil, nil, fmt.Errorf("series is missing iCalUID")
	}
	var exceptions []*calendar.Event
	versions := map[string]string{}
	call := m.svc.Events.List(m.calendarID).ICalUID(p.ICalUID).ShowDeleted(true).SingleEvents(false)
	var guard pageTokenGuard
	err := call.Pages(ctx, func(page *calendar.Events) error {
		if err := guard.check(page.NextPageToken); err != nil {
			return err
		}
		for _, e := range page.Items {
			if e.Id != p.Id && e.RecurringEventId != p.Id {
				continue
			}
			if e.Id == "" || versions[e.Id] != "" || (e.Etag == "" && e.Status != "cancelled") {
				return fmt.Errorf("cannot verify series exceptions")
			}
			versions[e.Id] = e.Etag
			if e.Id == p.Id {
				continue
			}
			when := eventDatePointInstant(e.OriginalStartTime, "UTC")
			if when.IsZero() {
				return fmt.Errorf("missing original start for exception %s", e.Id)
			}
			if e.Status == "cancelled" {
				versions[e.Id] = "cancelled:" + slotValue(e.OriginalStartTime) + ":" + e.Etag
			}
			if !when.Before(at) {
				exceptions = append(exceptions, e)
			}
		}
		return nil
	})
	if err == nil && versions[p.Id] != p.Etag {
		err = fmt.Errorf("series changed or was missing during split")
	}
	return exceptions, versions, err
}

func futureFields(event *calendar.Event) (map[string]json.RawMessage, error) {
	data, err := json.Marshal(event)
	if err != nil {
		return nil, err
	}
	var fields map[string]json.RawMessage
	err = json.Unmarshal(data, &fields)
	return fields, err
}

func futureCopy(e, parent, patch *calendar.Event) (*calendar.Event, error) {
	if len(e.Attendees) > 0 || patch.Attendees != nil || forceSendsField(patch, "Attendees") {
		return nil, usage("cannot split an event with guests or resources without resetting responses or reservations")
	}
	if e.ConferenceData != nil || e.HangoutLink != "" {
		return nil, usage("cannot copy a conference to a separate series")
	}
	if e.EndTimeUnspecified {
		return nil, usage("cannot safely split an event with an unspecified end time")
	}
	if e.Locked || e.AttendeesOmitted || e.PrivateCopy || (e.EventType != "" && e.EventType != "default") || (e.Organizer != nil && !e.Organizer.Self) {
		return nil, usage("cannot safely copy a locked, incomplete, non-organizer or special event")
	}
	body := &calendar.Event{
		Summary: e.Summary, Description: e.Description, Location: e.Location, ColorId: e.ColorId,
		Start: e.Start, End: e.End, Source: e.Source, Status: e.Status, Visibility: e.Visibility,
		Transparency: e.Transparency, Reminders: e.Reminders, ExtendedProperties: e.ExtendedProperties,
		Attachments:           e.Attachments,
		GuestsCanInviteOthers: e.GuestsCanInviteOthers, GuestsCanModify: e.GuestsCanModify,
		GuestsCanSeeOtherGuests: e.GuestsCanSeeOtherGuests, EventLabelId: e.EventLabelId,
	}
	changes, err := futureFields(patch)
	if err != nil {
		return nil, err
	}
	if e != parent {
		clear(changes)
	}
	delete(changes, "start")
	delete(changes, "end")
	data, err := json.Marshal(changes)
	if err != nil {
		return nil, err
	}
	if changes["colorId"] != nil {
		body.EventLabelId = ""
	}
	if changes["eventLabelId"] != nil {
		body.ColorId = ""
	}
	if changes["reminders"] != nil {
		body.Reminders = nil
	}
	if changes["attachments"] != nil {
		body.Attachments = nil
	}
	if changes["extendedProperties"] != nil && body.ExtendedProperties != nil {
		body.ExtendedProperties = &calendar.EventExtendedProperties{Private: maps.Clone(body.ExtendedProperties.Private), Shared: maps.Clone(body.ExtendedProperties.Shared)}
	}
	if err = json.Unmarshal(data, body); err != nil {
		return nil, err
	}
	if body.Reminders != nil {
		body.Reminders.ForceSendFields = []string{"UseDefault"}
		for _, reminder := range body.Reminders.Overrides {
			reminder.ForceSendFields = []string{"Minutes"}
		}
	}
	return body, nil
}

func (m *calendarMutationContext) copyException(ctx context.Context, id string, old, body *calendar.Event, send string) error {
	target, err := recurringInstance(ctx, m.svc, m.calendarID, id, slotValue(old.OriginalStartTime), false)
	if err != nil {
		return err
	}
	if target.RecurringEventId != id || target.Etag == "" {
		return fmt.Errorf("cannot verify successor instance")
	}
	if body == nil && old.Status == "cancelled" {
		call := m.svc.Events.Delete(m.calendarID, target.Id).SendUpdates(send).Context(ctx)
		call.Header().Set("If-Match", target.Etag)
		return call.Do()
	}
	call := m.svc.Events.Update(m.calendarID, target.Id, body).SendUpdates(send).SupportsAttachments(true).ConferenceDataVersion(1).Context(ctx)
	if eventHasLabelMutation(body) {
		call = call.EventLabelVersion(eventLabelVersion)
	}
	call.Header().Set("If-Match", target.Etag)
	result, err := call.Do()
	if err != nil {
		return err
	}
	if result == nil || result.RecurringEventId != id || result.Status != old.Status {
		return fmt.Errorf("calendar did not confirm copied exception status")
	}
	return nil
}

func sameFutureRule(got []string, want string) bool {
	if len(got) != 1 || !strings.HasPrefix(got[0], "RRULE:") {
		return false
	}
	parts := func(s string) []string {
		fields := strings.Split(strings.TrimPrefix(s, "RRULE:"), ";")
		slices.Sort(fields)
		return fields
	}
	return slices.Equal(parts(got[0]), parts(want))
}

func (m *calendarMutationContext) updateFuture(ctx context.Context, r recurringScopeResolution, patch *calendar.Event, send string) (*calendar.Event, error) {
	at, first, err := futureBoundary(r)
	if err != nil {
		return nil, err
	}
	p := r.Parent
	if send == "" {
		send = sendUpdatesNone
	}
	ctx = gogapi.WithoutRetries(ctx)
	if first {
		if len(patch.Recurrence) > 0 {
			if enrichErr := ensureRecurringPatchDateTimes(ctx, m.svc, m.calendarID, p.Id, patch); enrichErr != nil {
				return nil, enrichErr
			}
		}
		call := m.svc.Events.Patch(m.calendarID, p.Id, patch).SendUpdates(send).SupportsAttachments(true).ConferenceDataVersion(1).Context(ctx)
		if eventHasLabelMutation(patch) {
			call = call.EventLabelVersion(eventLabelVersion)
		}
		call.Header().Set("If-Match", p.Etag)
		return call.Do()
	}
	if m.account == "" || p.Creator == nil || !strings.EqualFold(p.Creator.Email, m.account) || p.Organizer == nil || !strings.EqualFold(p.Organizer.Email, m.account) {
		return nil, usage("split a series only from its creator and organizer account")
	}
	exceptions, versions, err := m.futureExceptions(ctx, p, at)
	if err != nil {
		return nil, err
	}
	next, err := futureCopy(p, p, patch)
	if err != nil {
		return nil, err
	}
	rule, err := m.remainingRule(ctx, p, at, versions, &exceptions)
	if err != nil {
		return nil, err
	}
	if patch.Recurrence != nil || forceSendsField(patch, "Recurrence") || slices.Contains(patch.NullFields, "Recurrence") || (len(exceptions) > 0 && (patch.Start != nil || patch.End != nil)) {
		return nil, usage("change the recurrence or exception times separately from a future split")
	}
	next.Id = fmt.Sprintf("%x", rand.Text())
	next.Recurrence = []string{rule}
	if err = setFutureTimes(r, next, patch, at, versions[r.TargetEventID] != ""); err != nil {
		return nil, err
	}
	copies := make([]*calendar.Event, len(exceptions))
	for i, e := range exceptions {
		if e.Status != "cancelled" || e.Start != nil || e.End != nil {
			if e.Start == nil || e.End == nil {
				return nil, fmt.Errorf("incomplete exception times")
			}
			if e.Visibility != next.Visibility || e.Creator != nil && !strings.EqualFold(m.account, e.Creator.Email) {
				return nil, usage("cannot preserve exception visibility or creator during a split")
			}
			copies[i], err = futureCopy(e, p, patch)
			if err != nil {
				return nil, err
			}
		}
	}
	created, err := m.insertEvent(ctx, next, calendarInsertOptions{sendUpdates: send, conferenceVersion1: true, supportsAttachments: true})
	if err == nil && (created.Id != next.Id || created.RecurringEventId != "" || !sameFutureRule(created.Recurrence, rule)) {
		err = fmt.Errorf("calendar did not confirm the requested successor series")
	}
	for i, e := range exceptions {
		if err != nil {
			break
		}
		err = m.copyException(ctx, next.Id, e, copies[i], send)
	}
	if err == nil {
		var current map[string]string
		var checked []*calendar.Event
		checked, current, err = m.futureExceptions(ctx, p, at)
		if err == nil {
			var checkRule string
			checkRule, err = m.remainingRule(ctx, p, at, current, &checked)
			if err == nil && checkRule != rule {
				err = fmt.Errorf("series slots changed during split")
			}
		}
		if err == nil && !maps.Equal(current, versions) {
			err = fmt.Errorf("series exceptions changed during split")
		}
	}
	if err != nil {
		return nil, fmt.Errorf("original series %s was not shortened; inspect successor %s and remove it if present before retrying: %w", p.Id, next.Id, err)
	}
	if err = m.endFuture(ctx, r, send); err != nil {
		return nil, fmt.Errorf("successor %s created; check whether original %s still includes %s before retrying. If so, remove the duplicate successor after verifying both series: %w", next.Id, p.Id, slotValue(r.Instance.OriginalStartTime), err)
	}
	return created, nil
}

func setFutureTimes(r recurringScopeResolution, next, patch *calendar.Event, at time.Time, overridden bool) error {
	p := r.Parent
	rule := p.Recurrence[0]
	next.Start = normalizeRecurringPatchDateTime(r.Instance.OriginalStartTime, p.Start)
	if r.Instance.End != nil {
		next.End = normalizeRecurringPatchDateTime(r.Instance.End, p.End)
	} else {
		next.End = nil
	}
	if p.End == nil || (next.End == nil && !overridden) {
		return fmt.Errorf("missing series duration")
	}
	if overridden {
		end := at.Add(eventDatePointInstant(p.End, "UTC").Sub(eventDatePointInstant(p.Start, "UTC")))
		next.End = cloneEventDateTime(p.End)
		if p.End.Date != "" {
			next.End.Date = end.Format(time.DateOnly)
		} else {
			next.End.DateTime = end.Format(time.RFC3339)
		}
	}
	if patch.Start != nil {
		parts := strings.Split(strings.TrimPrefix(rule, "RRULE:"), ";")
		zone, zoneErr := time.LoadLocation(p.Start.TimeZone)
		changed := eventDatePointInstant(patch.Start, "UTC")
		if zoneErr != nil || p.Start.Date != "" || patch.Start.DateTime == "" || patch.Start.TimeZone != p.Start.TimeZone ||
			changed.In(zone).Format(time.DateOnly) != at.In(zone).Format(time.DateOnly) || strings.Contains(rule, "UNTIL=") ||
			!(slices.Contains(parts, "FREQ=DAILY") || slices.Contains(parts, "FREQ=WEEKLY")) ||
			strings.Contains(rule, "BYHOUR=") || strings.Contains(rule, "BYMINUTE=") || strings.Contains(rule, "BYSECOND=") {
			return usage("a future time change needs the same local date and explicit series timezone on a daily or weekly series without UNTIL or time selectors")
		}
		next.Start = cloneEventDateTime(patch.Start)
	}
	if patch.End != nil {
		next.End = normalizeRecurringPatchDateTime(patch.End, p.End)
	}
	return nil
}

func (m *calendarMutationContext) verifyCancellations(ctx context.Context, parent string, exceptions []*calendar.Event, versions map[string]string) error {
	for i, e := range exceptions {
		if e.Status != "cancelled" {
			continue
		}
		if e.Start == nil || e.End == nil {
			full, getErr := m.svc.Events.Get(m.calendarID, e.Id).Context(ctx).Do()
			if getErr != nil {
				return getErr
			}
			if full.Id != e.Id || full.RecurringEventId != parent || full.Status != "cancelled" || full.OriginalStartTime == nil || slotValue(full.OriginalStartTime) != slotValue(e.OriginalStartTime) || e.Etag != "" && full.Etag != e.Etag {
				return fmt.Errorf("cancellation changed during lookup")
			}
			exceptions[i] = full
			e = full
		}
		if e.Start == nil && e.End == nil {
			fields, fieldsErr := futureFields(e)
			if fieldsErr != nil {
				return fieldsErr
			}
			for field := range fields {
				switch field {
				case "id", "recurringEventId", "originalStartTime", "status", "etag", "iCalUID", "kind", "updated", "created", "sequence", "htmlLink", "eventType", "creator", "organizer":
				default:
					return fmt.Errorf("cannot preserve cancelled occurrence details without its times")
				}
			}
		}
		if e.Etag == "" {
			data, encodeErr := json.Marshal(e)
			if encodeErr != nil {
				return encodeErr
			}
			versions[e.Id] = string(data)
		} else {
			versions[e.Id] = e.Etag
		}
	}
	return nil
}
