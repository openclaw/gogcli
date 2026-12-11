// Package caldav reads and replaces event alarms through Google Calendar's
// CalDAV endpoint. The Calendar REST API cannot represent a reminder that
// fires after an all-day event's midnight start ("on the day at 9am");
// CalDAV can. Everything except VALARM blocks is passed through untouched.
package caldav

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	ActionDisplay = "DISPLAY"
	ActionEmail   = "EMAIL"
)

// Alarm is one VALARM, expressed as an offset from the event start.
// A positive offset fires after the start.
type Alarm struct {
	Action string
	Offset time.Duration
}

var errUnsupportedTrigger = errors.New("unsupported trigger")

// ErrNoEvent is returned when a calendar object lacks the requested VEVENT.
var ErrNoEvent = errors.New("caldav: calendar object has no matching event")

var durationPattern = regexp.MustCompile(`^([+-])?P(?:(\d+)W)?(?:(\d+)D)?(?:T(?:(\d+)H)?(?:(\d+)M)?(?:(\d+)S)?)?$`)

func parseDuration(value string) (time.Duration, error) {
	match := durationPattern.FindStringSubmatch(strings.ToUpper(strings.TrimSpace(value)))
	if match == nil {
		return 0, fmt.Errorf("%w: %q", errUnsupportedTrigger, value)
	}
	units := []time.Duration{7 * 24 * time.Hour, 24 * time.Hour, time.Hour, time.Minute, time.Second}
	var total time.Duration
	seen := false

	for i, unit := range units {
		if match[i+2] == "" {
			continue
		}
		seen = true

		n, err := strconv.ParseInt(match[i+2], 10, 64)
		if err != nil {
			return 0, fmt.Errorf("%w: %q", errUnsupportedTrigger, value)
		}
		total += time.Duration(n) * unit
	}

	if !seen {
		return 0, fmt.Errorf("%w: %q", errUnsupportedTrigger, value)
	}

	if match[1] == "-" {
		total = -total
	}

	return total, nil
}

func formatDuration(offset time.Duration) string {
	sign := ""
	if offset < 0 {
		sign = "-"
		offset = -offset
	}
	minutes := int64(offset / time.Minute)
	days, hours, mins := minutes/1440, (minutes%1440)/60, minutes%60
	var b strings.Builder
	b.WriteString(sign + "P")

	if days > 0 {
		fmt.Fprintf(&b, "%dD", days)
	}

	if hours > 0 || mins > 0 || days == 0 {
		b.WriteString("T")

		if hours > 0 {
			fmt.Fprintf(&b, "%dH", hours)
		}

		if mins > 0 || hours == 0 {
			fmt.Fprintf(&b, "%dM", mins)
		}
	}

	return b.String()
}

type block struct {
	start, end int // line indexes of BEGIN:VEVENT and END:VEVENT
	recurrence string
}

func splitLines(ics string) []string {
	return strings.SplitAfter(ics, "\n")
}

func lineName(line string) (name, params, value string) {
	line = strings.TrimRight(line, "\r\n")

	head, value, ok := strings.Cut(line, ":")
	if !ok {
		return "", "", ""
	}
	name, params, _ = strings.Cut(head, ";")

	return strings.ToUpper(name), strings.ToUpper(params), value
}

func isLine(line, want string) bool {
	return strings.EqualFold(strings.TrimRight(line, "\r\n"), want)
}

func eventBlocks(lines []string) []block {
	var blocks []block
	current := -1

	for i, line := range lines {
		switch {
		case isLine(line, "BEGIN:VEVENT"):
			current = i
			blocks = append(blocks, block{start: i, end: -1})
		case isLine(line, "END:VEVENT") && current >= 0:
			blocks[len(blocks)-1].end = i
			current = -1
		case current >= 0:
			if name, _, value := lineName(line); name == "RECURRENCE-ID" {
				blocks[len(blocks)-1].recurrence = strings.TrimSpace(value)
			}
		}
	}

	complete := blocks[:0]
	for _, b := range blocks {
		if b.end > b.start {
			complete = append(complete, b)
		}
	}

	return complete
}

func findBlock(lines []string, recurrenceID string) (block, bool) {
	for _, b := range eventBlocks(lines) {
		if b.recurrence == recurrenceID {
			return b, true
		}
	}

	return block{}, false
}

// HasEvent reports whether the calendar object holds the series master
// (recurrenceID "") or the edited instance with that RECURRENCE-ID value.
func HasEvent(ics, recurrenceID string) bool {
	_, ok := findBlock(splitLines(ics), recurrenceID)
	return ok
}

// Alarms returns the alarms of the series master (recurrenceID "") or of the
// edited instance with that RECURRENCE-ID value. Alarms whose trigger is not
// a start-relative duration are skipped.
func Alarms(ics, recurrenceID string) []Alarm {
	lines := splitLines(ics)

	b, ok := findBlock(lines, recurrenceID)
	if !ok {
		return nil
	}
	alarms := []Alarm{}
	inAlarm := false
	var action string
	var offset time.Duration
	var valid bool

	for _, line := range lines[b.start:b.end] {
		switch {
		case isLine(line, "BEGIN:VALARM"):
			inAlarm, action, valid = true, "", false
		case isLine(line, "END:VALARM"):
			if inAlarm && valid {
				alarms = append(alarms, Alarm{Action: action, Offset: offset})
			}
			inAlarm = false
		case inAlarm:
			name, params, value := lineName(line)
			switch name {
			case "ACTION":
				action = strings.ToUpper(strings.TrimSpace(value))
			case "TRIGGER":
				if strings.Contains(params, "DATE-TIME") || strings.Contains(params, "RELATED=END") {
					continue
				}

				parsed, err := parseDuration(value)
				if err == nil {
					offset, valid = parsed, true
				}
			}
		}
	}

	return alarms
}

// ReplaceAlarms returns ics with every VALARM of the selected VEVENT replaced
// by alarms. emailAttendee is the address EMAIL alarms are sent to.
func ReplaceAlarms(ics, recurrenceID string, alarms []Alarm, emailAttendee string) (string, error) {
	lines := splitLines(ics)

	b, ok := findBlock(lines, recurrenceID)
	if !ok {
		return "", fmt.Errorf("%w (recurrence-id %q)", ErrNoEvent, recurrenceID)
	}

	eol := "\r\n"
	if !strings.Contains(ics, "\r\n") {
		eol = "\n"
	}

	out := make([]string, 0, len(lines)+len(alarms)*6)
	out = append(out, lines[:b.start]...)
	inAlarm := false

	for _, line := range lines[b.start:b.end] {
		switch {
		case isLine(line, "BEGIN:VALARM"):
			inAlarm = true
		case isLine(line, "END:VALARM"):
			inAlarm = false
		case !inAlarm:
			out = append(out, line)
		}
	}

	for _, alarm := range alarms {
		out = append(out, alarmLines(alarm, emailAttendee, eol)...)
	}

	out = append(out, lines[b.end:]...)

	return strings.Join(out, ""), nil
}

func alarmLines(alarm Alarm, emailAttendee, eol string) []string {
	lines := []string{"BEGIN:VALARM", "ACTION:" + alarm.Action, "DESCRIPTION:This is an event reminder"}
	if alarm.Action == ActionEmail {
		lines = append(lines, "SUMMARY:Alarm notification")
		if emailAttendee != "" {
			lines = append(lines, "ATTENDEE:mailto:"+emailAttendee)
		}
	}

	lines = append(lines, "TRIGGER:"+formatDuration(alarm.Offset), "END:VALARM")
	for i := range lines {
		lines[i] += eol
	}

	return lines
}
