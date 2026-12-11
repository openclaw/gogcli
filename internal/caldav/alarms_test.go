package caldav

import (
	"strings"
	"testing"
	"time"
)

const seriesICS = "BEGIN:VCALENDAR\r\n" +
	"PRODID:-//Google Inc//Google Calendar 70.9054//EN\r\n" +
	"VERSION:2.0\r\n" +
	"BEGIN:VEVENT\r\n" +
	"DTSTART;VALUE=DATE:20270701\r\n" +
	"DTEND;VALUE=DATE:20270702\r\n" +
	"RRULE:FREQ=DAILY;COUNT=5\r\n" +
	"UID:series-1@google.com\r\n" +
	"DESCRIPTION:a long description that Google folds onto a second line so tha\r\n" +
	" t the continuation starts with a space\r\n" +
	"SUMMARY:Series\r\n" +
	"BEGIN:VALARM\r\n" +
	"ACTION:DISPLAY\r\n" +
	"DESCRIPTION:This is an event reminder\r\n" +
	"TRIGGER:P0DT9H0M0S\r\n" +
	"END:VALARM\r\n" +
	"BEGIN:VALARM\r\n" +
	"ACTION:EMAIL\r\n" +
	"DESCRIPTION:This is an event reminder\r\n" +
	"SUMMARY:Alarm notification\r\n" +
	"ATTENDEE:mailto:me@example.com\r\n" +
	"TRIGGER:-P0DT6H0M0S\r\n" +
	"END:VALARM\r\n" +
	"END:VEVENT\r\n" +
	"BEGIN:VEVENT\r\n" +
	"DTSTART;VALUE=DATE:20270703\r\n" +
	"DTEND;VALUE=DATE:20270704\r\n" +
	"UID:series-1@google.com\r\n" +
	"RECURRENCE-ID;VALUE=DATE:20270703\r\n" +
	"SUMMARY:Series edited\r\n" +
	"BEGIN:VALARM\r\n" +
	"ACTION:DISPLAY\r\n" +
	"DESCRIPTION:This is an event reminder\r\n" +
	"TRIGGER:-P1D\r\n" +
	"END:VALARM\r\n" +
	"END:VEVENT\r\n" +
	"END:VCALENDAR\r\n"

func TestParseDuration(t *testing.T) {
	cases := map[string]time.Duration{
		"P0DT9H0M0S":    9 * time.Hour,
		"PT9H":          9 * time.Hour,
		"-P0DT6H0M0S":   -6 * time.Hour,
		"-P1D":          -24 * time.Hour,
		"P0D":           0,
		"-P6DT15H0M0S":  -(6*24 + 15) * time.Hour,
		"-P4W":          -28 * 24 * time.Hour,
		"PT9H17M":       9*time.Hour + 17*time.Minute,
		"+PT30M":        30 * time.Minute,
		"-P0DT0H30M0S":  -30 * time.Minute,
		"P1DT9H":        33 * time.Hour,
		"P0DT23H59M0S":  23*time.Hour + 59*time.Minute,
		"-P27DT15H0M0S": -(27*24 + 15) * time.Hour,
	}
	for in, want := range cases {
		got, err := parseDuration(in)
		if err != nil || got != want {
			t.Errorf("parseDuration(%q) = %v, %v; want %v", in, got, err, want)
		}
	}

	for _, in := range []string{"", "P", "PT", "9H", "20270101T090000Z", "P1X"} {
		if _, err := parseDuration(in); err == nil {
			t.Errorf("parseDuration(%q) succeeded, want error", in)
		}
	}
}

func TestFormatDurationRoundTrips(t *testing.T) {
	cases := map[time.Duration]string{
		9 * time.Hour:                 "PT9H",
		-6 * time.Hour:                "-PT6H",
		0:                             "PT0M",
		9*time.Hour + 17*time.Minute:  "PT9H17M",
		-24 * time.Hour:               "-P1D",
		-(6*24 + 15) * time.Hour:      "-P6DT15H",
		30 * time.Minute:              "PT30M",
		-(28 * 24 * time.Hour):        "-P28D",
		-(24*time.Hour + time.Minute): "-P1DT1M",
	}
	for in, want := range cases {
		got := formatDuration(in)
		if got != want {
			t.Errorf("formatDuration(%v) = %q; want %q", in, got, want)
		}

		back, err := parseDuration(got)
		if err != nil || back != in {
			t.Errorf("parseDuration(%q) = %v, %v; want %v", got, back, err, in)
		}
	}
}

func TestAlarms(t *testing.T) {
	master := Alarms(seriesICS, "")
	if len(master) != 2 ||
		master[0] != (Alarm{Action: ActionDisplay, Offset: 9 * time.Hour}) ||
		master[1] != (Alarm{Action: ActionEmail, Offset: -6 * time.Hour}) {
		t.Fatalf("master alarms = %+v", master)
	}

	instance := Alarms(seriesICS, "20270703")
	if len(instance) != 1 || instance[0] != (Alarm{Action: ActionDisplay, Offset: -24 * time.Hour}) {
		t.Fatalf("instance alarms = %+v", instance)
	}

	if got := Alarms(seriesICS, "20270704"); got != nil {
		t.Fatalf("missing instance alarms = %+v, want nil", got)
	}

	if !HasEvent(seriesICS, "") || !HasEvent(seriesICS, "20270703") || HasEvent(seriesICS, "20270704") {
		t.Fatal("HasEvent mismatch")
	}
}

func TestAlarmsNoneIsEmptyNotNil(t *testing.T) {
	ics := "BEGIN:VCALENDAR\r\nBEGIN:VEVENT\r\nUID:x\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"

	got := Alarms(ics, "")
	if got == nil || len(got) != 0 {
		t.Fatalf("Alarms = %#v, want empty non-nil slice", got)
	}
}

func TestAlarmsSkipsAbsoluteAndEndRelativeTriggers(t *testing.T) {
	ics := "BEGIN:VEVENT\r\nUID:x\r\n" +
		"BEGIN:VALARM\r\nACTION:DISPLAY\r\nTRIGGER;VALUE=DATE-TIME:20270101T090000Z\r\nEND:VALARM\r\n" +
		"BEGIN:VALARM\r\nACTION:DISPLAY\r\nTRIGGER;RELATED=END:-PT5M\r\nEND:VALARM\r\n" +
		"BEGIN:VALARM\r\nACTION:DISPLAY\r\nTRIGGER;RELATED=START:PT9H\r\nEND:VALARM\r\n" +
		"END:VEVENT\r\n"

	got := Alarms(ics, "")
	if len(got) != 1 || got[0].Offset != 9*time.Hour {
		t.Fatalf("Alarms = %+v", got)
	}
}

func TestReplaceAlarmsTouchesOnlyTheTargetAlarms(t *testing.T) {
	want := []Alarm{{Action: ActionDisplay, Offset: 18 * time.Hour}, {Action: ActionEmail, Offset: 9 * time.Hour}}

	out, err := ReplaceAlarms(seriesICS, "", want, "me@example.com")
	if err != nil {
		t.Fatal(err)
	}

	got := Alarms(out, "")
	if len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("master alarms after replace = %+v", got)
	}

	if inst := Alarms(out, "20270703"); len(inst) != 1 || inst[0].Offset != -24*time.Hour {
		t.Fatalf("instance alarms changed: %+v", inst)
	}

	if !strings.Contains(out, "ATTENDEE:mailto:me@example.com\r\nTRIGGER:PT9H\r\n") {
		t.Fatalf("email alarm missing attendee:\n%s", out)
	}

	strip := func(s string) string {
		cleared, clearErr := ReplaceAlarms(s, "", nil, "")
		if clearErr != nil {
			t.Fatal(clearErr)
		}

		return cleared
	}
	if strip(out) != strip(seriesICS) {
		t.Fatal("content outside the master's VALARM blocks changed")
	}

	if !strings.Contains(strip(out), " t the continuation starts with a space\r\n") {
		t.Fatal("folded line was not preserved")
	}
}

func TestReplaceAlarmsOnInstance(t *testing.T) {
	out, err := ReplaceAlarms(seriesICS, "20270703", []Alarm{{Action: ActionDisplay, Offset: 9 * time.Hour}}, "")
	if err != nil {
		t.Fatal(err)
	}

	if inst := Alarms(out, "20270703"); len(inst) != 1 || inst[0].Offset != 9*time.Hour {
		t.Fatalf("instance alarms = %+v", inst)
	}

	if master := Alarms(out, ""); len(master) != 2 {
		t.Fatalf("master alarms changed: %+v", master)
	}

	if _, err := ReplaceAlarms(seriesICS, "20270709", nil, ""); err == nil {
		t.Fatal("expected error for a missing instance")
	}
}

func TestReplaceAlarmsClearAndBareNewlines(t *testing.T) {
	ics := strings.ReplaceAll(seriesICS, "\r\n", "\n")

	out, err := ReplaceAlarms(ics, "", []Alarm{{Action: ActionDisplay, Offset: 0}}, "")
	if err != nil {
		t.Fatal(err)
	}

	if strings.Contains(out, "\r") {
		t.Fatal("introduced CRLF into an LF document")
	}

	if got := Alarms(out, ""); len(got) != 1 || got[0].Offset != 0 {
		t.Fatalf("alarms = %+v", got)
	}

	cleared, err := ReplaceAlarms(out, "", nil, "")
	if err != nil {
		t.Fatal(err)
	}

	if got := Alarms(cleared, ""); len(got) != 0 {
		t.Fatalf("alarms after clear = %+v", got)
	}
}

func TestUID(t *testing.T) {
	if got := UID(seriesICS); got != "series-1@google.com" {
		t.Fatalf("UID = %q", got)
	}
}
