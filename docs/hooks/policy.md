# Agent hook policy

`tokenhound hook run --agent claude-code` checks one proposed tool call of a coding
agent for AI keys before it runs. It reads the agent's hook payload on standard input,
scans only the proposed content and answers in the agent's hook protocol.

Install it in Claude Code with `tokenhound hook install --claude-code` and remove it
with `tokenhound hook uninstall --claude-code`; see `claude-code.md`.

## What is scanned

Only the content the call would run or write:

| Tool | Content | Named in messages as |
|------|---------|----------------------|
| `Bash` | `tool_input.command` | Bash command |
| `Write` | `tool_input.content` | file write |
| `Edit` | `tool_input.new_string` | file edit |
| `MultiEdit` | every `tool_input.edits[].new_string` | file edit |
| `NotebookEdit` | `tool_input.new_source` | file edit |
| `mcp__*` | every string value of `tool_input`, walked recursively (keys excluded) | MCP call |

Every other tool (`Read`, `Glob`, ...) is allowed silently without a scan. The hook
never reads the transcript, history, the files the call names or the working
directory's files. The content is scanned through the public `tokenhound.Scan` API as
one `Reader` source with target kind `stdin` and id `hook:claude-code`.

## Decisions

| Finding (unsuppressed) | `hook.mode: block` (default) | `hook.mode: warn` |
|------------------------|------------------------------|-------------------|
| `live` | block | warn |
| unverified (`not-verified`, `unknown`, `rate-limited`), confidence `high` | block | warn |
| unverified, confidence `medium` or `low` | warn | warn |
| `dead` | warn | warn |

- Suppressed findings (ignore file, baseline, test marker) are silent.
- Inline `tokenhound:allow` in proposed content is not honoured.
- Verification stops 3 seconds after the scan starts. A key not verified by then is
  `unknown` with `status_reason: deadline`, and the table applies.
- With several findings, the message names the most severe one (block before warn,
  live first, then Report order) and adds `(+N more)`.

Messages are one line, name the tool kind, show only the redacted key and suggest the
provider's environment variable, for example:

```
Blocked: this Bash command contains a live OpenAI key (sk-pro...a1b2 (51)). Use $OPENAI_API_KEY instead and keep the key in your shell env or a secret manager.
```

## Claude Code protocol

The hook always exits 0 and writes at most one JSON line on stdout.

- Block: `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"<message>"}}`
- Warn: `{"systemMessage":"Warning: ..."}` (no decision: the permission prompt still
  appears)
- Clean: no output

The hook never answers `allow`. An unknown or missing `--agent` is a usage error
(exit 2). See `docs/adr/0004-pretooluse-runs-before-permission-prompt.md`.

## Configuration

| Key | Values | Flag | Environment |
|-----|--------|------|-------------|
| `hook.mode` | `block` (default), `warn` | `--mode` | `TOKENHOUND_HOOK_MODE` |
| `hook.on_error` | `warn-allow` (default), `block` | `--on-error` | `TOKENHOUND_HOOK_ON_ERROR` |

Both are honoured only from the user tier: flags, environment and the user config file
`<user config dir>/tokenhound/config.yaml`. A project `tokenhound.yaml` cannot set
them; its `hook.*` keys are ignored and each prints one stderr line such as
`TokenHound hook warning: untrusted_config_key (hook.mode)`. The project ignore file and
baseline (at the agent's working directory) still apply.

## Internal failures

When the hook cannot decide, it follows `hook.on_error`:

| Code | Cause |
|------|-------|
| `payload_invalid` | the payload is not a PreToolUse payload |
| `config_invalid` | the user config, an environment value or a hook flag is invalid |
| `internal_panic` | the hook panicked |
| `scan_failed` | the scan failed, did not finish within about 3.4 s, or skipped part of the content (for example over `limits.max_file_bytes`) |

`warn-allow` answers `{"systemMessage":"TokenHound hook error: config invalid (config_invalid). Tool call allowed."}`;
`block` denies with `TokenHound hook error: ... (code). Tool call blocked.` The message
carries the code only, never error text. When the config is invalid, `on_error` comes
from `--on-error`, else `TOKENHOUND_HOOK_ON_ERROR`, else `warn-allow`. See
`docs/adr/0003-hook-block-by-default-and-warn-allow.md`.

## What the hook prevents and what it does not

It prevents live and high-confidence keys in Bash commands, file writes, edits,
notebook edits and MCP calls from running or being written, and keeps a blocked command
from being saved to Claude Code's "don't ask again" allowlist.

It does not see:

- keys the agent reads into its context (for example by opening a `.env` file);
- keys pasted into a prompt;
- warned keys (dead or lower-confidence) that the user lets through, including with
  "don't ask again";
- anything with `hook.mode: warn`, which only warns.

The session-end scan reports keys like these after the session, when they end up in
Claude Code's settings files or the session's transcript: see "Session-end scan"
below and `docs/adr/0005-claude-code-session-end-hook.md`. It reports; it does not
prevent. README and launch copy must not claim more than this section.

## Session-end scan

`tokenhound hook install --claude-code` also adds a `SessionEnd` hook that runs
`tokenhound hook run --agent claude-code --event session-end` once when a Claude Code
session ends (`--no-session-scan` leaves it out). It scans only:

- `~/.claude/settings.json`, `~/.claude/settings.local.json` and `~/.claude.json`;
- `.claude/settings.local.json` and `.claude/settings.json` under the session's
  working directory;
- the session's own transcript, when it is a `.jsonl` file under
  `~/.claude/projects/` (otherwise it is skipped with `transcript_outside_surface`).

Keys new since the last run are printed on stderr in at most two lines, for example:

```
TokenHound: 1 new live OpenAI key in .claude/settings.local.json:14 (sk-pro...a1b2 (51)). Run: tokenhound fix th_3f9a1c2e7b6d4a10
```

They are recorded, redacted, in `<user config dir>/tokenhound/state/`, and bare
`tokenhound` and `tokenhound agents` then add
`N new keys found after your last Claude Code session` to their meta line until the
keys are fixed or gone. The run reads only the user config file and `TOKENHOUND_*`
(a project `tokenhound.yaml` is not read), writes nothing to stdout, returns within 5
seconds and always exits 0. `hook.session_scan: false` in the user config turns it
off. Details are in `claude-code.md`.
