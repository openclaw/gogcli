# Date and Time Input Formats

Use one parsing contract across commands.

## Canonical choices

- Prefer `RFC3339` in automation: `2026-02-13T15:04:05Z`
- Use `YYYY-MM-DD` for date-only fields (birthdays, date-only due values)
- Keep timezone explicit when time matters

## Accepted input formats

- Date-only: `YYYY-MM-DD`
- Datetime: `RFC3339` / `RFC3339Nano`
- ISO offset without colon: `YYYY-MM-DDTHH:MM:SS-0800`
- Local datetime (no timezone):
  - `YYYY-MM-DDTHH:MM[:SS]`
  - `YYYY-MM-DD HH:MM[:SS]`

## Relative forms

Calendar range flags (`--from` / `--to`) also accept:

- `now`, `today`, `tomorrow`, `yesterday`
- Weekday names: `monday`, `next friday`

## Calendar windows

Calendar range commands reject equal or reversed bounds as usage errors before
requesting events. Bounds must span at least one second at the API's precision.
Date-only `--to` values include that whole day.

`calendar search` defaults to 30 days before now through 90 days after now. A
historical `--from` with no `--to` keeps the end at now + 90 days. If an explicit
start would meet or exceed that default end, the search instead ends 90 days
after the start. Pass both bounds for an exact window.

To turn a timed event into an all-day event, use `calendar update` with
`--all-day --from 2027-01-05 --to 2027-01-06`. The end date is exclusive.
To switch back, supply both timestamps with offsets and omit `--all-day`.

## Editing a recurring series

Use `calendar update` or `calendar delete` with `--scope future` and
`--original-start` to include that occurrence and everything after it.
For both `single` and `future`, timestamps in different UTC offsets match the same instant. For a moved occurrence use its original slot. Use a date for an all-day
series. At the first occurrence, update edits the whole series. Future delete refuses
to delete the master at that boundary because Google may also delete linked
series. Inspect them before explicitly using `--scope all`.

For a single RRULE, update creates a successor series before ending the
original. It keeps the original timezone and end condition, reduces COUNT by
the number of preceding slots (including cancelled ones), and copies later
overrides and cancellations. Existing exceptions keep their complete contents,
even where a field happened to match the original. The update applies to
regular slots. Cancelled instances retain the override details Calendar returns.
The result identifies the new series. Delete
shortens the original directly. Additional recurrence dates, exclusions,
changing the rule during a split, and rescheduling future exceptions are
rejected. To move the start time, keep the same local date and specify the
series timezone. This requires a daily or weekly rule without UNTIL or time
selectors. Split only from the original creator and organizer account.
Exceptions must have the same visibility as the successor. Split requests with guests, resource bookings, unspecified end times or existing conferences
stop before insertion to avoid losing responses, bookings or conference access.
Make Zoom changes separately. For the whole series, including its first slot,
use `--scope all` on the master so the Zoom rollback path is available.

Calendar returns at most 730 slots, even for rules without an end date. The
command checks all original slots, including cancellations, against the series
exceptions. At the provider limit the new series uses the remaining COUNT so
a split cannot start another 730 occurrences. Verify dates after a split.

This uses multiple Calendar requests. Avoid concurrent edits. If a step fails,
inspect the IDs in the error with `calendar get`. When the original still
contains the full series, remove the duplicate successor after checking its
contents. If the original ends just before the boundary, keep the successor
and verify its dates before making further changes. Notifications already sent
cannot be recalled.

## Duration forms

Tracking `--since` also accepts `time.ParseDuration` values such as:

- `24h`
- `15m`

## Agent guidance

- Generate RFC3339 for all datetime fields by default.
- Use date-only for fields explicitly documented as dates.
- For local scheduling, pass an explicit offset (or timezone-aware RFC3339) to avoid ambiguity.

## Repeating tasks

For monthly and yearly repeats, `tasks add` uses the original due day or the
last day of a shorter month. A monthly task starting on January 31, 2026 falls
on February 28, March 31 and April 30. A yearly task starting on February 29
uses February 28 in common years and returns to February 29 in leap years.
This applies to `--repeat`, `--recur` and the `--recur-rrule` cadence alias.
