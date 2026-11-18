# Agent skill

[`skills/tokenhound/SKILL.md`](../skills/tokenhound/SKILL.md) is an
[Agent Skill](https://agentskills.io) that teaches a coding agent to find, explain and
contain leaked AI keys with TokenHound, without ever seeing a key. The agent loads it
when you ask it to scan for secrets, check for leaked keys or walk through key
rotation.

Without the skill, an agent asked to "scan for secrets" tends to open `.env` files,
agent config or transcripts itself. That puts every key it reads into its context, its
transcript and the model provider's logs. With the skill, it calls TokenHound instead
and works only with redacted keys.

## What the skill does

1. Chooses how to call TokenHound: the [MCP server](mcp.md) tools (`scan`,
   `verify_status`, `fix_plan`, `report`) when they are present, else the `tokenhound`
   binary on `PATH`, else `npx tokenhound`. CLI commands always carry `--format json`.
2. Scans and reports: the headline sentence first (for example
   "2 live keys, $3,100 a day at risk, grade D"), then live keys in report order with
   provider, redacted key, dollars a day and first location, then unverified
   (not-verified, unknown, rate-limited) and dead keys in one line each.
3. Walks through each live key's fix plan in order: open the revoke link, create a
   replacement, update every listed location to read an environment variable, purge
   history, check usage, and ScopeKeeper last.
4. After you say the key is revoked, scans again and confirms the finding is dead.
5. Ends by offering the pre-tool hook for your agent.

## Safety rules

The skill tells the agent to:

- never print, paste, echo or quote a key, and never ask you for one;
- never open a finding's file just to show the key, and show keys only in their
  redacted form (`sk-pro...a1b2 (51)`);
- never open `.env` files, agent config, shell history or transcript files to look for
  keys, and call TokenHound instead;
- never revoke a key itself (you revoke it on the provider's page; TokenHound never
  revokes either);
- ask for your explicit confirmation before running any `git filter-repo` command.

`make skill-lint` checks the skill against the binary: every `tokenhound` command and
flag it names exists, every MCP tool it names is served by `tokenhound mcp`, and the
file holds only ASCII, no dash or ellipsis characters and nothing TokenHound detects as
a key.

## Install

The skill is one file. Copy the `skills/tokenhound` directory (with its `SKILL.md`)
into the skills directory your agent reads.

### Claude Code

For every project (user skill):

```sh
mkdir -p ~/.claude/skills/tokenhound
cp skills/tokenhound/SKILL.md ~/.claude/skills/tokenhound/SKILL.md
```

For one repository (project skill, shared through git): copy it to
`.claude/skills/tokenhound/SKILL.md` in that repository.

### Codex

Codex reads skills from `.agents/skills` directories: `~/.agents/skills` for every
project, and `.agents/skills` in the directory you start Codex in and in each parent
up to the repository root.

```sh
mkdir -p ~/.agents/skills/tokenhound
cp skills/tokenhound/SKILL.md ~/.agents/skills/tokenhound/SKILL.md
```

For one repository, copy it to `.agents/skills/tokenhound/SKILL.md` there.

### Cursor

Cursor reads skills from `.cursor/skills/` or `.agents/skills/` in a project and from
`~/.cursor/skills/` or `~/.agents/skills/` for every project. It also reads the Claude
Code and Codex skill directories, so a copy installed for either of them works in
Cursor too.

```sh
mkdir -p ~/.cursor/skills/tokenhound
cp skills/tokenhound/SKILL.md ~/.cursor/skills/tokenhound/SKILL.md
```

## Add the MCP server too

The skill works with the CLI alone, but the MCP server is the better path: the agent
calls tools that return only redacted keys, and the server keeps the last scan in
memory for `verify_status`, `fix_plan` and `report`. See [MCP server](mcp.md) for the
install snippet of each agent.

## The pre-tool hook

The skill ends by offering `tokenhound hook install --claude-code`, which installs the
Claude Code pre-tool hook that blocks live keys in commands, file writes and MCP calls
before they run. The install command ships with a later release; the skill offers it
only "if your TokenHound version has it".
