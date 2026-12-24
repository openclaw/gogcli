# `gog calendar`

> Generated from `gog schema --json`. Do not edit this page by hand; run `make docs-commands`.

Google Calendar

## Usage

```bash
gog calendar (cal) <command> [flags]
```

## Parent

- [gog](gog.md)

## Subcommands

- [gog calendar acl](gog-calendar-acl.md) - List calendar ACL
- [gog calendar alias](gog-calendar-alias.md) - Manage calendar aliases
- [gog calendar calendars](gog-calendar-calendars.md) - List calendars
- [gog calendar changed](gog-calendar-changed.md) - List most recently changed events (including deletions)
- [gog calendar colors](gog-calendar-colors.md) - Show calendar colors
- [gog calendar conflicts](gog-calendar-conflicts.md) - Find busy-time overlaps across calendars. A nonzero exit still prints overlaps that were read.
- [gog calendar create](gog-calendar-create.md) - Create an event
- [gog calendar create-calendar](gog-calendar-create-calendar.md) - Create a new secondary calendar
- [gog calendar delete](gog-calendar-delete.md) - Delete an event
- [gog calendar delete-calendar](gog-calendar-delete-calendar.md) - Delete an owned secondary calendar
- [gog calendar event](gog-calendar-event.md) - Get event
- [gog calendar events](gog-calendar-events.md) - List events from a calendar or all calendars
- [gog calendar focus-time](gog-calendar-focus-time.md) - Create a Focus Time block
- [gog calendar freebusy](gog-calendar-freebusy.md) - Get free/busy
- [gog calendar labels](gog-calendar-labels.md) - List a calendar's event labels
- [gog calendar move](gog-calendar-move.md) - Move an event to another calendar
- [gog calendar out-of-office](gog-calendar-out-of-office.md) - Create an Out of Office event
- [gog calendar propose-time](gog-calendar-propose-time.md) - Generate URL to propose a new meeting time (browser-only feature)
- [gog calendar raw](gog-calendar-raw.md) - Dump raw Google Calendar API response as JSON (Events.Get; lossless; for scripting and LLM consumption)
- [gog calendar respond](gog-calendar-respond.md) - Respond to an event invitation
- [gog calendar search](gog-calendar-search.md) - Search events
- [gog calendar subscribe](gog-calendar-subscribe.md) - Add a calendar to your calendar list
- [gog calendar team](gog-calendar-team.md) - Show events for Workspace group members (service account, direct token, or ADC)
- [gog calendar time](gog-calendar-time.md) - Show server time
- [gog calendar unsubscribe](gog-calendar-unsubscribe.md) - Remove a calendar from your calendar list
- [gog calendar update](gog-calendar-update.md) - Update an event
- [gog calendar update-calendar](gog-calendar-update-calendar.md) - Update calendar-level settings (summary, description, location, timezone)
- [gog calendar users](gog-calendar-users.md) - List workspace users (use their email as calendar ID)
- [gog calendar working-location](gog-calendar-working-location.md) - Set working location (home/office/custom)

## Flags

| Flag | Type | Default | Help |
| --- | --- | --- | --- |
| `--access-token` | `string` |  | Use provided access token directly (bypasses stored refresh tokens; token expires in ~1h) |
| `-a`<br>`--account`<br>`--acct` | `string` |  | Account email, alias, or auto for authenticated Google API commands |
| `--client` | `string` |  | OAuth client name (selects stored credentials + token bucket) |
| `--color` | `string` | auto | Color output: auto\|always\|never |
| `--disable-commands` | `string` |  | Comma-separated list of disabled commands; dot paths allowed |
| `-n`<br>`--dry-run`<br>`--dryrun`<br>`--noop`<br>`--preview` | `bool` |  | Do not make changes; print intended actions and exit successfully |
| `--enable-commands` | `string` |  | Comma-separated list of enabled command prefixes; dot paths allowed (restricts CLI) |
| `--enable-commands-exact` | `string` |  | Comma-separated list of exact enabled commands; dot paths allowed and parent commands do not enable children |
| `-y`<br>`--force`<br>`--assume-yes`<br>`--yes` | `bool` |  | Skip confirmations for destructive commands |
| `--gmail-no-send` | `bool` | false | Block Gmail send operations (agent safety) |
| `-h`<br>`--help` | `kong.helpFlag` |  | Show context-sensitive help. |
| `--home` | `string` |  | Override gogcli config/data/state/cache root (equivalent to GOG_HOME) |
| `-j`<br>`--json`<br>`--machine` | `bool` | false | Output JSON to stdout (best for scripting) |
| `--no-input`<br>`--non-interactive`<br>`--noninteractive` | `bool` |  | Never prompt; fail instead (useful for CI) |
| `-p`<br>`--plain`<br>`--tsv` | `bool` | false | Output stable, parseable text to stdout (TSV; no colors) |
| `--quota-project` | `string` |  | Google Cloud project to bill for API usage (sent as X-Goog-User-Project; some APIs require it with --access-token or ADC) |
| `--readonly` | `bool` | false | Block mutating API requests at runtime; auth add also requests read-only OAuth scopes |
| `--results-only` | `bool` |  | In JSON mode, emit only the primary result (drops envelope fields like nextPageToken) |
| `--select`<br>`--pick`<br>`--project` | `string` |  | In JSON mode, select comma-separated fields (best-effort; supports dot paths). Desire path: use --fields for most commands. |
| `-v`<br>`--verbose` | `bool` |  | Enable verbose logging |
| `--version` | `kong.VersionFlag` |  | Print version and exit |
| `--wrap-untrusted` | `bool` | false | In JSON/raw output, wrap fetched text fields in external untrusted-content markers |

## See Also

- [gog](gog.md)
- [Command index](README.md)
