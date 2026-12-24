# Chat output

Message and thread tables replace control characters in sender names and
text with spaces, including in `--plain` output. Use `--json` for the original
values.

## Sender identity

JSON output from `gog chat messages list`, `gog chat messages search`, and
`gog chat threads list` includes the sender's API identity beside the existing
display name:

- `sender`: the display name, or resource name when no display name is available.
- `senderName`: the Chat API resource name, such as `users/123`.
- `senderType`: the Chat API user type, such as `HUMAN` or `BOT`.

Use `senderName` to match a sender in scripts. Display names can change and are
controlled by users. When untrusted-content wrapping is enabled, `sender` remains
wrapped; `senderName` and `senderType` remain plain API identity fields. Identity
values are empty or omitted when the API does not supply them.

## Recent spaces

`gog chat spaces list --json` includes `lastActiveTime` when Chat supplies it.
To see the most recently active spaces across all pages, run

```bash
gog chat spaces list --all --sort recent --plain
```

The command fetches all pages before sorting. Use `--max` to adjust the page
size and omit `--page`. Equal timestamps keep their API order. Spaces with
missing or invalid timestamps come last. The sorted table adds a
`LAST_ACTIVE_TIME` column. Without `--sort recent`, the original three
columns and API order stay unchanged.

## Markdown attachments

`gog chat messages send` uploads files ending in `.md` as `text/markdown`
so Chat can render Markdown. Other files keep automatic content detection.
Use [one attachment flag per file](gmail-workflows.md), including for names
that contain commas.

## Attachments

`chat messages list --json` returns attachment metadata when available.
Use `chat attachments download spaces/SPACE/messages/MESSAGE --out ./files/`
to save uploads. For a single attachment, append `/attachments/ATTACHMENT`
to the message resource name. Drive references are reported separately.
The command works with runtime `--readonly`, subject to Workspace access.

Directory downloads sanitize sender-provided filenames and reject collisions
before downloading. Use a trusted directory with hard link support. Replacing
an existing file requires an explicit output filename and `--overwrite`.
Use `--wrap-untrusted` to mark filenames and other fetched content in JSON.
Treat downloads as untrusted files.

Coverage uses simulated Chat API responses. Consumer Google accounts cannot
verify Workspace Chat attachment downloads.
