# Gmail Workflows

read_when:
- Working with Gmail content, filters, watches, labels, or agent-safe reads.
- Reviewing Gmail commands that cross from read-only into send or modify flows.

Gmail is one of gog's broadest surfaces. Use command-specific pages for exact
flags, and use this page to choose the right workflow shape.

## Search and Read

```bash
gog gmail search 'newer_than:7d' --max 10 --json
gog gmail get <messageId> --json
gog gmail thread get <threadId> --json
```

Gmail queries beginning with `-`, such as `-in:inbox`, require the option
delimiter `--` even when quoted. Put every command flag, including `--max` and
`--json`, before `--`; everything after it is treated as positional query text.

```bash
gog gmail search --max 2 --json -- '-in:inbox newer_than:7d'
gog gmail messages search --max 2 --json -- '-in:inbox newer_than:7d'
```

In `gmail search`, the `LABELS` column and JSON `threads[].labels` include
[labels from any message in the thread](https://developers.google.com/workspace/gmail/api/guides/labels),
even messages that did not match the query. A sent message followed by an
unread inbox reply can now show `["SENT","INBOX","UNREAD"]` where it used to
show only `["SENT"]`. Each case-sensitive label ID appears once in first-seen
order, displayed by name when known. The array is omitted if no message has
labels or you request `--ids-only`. Use `gmail messages search` for labels on
individual matches.

### Newest matching thread search

`gog gmail search --newest 'in:inbox' --max 10` walks matching messages in
Gmail's message-list order and emits each thread once, using its first matching
message as the recency representative. DATE and `internalDateIso` come from that
matching message, even when the thread contains a newer nonmatching message.
The remaining summary fields and message count describe the thread as before.
This mode addresses replies to old threads falling behind newer conversations
in the default `threads.list` order. It is opt-in pending live provider validation;
Gmail does not document a stable list ordering or snapshot guarantee.

Pass the returned `nextPageToken` unchanged with `--newest --page`; it is a gog
cursor bound to the account and query, carrying previously emitted thread IDs.
If the cursor lacks that binding or Gmail repeats a page token during a scan,
the command stops with an error. Restart the search without a cursor.
For large cursors, save the JSON `nextPageToken` to a file and pass
`--newest --page-file cursor.txt` to avoid operating-system argument limits.
The file is limited to 512 KiB; trailing whitespace is allowed. `--page-file`
cannot be combined with `--page`.
It is not interchangeable with default search or message-search page tokens.
`--all` continues this same walk; `--ids-only` skips thread-detail reads. Duplicate
messages can require extra list requests. One call scans at most 100 message
pages and may return fewer than `--max` threads, including zero, with a
continuation. An empty page with a continuation is not the end of the search. The mode
supports up to 10,000 distinct threads and a 512 KiB cursor; narrow broader queries.
Do not combine it with `--oldest`. Mailbox changes during paging can still change
results; restart the search when a matching message disappears.

Both searches fetch each result's headers and labels with one extra API call
per result. For bulk jobs that only need IDs, `--ids-only` returns what Gmail's
list call already holds (`id` and `threadId` for messages, `id` for threads) and
makes one list call per page. Combine it with `--all --max 500`, Gmail's largest
page, and pass the IDs to `gmail batch modify`, which groups IDs into requests of at most 1,000:

```bash
gog gmail messages search 'list:example.com' --all --max 500 --ids-only --json --results-only |
  jq -r '.[].id' | xargs -n 1000 gog gmail batch modify --add-label Newsletters
```

For bulk label changes, this uses far fewer Gmail quota units than calling
`gmail thread modify` for each thread. The batch command labels the matching
messages. Thread modification applies to every message in the thread.

`--ids-only` rejects `--include-body`, `--full`, `--include-attachments`,
`--include-recipients`, `--headers`, `--sanitize-content`, and, for `gmail search`, `--oldest`.

Concurrent thread detail requests share a pause when Gmail reports a rate
limit. If a thread detail still cannot be fetched, the search stops pending
requests and fails without emitting partial results. Retry the search after
resolving the reported API error.

Quoted operators such as `"is:unread"` are literal phrases and are passed to Gmail without adding a label filter. `gmail thread get` includes nonempty Cc and Bcc headers in its text output.

### Compact reads and exact exports

Use `gmail search --compact` for one page of up to 100 thread summaries.
It keeps up to 100 labels per thread and marks shortened label lists in
`truncated_fields`. Compact search includes Spam and Trash for explicit positive scopes such as
`in:anywhere`, `in:spam` or `in:trash`. Follow `nextPageToken` with `--page`.
Use `gmail thread ids` for the ordered
message IDs and selected metadata in a thread. Check `truncated_fields` for
shortened or omitted fields. Neither command downloads attachment bytes.

```bash
gog --readonly gmail search 'in:inbox' --compact --max 20 --json
gog --readonly gmail thread ids THREAD_ID --json
gog --readonly gmail export raw MESSAGE_ID --out message.eml
gog --readonly gmail export attachment MESSAGE_ID ATTACHMENT_ID --out attachment.bin
```

An export writes the original bytes to a private file and prints JSON metadata.
It replaces an existing destination atomically after validating the response.
Missing data, invalid encoding and size mismatches leave the old file intact.
Use a local destination that supports owner-only permissions. Choose a
directory you own that other users cannot rename files in. On Unix use a
direct path without symlinks or `..` components. Export fails
if it cannot establish private access. On Linux choose a local filesystem
such as ext4, XFS, Btrfs or tmpfs. Network, FUSE, 9P (including WSL Windows
drives) and unrecognized filesystems are refused. Windows volumes must
support persistent access control lists.
Use `--max-bytes` to lower the 50 MiB decoded limit. For chunked access from
an agent, see [additional MCP reads](mcp.md#additional-reads).

### Full payloads and raw MIME

`gmail get --format full --json` exposes Gmail's parsed message under `message`;
`gmail thread get` accepts Gmail links with `f:` or `thread-f:` view identifiers.
`gmail get` accepts `msg-f:` links. You can also pass the encoded final fragment
segment on its own. For other link formats (including `thread-a`), pass the
corresponding Gmail API ID.

`gmail thread get --json` exposes parsed messages under `thread.messages`.
Nested `payload.parts[].body.data` and `body.size` values come from Gmail: gog
does not rewrite the encoded data or recalculate its declared size. Base64url
decoding `body.data` is distinct from reading gog's top-level `body`, which
selects a text part and applies transfer-encoding and charset handling.

Gmail message, thread, and draft displays replace control characters with
spaces. Body text keeps line breaks and tabs. Table cells and headers stay on
one line. Use `--json` to read the original values.

For the RFC822 representation stored by Gmail, retrieve raw MIME:

```bash
gog --readonly gmail get <messageId> --format raw --json
```

Base64url-decode `message.raw`, parse the MIME structure, and apply each part's
`Content-Transfer-Encoding` once. Use that representation when checking the
stored MIME, rather than rebuilding it from the parsed full payload. The normal
text output of `gmail get --format raw` includes headings. It formats control
characters only when writing directly to a terminal. Use JSON for byte
comparisons. Omit `--sanitize-content` and `--wrap-untrusted` when comparing
source representations.

A difference between decoded full-payload length, `body.size`, and decoded raw
MIME length does not by itself identify the cause. Compare the actual bytes,
line endings, and charset conversions; do not truncate data to `body.size` or
assume a length delta proves harmless normalization.

Native quoted replies read `format=full` and decode its text parts; they do not
generally choose the raw MIME body or reconcile the two representations. Reply
`--dry-run` is offline and does not fetch or validate the original quote. There
is currently no native read-only command that builds and verifies the complete
outgoing quote before a draft write. A workflow requiring full/raw equivalence
must stop on an unexplained mismatch. The missing-inline-image validation
described below is narrower and does not establish body equivalence.

Use `--from-contact 'Ada Lovelace'` with `gmail search` to resolve a contact
into a sender query. If contact search misses, the fallback scans connections
page by page and retains only exact name or email matches. Multiple matching
contacts require a more specific selector; a repeated page token stops with a
pagination error instead of leaving the command stuck.

Query-based bulk message commands and autoreply also reject repeated page
tokens, including empty pages, before modifying messages or sending replies.
Their existing `--max` limit still stops the scan as soon as it is reached.

For agents, logs, or issue reports, prefer sanitized content:

```bash
gog gmail get <messageId> --sanitize-content --json
gog gmail thread get <threadId> --sanitize-content --json
```

`--sanitize-content` strips unsafe/raw payload details while keeping useful
message text for automation. Message JSON remains under the `message` key;
add `--results-only` to emit that sanitized message directly. Both shapes emit
the message headers and body once.

Message search can include recipient headers and sanitized content from its
existing per-message reads:

```bash
gog gmail messages search 'newer_than:7d' --include-recipients --include-body --sanitize-content --json
```

`--include-recipients` adds To, Cc, and Bcc to JSON results. `--sanitize-content`
removes HTML and HTTP(S) URLs from returned body/header text, as in `gmail get`;
it cannot be combined with an HTML body format. Add `--wrap-untrusted` to mark
sender and recipient display text as untrusted, including with `--results-only`
and `--select`. MCP `gmail_search` exposes `include_recipients` and
`sanitize_content` with the same behavior.

To include other headers in JSON results, such as mailing-list ones, name them
with `--headers` (up to 50 names, each at most 256 bytes; printable ASCII
without spaces or colons):

```bash
gog gmail messages search 'newer_than:7d' --headers List-Id,Sender --json |
  jq -r '.messages[] | .headers["List-Id"]'
```

Each result gets a `headers` object keyed by the canonical header name, whatever
case you typed: `list-id` becomes `List-Id`, and acronyms are not kept, so
`Message-ID` becomes `Message-Id`. These are real header names, unlike the
snake_case keys of the `headers` object in `gmail get`. A header the message
lacks is an empty string, and a repeated one gives its first value. The headers
come from the same per-message read, so there are no extra API calls;
`--sanitize-content` and `--wrap-untrusted` apply to them as to the other header
fields. Combines with `--include-recipients`. MCP `gmail_search` takes the names
as a `headers` array.

Message JSON exposes Reply-To as `headers.reply_to` in both full and default
metadata reads. With `--sanitize-content`, use `message.headers.reply_to` (or
`headers.reply_to` with `--results-only`); sanitized thread reads expose it in
each `thread.messages[].headers.reply_to`. Custom metadata `--headers` lists
remain explicit: include `Reply-To` when you need it.

```bash
gog gmail get <messageId> --format metadata --json --select headers.reply_to
gog gmail get <messageId> --sanitize-content --wrap-untrusted --json
```

`--wrap-untrusted` marks this externally supplied header as untrusted content,
including in sanitized thread output. A missing header is empty in ordinary
message JSON and omitted in sanitized output. Reading Reply-To does not change
reply routing or send a message.

With `--wrap-untrusted`, standard field names such as `From`, `Subject`, and
`Reply-To` stay unchanged in Gmail `payload.headers` arrays, including nested
MIME parts, so scripts can still select headers by name. Header values and
custom or malformed field names remain wrapped. Flattened From, To, Cc, and
Bcc values are also wrapped because their display names are sender-controlled.

Thread and draft attachment downloads honor `--dry-run` before opening account
credentials, fetching messages, or writing files. Thread downloads keep their
current-directory default or explicit `--out-dir`; draft downloads retain the
existing configured attachment directory.

## Filters

Export filters as Gmail WebUI-compatible XML:

```bash
gog gmail settings filters export --out filters.xml
```

Keep API JSON when a script needs the Gmail API shape:

```bash
gog gmail settings filters export --format json --json
```

Command pages:

- [`gog gmail settings filters export`](commands/gog-gmail-settings-filters-export.md)
- [`gog gmail settings filters list`](commands/gog-gmail-settings-filters-list.md)
- [`gog gmail settings filters create`](commands/gog-gmail-settings-filters-create.md)
- [`gog gmail settings filters delete`](commands/gog-gmail-settings-filters-delete.md)

## Attachment-only messages and draft edits

To send attachments without a cover message, explicitly provide an empty body
or an empty body file. Omitting body input still fails validation.

```bash
gog gmail send --to printer@example.com --subject "Print" --body '' --attach document.pdf
```

For Gmail sends, draft creation and updates, and Chat messages, repeat
`--attach` once per file. For example, `--attach 'Report, final.pdf' --attach notes.txt`
selects two files. Commas are literal. Replace older comma-separated lists
with repeated flags and remove any backslashes previously used to escape commas.
Empty `--attach=` arguments are ignored. To remove attachments from a draft,
use `--clear-attachments`.

`gmail drafts update` preserves existing To, Cc, and Bcc recipients when their
flags are omitted. Use `--cc ''` or `--bcc ''` to clear that header, or supply
replacement addresses. With `--reply-all`, omitted recipient flags are instead
derived from the original message; explicit values, including empty ones,
override that selection. Dry-run output reports which headers will be kept
without fetching the draft.

## Plain-Text Bodies in Gmail Web

gog sends `--body` and `--body-file` as text/plain and preserves long logical
lines. Gmail web still displays a text/plain-only message with its own line
break about every 70 characters, so paragraphs break mid-sentence in a wide
window and wrap again on a phone. Mail written in Gmail's composer always
carries a text/html alternative, which reflows to the window.

`--html-from-text` adds that alternative when only a plain body is given: the
plain text, HTML-escaped, with each line break kept as `<br>`. The text/plain
part is unchanged, and an explicit `--body-html` or `--body-html-file` still
wins. It applies to `gmail send`, `reply`, `reply-all`, `autoreply`, and
`drafts create`, `update`, `reply`, and `reply-all`; forwards keep their own
`--note-html` flags. Set `GOG_GMAIL_HTML_FROM_TEXT=1` to turn it on for every
one of those commands. Like other compose flags it cannot be combined with
`--raw-file`; with the environment variable set, pass `--html-from-text=false`
to send or store an exact RFC822 message.

```bash
gog --account you@example.com gmail send \
  --to recipient@example.com --subject "Update" \
  --body-file update.txt --html-from-text
```

## Drafts Sent from Gmail Web

gog preserves long logical lines when building a plain-text draft from `--body`
or `--body-file`. Gmail web has been reported to insert hard line breaks when
it opens and sends such a draft without edits; see the
[before/after MIME comparison in #1058](https://github.com/openclaw/gogcli/issues/1058#issuecomment-5501187051).

For drafts you intend to review and send in Gmail web, the reported workaround
is to supply HTML paragraphs through `--body-html` or `--body-html-file`:

```bash
gog --account you@example.com gmail drafts create \
  --to recipient@example.com --subject "Draft for review" \
  --body-html '<p>One continuous paragraph that can reflow.</p><p>Another paragraph.</p>'
```

This creates an HTML draft; it does not change plain-text MIME behavior. Check
the draft and recipient-client rendering before relying on the workaround for
a particular workflow. `--html-from-text` gives a plain `--body` draft the same
kind of HTML part.

## Signatures on drafts

`gmail drafts create` and `gmail drafts update` accept the same `--signature`,
`--signature-from`, and `--signature-file` flags as `gmail send`. Gmail does not
add a signature to drafts created through the API, so these flags append it,
above any `--quote`. When `--auto-from-addressed-alias` picks the sender,
`--signature` uses that alias. `drafts update` appends the signature to the body
given in that call.

An HTML signature adds an HTML alternative when the supplied body is plain text,
preserving image-only signatures and escaping the original body text.

## Text direction in HTML messages

In the HTML part of a message gog sends or saves as a draft, the author's text
is marked `dir="auto"`, so it takes the direction of its first letter, and
English text keeps its direction when a reply written right to left quotes it.
When gog turns plain text into HTML (`--html-from-text`, a `--body` above a quote or beside a
draft's signature, a `--note`, a plain-text `--signature-file`), each line gets
a `<div dir="auto">` of its own, as Gmail's mobile apps write it, so a Hebrew
or Arabic line reads right to left among English ones. HTML given through
`--body-html` or `--note-html` (or their `-file` forms) goes into one
`<div dir="auto">`, which follows its first letter as a whole; `dir` attributes
inside it still apply, so mark the paragraphs of a mixed-language message, or a
layout table, yourself. A whole HTML document, or HTML that opens with what
belongs in a document's head (a `<base>`, `<link>`, `<meta>`, `<style>` or
`<title>`), goes in as given. A signature in a block of its own is marked too;
with a plain-text reply body, the signature's text is converted along with the
body. Plain text you give is unchanged, a message with no HTML part has nothing
to mark, and a `--raw-file` message, sent or saved as a draft, goes as it is.

## Stage an exact RFC822 message as a draft

Use the same prebuilt MIME file as `gmail send --raw-file` to stage a draft
without rebuilding its headers, multipart alternatives, or CID inline images:

```bash
gog --account you@example.com --gmail-no-send gmail drafts create --raw-file approved.eml --json
gog --account you@example.com --gmail-no-send gmail drafts update DRAFT_ID --raw-file approved.eml --json
gog --account you@example.com --gmail-no-send gmail drafts create --raw-file - < approved.eml
```

Raw create and update submit the input bytes unchanged. Raw update replaces the
entire message: it does not merge the old recipients, attachments, thread ID, or
reply headers. The draft ID stays stable, but Gmail replaces the nested message
ID. JSON retains the normal `draftId`, `message`, `threadId`, `inReplyTo`,
`references`, and `replyContextSource` fields. Text output includes `draft_id`
and `message_id`.

Rules:

- Supply a non-empty, parseable RFC822 message with exactly one valid `From`
  address matching the account or a verified send-as alias. The caller's
  display name is not replaced. Alias validation requires Gmail settings access.
- Recipients may be omitted for a draft; any supplied recipient addresses must
  be valid. Direct access tokens and ADC require an explicit `--account`.
- Compose flags cannot be combined with raw input, including body, recipient,
  attachment, sender, reply, quote, signature, and update's clear flags. If
  `GOG_GMAIL_AUTO_FROM_ADDRESSED_ALIAS` is enabled, disable it for raw mode with
  `--auto-from-addressed-alias=false`.
- Optional `--thread-id` sets only `message.threadId`; it does not fetch a reply
  target or rewrite headers. Gmail thread URLs are accepted. To join a thread,
  the raw message must also contain suitable `In-Reply-To` and `References`
  headers and a matching subject.
- Input is limited to 36,700,160 bytes (35 MiB), before the outer base64url
  encoding. Files and stdin are bounded; oversize inputs fail before any API
  call. Gmail can still reject messages for other server-side limits.
- Global and per-account no-send policies permit draft create and update.
  `--readonly` blocks these mutations before authentication. `--dry-run` works
  offline, even with `--readonly`, and reports only the source, byte count,
  SHA-256, optional thread ID, and update's draft ID, never message content.
- Draft writes need `gmail.compose`, `gmail.modify`, or `mail.google.com` OAuth
  scope. A token with only `gmail.send` cannot create or update drafts.

Retrieve the stored MIME for verification:

```bash
gog --account you@example.com --readonly gmail drafts get DRAFT_ID --format raw --plain > stored.eml
gog --account you@example.com --readonly gmail drafts get DRAFT_ID --format raw --json
```

Redirected raw draft output contains only the decoded RFC822 bytes, without a
heading or added newline. When writing directly to a terminal, gog formats
control characters as it does in message bodies. JSON retains the `draft` envelope with `draft.message.raw` in
base64url form. The default `--format full` is unchanged. Raw retrieval cannot
be combined with `--download` or `--use-indexed-attachment-ids`. Omit
`--wrap-untrusted` when comparing bytes, since text wrapping changes output.

The CLI guarantees unchanged bytes at submission, not unchanged Gmail storage
or Gmail web editing. Compare the retrieved MIME and inspect the draft in the
intended mail client before relying on it as a review artifact.

## Send Guardrails

Block send operations globally for one run:

```bash
gog --gmail-no-send gmail send --to you@example.com --subject test --body body
```

Or use the environment variable in agent shells:

```bash
export GOG_GMAIL_NO_SEND=1
```

For account-specific send blocking, use the no-send config commands:

- [`gog config no-send set`](commands/gog-config-no-send-set.md)
- [`gog config no-send list`](commands/gog-config-no-send-list.md)
- [`gog config no-send remove`](commands/gog-config-no-send-remove.md)

### Send an exact RFC822 message

Use raw mode when a trusted caller has already constructed and approved the
complete message, including its headers and MIME body:

```bash
gog --account you@example.com gmail send --raw-file approved.eml
cat approved.eml | gog --account you@example.com gmail send --raw-file - --thread-id <threadId>
```

Raw mode sends the input bytes unchanged. It cannot be combined with compose,
reply, attachment, signature, or tracking flags; `--thread-id` is the only
optional message setting, and Gmail thread URLs are accepted. The single `From`
address must match the authenticated account or a verified send-as alias;
checking aliases requires Gmail settings access, so a `--gmail-scope send` token
can send only from its own account. Direct access tokens and ADC require an
explicit `--account`. Read-only and global/per-account no-send policies still
apply. A dry-run validates the RFC822 structure without authentication and
reports only the source, byte count, SHA-256 digest, and optional thread ID.
Raw send uses the same 35 MiB input bound as raw drafts.

Command page: [`gog gmail send`](commands/gog-gmail-send.md).

## Import an RFC822 Message

Import one existing RFC822/EML message from a file or stdin:

```bash
gog gmail import message.eml --label Imported --never-mark-spam
cat message.eml | gog gmail import - --internal-date-source receivedTime
```

Use `--dry-run` to parse the message and report its source, byte count, key
headers, labels, and import controls without authenticating or changing the
mailbox. `--internal-date-source dateHeader` (the default) asks Gmail to use a
valid `Date` header; `receivedTime` uses the import time. The optional
`--process-for-calendar` flag lets Gmail process calendar invitations.

This command imports one message through Gmail's normal delivery scanning and
classification. It does not fetch from IMAP, synchronize mailboxes, or
orchestrate bulk migrations.

Command page: [`gog gmail import`](commands/gog-gmail-import.md).

## Modify Labels

`gmail batch modify` and `gmail thread modify` accept repeated literal label
names or IDs with `--add-label` and `--remove-label`. Commas and backslashes stay
inside each label name:

```bash
gog gmail batch modify <messageId> --add-label 'Status, important'
gog gmail thread modify <threadId> --remove-label 'Projects\Review'
gog gmail batch modify <messageId> --add INBOX,UNREAD --add-label 'Status, important'
```

The existing `--add` and `--remove` flags still split comma-separated values.
Both forms can be repeated and combined. Label IDs remain case-sensitive;
label names use normal name lookup.

To label messages by query, preview with an explicit positive message limit.
Review the selected IDs and resolved label IDs. Repeat the command with
the returned checksum to apply that selection.

```sh
gog gmail batch modify -q 'list:example.com' --max 50 --add-label Newsletters --json
gog gmail batch modify -q 'list:example.com' --max 50 --add-label Newsletters --apply CHECKSUM
```

The query reads message IDs only. It applies to at most the first `--max`
messages in Gmail order. A different account, query, limit, selection, order
or resolved label list requires another preview. Mail can still change after
the last lookup. The write uses only the reviewed IDs. After a partial
failure, check the applied prefix before retrying by explicit ID. Positional
IDs keep their direct behavior. `--dry-run` only shows the offline request.

`gmail batch modify` sends at most 1,000 message IDs per API request. If a later
request fails, the error reports the offset of that batch; earlier batches have
already been applied. Resolve the reported error, then retry only the remaining
IDs. A successful result reports all requested IDs.

## Reply and Reply All

The Gmail API has no reply method. Clients fetch the original message, build a
complete RFC MIME message, and call `messages.send`. Use the first-class reply
commands so gog owns that composition work:

```bash
gog gmail reply <messageId> --body-file reply.txt
gog gmail reply-all <messageId> --body-file reply.txt \
  --bcc '"Introducer" <introducer@example.com>'
```

Reply defaults match normal Gmail composition:

- The original subject is inherited with one `Re:` prefix.
- The original message is quoted; use `--no-quote` to omit it.
- `reply` targets `Reply-To` when present, otherwise `From`.
- `reply-all` also carries forward original To/Cc recipients while excluding
  the active account and its send-as aliases.
- Display names are preserved.
- CID-backed inline images referenced by quoted HTML are fetched and rebuilt
  as `multipart/related`. If a referenced MIME part is missing, the command
  fails instead of sending broken images.

Recipient flags modify the derived recipient set. `--to`, `--cc`, and `--bcc`
are additive; naming an inherited recipient in a different field moves it
there. Repeat `--remove` to subtract recipients from every field:

```bash
gog gmail reply-all <messageId> --body "Thanks all" \
  --bcc introducer@example.com \
  --remove former-participant@example.com
```

An explicit `--subject` override is supported. A changed subject cannot meet
Gmail's thread-matching requirement, so gog keeps the RFC reply headers but
does not force the original `threadId`; Gmail creates a new conversation.

To stage a reply for review instead of sending it, use the draft-side
counterparts. By default they build the same message from the same composition
flags, saving it as a draft instead of sending, so they work under no-send
guardrails:

```bash
gog gmail drafts reply <messageId> --body-file reply.txt
gog gmail drafts reply-all <messageId> --body "Thanks all"
```

### Drafts with missing inline images

Missing quoted CID resources still fail by default. For a reviewable draft, opt
in to replacing an unambiguously missing `<img src="cid:...">` with a visible
text placeholder:

```bash
gog --gmail-no-send gmail drafts reply <messageId> --body "Thanks" \
  --missing-inline-images=placeholder --json
```

This policy is available on `drafts reply`, `drafts reply-all`, and on
`drafts create` and `drafts update` with `--quote`. It cannot be combined with
`--no-quote` or `--raw-file`. It preserves the remaining quoted HTML and valid
inline resources. Placeholders include the missing Content-ID and image alt
text; the plain alternative retains its original text plus corresponding
markers, or is derived from the repaired HTML when no plain text exists.

Successful replacement exits zero, warns on stderr, and adds metadata to the
normal draft result (also retained with `--results-only`):

```json
{"degraded":true,"warnings":[{"code":"missing_inline_image","sourceMessageId":"source-id","contentId":"missing@example.test","occurrences":1,"replacement":"placeholder"}]}
```

Have the calling workflow require human review of degraded drafts. Unaffected
results omit these fields. Dry runs remain offline: they report the requested
policy without inspecting the source or claiming that degradation will occur.

Only genuinely absent image parts qualify. Missing references in CSS, SVG,
`srcset`, `<picture>`, or other resource-bearing contexts remain errors, as do
ambiguous image attributes and complex image styles. Duplicate MIME IDs,
malformed multipart boundaries, invalid transfer encoding, unavailable body
data, and failed attachment downloads are never converted to placeholders.
Before replacing an image, gog fetches the original raw MIME to validate its
structure and confirm that the part is absent there too. This check accepts
ordinary mixed/alternative/related MIME, limits the source to 35 MiB, 64 nested
levels, 1,000 parts, and 64 KiB of headers per part, and rejects embedded messages
and other multipart types. Messages without missing images need no extra raw fetch.

## Forward

Replies and forwards quote the body contents of full HTML messages inside a
local wrapper. Body colors, background images, direction, and inline styles
stay on that wrapper; document-wide `<style>` and `<link>` elements are omitted
so they cannot change the new message's appearance. Layouts that depend on an
original stylesheet may therefore render differently in the quote.

`gog gmail forward` sends a message on with a `Fwd:` subject, a Gmail-style
forwarded-message block, and the original attachments (skip them with
`--skip-attachments`). `gog gmail drafts forward` saves the same composition
as a draft instead; unlike the send side it does not require `--to`, matching
Gmail's UI, which allows an addressless forward draft:

```bash
gog gmail forward <messageId> --to colleague@example.com --note "FYI"
gog gmail drafts forward <messageId> --note "FYI"
```

The forwarded-message block lists whichever of the original's From, Date,
Subject, To and Cc it has that aren't blank, in line with Gmail's forwards: the
sender and each recipient as `Name <email>`, or `<email>` without a name, with
the addresses linked in the HTML part. A group lists only its members, so a To
of only `undisclosed-recipients:;` is left empty, and a value that isn't a
valid address list is shown as it appears in the original. In the HTML part
this block and a reply's "On … wrote:" line are marked left-to-right, since gog
writes them in English, and each value taken from the original (a name, an
address, the subject, the date) keeps its own direction, so a Hebrew or Arabic
name doesn't reorder the line around it.

Remote HTTP images remain remote references. Only MIME parts referenced with
`cid:` are copied into the outgoing message.

The note above the forwarded message takes the same forms as a reply body:
plain text through `--note` or `--note-file`, HTML through `--note-html` or
`--note-html-file`. One of the two files may be `-` for stdin. A plain note
keeps its line breaks in the HTML part, an HTML-only note also gets a
plain-text version, and when both are given each goes to its own part:

```bash
gog gmail drafts forward <messageId> --note-html '<p>FYI, <b>see below</b>.</p>'
```

An HTML note with no text, such as a lone image, leaves the forward without a
plain part unless the signature has text.

`gmail forward` and `gmail drafts forward` accept the same `--signature`,
`--signature-from`, and `--signature-file` flags as `gmail send`. Gmail does not
add a signature to messages created through the API, so these flags append it
between the note and the forwarded message. When the original has only a
plain-text body, or no body text at all, and the note or the signature has HTML,
the forward also gets an HTML part with the escaped original text, so an HTML
note or an image-only signature is not lost.

`gmail send --reply-to-message-id` remains available as lower-level
composition. It now inherits an omitted subject, but its explicit `--to` and
`--cc` values retain replacement semantics and quoting remains opt-in. Prefer
`gmail reply` or `gmail reply-all` for ordinary replies.

Official behavior references:

- [Gmail API: Manage threads](https://developers.google.com/workspace/gmail/api/guides/threads)
- [Gmail API: Create and send messages](https://developers.google.com/workspace/gmail/api/guides/sending)
- [RFC 2387: multipart/related](https://www.rfc-editor.org/rfc/rfc2387.html)
- [RFC 2392: Content-ID URLs](https://www.rfc-editor.org/rfc/rfc2392)

Outgoing attachment and inline MIME parts each receive a distinct
`X-Attachment-Id`, stable when the same ordered attachments are rebuilt. Regular
attachments also receive a matching `Content-ID`; quoted inline images preserve
their original Content-IDs so existing `cid:` references continue to resolve.

## Attachment Confirmation

`gmail send --json`, `gmail drafts create|update --json`, and
`gmail drafts reply|reply-all --json` include an `attachments` array when the
resulting message contains attachments:

```json
{"attachments":[{"filename":"report.pdf","size":2411233}]}
```

Sizes are reported in bytes. Draft updates report preserved attachments when
`--attach` is omitted; `--clear-attachments` removes them and omits the field.

## Watches and Pub/Sub

Gmail watch/PubSub workflows are documented in [Gmail watch](watch.md).

Key command pages:

- [`gog gmail watch start`](commands/gog-gmail-settings-watch-start.md)
- [`gog gmail watch serve`](commands/gog-gmail-settings-watch-serve.md)
- [`gog gmail watch pull`](commands/gog-gmail-settings-watch-pull.md)
- [`gog gmail watch renew`](commands/gog-gmail-settings-watch-renew.md)
- [`gog gmail history`](commands/gog-gmail-history.md)

## Email Tracking

Open tracking is documented in [Email Tracking](email-tracking.md) and
[Email Tracking Worker](email-tracking-worker.md).

## Raw Gmail

Use [`gog gmail raw`](commands/gog-gmail-raw.md) when you need the underlying
Gmail API `Message` object. See [Raw API Dumps](raw-api.md) for safety notes.
