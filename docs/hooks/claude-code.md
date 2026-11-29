# Claude Code hook

TokenHound runs as a Claude Code `PreToolUse` hook: before each Bash command, file
write, edit, notebook edit and MCP call, `tokenhound hook run --agent claude-code`
checks the proposed content for AI keys and blocks live and high-confidence keys. A
second, `SessionEnd` hook scans the session's Claude Code settings and transcript when
the session ends, for keys the pre-tool hook cannot see (see "Session-end scan"
below). See `policy.md` for what is blocked, what warns, and what the hooks do not
see.

```sh
tokenhound hook install --claude-code
```

## What install writes

Install adds two hook groups to `~/.claude/settings.json` (your user settings, used
in every project; `$CLAUDE_CONFIG_DIR/settings.json` when
[CLAUDE_CONFIG_DIR](#claude_config_dir) is set):

```json
{
  "hooks": {
    "PreToolUse": [
      {
        "matcher": "Bash|Write|Edit|MultiEdit|NotebookEdit|mcp__.*",
        "hooks": [
          {
            "type": "command",
            "command": "/usr/local/bin/tokenhound hook run --agent claude-code"
          }
        ]
      }
    ],
    "SessionEnd": [
      {
        "hooks": [
          {
            "type": "command",
            "command": "/usr/local/bin/tokenhound hook run --agent claude-code --event session-end",
            "timeout": 10
          }
        ]
      }
    ]
  }
}
```

The groups are appended to `hooks.PreToolUse` and `hooks.SessionEnd`. The SessionEnd
group has no matcher; its `"timeout": 10` raises Claude Code's 1.5 second default for
SessionEnd hooks (the run itself ends within 5 seconds). `--no-session-scan` installs
the PreToolUse hook only and leaves an existing SessionEnd hook as it is. Every other key, hook group, hook and
value stays where it is, in the same order and with the same bytes: numbers, string
escapes, the file's indent (spaces or tabs), CRLF or LF line endings and a missing or
present final newline are all kept. Only the lists and objects on the path to the new
group are written out again, in the file's own indent.

The write is atomic (a temporary file in the same directory, then a rename). When the
settings file is a symlink, the file it points to is written and the link stays. An
existing file keeps its mode; a new file is created `0600` in a `~/.claude` directory
created `0700`.

```
$ tokenhound hook install --claude-code
Updated ~/.claude/settings.json: added the PreToolUse hook that checks Bash, Write, Edit, MultiEdit, NotebookEdit and MCP calls for AI keys; added the SessionEnd hook that scans Claude Code settings and this session's transcript for new AI keys when a session ends.
Undo: tokenhound hook uninstall --claude-code
$ tokenhound hook install --claude-code
Already installed: ~/.claude/settings.json runs tokenhound hook run --agent claude-code before each tool call.
Already installed: ~/.claude/settings.json runs tokenhound hook run --agent claude-code --event session-end when a Claude Code session ends.
```

The first line says `Wrote` when the settings file did not exist yet. Running install
again changes nothing and does not touch the file. A TokenHound hook whose command
points at another binary (you moved or reinstalled tokenhound) is rewritten in place
(`updated the PreToolUse hook command`), a SessionEnd hook with another timeout gets
`"timeout": 10` back (`updated the SessionEnd hook timeout`), and duplicate
TokenHound hooks are removed.

A PreToolUse hook is TokenHound's when its command is any program followed by
` hook run --agent claude-code`; a SessionEnd hook when it ends with
` hook run --agent claude-code --event session-end`. Hooks that do not end that way
are never touched.

## Which program the hook runs

1. `--command <program>` is used as it is, for example
   `tokenhound hook install --claude-code --command "npx tokenhound"`.
2. Otherwise the hook runs the binary you ran install with, by its absolute path
   (symlinks resolved). When a `tokenhound` on your PATH is a link to that same file
   (Homebrew, asdf, mise, nix), the PATH entry is used instead, so the hook survives
   an upgrade that moves the versioned binary. A path with spaces or shell
   characters is double-quoted.
3. When that binary sits in a package runner cache (`npx`, `pnpm dlx`, `bunx`, `uvx`,
   `pipx run`, `go run`), which can be deleted at any time, the hook runs the first `tokenhound` on
   your PATH outside those caches instead.
4. If there is none and the binary came from an `npx` or `uvx` cache, the hook runs
   `npx tokenhound` or `uvx tokenhound`, so `npx tokenhound hook install --claude-code`
   works without `--command`, and install prints
   `The hook runs tokenhound through its package runner: npx tokenhound (pass --command to change it)`.
5. Otherwise the hook runs the bare name `tokenhound` and install prints
   `Warning: tokenhound is not on PATH; install it so the hook keeps working`.

The cache paths recognised are those containing `/_npx/`, `/pnpm/dlx/`, `/bunx-`,
`/pipx/.cache/`, `/.cache/uv/`, `/uv/cache/`, `/uv/archive-v` or `/go-build<digits>/`
(any case, either slash).

## Project settings

```sh
tokenhound hook install --claude-code --project
```

writes `.claude/settings.json` at the top of the current git repository instead
(creating `.claude/` with mode `0755`), so everyone who uses Claude Code in the repo
gets the hook. The output names it `.claude/settings.json (project settings in this
repo)` and the undo line is `tokenhound hook uninstall --claude-code --project`.
Outside a repository it prints `Not in a git repo: no Claude Code project hook
installed.` and exits 2. A project hook usually wants a program every teammate has, so
consider `--command tokenhound` or `--command "npx tokenhound"`.

## CLAUDE_CONFIG_DIR

Claude Code reads its user configuration from the directory `CLAUDE_CONFIG_DIR`
names, when it is set. Its documentation
([Explore the .claude directory](https://code.claude.com/docs/en/claude-directory))
says every `~/.claude` path moves under that directory, and `~/.claude.json` with it.
TokenHound resolves the same way:

| Without `CLAUDE_CONFIG_DIR` | With `CLAUDE_CONFIG_DIR=/x/claude` |
| --- | --- |
| `~/.claude/settings.json` | `/x/claude/settings.json` |
| `~/.claude/settings.local.json` | `/x/claude/settings.local.json` |
| `~/.claude.json` | `/x/claude/.claude.json` |
| `~/.claude/projects/**/*.jsonl` | `/x/claude/projects/**/*.jsonl` |

Project files (`.claude/settings.json` and `.claude/settings.local.json` in a
repository) do not move. With the variable set, `hook install --claude-code` and
`hook uninstall --claude-code` change `settings.json` in that directory and name the
real path in their output:

```
$ CLAUDE_CONFIG_DIR=/x/claude tokenhound hook install --claude-code
Wrote /x/claude/settings.json (from CLAUDE_CONFIG_DIR): added the PreToolUse hook that ...
Undo: tokenhound hook uninstall --claude-code
```

Run uninstall with the same `CLAUDE_CONFIG_DIR`. The session-end scan, `tokenhound`,
`scan` and `agents` read the moved files too; a finding there is located as
`$CLAUDE_CONFIG_DIR/settings.json` when the directory is outside your home directory
and as `~/...` when it is inside. A `CLAUDE_CONFIG_DIR` that is not an absolute path,
or one that exists but is not a readable directory, makes install and uninstall print
one line naming it and exit 2:

```
CLAUDE_CONFIG_DIR is not an absolute path (claude): set it to an absolute path, as Claude Code expects, then run again.
Cannot read CLAUDE_CONFIG_DIR /x/claude: not a readable directory. Fix it or unset CLAUDE_CONFIG_DIR, then run again.
```

Scans do not guess at a relative value: they read `~/.claude` and warn. `tokenhound`,
`scan` and `agents` add a `surface_parse_failed` warning with location
`CLAUDE_CONFIG_DIR` and detail `config_dir_relative` to the Report; the session-end
scan prints `TokenHound session scan warning: config_dir_relative.` and records the
code. Path rules for the machine scope
in `.tokenhound-ignore` start with `~/`, so they cannot name a file under a
`CLAUDE_CONFIG_DIR` outside home; ignore such a finding by its id instead.

## Claude Code not found

Install into the user settings checks that Claude Code is on this machine: a
`~/.claude` directory (the `CLAUDE_CONFIG_DIR` directory when it is set), or one of
the Claude Code files in the surface registry (`~/.claude.json`, settings,
transcripts, at their moved paths with `CLAUDE_CONFIG_DIR`). Without one it prints
`Claude Code not found: no hook installed.` and exits 2. `--force` installs anyway and
creates `~/.claude/` (or the `CLAUDE_CONFIG_DIR` directory). `--project` and uninstall
skip the check.

## Uninstall

```
$ tokenhound hook uninstall --claude-code
Removed the TokenHound PreToolUse hook from ~/.claude/settings.json.
Removed the TokenHound SessionEnd hook from ~/.claude/settings.json.
$ tokenhound hook uninstall --claude-code
Not installed: no TokenHound hook in ~/.claude/settings.json.
```

Uninstall removes only TokenHound's hooks, both of them (also after an install with
`--no-session-scan`). A group TokenHound shares with your own hook keeps your hook; a
group, the `hooks.PreToolUse` or `hooks.SessionEnd` list and the `hooks` object are
removed only when removing TokenHound's hook left them empty. After an install and an
uninstall the file is byte for byte what it was before. (A `hooks` object or event
list that was already empty before install is removed too, because uninstall cannot
tell it apart from one TokenHound created.) A missing settings file is `Not
installed`.

## A settings file TokenHound cannot change

When the settings file is not valid JSON, or its top level is not an object, `hooks` is
not an object or `hooks.PreToolUse` is not a list, install and uninstall change
nothing, print one line and exit 2:

```
Cannot change ~/.claude/settings.json: not valid JSON (line 3, column 5). Fix the file, then run again.
Cannot change ~/.claude/settings.json: hooks.PreToolUse is not a list. Fix the file, then run again.
```

The line names only the file and a position or a settings key, never the file's
content, which can hold keys. An empty or whitespace-only file counts as `{}`. A file
that cannot be written (for example a read-only directory) prints
`Error: could not write ~/.claude/settings.json` and exits 2, leaving the file as it
was.

## Session-end scan

When a Claude Code session ends, the SessionEnd hook runs
`tokenhound hook run --agent claude-code --event session-end` with the SessionEnd
payload (`session_id`, `transcript_path`, `cwd`, `reason`) on stdin. It scans only
`~/.claude/settings.json`, `~/.claude/settings.local.json`, `~/.claude.json`,
`<cwd>/.claude/settings.local.json`, `<cwd>/.claude/settings.json` and the session's
transcript (when it is a `.jsonl` file under `~/.claude/projects/`, symlinks
resolved). With `CLAUDE_CONFIG_DIR` set, the first three and the transcript directory
are the moved ones (see [CLAUDE_CONFIG_DIR](#claude_config_dir)). Nothing else is
read: no git, no directory walk, no other transcript.

Keys new since the last run print a notice of at most two lines on stderr:

```
TokenHound: 1 new live OpenAI key in .claude/settings.local.json:14 (sk-pro...a1b2 (51)). Run: tokenhound fix th_3f9a1c2e7b6d4a10
TokenHound: 3 new keys in Claude Code files after this session, first a live OpenAI key in ~/.claude.json:5 (sk-pro...a1b2 (51)).
Run: tokenhound fix th_3f9a1c2e7b6d4a10, or tokenhound agents to see all.
```

Locations are relative to the session's directory when inside it, `~/` when inside
the home directory, else absolute. A key is reported once: the next session with the
same files prints nothing.

Claude Code discards a SessionEnd hook's output, so the notice may not show in every
front end. The run also records its findings, and the next bare `tokenhound` or
`tokenhound agents` adds `N new keys found after your last Claude Code session` to
the meta line of its terminal summary. `tokenhound fix <id>` removes the key from the
reminder after printing its plan. A complete scan (no `timeout`, `file_too_large`,
`read_failed`, `file_unreadable` or `surface_parse_failed` warning) that no longer
finds a key stored with a home location (`~/...`, or a path under a
`CLAUDE_CONFIG_DIR` outside home) drops it; a key found in a project
file of the session stays until `tokenhound fix` removes it.

### State files

Both live in `<user config dir>/tokenhound/state/` (directory `0700`, files `0600`,
written atomically); the user config directory is `$XDG_CONFIG_HOME` or `~/.config`
on Linux, `~/Library/Application Support` on macOS and `%APPDATA%` on Windows.

- `claude-code-baseline.json`: baseline v1 (`docs/schema/baseline.v1.json`, the format
  of `tokenhound baseline`) of every key the hook has seen, sorted by id. A missing
  file is the first run, which reports everything once.
- `last-session-findings.json`: the new findings and the warning codes of the last
  run, for the reminder:

```json
{
  "schema_version": 1,
  "session_id": "4f1c...",
  "scanned_at": "2026-11-18T09:30:00Z",
  "findings": [
    {"id": "th_3f9a1c2e7b6d4a10", "provider": "openai", "status": "live", "redacted": "sk-pro...a1b2 (51)", "location": ".claude/settings.local.json:14"}
  ],
  "warnings": []
}
```

Only ids, provider ids, statuses, redacted keys and display locations are stored, never
a key.

### Limits, configuration and failures

Verification stops after 3 seconds, the scan after 4, and the run returns within 5
seconds at the latest; it always exits 0 and writes nothing to stdout. Files up to 64
MiB are read (a whole transcript included). Configuration comes from the user config
file and `TOKENHOUND_*` only (`TOKENHOUND_VERIFY=false` turns verification off); no
`tokenhound.yaml`, project ignore file or project baseline is read. `--verify` on the
hook command turns verification on over the user file and `TOKENHOUND_VERIFY=false`.
`hook.session_scan: false` in the user config turns the scan off.

A failure prints one line `TokenHound session scan warning: <code>.` and records the
code: `payload_invalid`, `config_invalid`, `scan_failed`, `internal_panic` or
`state_invalid` (a state file that cannot be parsed or written), and
`config_dir_relative` (`CLAUDE_CONFIG_DIR` is set but not an absolute path, so
`~/.claude` was read). These codes are
recorded without a line: `timeout` (partial scan), `file_too_large`,
`file_unreadable` (a session file that exists but was not read, such as a symlink)
and `transcript_outside_surface`.

## Exit codes

0 installed, already installed, removed or not installed; 2 usage error (such as
`--project` without `--claude-code`), Claude Code not found, not a git repository
(`--project`), a `CLAUDE_CONFIG_DIR` that is not an absolute path or not a readable
directory, a settings file that is not valid JSON or a file that cannot be written.
