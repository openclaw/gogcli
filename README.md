<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/readme-banner-dark.png">
  <img src="docs/assets/readme-banner-light.png" alt="gog: Google Workspace in your terminal. Example output of gog gmail search and gog calendar events.">
</picture>

[![CI](https://img.shields.io/github/actions/workflow/status/openclaw/gogcli/ci.yml?branch=main&style=flat-square&label=ci)](https://github.com/openclaw/gogcli/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/openclaw/gogcli?style=flat-square)](https://github.com/openclaw/gogcli/releases/latest)
[![Go](https://img.shields.io/github/go-mod/go-version/openclaw/gogcli?style=flat-square)](https://go.dev/)
[![License](https://img.shields.io/github/license/openclaw/gogcli?style=flat-square)](LICENSE)
[![Homebrew](https://img.shields.io/badge/Homebrew-openclaw%2Ftap-fbb040?style=flat-square&logo=homebrew)](https://github.com/openclaw/homebrew-tap)

**gog** is one command for Gmail, Calendar, Drive, Docs, Sheets, Slides and the
rest of Google Workspace. Read it in the terminal, pipe it as JSON, and limit
what a script may touch.

[Install](#install) · [Quick start](#quick-start) · [Documentation](https://gogcli.sh/) · [Examples](docs/examples.md) · [Changelog](CHANGELOG.md)

> [!IMPORTANT]
> **Using gog through an AI agent?** From February 1, 2027, Google requires
> AI-driven tools to reach Workspace data through its own MCP servers or
> `gwscli`. gog calls the REST APIs directly, so agent use, including `gog mcp`,
> falls outside those terms, and gog cannot be maintained under them. Running gog
> yourself, or from scripts that no AI model drives, is not affected.
> [Read what this means](#googles-ai-agent-rules).

## Install

```bash
brew install openclaw/tap/gogcli
```

Homebrew works on macOS and Linux; the prebuilt macOS binaries need macOS 15 or
later. With Go, use `go install github.com/openclaw/gogcli/cmd/gog@latest`. The
[install guide](docs/install.md) covers Docker, Windows, standalone binaries and
Homebrew trust.

Install scripts that still use the former `github.com/steipete/gogcli` module path
should switch to `github.com/openclaw/gogcli`.

## Quick start

gog uses your own Google OAuth client. Create a Desktop client in a
[Google Cloud project](https://console.cloud.google.com/auth/clients), download
its JSON file, then:

```bash
gog auth credentials set "$HOME/Downloads/client_secret.json"
gog auth add you@gmail.com --services gmail,calendar,drive
export GOG_ACCOUNT=you@gmail.com

gog auth doctor --check
gog gmail search 'newer_than:7d' --max 10
```

The [five-minute quickstart](docs/quickstart.md) walks through enabling the APIs,
the consent screen, avoiding tokens that expire every week, and authorizing a
machine without a browser.

## What you can do

| | Try |
| --- | --- |
| **Mail** | `gog gmail search 'is:unread newer_than:7d'` |
| **Calendar** | `gog calendar events --today` |
| **Files and sharing** | `gog drive ls`, `gog drive audit sharing --parent <folderId>` |
| **Docs, Sheets, Slides, Forms** | `gog docs`, `gog sheets`, `gog slides`, `gog forms` |
| **People and tasks** | `gog contacts`, `gog tasks` |
| **Meetings and chat** | `gog meet`, [`gog chat`](docs/chat-output.md), `gog zoom` |
| **Analytics and publishing** | `gog analytics`, [`gog searchconsole`](docs/searchconsole-queries.md), [`gog adsense`](docs/adsense.md), [`gog youtube`](docs/youtube.md) |
| **Workspace administration** | [`gog admin`](docs/workspace-admin.md), `gog groups`, `gog keep` |
| **Any other Google API** | `gog api describe`, `gog api call` |

Every command has a page in the [command index](docs/commands/README.md), and
`gog help <command>` prints the same reference.

Consumer Google accounts work with the user-facing APIs. Admin Directory, Cloud
Identity Groups, Chat, Keep and domain-wide delegation need a managed
[Google Workspace domain](docs/workspace-admin.md).

For Gmail queries that begin with `-`, place all flags before `--`. See
[Search and Read](docs/gmail-workflows.md#search-and-read).

## Use it in scripts

`--json` prints structured output and `--plain` prints stable TSV. Prompts,
progress and warnings go to stderr, so pipes stay clean.

```bash
gog --readonly gmail search 'is:unread' --json | jq -r '.threads[].subject'
```

You can narrow what a script is allowed to do, down to single commands:

```bash
gog --account you@gmail.com \
  --enable-commands-exact gmail.search,gmail.get \
  --gmail-no-send --readonly --no-input --wrap-untrusted --json \
  gmail search 'newer_than:7d'
```

- [Automation](docs/automation.md): output formats, exit codes and `gog schema --json`
- [Safety profiles](docs/safety-profiles.md): binaries with the command policy built in
- [MCP server](docs/mcp.md): typed tools over stdio, read-only by default

## Accounts

One installation can hold several Google accounts, OAuth clients and Workspace
service accounts. Tokens go into the system keyring; headless machines can use the
encrypted file backend.

```bash
gog auth list --check
gog auth alias set work you@company.com
gog --account work gmail search 'is:unread'
```

To let gog send mail but not read it, add the account with `--gmail-scope send`.
[`read-send` and `modify`](docs/auth-clients.md#gmail-mailbox-access) also read or
change mail without access to its settings. All three permit sending.

More: [OAuth clients and service accounts](docs/auth-clients.md) ·
[services and scopes](docs/oauth-services.md) ·
[paths and stored state](docs/paths.md)

## Google's AI agent rules

On November 24, 2026, Google added the [Workspace AI Tools Addendum](https://workspace.google.com/terms/ai-tools)
to the Google APIs Terms of Service. From February 1, 2027, any tool that "is
or is driven by an AI Agent, an AI Harness or an AI model" must reach Workspace
data through a Google MCP server. Google's [usage tiers page](https://developers.google.com/workspace/tools-safety)
names its Workspace MCP servers and its own `gwscli` as the paths agents must
use instead of the REST APIs. The addendum counts command-line tools, proxies,
and connectors as access points, forbids disguising a tool to avoid the rule,
and has no exception for development or testing.

Under these rules, gog cannot be maintained. gog calls the Workspace REST APIs
directly, and it is built with coding agents that write a change, run it
against live Google accounts, and check the result (see
[Live testing](docs/live-testing.md)). An agent running gog against a real
account is an agent-driven tool calling REST, whether the task is real work or
a test. Mocked tests remain possible, but they cannot catch changes in Google's
APIs.

The rules also cover you if an AI agent drives gog, including through
`gog mcp`: gog runs with your own OAuth client, so the API terms apply to your
use. Google enforces the rule technically by capping agents that call REST
directly at Standard tier quotas, but the contractual requirement applies
either way. Running gog yourself, or from scripts and CI jobs that no AI model
drives, is not affected. For agent access, Google points to its
[Workspace MCP servers](https://developers.google.com/workspace/guides/configure-mcp-servers)
and [`gwscli`](https://developers.google.com/workspace/guides/workspace-cli).

## Development

The minimum Go version is declared in [go.mod](go.mod).

```bash
make build
bin/gog --help
make ci
```

See [live testing](docs/live-testing.md) for opt-in Google API smoke tests and
[releasing](docs/RELEASING.md) for the maintainer workflow.

## Credits

Inspired by Mario Zechner's [gmcli](https://github.com/badlogic/gmcli),
[gccli](https://github.com/badlogic/gccli) and
[gdcli](https://github.com/badlogic/gdcli).

gog is open source under the [MIT license](LICENSE) and is not affiliated with Google.
