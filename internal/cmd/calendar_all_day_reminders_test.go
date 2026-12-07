package cmd

import (
	"strings"
	"testing"
	"time"

	"github.com/openclaw/gogcli/internal/caldav"
)

func TestParseAllDayReminder(t *testing.T) {
	cases := []struct {
		in   string
		want allDayReminder
	}{
		{"popup:0d@9am", allDayReminder{"popup", 0, "09:00"}},
		{"popup:0d@6pm", allDayReminder{"popup", 0, "18:00"}},
		{"email:1d@18:00", allDayReminder{"email", 1, "18:00"}},
		{"POPUP:2W@9:30AM", allDayReminder{"popup", 14, "09:30"}},
		{"popup:4w@00:00", allDayReminder{"popup", 28, "00:00"}},
		{"popup:28d@12am", allDayReminder{"popup", 28, "00:00"}},
		{"popup:0d@12pm", allDayReminder{"popup", 0, "12:00"}},
		{"popup:0d@23:59", allDayReminder{"popup", 0, "23:59"}},
		{" popup:3d@ 7 pm ", allDayReminder{"popup", 3, "19:00"}},
	}
	for _, tc := range cases {
		got, err := parseAllDayReminder(tc.in)
		if err != nil || got != tc.want {
			t.Errorf("parseAllDayReminder(%q) = %+v, %v; want %+v", tc.in, got, err, tc.want)
		}
	}

	invalid := []string{
		"popup",
		"sms:0d@9am",
		"popup:@9am",
		"popup:0@9am",
		"popup:1h@9am",
		"popup:0d@",
		"popup:0d@9",
		"popup:0d@25:00",
		"popup:0d@9:60",
		"popup:0d@13pm",
		"popup:0d@0am",
		"popup:29d@9am",
		"popup:5w@9am",
		"popup:-1d@9am",
	}
	for _, in := range invalid {
		if got, err := parseAllDayReminder(in); err == nil {
			t.Errorf("parseAllDayReminder(%q) = %+v, want error", in, got)
		}
	}
}

func TestAllDayReminderAlarmRoundTrip(t *testing.T) {
	cases := []struct {
		reminder allDayReminder
		offset   time.Duration
	}{
		{allDayReminder{"popup", 0, "09:00"}, 9 * time.Hour},
		{allDayReminder{"popup", 0, "00:00"}, 0},
		{allDayReminder{"email", 1, "18:00"}, -6 * time.Hour},
		{allDayReminder{"popup", 1, "00:00"}, -24 * time.Hour},
		{allDayReminder{"popup", 7, "09:00"}, -(6*24 + 15) * time.Hour},
		{allDayReminder{"popup", 28, "00:00"}, -28 * 24 * time.Hour},
		{allDayReminder{"popup", 0, "23:59"}, 23*time.Hour + 59*time.Minute},
	}
	for _, tc := range cases {
		alarm := tc.reminder.alarm()
		if alarm.Offset != tc.offset || alarm.Action != alarmAction(tc.reminder.Method) {
			t.Errorf("%+v.alarm() = %+v, want offset %v", tc.reminder, alarm, tc.offset)
		}
		if back := allDayReminderFromAlarm(alarm); back != tc.reminder {
			t.Errorf("allDayReminderFromAlarm(%+v) = %+v, want %+v", alarm, back, tc.reminder)
		}
	}

	// Alarms Google stores but its UI cannot show still read back faithfully.
	nextDay := allDayReminderFromAlarm(caldav.Alarm{Action: "AUDIO", Offset: 33 * time.Hour})
	if nextDay != (allDayReminder{"audio", -1, "09:00"}) {
		t.Errorf("next-day audio alarm = %+v", nextDay)
	}
}

func TestBuildReminderPlanWithoutTimeOfDayMatchesBuildReminders(t *testing.T) {
	for _, input := range [][]string{nil, {""}, {"popup:30m", "email:1d"}, {"popup:0m"}} {
		plan, err := buildReminderPlan(input, false)
		if err != nil {
			t.Fatalf("buildReminderPlan(%v): %v", input, err)
		}
		want, _ := buildReminders(input, false)
		if plan.AllDay != nil {
			t.Errorf("buildReminderPlan(%v).AllDay = %+v, want nil", input, plan.AllDay)
		}
		if (plan.Event == nil) != (want == nil) || (want != nil && len(plan.Event.Overrides) != len(want.Overrides)) {
			t.Errorf("buildReminderPlan(%v).Event = %+v, want %+v", input, plan.Event, want)
		}
	}
	plan, err := buildReminderPlan(nil, true)
	if err != nil || plan.AllDay != nil || plan.Event == nil || len(plan.Event.Overrides) != 0 {
		t.Fatalf("no-reminders plan = %+v, %v", plan, err)
	}
}

func TestBuildReminderPlanTimeOfDay(t *testing.T) {
	plan, err := buildReminderPlan([]string{"popup:0d@9am", "popup:0d@6pm", "email:1d@18:00", "popup:1d", "popup:0d@9am"}, false)
	if err != nil {
		t.Fatal(err)
	}
	wantAlarms := []caldav.Alarm{
		{Action: caldav.ActionDisplay, Offset: 9 * time.Hour},
		{Action: caldav.ActionDisplay, Offset: 18 * time.Hour},
		{Action: caldav.ActionEmail, Offset: -6 * time.Hour},
		{Action: caldav.ActionDisplay, Offset: -24 * time.Hour},
	}
	if len(plan.AllDay) != len(wantAlarms) {
		t.Fatalf("alarms = %+v", plan.AllDay)
	}
	for i, want := range wantAlarms {
		if plan.AllDay[i] != want {
			t.Errorf("alarm %d = %+v, want %+v", i, plan.AllDay[i], want)
		}
	}

	// REST gets only what it can express: reminders at or before midnight.
	if plan.Event == nil || plan.Event.UseDefault || len(plan.Event.Overrides) != 2 {
		t.Fatalf("REST reminders = %+v", plan.Event)
	}
	if o := plan.Event.Overrides[0]; o.Method != "email" || o.Minutes != 360 {
		t.Errorf("override 0 = %+v", o)
	}
	if o := plan.Event.Overrides[1]; o.Method != "popup" || o.Minutes != 1440 {
		t.Errorf("override 1 = %+v", o)
	}

	if got := formatAllDayReminders(plan.allDayReminders()); got != "popup:1d@00:00, email:1d@18:00, popup:0d@09:00, popup:0d@18:00" {
		t.Errorf("formatted = %q", got)
	}
}

func TestBuildReminderPlanSameDayOnlySendsExplicitEmptyOverrides(t *testing.T) {
	plan, err := buildReminderPlan([]string{"popup:0d@9am"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Event == nil || plan.Event.Overrides == nil || len(plan.Event.Overrides) != 0 {
		t.Fatalf("REST reminders = %+v", plan.Event)
	}
	if strings.Join(plan.Event.ForceSendFields, ",") != "UseDefault,Overrides" {
		t.Fatalf("ForceSendFields = %v", plan.Event.ForceSendFields)
	}
}

func TestBuildReminderPlanMidnightForcesZeroMinutes(t *testing.T) {
	plan, err := buildReminderPlan([]string{"popup:0d@00:00"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Event.Overrides) != 1 || plan.Event.Overrides[0].Minutes != 0 || len(plan.Event.Overrides[0].ForceSendFields) != 1 {
		t.Fatalf("override = %+v", plan.Event.Overrides)
	}
}

func TestBuildReminderPlanErrors(t *testing.T) {
	cases := map[string][]string{
		"maximum 5":         {"popup:0d@1am", "popup:0d@2am", "popup:0d@3am", "popup:0d@4am", "popup:0d@5am", "popup:0d@6am"},
		"invalid time":      {"popup:0d@noon"},
		"more than 4 weeks": {"popup:6w@9am"},
		"invalid reminder":  {"popup:0d@9am", "bogus"},
	}
	for want, input := range cases {
		if _, err := buildReminderPlan(input, false); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("buildReminderPlan(%v) error = %v, want %q", input, err, want)
		}
	}
	if _, err := buildReminderPlan([]string{"popup:0d@9am"}, true); err == nil {
		t.Error("expected error combining a reminder with --no-reminders")
	}
}
