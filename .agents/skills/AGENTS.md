# Shared Maintainer Skills

Install the [shared Crabbox maintainer skill](https://github.com/openclaw/agent-skills/tree/main/skills/crabbox)
before running Crabbox proof. From a retained checkout of `openclaw/agent-skills`,
run the installer with Node.js.

```sh
node scripts/install-skills.cjs crabbox
```

Add `--mode copy` when symlinks are unavailable on your platform.
Existing skill destinations are skipped; review them before explicit replacement.

Read the complete installed `~/.agents/skills/crabbox/SKILL.md` and its required
references before use. Honor an alternate installation location configured by
the operator. If the skill is missing, report that prerequisite.

Repository test, platform, live-access, and approval rules still apply. Installing
a skill grants no credentials or authority to run remote or live operations.
Follow the [source comment rules](../../AGENTS.md#source-comments) for repository-owned tooling.
Keep shared workflow changes in the catalog, rather than copying them here.
