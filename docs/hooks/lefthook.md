# lefthook

When a repository has a lefthook config (`lefthook.yml`, `.lefthook.yml`,
`lefthook.yaml`, `.lefthook.yaml`, `lefthook.toml`, `.lefthook.toml`, `lefthook.json`,
`.lefthook.json`, or `lefthook.yml`, `lefthook.yaml`, `lefthook.toml` or
`lefthook.json` under `.config/`), `tokenhound hook install` writes nothing and prints
the block to add instead. lefthook then owns the hooks. The block is YAML: it goes into
the YAML config that was found, or into `lefthook.yml` when the config is TOML or JSON
(or translate it into that format).

For the pre-commit hook, add to `lefthook.yml`:

```yaml
pre-commit:
  commands:
    tokenhound:
      run: tokenhound scan --staged
```

For the pre-push hook, add:

```yaml
pre-push:
  commands:
    tokenhound:
      run: tokenhound scan --pre-push
      use_stdin: true
```

`use_stdin: true` hands git's pushed refs to `scan --pre-push`; without it the scan sees
no input and scans nothing. Merge the blocks into existing `pre-commit:` or `pre-push:`
sections. `--staged` scans only what the commit adds; `--pre-push` only the pushed
commits (see `git.md` and `docs/git.md`).

Skip the hooks once with `git commit --no-verify` or `git push --no-verify`
(or `LEFTHOOK=0`). To remove TokenHound, delete the `tokenhound:` command.
