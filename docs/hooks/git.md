# Git hooks

TokenHound runs as a git pre-commit hook (blocks a commit that adds a leaked key) and
as a git pre-push hook (blocks a push of commits that add one).

```sh
tokenhound hook install --pre-commit
tokenhound hook install --pre-push
tokenhound hook install --pre-commit --pre-push
```

Run it anywhere inside the repository. In a linked worktree (`git worktree add`) the
hook goes to the main repository's hooks directory, which every worktree shares.

## What the hooks scan

- **pre-commit** runs `tokenhound scan --staged`: only the lines the commit adds (the
  index against `HEAD`), never the rest of the working tree, so an old key in another
  file does not block every commit. With `git commit -a` or `git commit <paths>` git
  hands the hook a temporary index (`GIT_INDEX_FILE`), and that is what is scanned.
- **pre-push** runs `tokenhound scan --pre-push`: only the commits being pushed, read
  from the lines git writes to the hook's standard input. A new branch scans the
  commits no `refs/remotes/*` ref has; a branch deletion scans nothing. See
  `docs/git.md` for every case.

The exit code follows `tokenhound scan`: 0 lets the commit or push through, 1 (a key
that matches `fail_on`, by default a live key) stops it, 2 (a usage error) stops it too.
Only the redacted form of a key is ever printed.

## One owner for the hooks

TokenHound writes `.git/hooks/pre-commit` or `.git/hooks/pre-push` only when no hook
manager owns the repository's hooks. It looks for these, in order, and the first match
wins:

1. Husky: a `.husky/` directory, or a `core.hooksPath` that is `.husky` or sits under
   it. See `husky.md`.
2. lefthook: any lefthook config (`lefthook.yml`, `.lefthook.yaml`, `lefthook.toml`,
   `.config/lefthook.json` and the other names lefthook reads). See `lefthook.md`.
3. The pre-commit framework: `.pre-commit-config.yaml`. See `pre-commit.md`.
4. Any other `core.hooksPath` (read from your real git config, global and system
   included).

With a manager, install writes nothing, prints the snippet and the file it belongs in,
and exits 0. For another `core.hooksPath`, add this line to `<hooksPath>/pre-commit`:

```sh
tokenhound scan --staged
```

and this line to `<hooksPath>/pre-push`:

```sh
tokenhound scan --pre-push
```

## Output

```
$ tokenhound hook install --pre-commit
Wrote .git/hooks/pre-commit: runs tokenhound scan --staged before each commit.
Undo: tokenhound hook uninstall --pre-commit
$ tokenhound hook install --pre-commit
Already installed: .git/hooks/pre-commit runs tokenhound scan --staged.
```

Outside a repository install prints `Not in a git repo: no git hook installed.` and
exits 2; without git it prints `git not found: install git to install a git hook`.

## Chaining an existing hook

If a hook TokenHound did not write is already there, install moves it to
`<hook>.tokenhound-chained` (its mode is kept) and writes its own hook, which runs yours
first with the same arguments (and, for pre-push, the same standard input). If yours
fails, the commit or push fails with its exit code and TokenHound does not run.

```
Moved .git/hooks/pre-commit to .git/hooks/pre-commit.tokenhound-chained: it still runs first.
Wrote .git/hooks/pre-commit: runs your hook, then tokenhound scan --staged.
Undo: tokenhound hook uninstall --pre-commit
```

If `<hook>.tokenhound-chained` already exists as well, install changes nothing and exits
2. A hook TokenHound did not write is never overwritten or deleted.

## Uninstall

```sh
tokenhound hook uninstall --pre-commit
tokenhound hook uninstall --pre-push
```

Uninstall removes the TokenHound hook and moves a chained hook back, byte for byte with
its mode. Run again, it prints `Not installed` and changes nothing.

## The generated script

The hook is a POSIX `/bin/sh` script with `# tokenhound-managed v2` on its second line.
It holds no timestamp or version, only the absolute path of the tokenhound that
installed it, so a reinstall compares bytes and an older TokenHound hook is updated in
place. A `# tokenhound-managed v1` hook from an earlier release let the commit or push
through when `tokenhound` was not on `PATH`; run `tokenhound hook install --pre-commit`
(or `--pre-push`) again to replace it. The install output then adds
`The earlier hook let the commit through when tokenhound was not on PATH; this one blocks it.`
Uninstall removes a v1 hook too.

### When tokenhound is not on PATH

The hook runs `tokenhound` from `PATH`. When it is not there, it runs the binary that
ran `hook install`, whose absolute path the script records (unless that binary was in
an npx, uvx or pipx cache, or `go run`'s build directory, which can vanish at any
time). When neither is found (uninstalled, moved), no scan can run, so the hook fails
closed: it blocks the commit or push with two lines on stderr and exits 1:

```
tokenhound not found on PATH: commit blocked, no pre-commit scan ran.
Install TokenHound (https://github.com/aiagentpro/tokenhound#install), or skip the hook once with git commit --no-verify.
```

The pre-push hook says `push blocked, no pre-push scan ran.` and `git push --no-verify`.
To let commits and pushes through without a scan instead, with a warning, set
`TOKENHOUND_HOOK_MISSING=allow` in the environment git runs hooks in:

```
Warning: tokenhound not found on PATH: pre-commit scan skipped (TOKENHOUND_HOOK_MISSING=allow).
```

Any other value blocks.

GUI git clients: GitHub Desktop, VS Code, Tower, SourceTree and other apps started
from the Dock or Finder get the login `PATH`, which on macOS often lacks
`/opt/homebrew/bin`, `~/go/bin` or a version manager's shims. The recorded path covers
them as long as the binary that ran `hook install` stays where it was. After moving or
reinstalling TokenHound somewhere else, run `tokenhound hook install --pre-commit`
again from a terminal so the hook records the new path; setting
`TOKENHOUND_HOOK_MISSING=allow` for the app instead lets its commits through
unscanned. The snippets for Husky, lefthook and a `core.hooksPath`
directory run `tokenhound` directly, so a missing binary fails there too, with the
shell's `command not found`; the pre-commit framework builds its own copy.

## Skipping the hook once

```sh
git commit --no-verify
git push --no-verify
```
