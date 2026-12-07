package cmd

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"google.golang.org/api/calendar/v3"

	"github.com/openclaw/gogcli/internal/caldav"
)

const (
	reminderMethodEmail = "email"
	minutesPerDay       = 24 * 60
	maxReminderMinutes  = 40320
	maxEventReminders   = 5
)

// allDayReminder is a reminder on an all-day event the way Google Calendar
// shows it: a number of days before the event, at a time of day.
type allDayReminder struct {
	Method     string `json:"method"`
	DaysBefore int    `json:"daysBefore"`
	Time       string `json:"time"`
}

// reminderPlan is what one set of --reminder flags asks of each API.
type reminderPlan struct {
	// Event is the REST reminders payload; nil leaves the calendar defaults.
	Event *calendar.EventReminders
	// AllDay is the event's complete alarm list, set only when a time-of-day
	// reminder was requested. The Calendar REST API cannot store a reminder
	// that fires after an all-day event's midnight start, so these go
	// through CalDAV.
	AllDay []caldav.Alarm
}

func (p reminderPlan) allDayReminders() []allDayReminder {
	return allDayRemindersFromAlarms(p.AllDay)
}

// allDayRemindersFromAlarms lists reminders in the order they fire, so write
// and read output agree whatever order Google stores them in.
func allDayRemindersFromAlarms(alarms []caldav.Alarm) []allDayReminder {
	if alarms == nil {
		return nil
	}

	sorted := slices.Clone(alarms)
	slices.SortStableFunc(sorted, func(a, b caldav.Alarm) int {
		return cmp.Or(cmp.Compare(a.Offset, b.Offset), cmp.Compare(a.Action, b.Action))
	})

	out := make([]allDayReminder, 0, len(sorted))
	for _, alarm := range sorted {
		out = append(out, allDayReminderFromAlarm(alarm))
	}

	return out
}

var errTimeOfDayReminderNeedsAllDay = usage("time-of-day reminders (e.g., popup:0d@9am) only apply to all-day events; use a duration such as popup:30m")

var (
	allDayReminderPattern = regexp.MustCompile(`^(\d+)(d|w)@(.+)$`)
	clockTimePattern      = regexp.MustCompile(`^(\d{1,2})(?::(\d{2}))?\s*(am|pm)?$`)
)

func isTimeOfDayReminder(s string) bool {
	return strings.Contains(s, "@")
}

func parseClockTime(s string) (int, error) {
	match := clockTimePattern.FindStringSubmatch(strings.ToLower(strings.TrimSpace(s)))
	if match == nil {
		return 0, fmt.Errorf("invalid time of day: %q (expected e.g., 9am, 6:30pm, 18:00)", s)
	}
	hour, _ := strconv.Atoi(match[1])
	minute := 0
	if match[2] != "" {
		minute, _ = strconv.Atoi(match[2])
	}
	switch meridiem := match[3]; {
	case meridiem == "" && match[2] == "":
		return 0, fmt.Errorf("invalid time of day: %q (expected e.g., 9am, 6:30pm, 18:00)", s)
	case meridiem != "" && (hour < 1 || hour > 12):
		return 0, fmt.Errorf("invalid time of day: %q (hour must be 1-12 with am/pm)", s)
	case meridiem == "am" && hour == 12:
		hour = 0
	case meridiem == "pm" && hour != 12:
		hour += 12
	}
	if hour > 23 || minute > 59 {
		return 0, fmt.Errorf("invalid time of day: %q", s)
	}
	return hour*60 + minute, nil
}

// parseAllDayReminder parses method:<N>(d|w)@<time>, e.g. popup:0d@9am.
func parseAllDayReminder(s string) (allDayReminder, error) {
	const format = "expected method:days@time, e.g., popup:0d@9am or email:1w@18:00"
	method, rest, ok := strings.Cut(strings.TrimSpace(s), ":")
	if !ok {
		return allDayReminder{}, fmt.Errorf("invalid reminder format: %q (%s)", s, format)
	}
	method = strings.ToLower(strings.TrimSpace(method))
	if method != reminderMethodEmail && method != reminderMethodPopup {
		return allDayReminder{}, fmt.Errorf("invalid reminder method: %q (expected 'email' or 'popup')", method)
	}
	match := allDayReminderPattern.FindStringSubmatch(strings.ToLower(strings.TrimSpace(rest)))
	if match == nil {
		return allDayReminder{}, fmt.Errorf("invalid reminder format: %q (%s)", s, format)
	}
	days, err := strconv.Atoi(match[1])
	if err != nil {
		return allDayReminder{}, fmt.Errorf("invalid reminder format: %q (%s)", s, format)
	}
	if match[2] == "w" {
		days *= 7
	}
	if days*minutesPerDay > maxReminderMinutes {
		return allDayReminder{}, fmt.Errorf("reminder %q is more than 4 weeks before the event", s)
	}
	clock, err := parseClockTime(match[3])
	if err != nil {
		return allDayReminder{}, err
	}
	return allDayReminder{Method: method, DaysBefore: days, Time: formatClockTime(clock)}, nil
}

func formatClockTime(minutes int) string {
	return fmt.Sprintf("%02d:%02d", minutes/60, minutes%60)
}

// alarm converts to an offset from the event's midnight start.
func (r allDayReminder) alarm() caldav.Alarm {
	clock, _ := parseClockTime(r.Time)
	return caldav.Alarm{
		Action: alarmAction(r.Method),
		Offset: time.Duration(clock-r.DaysBefore*minutesPerDay) * time.Minute,
	}
}

func allDayReminderFromAlarm(alarm caldav.Alarm) allDayReminder {
	minutes := int(alarm.Offset / time.Minute)
	// Floor division: 6pm the day before is -360 minutes, i.e. day -1 at 18:00.
	day := minutes / minutesPerDay
	clock := minutes % minutesPerDay
	if clock < 0 {
		clock += minutesPerDay
		day--
	}
	return allDayReminder{Method: reminderMethod(alarm.Action), DaysBefore: -day, Time: formatClockTime(clock)}
}

func alarmAction(method string) string {
	if method == reminderMethodEmail {
		return caldav.ActionEmail
	}
	return caldav.ActionDisplay
}

func reminderMethod(action string) string {
	switch action {
	case caldav.ActionDisplay:
		return reminderMethodPopup
	case caldav.ActionEmail:
		return reminderMethodEmail
	default:
		return strings.ToLower(action)
	}
}

// buildReminderPlan extends buildReminders with time-of-day reminders for
// all-day events. Without one, the plan is exactly the REST payload.
func buildReminderPlan(reminders []string, noReminders bool) (reminderPlan, error) {
	entries := make([]string, 0, len(reminders))
	timeOfDay := false
	for _, r := range reminders {
		if r = strings.TrimSpace(r); r != "" {
			entries = append(entries, r)
			timeOfDay = timeOfDay || isTimeOfDayReminder(r)
		}
	}
	if !timeOfDay {
		event, err := buildReminders(reminders, noReminders)
		return reminderPlan{Event: event}, err
	}
	if noReminders {
		return reminderPlan{}, usage("cannot use both --reminder and --no-reminders")
	}
	if len(entries) > maxEventReminders {
		return reminderPlan{}, usagef("maximum %d reminders allowed (got %d)", maxEventReminders, len(entries))
	}

	plan := reminderPlan{
		// The REST payload carries the reminders it can express, so both APIs
		// agree once the CalDAV write lands.
		Event: &calendar.EventReminders{
			Overrides:       []*calendar.EventReminder{},
			ForceSendFields: []string{"UseDefault", "Overrides"},
		},
		AllDay: make([]caldav.Alarm, 0, len(entries)),
	}
	seen := map[caldav.Alarm]bool{}
	for _, entry := range entries {
		alarm, err := parseReminderAlarm(entry)
		if err != nil {
			return reminderPlan{}, usagef("%v", err)
		}
		if seen[alarm] {
			continue
		}
		seen[alarm] = true
		plan.AllDay = append(plan.AllDay, alarm)
		if alarm.Offset <= 0 {
			override := &calendar.EventReminder{
				Method:  reminderMethod(alarm.Action),
				Minutes: int64(-alarm.Offset / time.Minute),
			}
			if override.Minutes == 0 {
				override.ForceSendFields = []string{"Minutes"}
			}
			plan.Event.Overrides = append(plan.Event.Overrides, override)
		}
	}
	return plan, nil
}

func parseReminderAlarm(entry string) (caldav.Alarm, error) {
	if isTimeOfDayReminder(entry) {
		reminder, err := parseAllDayReminder(entry)
		if err != nil {
			return caldav.Alarm{}, err
		}
		return reminder.alarm(), nil
	}
	method, minutes, err := parseReminder(entry)
	if err != nil {
		return caldav.Alarm{}, err
	}
	return caldav.Alarm{Action: alarmAction(method), Offset: -time.Duration(minutes) * time.Minute}, nil
}

func formatAllDayReminders(reminders []allDayReminder) string {
	parts := make([]string, 0, len(reminders))
	for _, r := range reminders {
		parts = append(parts, fmt.Sprintf("%s:%dd@%s", r.Method, r.DaysBefore, r.Time))
	}
	return strings.Join(parts, ", ")
}
