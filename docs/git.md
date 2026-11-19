# Git scanning

`tokenhound scan` reads a git repository four ways. All of them run the system `git`
binary (version 2.40 or newer) through `internal/gitx`, the only package that starts a
process.

## Flags

| Flag | What it adds |
|------|--------------|
| `--history` | The added lines of every commit of every ref (`git log -p --all --full-history --diff-merges=first-parent`). |
| `--since <ref>` | Implies `--history`, limited to commits reachable from `HEAD` but not from `<ref>`. |
| `--staged` | Only the added lines of the staged changes (`git diff --cached`), not the working tree. |
| `--pre-push` | Only the added lines of the commits being pushed (see below), not the working tree. |
| `--include-ignored` | Walks every file in the working tree, including files `.gitignore` excludes. |

`--history`, `--since` and `--staged` take the optional path argument as the repository
(default `.`) and may be combined. `--history` and `--since` add a source next to the
working tree scan; `--staged` replaces the working tree: `scan --staged` reads what
the next commit adds and nothing else, and `scan --staged --history` reads the index
and the history. They cannot be used with standard input (`-`). Locations from all
sources share the repo target, so one key seen in the working tree and in history is
one finding. The same holds for `baseline`, `fix` and `report`, which rescan through
the same flags. The bare `tokenhound` command is unchanged: its `--staged` still adds the
staged changes to the working tree scan.

Why `--staged` drops the working tree: the git pre-commit hook runs it, and a hook must
judge what is being committed. Scanning the tree would block every commit on an old key
in another file and verify every key on each commit. When git runs the hook with a
temporary index (`git commit -a`, `git commit <paths>`), it sets `GIT_INDEX_FILE`, and
`--staged` reads that index.

## Pushed commits (--pre-push)

`scan --pre-push` is what the git pre-push hook runs (`tokenhound hook install
--pre-push`, `docs/hooks/git.md`). It reads git's pre-push lines from standard input,
one per pushed ref: `<local ref> <local sha> <remote ref> <remote sha>`, each sha 40 or
64 hex characters, and scans only the pushed commits:

- An update scans `<remote sha>..<local sha>`.
- A new branch (remote sha all zeros) scans the commits of the local sha that no
  `refs/remotes/*` ref has.
- A deletion (local sha all zeros) scans nothing.
- When a remote sha is not in this repository (a force push over commits never
  fetched), the scan reruns once with every range as its local sha minus
  `refs/remotes/*`.
- Two refs that share commits report each location once.
- No input, or deletions only, prints nothing and exits 0.

Any other input line, or a commit that still does not resolve, exits 2 and git aborts
the push. When `PRE_COMMIT_FROM_REF` and `PRE_COMMIT_TO_REF` are set (the pre-commit
framework sets them for its pre-push stage), standard input is ignored and the scan
reads `FROM..TO`; setting only one of them exits 2. `--pre-push` cannot be combined
with `--staged`, `--history`, `--since` or `-`.

`--since` accepts a hex commit id (4 to 64 characters), a branch or a tag. The value
must not start with `-`, must not hold whitespace or control characters, must pass
`git check-ref-format --allow-onelevel` (unless it is hex) and must resolve to a
commit. Anything else exits 2 with a one-line message and nothing runs. Expressions such
as `HEAD~3` or `a..b` are not accepted.

Library equivalents: `tokenhound.History(repo, tokenhound.HistoryOptions{Since: ref})`
(`Until` sets the tip commit and `ExcludeRemotes` leaves out what `refs/remotes/*` has),
`tokenhound.Staged(repo)`, `Options.IncludeIgnored` and `Options.Now`.

## Locations

- History: `kind: commit` with `path`, `line` (the line in the file as that commit left
  it), `commit` (the full id), `author` (the name only, never the email) and `date` (the
  author date in UTC). Only added lines are scanned; a key that a commit removed is
  found at the commit that added it.
- Staged: `kind: staged` with `path` and `line`. Deleted and binary files are skipped.

A file larger than `limits.max_file_bytes` in one commit is skipped with a
`file_too_large` warning. Commit messages, diff text and emails never appear in any
output or warning.

## first_seen and age_days

After the scan, a finding with commit locations gets `first_seen` (`commit`, `author`,
`date`), the earliest commit location (ties are broken by the smaller commit id), and
`age_days`, the whole days from that date to `meta.generated_at`, never below 0. A
finding without a commit location has neither field. Under `--deterministic`,
`generated_at` is the Unix epoch, so ages are 0; the library `Options.Now` pins
`generated_at` to a chosen time.

## The working tree and ignored files

Inside a git work tree, a plain scan reads what git would commit: tracked files plus
untracked files that are not ignored (`git ls-files --cached --others --exclude-standard`).
Files that are tracked but deleted, symlinks and submodules are skipped. Ignored trees
such as `node_modules` and build output are not read. `--include-ignored` restores the
full walk, and a single file path is always read as given.

## Without git

- `--history`, `--since`, `--staged` or `--pre-push` exits 2 with
  `git not found: install git or drop --history/--since/--staged/--pre-push`.
- Outside a work tree the same flags exit 2 with `not a git repository: <path>`.
- A plain scan of a directory that has a `.git` entry walks the tree and adds a
  `git_not_found` warning; ignored files are then read too.

## What keeps git safe

Every call passes `-c core.fsmonitor=false`, `-c core.hooksPath=<null device>`,
`-c core.quotePath=false`, and for `log` and `diff` also `--no-ext-diff`,
`--no-textconv` and `--no-color`. The environment is built from a short allowlist (`PATH`,
`HOME`, `SYSTEMROOT`, `TMPDIR`, `TEMP`, `USERPROFILE`, `LANG`, `LC_ALL` and, only when
it is set, `GIT_CONFIG_GLOBAL`) plus `GIT_CONFIG_NOSYSTEM=1`, `GIT_TERMINAL_PROMPT=0`
and `GIT_PAGER=cat`, so `GIT_DIR`, `GIT_EXTERNAL_DIFF` and similar variables are not
inherited. `GIT_CONFIG_GLOBAL` lets the container image trust mounted repositories
(`safe.directory`) even when the runtime overrides `HOME`; the overrides above win
over anything a global config sets. A repository's own config
(fsmonitor, `diff.external`, textconv, hooks) therefore never runs a program. Git is
started with argument slices, never a shell, and only `internal/gitx` may do so (lint
rule AD-14).

The one exception is `tokenhound hook install`, which reads `core.hooksPath` with the
user's real config (system and global included, without the null hooks path and
without `GIT_CONFIG_NOSYSTEM`), because it must see the hooks path git itself uses.
That call is `git config --get` only and runs no hook.
