---
title: Automation
description: "Use gog safely from scripts, CI, and agents with stable output, exit codes, and runtime policy discovery."
---

# Automation

`gog` has one command surface for humans and automation. There is no separate
agent mode or agent command namespace.

Root help summarizes the human-facing contract:

```bash
gog --help
gog help drive ls
```

Before `--`, a standalone `--help` or `-h` anywhere prints help for the most
specific command and exits successfully. This works even after an incomplete
option, as in `gog drive ls --parent --help`. You can also use `gog help drive ls`.
For the configured keyring backend, run `gog auth keyring`.

Omit an optional flag to use its default. A missing, empty, or whitespace-only
value or positional target exits with usage code 2 before the command runs.
For example, `--account "$account"` fails if the variable is empty, so the
command cannot silently run under another account. Explicit clears still work
where documented, such as `gog tasks update LIST TASK --notes ''`.

Floating-point flags require finite numbers. This includes Classroom
`submissions grade --draft` and `--assigned`, coursework `--max-points`, and
Docs and Slides measurements. Values such as `NaN`, `Inf` and `-Infinity`
exit with usage code 2 even with `--dry-run`. With `--json`, stdout contains
the usage error instead of an empty preview.

Option values can start with a dash. Negative numbers and text such as
`--content "- first item"` work with a space. A registered flag or alias,
or a token shaped like a long flag such as `--jsn`, signals a missing value.
Use the equals form to pass such a value literally, as in `--content=--help`.
Use `--` before positional values that look like flags. A lone `-` still
works for standard input on commands that support it.

The machine-readable contract is:

```bash
gog schema --json
```

The schema contains the complete command tree, arguments, flags, stable exit
codes, output formats, and effective safety state for that invocation.

## Machine output

Use `--json` for structured output or `--plain` for stable TSV. Primary data is
written to stdout; prompts, progress, warnings, and diagnostics are written to
stderr.

```bash
gog --json gmail search 'newer_than:7d'
gog --plain calendar events --today
```

`calendar conflicts`, `calendar freebusy` and `calendar team` exit nonzero if
a calendar cannot be read. Known results stay on stdout. Full JSON includes
`incomplete: true` and `calendarErrors`. Always check the exit status, especially
with `--results-only`, which drops this metadata.

```bash
if gog --json calendar conflicts --today > conflicts.json; then
  jq '.conflicts' conflicts.json
else
  # Inspect partial results without treating an empty list as availability.
  jq 'select(.incomplete) | {calendarErrors, conflicts}' conflicts.json >&2
  exit 1
fi
```

`--results-only` and `--select` transform JSON and therefore require
`--json`. Contradictory output flags fail with usage exit code 2 instead of
being silently ignored. Explicit output flags override `GOG_JSON` and
`GOG_PLAIN` environment defaults. `gog schema` always emits JSON and rejects
`--plain`.

`--fields` is accepted as an alias for `--select` output projection on commands
that do not define their own API field-mask `--fields`; commands with a local
field-mask flag keep that command-specific meaning.

`--results-only` unwraps the primary result before `--select` projects it. For
lists, select item-relative fields: `--results-only --select id`. Dot paths
traverse object keys or numeric array indexes; they do not broadcast through
nested arrays (`--select items.id` selects nothing). Unmatched object fields
are omitted. If a selected path matches no objects in a nonempty result, gog
warns once on stderr while preserving JSON output and the exit status. A field
present as `null` counts as a match; empty results do not produce this warning.

Use `--no-input` in CI and unattended processes. Use `--wrap-untrusted` when
Google-hosted free text will be consumed by an LLM or another instruction-aware
system. Chat message and thread listings also wrap flattened sender display
names. Raw Chat JSON responses, including those from `gog api call`, wrap
`formattedText` too. Without the flag, ordinary JSON strings remain unchanged.

Use `--readonly` (or `GOG_READONLY=1`) as a runtime backstop. It permits GET,
HEAD, OPTIONS, and the small allowlist of Google APIs whose query operations use
POST, while rejecting mutating API requests before network dispatch. This guard
is independent of OAuth scopes and command names, propagates into MCP child
processes, and also blocks Zoom meeting mutations. `gog auth add --readonly`
continues to request read-only OAuth scopes where Google provides them.

```bash
gog --readonly --account you@example.com gmail search 'newer_than:7d'
gog --readonly --account you@example.com calendar freebusy you@example.com
```

Interactive browser commands fail fast under `--no-input`. Preview
`gog auth manage` with `--dry-run`; use `gog auth import` for unattended token
installation.

## Schema automation metadata

Runtime command lists (`--enable-commands`, `--enable-commands-exact`, and
`--disable-commands`, including their environment defaults) reject nonblank
values containing only commas and whitespace with usage exit code `2`. Empty
values still clear that runtime list; omit a list or pass an empty value to leave
it unset. Extra commas around actual command names are accepted.

Runtime command lists treat Gmail settings shortcuts and their full paths
as the same command. For example, `gmail.settings` covers `gmail watch`,
and `gmail.watch.serve` also matches `gmail settings watch serve`. Exact
lists still require the complete command path in either spelling.

The top-level `automation` object has three parts:

| Field | Meaning |
| --- | --- |
| `output_formats` | Stable machine-output modes supported by the CLI. |
| `exit_codes` | Named process exit statuses for branching without parsing stderr. |
| `safety` | Effective runtime flags, command guards, and baked safety profile. |

Example:

```bash
gog \
  --enable-commands-exact schema,gmail.search \
  --gmail-no-send \
  --readonly \
  --no-input \
  --wrap-untrusted \
  schema --json |
  jq '.automation'
```

The safety snapshot describes the current invocation. Apply the same global
flags to the operation:

```bash
common_flags=(
  --account you@example.com
  --enable-commands-exact schema,gmail.search
  --gmail-no-send
  --readonly
  --no-input
  --wrap-untrusted
)

gog "${common_flags[@]}" schema --json |
  jq -e '
    .schema_version == 1 and
    .automation.safety.no_input and
    .automation.safety.wrap_untrusted and
    .automation.safety.gmail_no_send and
    .automation.safety.readonly and
    (.automation.safety.command_rules.enabled_exact | index("gmail.search"))
  '

gog "${common_flags[@]}" gmail search 'newer_than:7d' --json
```

Schema output does not validate credentials, refresh OAuth tokens, test Google
API access, or attest to a later process. Use:

```bash
gog auth list --check --json --no-input
gog auth doctor --check --json --no-input
```

These commands treat failed checks as diagnostic results. If they emit the
report successfully, they can exit `0` even when authentication is unhealthy.
For an OAuth-token preflight, require `auth doctor` top-level `status` to be
`ok` before continuing:

```bash
doctor_json="$(gog --no-input --json auth doctor --check)" &&
  printf '%s\n' "$doctor_json" | jq -se 'length == 1 and .[0].status == "ok"' >/dev/null &&
  run_next_command
```

The assignment stops the chain if `gog` fails, while `jq -se` requires exactly
one result and rejects empty or malformed output and any `warn` or `error`
status. For `auth list --check`, inspect each account's `valid` and `error`
fields. A service-account row with `valid: true` and
`error: "service account (not checked)"` only confirms local configuration; it
does not prove provider access. Service accounts, Application Default
Credentials, and `GOG_ACCESS_TOKEN` should instead be validated with a
least-privilege read against the intended service.

## Exit codes

Google API rate-limit retries cover HTTP 429 and HTTP 403 responses whose
reason is `rateLimitExceeded` or `userRateLimitExceeded`. Concurrent requests
using the same HTTP transport share one pause. Without `Retry-After`, the pause
doubles from 1 second to at most 8 seconds, with jitter, and responses from
requests already in flight when it started do not lengthen it. A pause holds new
attempts and retries, then spreads their release over as much as 250
milliseconds. gog honors `Retry-After` in seconds or as an HTTP date, up to 60
seconds per wait. A request returns the rate-limit error
if it reaches 12 rate-limit responses or runs out of its 120-second retry
budget, measured from its first rate-limit response. Cancelling the command
cancels a pending wait. Upload bodies are closed even when a request is
rejected by the circuit breaker or cannot be buffered for retry, so those
failures release the associated file or stream resources.

Command cancellation also stops in-flight YouTube requests, Chat unread-message
lookups and sends, and People profile and relation reads.

After a server error (5xx), gog retries reads (including recognized read-only
POSTs), Gmail message label changes, Chat message creation with a request ID,
PUT and DELETE requests when the body can be replayed. Other writes, including
sends, creates, appends, PATCH requests and batch updates, may have
already taken effect. Inspect the result before trying again. Docs and Slides
image inserts can still retry a 400 that says Google could not retrieve the
image. For `api call`, a POST outside the recognized safe endpoints returns
the first server error, even if a particular API uses it for a lookup.

Gmail sends, imports, and draft creation do not retry the whole request after a
server error (5xx), including when called through `api call`. Gmail may have
applied the write before returning the error. Check Sent or Drafts before
retrying a send or draft creation. For imports and inserts, search the destination
mailbox by the original Message-ID when available before retrying. Rate-limit and
authentication retries still apply. Large imports also fail closed if upload
session setup returns a 5xx; existing resumable sessions retain chunk recovery.

If `sheets append` reports missing update metadata, it returns an error without
success output or another append attempt. Inspect the spreadsheet before
retrying: the write may have succeeded despite the incomplete response.

| Code | Name | Meaning |
| ---: | --- | --- |
| 0 | `ok` | Success |
| 1 | `error` | Generic or unclassified failure |
| 2 | `usage` | Invalid command syntax, arguments, or flags |
| 3 | `empty_results` | Successful query with no results where empty-result signaling applies |
| 4 | `auth_required` | Missing, expired, revoked, or unusable authentication |
| 5 | `not_found` | Requested resource does not exist |
| 6 | `permission_denied` | Authenticated caller lacks permission |
| 7 | `rate_limited` | API quota or rate limit reached |
| 8 | `retryable` | Transient server, network timeout, or circuit-breaker failure |
| 10 | `config` | Required local configuration or credentials are missing |
| 11 | `orphaned` | Requested Docs comment is no longer attached to content |
| 130 | `cancelled` | Interrupted with Ctrl-C or context cancellation |

Malformed local payloads, such as invalid token-import JSON or timestamps, use
`usage` (`2`). Commands that cannot run because their required local setup is
absent or incomplete use `config` (`10`).

If Google rejects an OAuth token refresh with `invalid_grant`, ordinary service
commands exit with `auth_required` (`4`) and retain their reauthorization
advice, including in `--no-input` and `--readonly` runs. The diagnostic
commands above instead report the failed check in their structured result.

The same classifications apply to direct HTTP integrations such as Photos
Library, Photos Picker, and Places. For example, an expired or deleted Picker
session returns `not_found` (`5`) instead of a generic error.

Read the map programmatically:

```bash
gog schema --json | jq '.automation.exit_codes'
```

Automation should branch on exit status rather than human error text:

```bash
if output=$(gog --no-input --json drive get "$file_id"); then
  printf '%s\n' "$output"
else
  rc=$?
  case $rc in
    4)  printf '%s\n' "authentication required" >&2 ;;
    5)  printf '%s\n' "file not found" >&2 ;;
    7|8) printf '%s\n' "retry later" >&2 ;;
    *)  exit "$rc" ;;
  esac
fi
```

New classifications may be added. Keep a generic non-zero fallback.

## Discovery document cache

`gog api call` and `gog api describe` share a 24-hour on-disk cache of
Discovery documents under the configured cache directory's `discovery`
subdirectory. It keeps at most 32 documents and 64 MiB, evicting the oldest
documents; individual documents are limited to 16 MiB. API versions, endpoint
overrides and service-hosted fallback behavior use separate cache keys.

Pass `--no-cache` to either command to fetch without reading or writing this
cache. Missing, expired or corrupt entries are fetched again. Cache failures
do not prevent network access, and failed fetches are not cached. `api list`
and actual API responses remain uncached; authorization and command-policy
checks still run on every call.

`gog api list --plain` emits TSV columns `NAME`, `VERSION`, `TITLE`,
`DESCRIPTION`, and `PREFERRED`. Embedded line breaks and terminal controls are
normalized or escaped so each API occupies one row. Default output and `--json`
preserve the full Discovery catalog response, including its metadata.

## API endpoints for tests and relays

Generic API commands support service-hosted Discovery documents such as Meet v2
when the default central Directory returns 404. Explicit
`GOG_DISCOVERY_BASE_URL` overrides retain their existing behavior.

`GOG_GOOGLE_API_BASE_URL=http(s)://host[:port]` sends Google API requests for
`https://googleapis.com` and `https://*.googleapis.com` to a test server,
emulator, proxy, or relay that adds credentials outside gog. Path and query are
kept and the original host is sent as `X-Forwarded-Host`. While it is set, gog
attaches no credentials to Google API requests (no OAuth, ADC, service-account,
`--access-token`, or API-key credentials), does not need stored tokens, and
refuses cross-origin redirects, so the relay handles any upstream redirects.
`--account` still selects the account label. Use https for endpoints that are
not on loopback.
Discovery documents still use `GOG_DISCOVERY_BASE_URL`; gRPC clients such as
the Pub/Sub pull used by `gmail watch pull`, Maps/Places API-key calls, and
downloads from non-googleapis.com URLs are not redirected, and `gog auth` commands
still talk to Google directly. Invalid values fail
with a usage error.

## MCP discovery

MCP uses its standard `tools/list` request for client-side tool discovery. To
inspect the filtered server surface from a shell before starting it:

```bash
gog mcp --list-tools
gog mcp --allow-tool gmail_search,docs_get --list-tools
```

Write tools remain hidden unless `--allow-write` is set and the tool also
matches `--allow-tool`.

## Error envelopes and list metadata

In JSON mode (`--json`, `-j`, `--machine`, or the JSON environment defaults),
a failed command emits one object on stdout with `error.code`, `error.message`,
and `error.class`. The numeric code matches the exit status; the class uses the
stable exit-code names above, such as `usage`, `auth_required`, or `retryable`.
Explicit `--json=false` also disables automatic JSON selection.
Human diagnostics on stderr remain unchanged. Error envelopes bypass
`--results-only` and `--select` so their fields remain available.

If a command has already written output, gog preserves that output and does not
append an error object. This includes an empty list with `--fail-empty` (exit 3)
and commands that report partial progress before failing. Always check the exit
status, even when stdout contains a normal result.

Paged list envelopes using the common paginator, and Drive file lists, include
`count` (the number of returned result rows) and `has_more` (whether
`nextPageToken` is nonempty). Existing command-specific aggregate values take
precedence. These fields do not represent the total number of matching rows on
the server. `--results-only` still unwraps the primary result collection and
removes envelope metadata.

Running `gog` without arguments now shows the executable path, description, and
local auth/config status instead of help. Explicit `gog --help` still shows the
command overview. JSON environment defaults produce the status object alone,
without the text header. Normal command restrictions also apply to this implicit
`status` command.
