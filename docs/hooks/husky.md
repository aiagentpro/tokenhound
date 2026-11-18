# Husky

When a repository uses Husky (a `.husky/` directory, or a `core.hooksPath` that is
`.husky` or sits under it, such as `.husky/_`), `tokenhound hook install` writes nothing
and prints the line to add instead. Husky then owns the hooks.

Add this line to `.husky/pre-commit`:

```sh
tokenhound scan --staged
```

Add this line to `.husky/pre-push`:

```sh
tokenhound scan --pre-push
```

Husky runs the file with the hook's arguments and standard input, so `scan --pre-push`
reads git's pushed refs as it does under a plain git hook. `--staged` scans only what
the commit adds; `--pre-push` only the pushed commits (see `git.md` and
`docs/git.md`). Without `tokenhound` on `PATH` the command fails, so install it for
everyone who commits, or guard it with `command -v tokenhound >/dev/null || exit 0`.

Skip the hooks once with `git commit --no-verify` or `git push --no-verify`. To remove
TokenHound, delete the line.
