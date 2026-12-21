---
summary: "Output helpers (tables + paging)"
read_when:
  - Adding/changing list commands
  - Touching pagination output
---

# Command output

## Tables

Use `outfmt.WriteTable(ctx, stdoutWriter(ctx), rows, columns)` for typed
columns. For custom formatting, call `w, flush := tableWriter(ctx)` and
`defer flush()`. Plain output goes directly to the invocation's stdout.
The default writer aligns columns with `tabwriter`.

## Pagination

Keep each command's JSON fields, empty array handling and exit status.
`printNextPageHint(u, token)` sends `# Next page: --page <token>` to stderr.
Commands with an all-pages flag use `printNextPageHintWithAll` and pass
the exact supported flag text. Both helpers skip empty tokens.

## Key-value results

Use `writeResult(ctx, u, ...)` from `internal/cmd/output_helpers.go` for
simple results. Keep keys consistent between plain and JSON output. Include
the primary identifier and explicit booleans for actions such as removal.
