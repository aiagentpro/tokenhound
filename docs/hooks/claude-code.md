# Claude Code hook

TokenHound runs as a Claude Code `PreToolUse` hook: before each Bash command, file
write, edit, notebook edit and MCP call, `tokenhound hook run --agent claude-code`
checks the proposed content for AI keys and blocks live and high-confidence keys. See
`policy.md` for what is blocked, what warns, and what the hook does not see.

```sh
tokenhound hook install --claude-code
```

## What install writes

Install adds one hook group to `~/.claude/settings.json` (your user settings, used in
every project):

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
    ]
  }
}
```

The group is appended to `hooks.PreToolUse`. Every other key, hook group, hook and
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
Updated ~/.claude/settings.json: added the PreToolUse hook that checks Bash, Write, Edit, MultiEdit, NotebookEdit and MCP calls for AI keys.
Undo: tokenhound hook uninstall --claude-code
$ tokenhound hook install --claude-code
Already installed: ~/.claude/settings.json runs tokenhound hook run --agent claude-code before each tool call.
```

The first line says `Wrote` when the settings file did not exist yet. Running install
again changes nothing and does not touch the file. A TokenHound hook whose command
points at another binary (you moved or reinstalled tokenhound) is rewritten in place
(`updated the PreToolUse hook command`), and duplicate TokenHound hooks are removed.

A hook is TokenHound's when its command is any program followed by
` hook run --agent claude-code`. Hooks that do not end that way are never touched.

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
   your PATH outside those caches instead. If there is none, the hook runs the bare
   name `tokenhound` and install prints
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

## Claude Code not found

Install into the user settings checks that Claude Code is on this machine: a
`~/.claude` directory, or one of the Claude Code files in the surface registry
(`~/.claude.json`, settings, transcripts). Without one it prints
`Claude Code not found: no hook installed.` and exits 2. `--force` installs anyway and
creates `~/.claude/`. `--project` and uninstall skip the check.

## Uninstall

```
$ tokenhound hook uninstall --claude-code
Removed the TokenHound PreToolUse hook from ~/.claude/settings.json.
$ tokenhound hook uninstall --claude-code
Not installed: no TokenHound hook in ~/.claude/settings.json.
```

Uninstall removes only TokenHound's hooks. A group TokenHound shares with your own
hook keeps your hook; a group, the `hooks.PreToolUse` list and the `hooks` object are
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

## Exit codes

0 installed, already installed, removed or not installed; 2 usage error (such as
`--project` without `--claude-code`), Claude Code not found, not a git repository
(`--project`), a settings file that is not valid JSON or a file that cannot be written.
