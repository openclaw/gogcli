---
summary: "googleauth templates via `//go:embed`"
read_when:
  - Editing auth UI
  - Touching template parsing/escaping issues
---

# OAuth page templates

Edit the HTML in `internal/googleauth/templates/`. The declarations in
`internal/googleauth/templates_embed.go` embed those files in the binary.

Run `go test ./internal/googleauth -run TestEmbeddedTemplates_Parse` to parse
and render the account, success, error and cancellation pages. The success
page is tested both with and without an email address.
