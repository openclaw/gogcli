---
title: Overview
permalink: /
description: "One command for Gmail, Calendar, Drive, Docs, Sheets, Slides and the rest of Google Workspace, in your terminal, your scripts and your CI jobs."
---

## Try it

After you store an OAuth client and authorize an account ([Quickstart](quickstart.md) takes about five minutes), everything is a one-liner.

```bash
# Search this week's mail and read one message as text, without HTML or links.
gog gmail search 'newer_than:7d' --max 10
gog gmail get <messageId> --sanitize-content --json

# Today's calendar.
gog calendar events --today

# Workspace user and org-unit management with Admin SDK / domain-wide delegation.
gog --account admin@example.com admin users create ada@example.com \
  --first-name Ada --last-name Lovelace --change-password
gog --account admin@example.com admin orgunits list --type all

# Audit a Drive folder without changing anything.
gog drive tree --parent <folderId> --depth 2
gog drive du   --parent <folderId> --max 20 --json

# Edit a Doc, append to a Sheet table, push slides from Markdown.
gog docs format <docId> --match Status --bold --font-size 18
gog sheets table append <spreadsheetId> Tasks 'Ship README|done'
gog slides create-from-markdown "Weekly update" --content-file slides.md
```

## Why it works well in a shell

- **Predictable output.** `--json` for scripts, `--plain` TSV for `awk`. Prompts, progress and warnings go to stderr.
- **Many accounts at once.** Google accounts, OAuth client projects, access tokens, ADC and Workspace service accounts live side by side.
- **Limits you control.** Read-only mode, no-send Gmail, exact command allowlists, dry runs, and [binaries with the policy built in](safety-profiles.md).
- **Preview before changes.** Drive audits never write; contact merges need an explicit `--apply`.
- **Documentation that can't drift.** The [command index](commands/), `gog schema --json` and the [agent skills](agent-skills.md) come from the same command tree.

[Why gog](why-gog.md) explains the design and where its boundaries are.

## Find a guide

### Mail, files and people

- [Gmail workflows](gmail-workflows.md), [auto-reply](gmail-autoreply.md), [watch](watch.md) and [email tracking](email-tracking.md)
- [Drive audits](drive-audits.md) for sharing, size and inventory
- Contacts: [batches](contacts-batch.md), [duplicates](contacts-dedupe.md) and [JSON updates](contacts-json-update.md)
- [Photos Picker](photos-picker.md) for only the items someone chooses

### Docs, Sheets, Slides and Forms

- Docs: [Document snapshots](docs-fetch.md), [editing](docs-editing.md) and [atomic batches](docs-batch.md)
- Sheets: [CSV and TSV import](sheets-import.md), [keyed upserts](sheets-upsert.md), [tables](sheets-tables.md), [preview and verify values](sheets-reconcile.md), [formatting](sheets-formatting.md), [batches](sheets-batch-update.md) and [BigQuery-backed Connected Sheets](sheets-connected.md)
- Slides: [from Markdown](slides-markdown.md), [templates](slides-template-replacement.md) and [batches](slides-batch.md)
- [Forms batches](forms-batch.md) with a revision guard

### Scripts and servers

- [Automation](automation.md): output, exit codes and the machine-readable schema
- [Drive and Docs polling](polling.md) with saved cursors and optional hooks
- [MCP server](mcp.md) with typed, allowlisted tools
- [Paths and state](paths.md): `GOG_HOME`, XDG folders and the file keyring
- [Backup](backup.md): read this before pointing `gog backup push` at a busy mailbox

### Workspace and publishing

- [Workspace admin](workspace-admin.md): users, groups and organizational units
- [OAuth clients and service accounts](auth-clients.md), [services and scopes](oauth-services.md)
- [YouTube](youtube.md), [AdSense](adsense.md) and [Search Console](searchconsole-queries.md)
- [Live testing](live-testing.md) against a dedicated account, and the [gog and gws evaluation](gws-comparison.md)

## Project

Active development; the [changelog](https://github.com/openclaw/gogcli/blob/main/CHANGELOG.md) tracks what shipped recently. Goals and non-goals live in the [spec](spec.md). Released under the [MIT license](https://github.com/openclaw/gogcli/blob/main/LICENSE). Not affiliated with Google.
