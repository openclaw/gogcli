# Shared Maintainer Skills

Install the [shared Crabbox maintainer skill](https://github.com/openclaw/agent-skills/tree/main/skills/crabbox)
before running Crabbox proof. Use a retained checkout of `openclaw/agent-skills`
v0.10.0 or later and run the installer with Node.js.

```sh
node scripts/install-skills.cjs crabbox
```

If the Node.js entrypoint is missing from an unpinned checkout, update it or
use a fresh checkout of the current catalog. For a catalog pinned through
v0.9.1, run `python3 scripts/install-skills crabbox` (`python` on Windows).
See the [pinned-source installation instructions](https://github.com/openclaw/agent-skills/blob/main/docs/RELEASING.md#installing-a-pinned-source).

Add `--mode copy` when symlinks are unavailable on your platform.
Existing skill destinations are skipped; review them before explicit replacement.

Read the complete installed `~/.agents/skills/crabbox/SKILL.md` and its required
references before use. Honor an alternate installation location configured by
the operator. If the skill is missing, report that prerequisite.

Repository test, platform, live-access, and approval rules still apply. Installing
a skill grants no credentials or authority to run remote or live operations.
Follow the [source comment rules](../../AGENTS.md#source-comments) for repository-owned tooling.
Keep shared workflow changes in the catalog, rather than copying them here.
