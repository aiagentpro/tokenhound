# ADR 0005: The Claude Code session-end scan runs on SessionEnd and reports on stderr

Status: accepted

## Context

The PreToolUse hook (ADR 0004) sees only the content of a proposed tool call. Keys the
agent reads into its context, keys pasted into a prompt and warned keys the user saves
with "don't ask again" still land in Claude Code's settings files and in the
session's transcript. TokenHound should report them once, soon after the session,
without slowing the session down and without reading anything but that session's
Claude Code files.

Claude Code offers two candidate events:

- `Stop` fires after every response of the agent, many times per session.
- `SessionEnd` fires once, when the session ends. Its payload carries `session_id`,
  `transcript_path`, `cwd`, `hook_event_name: "SessionEnd"` and `reason`, one of
  `clear`, `resume`, `logout`, `prompt_input_exit` or `other`.

Checked against the Claude Code hooks documentation and CHANGELOG at version 2.1.327
(18 Nov 2026).

## Decision

- The scan is a `SessionEnd` hook, not a `Stop` hook: one scan per session, after the
  transcript is complete. `tokenhound hook install --claude-code` adds it as a
  matcherless group running `<tokenhound> hook run --agent claude-code --event
  session-end`; `--no-session-scan` leaves it out.
- SessionEnd hooks have no decision control and Claude Code discards their JSON output
  (a `systemMessage` is not shown). The hook therefore writes nothing to stdout,
  always exits 0 and prints its notice (at most two lines) on stderr. The durable
  channel is `last-session-findings.json` under `<user config dir>/tokenhound/state/`:
  bare `tokenhound` and `tokenhound agents` add "N new keys found after your last
  Claude Code session" to their meta line until the keys are fixed
  (`tokenhound fix <id>`) or no longer found.
- Claude Code gives a SessionEnd hook 1.5 seconds unless the hook sets a longer
  `timeout`. The installed hook sets `"timeout": 10`; the run itself returns within 5
  seconds (verification deadline 3 s, scan timeout 4 s, a backstop at 4.7 s).
- Only these files are read: `~/.claude/settings.json`, `~/.claude/settings.local.json`,
  `~/.claude.json`, `<cwd>/.claude/settings.local.json`, `<cwd>/.claude/settings.json`
  and the session's transcript when it is a `.jsonl` file under
  `~/.claude/projects/` (symlinks resolved). The scan goes through the public API
  (`tokenhound.SurfaceFiles`), never the engine.
- Only keys new since the last run are reported: a user-tier baseline v1 file,
  `claude-code-baseline.json`, holds every key the hook has seen (previous union
  current, so a partial scan never re-reports a key).
- Configuration comes from the user config file and `TOKENHOUND_*` only. No project
  `tokenhound.yaml`, ignore file or baseline is read, so a repository cannot turn the
  scan or verification off. `hook.session_scan: false` in the user config turns it
  off.

## Consequences

- A notice on stderr may not be visible in every Claude Code front end; the meta-line
  reminder on the next `tokenhound` or `tokenhound agents` is the reliable channel.
- A complete `tokenhound agents` or bare `tokenhound` scan drops from the reminder
  only keys stored with a home location (`~/...`), which both always scan. A key found
  in a project file of the session (for example `.claude/settings.local.json`) stays
  until `tokenhound fix <id>` removes it, because those scans may not read that
  project. A scan with a `timeout`, `file_too_large`, `read_failed`,
  `file_unreadable` or `surface_parse_failed` warning drops nothing.
- Failures never block or delay the session: each is one stderr line
  `TokenHound session scan warning: <code>.` and a code in the state file.
- Re-check the event, payload fields, output handling and timeout when Claude Code
  changes its hook protocol, and update the version above.
