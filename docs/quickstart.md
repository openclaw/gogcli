---
title: Quickstart
description: "Five minutes from a clean machine to a working gog setup with one Google account."
---

# Quickstart

Five minutes from a clean machine to authenticated Gmail, Calendar, and Drive
queries. For a deeper look at OAuth clients, service accounts, and named
profiles, read [Auth Clients](auth-clients.md) after this.

## 1. Install

```bash
brew install openclaw/tap/gogcli
gog --version
```

Other options (Docker, Windows ZIPs, source builds) are documented on
[Install](install.md).

## 2. Get an OAuth client

### Option A: One account, Personal mode (no `gcloud`, no consent-screen setup)

Google Cloud's [Personal mode](https://support.google.com/cloud/answer/15544987#personal-mode-onboarding) creates a single-account Desktop OAuth client from one page. It needs no consent-screen branding or test users, isn't subject to the 7-day test-user token expiry, and marks the client "Use this client for an AI-powered agent", which Google's hosted Workspace MCP servers require.

1. Sign the browser into **only** the account you're setting up, or use a private window. The page uses whichever Google Account is active.
2. Open Google's Personal mode page. gog opens the link Google publishes for Desktop clients:

   ```bash
   gog auth setup you@gmail.com --personal --open-console
   ```

3. Choose or create a project, keep "Desktop app" and "Use this client for an AI-powered agent", accept the terms and click **Continue**.
4. In the "OAuth client created" dialog, click **Download JSON** before closing it. The secret can't be shown again.
5. Store and authorize in one step. Replace the example path with the downloaded file.

   ```bash
   gog auth setup you@gmail.com --personal --credentials "$HOME/Downloads/client_secret.json" --login
   ```

Things to know:

- **One account per client.** Only the Google Account that created the client can authorize it; any other account fails with `client_user_mismatch`. For several accounts, set up each one separately under its own `--client <name>` (see [Auth Clients](auth-clients.md)), or use Option B.
- **One-time project choice.** A Personal mode project can't later become `External` or `Internal`, and an existing project can't become Personal mode.
- **One client per machine.** A Personal mode project can hold several clients. Give each machine or agent its own, named for where it runs, by running the page again and choosing the same project. To cut off one machine, run `gog auth remove <email>` there (it deletes the local token only) and delete that machine's client in the Console.
- **Revoking signs out every machine.** Google keeps one grant per account and project, not per client. Revoking any one token, or removing the app under the account's [third-party connections](https://myaccount.google.com/connections), signs out every machine using that project.
- **Other APIs.** If a command needs an API the page didn't enable, enable it in the same project.
- The page isn't in the Console's menus; it's reached through Google's link, which `--personal --open-console` opens.

### Option B: Multi-account or custom project setup (`gcloud` / manual Console)

For guided multi-user or custom project setup, inspect or execute the `gcloud` path:

```bash
gog auth setup you@gmail.com --gcloud-project my-gog-project --enable-apis --open-console
```

Add `--create-project` to create that project after confirmation. After downloading the
Desktop OAuth client JSON, one command can store it and start authorization:

```bash
gog auth setup you@gmail.com --gcloud-project my-gog-project \
  --credentials "$HOME/Downloads/client_secret.json" --login
```

Use `--dry-run --json --no-input` to inspect the complete plan without creating a project,
enabling APIs, storing credentials, opening a browser, or starting OAuth.

`gog` talks to Google APIs as you, using your own Cloud project. The one-time
setup is:

1. Open <https://console.cloud.google.com/projectcreate> and create a project.
2. Enable the APIs you intend to use: Gmail, Calendar, Drive, Docs, Sheets,
   Slides, Forms, Apps Script, People (Contacts), Tasks, Classroom — whatever
   you actually need. The [API library](https://console.cloud.google.com/apis/library)
   is the fastest way to enable several at once.
3. Configure the [OAuth consent screen](https://console.cloud.google.com/auth/branding)
   for "External" + your email; that is enough for personal use.
4. Create a **Desktop app** OAuth client at
   <https://console.cloud.google.com/auth/clients> and download the JSON.

Personal `gmail.com` accounts work for normal user APIs (Gmail, Calendar,
Drive, Docs, Sheets, Slides, Forms, Apps Script, Contacts/People, Tasks,
Classroom). Workspace-only APIs (Admin Directory, Cloud Identity Groups, Chat,
Keep with domain-wide delegation) require a managed domain — see
[Auth Clients](auth-clients.md).

> **Avoid weekly reauthorization:** External + Testing OAuth apps issue refresh
> tokens for user-data scopes that expire after seven days. In the same Cloud
> project, open [Audience](https://console.cloud.google.com/auth/audience), click
> **Publish app**, then **Confirm**. This changes the app to In production; it
> does not submit the app for verification. If you already authorized in
> Testing, re-run `gog auth add` once with the same services and
> `--force-consent`. Personal unverified apps can run In production, but
> sensitive scopes show a warning and remain subject to the lifetime 100-user
> cap. See Google's [expiration rules](https://developers.google.com/identity/protocols/oauth2#expiration)
> and [unverified-app limits](https://support.google.com/cloud/answer/7454865).

## 3. Store the OAuth client

Pass the path to the JSON file you downloaded.

```bash
gog auth credentials set "$HOME/Downloads/client_secret.json"
```

By default, `gog` stores the client secret in the keyring and writes only the
client ID to a file with mode `0600` in the [data directory](paths.md#what-goes-where).
See [OAuth clients](auth-clients.md) for named clients and legacy paths.

## 4. Authorize an account

```bash
gog auth add you@gmail.com --services gmail,calendar,drive,docs,sheets,contacts
```

`gog auth you@gmail.com` is shorthand for `gog auth add you@gmail.com`, with the same flags.

A browser tab opens. Choose the account you named on the command line, or
select **Use another account** if it isn't listed. Grant the requested access
when prompted. `gog` checks the address Google returns before saving a refresh
token in your OS keyring (Keychain on macOS, Secret Service on Linux,
Credential Manager on Windows).

For a headless machine, use `--manual` to paste the redirect URL or
`--remote --step 1` and `--step 2` to split the flow across two commands.
All three flows ask Google to show the account chooser. The authorization
links printed by `--manual` and remote step 1 include your email address as
a sign-in hint. Keep them private. If you chose the wrong account, restart
`gog auth add` with the same services and scopes (from step 1 for `--remote`).

The address must belong to a personal Google Account or a Google Workspace
account; an ordinary mailbox outside Google cannot complete Google OAuth. Custom
domains can still belong to either kind of Google account. If Google rejects
consent, retry with an explicit `--services` list; preserve any existing
services when reauthorizing an account.

Before following an `auth doctor` reauthorization hint, inspect
`gog auth list --json` and preserve the account's OAuth client, recorded services,
scope modes, and any extra scopes. A bare `auth add --force-consent` uses the
default service selection; it does not automatically restore the previous
grant. For example, a Gmail read-only grant needs `--services gmail
--gmail-scope readonly --force-consent`.

Installed-app authorization uses S256 PKCE. Complete a manual or remote flow
with the same `gog` home and client that generated its URL. After upgrading
from a pre-PKCE release, restart any unfinished flow at step 1.

Verify:

```bash
gog auth list --check
gog auth doctor --check
```

## 5. Set a default account

For a persistent default, open the account manager and click **Set default**
beside the account you want to use:

```bash
gog auth manage
```

`gog auth login` is an alias of this browser-based account manager. For account
authorization without automatically opening a browser, use
`gog auth add you@gmail.com --manual` (consent still happens in a browser).

If Google's consent page hangs after you click **Allow**, retry with
`gog auth add you@gmail.com --no-include-granted-scopes` and your existing
`--services` and scope flags. This omits incremental authorization without
changing the requested service scopes. For `--remote`, use the flag in both
steps; the printed step 2 command includes it. This option applies to this
authorization attempt, not future automatic reauthorization.
Use `gog auth doctor --check --no-input` for unattended health checks instead
of piping an interactive login flow through `head`.

The stored default applies when neither `--account` nor `GOG_ACCOUNT` is set.
If you previously exported `GOG_ACCOUNT`, run `unset GOG_ACCOUNT` to use the
stored default.

Alternatively, select an account for your shell with:

```bash
export GOG_ACCOUNT=you@gmail.com
```

Either approach lets you omit `--account` from commands. Account aliases such
as `work` are shortcuts for explicit selection; `default` and `auto` are
reserved names, not aliases you can create.

## 6. Run real commands

```bash
# Gmail
gog gmail search 'newer_than:7d' --max 10
gog gmail get <messageId> --sanitize-content --json

# Calendar
gog calendar events --today
gog calendar create primary --summary "Review" \
  --from "2026-05-06T10:00:00+02:00" \
  --to   "2026-05-06T10:30:00+02:00"

# Drive
gog drive ls --max 20
gog drive tree --parent <folderId> --depth 2
gog drive du   --parent <folderId> --max 20 --json
gog drive shortcut create <fileId> --parent <folderId>

# Docs / Sheets / Slides
gog docs cat <docId> --tab "Notes"
gog sheets get <spreadsheetId> 'Sheet1!A1:D20' --json
gog slides create-from-markdown "Weekly update" --content-file slides.md

# Profile
gog me
```

`--json` produces a stable JSON envelope on stdout; `--plain` produces TSV.
Human-facing progress, hints, and warnings always go to stderr, so pipes stay
parseable.

Workspace admins can create users and manage organizational units after
configuring Admin SDK access and domain-wide delegation:

```bash
gog --account admin@example.com admin users create ada@example.com \
  --first-name Ada \
  --last-name Lovelace \
  --change-password

gog --account admin@example.com admin orgunits list --type all
```

Cloud Identity Groups also require the Workspace service account and the
`https://www.googleapis.com/auth/cloud-identity.groups.readonly` delegated
scope:

```bash
gog --account admin@example.com groups list
```

With an explicit access token or `GOG_AUTH_MODE=adc`, `groups list` and Groups
backups also need `--account <workspace-email>` for their transitive membership
search. `groups members` can use the active principal without that flag.
`calendar team` uses the same Groups auth boundary. These Cloud Identity
lookups do not fall back to stored user OAuth.

See [Workspace Admin](workspace-admin.md) for service-account setup, generated
passwords, recovery fields, organizational units, and cleanup commands.

## 7. Shell completion (optional)

```bash
gog completion bash    >> ~/.bash_completion
gog completion zsh     >  "${fpath[1]}/_gog"
gog completion fish    >  ~/.config/fish/completions/gog.fish
```

## Where next

- [Auth Clients](auth-clients.md) — named clients, service accounts, ADC,
  Workspace domain-wide delegation, OIDC subject migration.
- [Workspace Admin](workspace-admin.md) — create, inspect, suspend, delete,
  and list Workspace users, organizational units, and groups.
- [Safety Profiles](safety-profiles.md) — runtime allow/deny lists and baked
  agent-safe binaries.
- [Gmail Workflows](gmail-workflows.md) and [Drive Audits](drive-audits.md) for
  the two surfaces most people start automating.
- [Command Index](commands/) — generated reference for every subcommand.
