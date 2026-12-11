# Calendar Reminders

`gog calendar create` and `gog calendar update` set event reminders with
`--reminder`. Timed events and all-day events use different forms.

## Timed events

Give each reminder as `method:duration`, counted back from the event start:

```sh
gog calendar update primary <eventId> --reminder popup:30m --reminder email:1d
```

- `method` is `popup` or `email`.
- `duration` is minutes, or a number with `m`, `h`, `d`, or `w`, up to 4 weeks.
- `--reminder ""` restores the calendar's defaults; `--no-reminders` removes all reminders.

## All-day events

Google Calendar shows an all-day event's reminders as a day and a time of day,
such as "On the same day at 9am". Give those as `method:days@time`:

```sh
# 9am and 6pm on the day
gog calendar create <calendarId> --summary "Birthday" \
  --from 2027-06-01 --to 2027-06-02 --all-day --rrule "RRULE:FREQ=YEARLY" \
  --reminder popup:0d@9am --reminder popup:0d@6pm

# The day before at 6pm, by email, and a week ahead at 9am
gog calendar update <calendarId> <eventId> \
  --reminder email:1d@18:00 --reminder popup:1w@9am
```

- `days` is `0d` for the day itself, or a number of days (`d`) or weeks (`w`) before, up to 4 weeks.
- `time` is `9am`, `6:30pm`, or 24-hour `18:00`.
- Up to 5 reminders per event. Plain `method:duration` entries may be mixed in.
- On a timed event, `method:days@time` is a usage error.

When any `method:days@time` reminder is given, the listed reminders replace all
of the event's existing reminders.

### Reading them back

For all-day events, `gog calendar event --json` and `gog calendar events --json`
add `reminders.allDay`:

```json
"reminders": {
  "useDefault": false,
  "allDay": [
    { "method": "popup", "daysBefore": 0, "time": "09:00" },
    { "method": "popup", "daysBefore": 0, "time": "18:00" }
  ]
}
```

- `allDay` with entries: the event's reminders.
- `allDay: []`: checked, and the event has none.
- No `allDay` field: not checked (see below). `reminders.overrides` is unchanged either way.

Find all-day events with no reminders:

```sh
gog calendar events <calendarId> --days 365 --json \
  | jq -r '.events[] | select(.reminders.allDay == []) | .summary'
```

### Requirement: the CalDAV API

The Calendar REST API counts reminders in minutes before the event start, so it
cannot store or return a reminder that fires after an all-day event's midnight
start. `gog` reads and writes these through Google's CalDAV endpoint, using the
Calendar access it already has. No new sign-in or scope is needed, but the
CalDAV API must be enabled once in the Google Cloud project that owns your
OAuth client:

<https://console.cloud.google.com/apis/library/caldav.googleapis.com>

Without it:

- Reads still succeed; output simply has no `reminders.allDay`. Run with
  `--verbose` to see why.
- Setting a `method:days@time` reminder fails before the event is changed, with
  a message pointing at the link above.
- `--no-reminders` still succeeds, but time-of-day reminders already on an
  all-day event stay (`--verbose` says so).

### Behavior notes

- `--no-reminders` on an all-day event also removes its time-of-day reminders
  when CalDAV is available.
- A `method:duration` reminder on an all-day event still counts back from
  midnight (`popup:30m` fires at 11:30pm the evening before) and leaves any
  time-of-day reminders in place.
- On a recurring series, reminders set with the default `--scope all` apply to
  the series; `--scope single` changes one occurrence. `--scope future` is not
  supported with `method:days@time`.
- Reminders belong to the signed-in account. Other people on a shared calendar
  keep their own.
- Calendar-level "All-day event notifications" defaults from the web UI are not
  exposed by either API and apply only to events created in Google Calendar
  itself; pass `--reminder` explicitly when creating events with `gog`.
