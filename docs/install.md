# Install

`gog` ships as a single binary. The visible version is injected at build time:
release builds use the tag, while local builds use `git describe`.

## Homebrew (macOS, Linux)

Prebuilt macOS binaries require macOS 15 or later on both Apple Silicon and Intel.

```bash
brew install openclaw/tap/gogcli
gog --version
```

Homebrew 7 may ask you to trust a third-party formula. Review the
[OpenClaw tap](https://github.com/openclaw/homebrew-tap) before accepting.
For a noninteractive install, `brew trust --formula openclaw/tap/gogcli`
limits trust to this formula.

Maintainers can verify the installed formula with these commands.

```bash
brew test openclaw/tap/gogcli
gog --version
```

## Docker / GHCR

The separate Docker workflow publishes a non-root GitHub Container Registry
image. Tags created by the unified release workflow do not trigger it
automatically; maintainers [dispatch Docker after release publication](RELEASING.md#docker-closeout).
Once the Docker workflow succeeds:

```bash
docker run --rm ghcr.io/openclaw/gogcli:latest version
docker run --rm ghcr.io/openclaw/gogcli:v0.50.0 version
```

Authenticated container runs should mount a persistent `GOG_HOME` directory and
use the encrypted file keyring:

```bash
docker volume create gogcli-state

docker run --rm -it \
  -e GOG_HOME=/persist/gogcli \
  -e GOG_KEYRING_BACKEND=file \
  -e GOG_KEYRING_PASSWORD \
  -v gogcli-state:/persist/gogcli \
  ghcr.io/openclaw/gogcli:latest \
  auth add you@gmail.com --services gmail,calendar,drive
```

The image pre-creates `/persist/gogcli` owned by its non-root `gog` user
(uid 10001), and Docker seeds an empty named volume from the image, so the
volume is writable on the first run. Two cases keep their existing ownership
and need a one-time fix before authenticating: a bind-mounted host directory,
and a non-empty volume that was first used with an image older than this
change. Give the whole tree to the runtime user (swap in `-v /path/on/host:/persist/gogcli`
for a bind mount):

```bash
docker run --rm --user 0 --entrypoint chown \
  -v gogcli-state:/persist/gogcli \
  ghcr.io/openclaw/gogcli:latest -R 10001:10001 /persist/gogcli
```

Keep `GOG_KEYRING_PASSWORD` in the shell session or your CI secret store. Do
not bake it into images, scripts, or checked-in profiles.
See [Paths and State](paths.md) for `GOG_HOME`, per-kind `GOG_*_DIR`
overrides, and legacy path compatibility.

## Headless agents and systemd

For headless agents, configure `gog` with the encrypted file keyring and pass
the same environment to the process that will actually invoke `gog`. A command
working in your login shell only proves that shell has the password; it does
not prove a systemd service, gateway, or agent subprocess inherited it.

Use this as the minimum runtime environment:

```ini
Environment=GOG_KEYRING_BACKEND=file
Environment=GOG_KEYRING_PASSWORD=replace-with-secret-manager-injection
Environment=GOG_HOME=/var/lib/gogcli
Environment=HOME=/home/openclaw
```

Then reload and restart the service before testing the OAuth-backed file-keyring
setup from the same entrypoint the agent uses:

```bash
systemctl --user daemon-reload
systemctl --user restart openclaw-gateway.service

systemctl --user show openclaw-gateway.service \
  --property=Environment

openclaw agent --agent main --message \
  'Run: doctor_json="$(gog --no-input --json auth doctor --check)" &&
  printf "%s\n" "$doctor_json" | jq -se "length == 1 and .[0].status == \"ok\"" >/dev/null &&
  gog gmail search "newer_than:1d" --max 1 --json'
```

If the shell command succeeds but the agent still reports `keyring.password`,
fix the agent or service environment first. Re-authenticating usually does not
help when `gog auth doctor --check` already shows readable tokens in the shell.
The JSON predicate is required for gating: `auth doctor` exits successfully
when it emits a diagnostic report, even if that report has failed checks.
For service accounts, Application Default Credentials, or `GOG_ACCESS_TOKEN`,
use a least-privilege service read instead; doctor does not validate those
authentication routes.

## Windows

Download the matching ZIP from the
[latest release](https://github.com/openclaw/gogcli/releases):

- `gogcli_<version>_windows_amd64.zip`
- `gogcli_<version>_windows_arm64.zip`

Extract `gog.exe` and put its directory on `PATH`.

## GitHub releases (raw binaries)

Release assets are uploaded by GoReleaser:

- `gogcli_<version>_darwin_amd64.tar.gz`
- `gogcli_<version>_darwin_arm64.tar.gz`
- `gogcli_<version>_linux_amd64.tar.gz`
- `gogcli_<version>_linux_arm64.tar.gz`
- `gogcli_<version>_windows_amd64.zip`
- `gogcli_<version>_windows_arm64.zip`
- `checksums.txt`

Browse the [releases page](https://github.com/openclaw/gogcli/releases) for
the latest tag and the full asset list.

## Build from source

```bash
git clone https://github.com/openclaw/gogcli.git
cd gogcli
make
./bin/gog --version
```

Source builds require at least the `go` version declared in `go.mod` (Go 1.26.0). The `toolchain` directive recommends Go 1.27.5 for normal builds and CI; Docker uses the same preferred toolchain. Environments with `GOTOOLCHAIN=local`, including CodeQL default setup, can use their installed Go 1.26 toolchain; CI tests that minimum series on Go 1.26.12.

## Safety-profile binaries

When `gog` is going to be invoked by an agent, sandbox, or other caller that
should not be able to broaden its own permissions, build a safety-profile
binary instead of the default one. See [Safety Profiles](safety-profiles.md).

```bash
./build-safe.sh safety-profiles/agent-safe.yaml -o bin/gog-agent-safe
./build-safe.sh safety-profiles/readonly.yaml   -o bin/gog-readonly
```

## Verify the install

```bash
gog --version
gog auth keyring         # report current keyring backend
gog --help               # discover top-level commands
```

After running [`gog auth credentials`](commands/gog-auth-credentials.md) and
[`gog auth add`](commands/gog-auth-add.md), `gog auth doctor --check` reports
keyring health, refresh-token validity, and Workspace-specific failure modes.

## Updating

- **Homebrew:** `brew upgrade openclaw/tap/gogcli`.
- **Docker:** pull a new tag (`ghcr.io/openclaw/gogcli:vX.Y.Z`).
- **GitHub release archives:** download the new tarball/ZIP and replace the
  binary.
- **Source builds:** `git pull && make` — the version string comes from
  `git describe`.

Refresh tokens and OAuth clients are forward-compatible across point releases;
no migration step is required for normal upgrades.

## Related command pages

- [`gog version`](commands/gog-version.md)
- [`gog auth keyring`](commands/gog-auth-keyring.md)
- [`gog auth credentials`](commands/gog-auth-credentials.md)
- [`gog auth add`](commands/gog-auth-add.md)
- [`gog auth doctor`](commands/gog-auth-doctor.md)
