# Chat output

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
