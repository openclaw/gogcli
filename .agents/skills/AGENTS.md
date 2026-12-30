# Shared Maintainer Skills

Before running Crabbox proof, install the
[pinned Crabbox skill](https://github.com/openclaw/crabbox/blob/6b3bbea1b6b999e440c5f945280e2a58841602f9/skills/crabbox/SKILL.md)
with GitHub CLI.

```sh
gh skill install openclaw/crabbox skills/crabbox --pin 6b3bbea1b6b999e440c5f945280e2a58841602f9 --dir "$HOME/.agents/skills"
```

Use the agent's configured skills directory with `--dir` if it differs from the
example. Review any existing `crabbox` installation before replacing it.

Read the complete installed `~/.agents/skills/crabbox/SKILL.md`, or the copy in
the configured directory, and its required references before use. If the skill
is missing, report that prerequisite.

Repository test, platform, live-access, and approval rules still apply. Installing
a skill grants no credentials or authority to run remote or live operations.
Follow the [source comment rules](../../AGENTS.md#source-comments) for repository-owned tooling.
Send shared Crabbox workflow changes to [openclaw/crabbox](https://github.com/openclaw/crabbox).
