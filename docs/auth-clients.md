# OAuth Clients

Use multiple OAuth client credentials (for different Google Cloud projects or brands) without mixing refresh tokens.

## Check one operation offline

```sh
gog --account you@example.com auth check-operation docs.write --json
gog --account you@example.com auth check-operation sheets.datasource.refresh
```

Use `auth check-operation` to compare command rules and locally recorded OAuth
scopes for `docs.cat`, `docs.write`, `sheets.get`, `sheets.update`,
`sheets.datasource.refresh`, `drive.get` or `drive.upload`. Other operations
return a usage error. Connected Sheets refresh checks for writable Sheets
and the additional BigQuery read-only scope separately.

A successful exit means the report was produced. Inspect `checks` for blocked
paths, missing scopes or unknown metadata. Select a stored OAuth account with
`--account` or `GOG_ACCOUNT`. With automatic selection or neither set, the
diagnostic skips keyring discovery and reports unknown scopes. This avoids
migrating legacy tokens during a read. Direct tokens, ADC, relays and
service accounts have no applicable stored OAuth scope report. The command
makes no Google requests and never executes the operation. It checks the
command path and read-only mode. Flag-specific restrictions, file access
(including `drive.file`), token validity, API enablement and IAM remain
unchecked. Use `auth doctor --check` separately for a live refresh check.

## Where credentials are stored

`gog auth credentials set` writes the client ID to `credentials.json` for the
`default` client or `credentials-<client>.json` for a named client. These
files live in the [data directory](paths.md#what-goes-where). For example,
with `GOG_HOME=/persist/gogcli` and no overrides, the work client uses
`/persist/gogcli/data/credentials-work.json`. Existing credentials in the old
configuration directory remain readable if the data file is missing.

The client secret goes in the keyring by default. The `--insecure` flag puts
it in the JSON file instead. Each client has its own tokens and default
account. The default client also maintains legacy token keys and reads the
old global account setting as a fallback.

## Selecting a client

Choose a client with `--client` or `GOG_CLIENT`.

```
gog --client work auth credentials set ~/Downloads/work-client.json
gog --client work auth add you@company.com
gog --client work gmail search "is:unread"
```

`gog` uses the first match in this order.

1) `--client` / `GOG_CLIENT` override
2) `account_clients` map in config
3) `client_domains` map in config
4) Credentials file named after the email domain (e.g. `credentials-example.com.json`)
5) `default`

## Domain auto-map

Map a domain when storing the client credentials.

```
gog --client work auth credentials set ~/Downloads/work.json --domain example.com
```

This writes `client_domains` into `config.json` so any `@example.com` account selects the `work` client.

## Token errors

Command errors, per-item results, backup diagnostics, `auth list --check`, `auth doctor --check`, and watch/verbose error logs omit OAuth provider descriptions, URLs, and response bodies. Recognized errors retain their code and recovery steps. For `invalid_grant`, reauthorize the same account and client with `gog --client <client> auth add <email>`, preserving the services and scopes shown by `gog auth list --json`.

Automatic reauthorization keeps the command runtime and OAuth client dependencies
when recovering from an expired or revoked token, so it can open the authorization
flow and retry the original request. It keeps the stored scope selection. For read-only service
presets, Drive file or read-only access, and limited Gmail or Photos access,
gog requests only the saved scopes. This also applies when other services have
write access. A complete grant for the same service takes precedence over
a read-only scope included alongside it.

## Listing stored credentials

```
gog auth credentials list
```

Shows stored credential files plus any configured domain mappings.

## Config example

```
{
  keyring_backend: "auto",
  account_clients: {
    "you@company.com": "work",
  },
  client_domains: {
    "example.com": "work",
  },
}
```

## Migration notes

- Legacy `token:<email>` entries are copied to `token:default:<email>` the first time they are read.
- Legacy `default_account` is still respected for the default client.
- Browser, manual, remote, and account-manager authorization use S256 PKCE.
  Manual state includes a short-lived verifier under the active `gog` config
  directory. Keep the same `GOG_HOME` and `--client` between remote steps.
- Manual or remote authorization started before v0.24.0 cannot be completed
  after upgrading. Run step 1 again to generate a PKCE-bound URL.

## Quota project

This selects request quota/billing attribution; it does not switch the Google
login, grant IAM access, enable an API, or change a project's billing setup.

Some Google APIs reject ADC or direct access tokens when they cannot identify
a quota project, even if the API is enabled in a project you control. Set
`--quota-project <project-id>` or `GOG_QUOTA_PROJECT` to send that project in
the `X-Goog-User-Project` header on authenticated Google API requests:

```bash
GOG_AUTH_MODE=adc gog --readonly --quota-project my-project calendar events
GOG_AUTH_MODE=adc GOG_QUOTA_PROJECT=my-project gog --readonly calendar events
```

The flag takes precedence over `GOG_QUOTA_PROJECT`. When both are unset, gog
adds no quota-project header and existing authentication behavior is unchanged.
`GOOGLE_CLOUD_QUOTA_PROJECT` and an ADC file's `quota_project_id` do not activate
this setting; configure the flag or gog-specific variable explicitly.

The setting applies to stored OAuth, direct-token, ADC, and delegated
service-account clients. A request's existing `X-Goog-User-Project` header takes
precedence. Gmail watch request clients and MCP commands retain the selected
project. API-key-only requests are unchanged.

The target API must be enabled on the project, and the authenticated principal
needs `serviceusage.services.use` there, such as through
`roles/serviceusage.serviceUsageConsumer`. See Google's
[quota-project requirements](https://docs.cloud.google.com/docs/quotas/set-quota-project).
This option does not grant IAM permissions or OAuth scopes, enable APIs, or
configure billing. Credentials still need the command's API scopes; for example,
ADC Calendar credentials need an appropriate Calendar scope independently of the
quota project.

## Gmail mailbox access

To manage labels and drafts without requesting the two Gmail settings scopes,
use the `modify` preset. Preview the requested scopes offline with this command.

```bash
gog auth add user@example.org --services gmail --gmail-scope modify --dry-run --json
```

Omit `--dry-run` to authorize. The preset requests `gmail.modify` plus identity
scopes. It disables merging prior grants during authorization and automatic
reauthorization. Google allows sending mail with `gmail.modify`. Use
`--gmail-no-send` on gog commands to block sends locally. The flag does not
restrict what another client can do with the same token.

## Workspace service accounts

Workspace Admin, group, org-unit, and Keep automation commonly run through a
service-account key with domain-wide delegation. Store the key for the
Workspace admin identity you want to impersonate:

```
gog auth service-account set admin@example.com --key ~/Downloads/service-account.json
gog auth service-account status admin@example.com
```

For a least-privilege Gmail DWD grant, persist the matching preset when registering
the key (also supported with `--keyring`):

```bash
gog auth service-account set sender@example.com --key service-account.json \
  --gmail-scope send --dwd-scopes https://www.googleapis.com/auth/gmail.send
gog auth service-account status sender@example.com --json
```

`--gmail-scope` accepts `full`, `readonly`, `send`, `read-send`, or `modify`, with the same
Gmail scope sets as `auth add`. Gmail token exchanges use that exact stored set;
other services keep their existing scopes. Keys without a preset retain the
previous full Gmail scope set. Re-register with `--gmail-scope full` to restore it.
The preset stays with the managed key during file/keyring migration; when using
the original unmodified key file, repeat `--gmail-scope`. Status reports `gmail_scope` and `gmail_scopes`. Limited grants intentionally cannot run
operations needing other Gmail permissions; ordinary sends tolerate a failed
send-as lookup, while explicit signature/alias operations still require settings
permissions.

Optional `--dwd-scopes` checks that the comma-separated scope list copied from the
Workspace Admin console contains every scope in the selected Gmail preset before
saving. This is local validation, not a call to Google or proof that DWD is enabled.
The Workspace administrator must authorize the service account's client ID with
those scopes; propagation and actual delegation still require a live token exchange.

File storage remains the default, and existing service-account key files keep
working. To migrate a configured account to the keyring, pass its original JSON
key file (or the currently stored key file) and add `--keyring`:

```bash
gog auth service-account set admin@example.com --key ~/Downloads/service-account.json --keyring
gog auth service-account status admin@example.com
```

This uses the same configured keyring backend as OAuth secrets. The managed
service-account file becomes a reference; the key itself goes into the keyring.
The generic legacy managed key file is removed after the reference is saved.
Unmanaged input files and separately configured Keep-specific key files are left
untouched. Secure or remove those copies yourself after verifying the migration.
Keyring access is required whenever the account is used, including by Keep.

To return to file storage, run `set` with the original JSON key and omit
`--keyring`. This also removes the old keyring entry. `unset` removes the managed
reference and its keyring entry. Before using an older gog version or moving to
another machine, restore file storage or provide the original key again; copying
a reference file alone does not migrate its keyring entry. Keep a secure recovery
copy of the original key until the migration is verified.

Cloud Identity Groups commands use the same Workspace service-account setup.
Include `https://www.googleapis.com/auth/cloud-identity.groups.readonly` in
domain-wide delegation, then run:

```bash
gog --account admin@example.com groups list
gog --account admin@example.com groups members engineering@example.com
gog --account admin@example.com calendar team engineering@example.com
```

Explicit `--access-token` and `GOG_AUTH_MODE=adc` auth remain available for
advanced environments. `groups list` and Groups backups also require
`--account <workspace-email>` because their transitive membership searches
need the Workspace identity; `groups members` can use the active principal
without that flag. `calendar team` shares the same Groups auth boundary.
Stored user OAuth tokens are not used for these Cloud Identity lookups.

Then run Admin SDK commands with that account:

```
gog --account admin@example.com admin users create ada@example.com \
  --first-name Ada \
  --last-name Lovelace \
  --change-password
```

See [Workspace Admin](workspace-admin.md) for user creation, organizational
units, cleanup, and group examples.
