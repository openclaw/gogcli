# Chat sender identity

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
