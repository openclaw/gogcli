# Shared Maintainer Skills

Crabbox is maintained in [openclaw/agent-skills](https://github.com/openclaw/agent-skills).
Maintainers must install the shared skill before running Crabbox proof. From a
retained checkout of that catalog:

```sh
python3 scripts/install-skills crabbox
```

On Windows, use `python`; add `--mode copy` when symlinks are unavailable.
Existing skill destinations are skipped; review them before explicit replacement.

Read the complete installed `~/.agents/skills/crabbox/SKILL.md` and its required
references before use. Honor an alternate installation location configured by
the operator. If the skill is missing, report that prerequisite.

Repository test, platform, live-access, and approval rules still apply. Installing
a skill grants no credentials or authority to run remote or live operations.
Follow the [source comment rules](../../AGENTS.md#source-comments) for repository-owned tooling.
Keep shared workflow changes in the catalog, rather than copying them here.
