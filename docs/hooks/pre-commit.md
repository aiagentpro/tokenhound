# pre-commit framework

TokenHound ships `.pre-commit-hooks.yaml` with two hooks that hold no logic, only a
fixed command:

| id | stage | runs |
| --- | --- | --- |
| `tokenhound` | `pre-commit` | `tokenhound scan --staged` |
| `tokenhound-pre-push` | `pre-push` | `tokenhound scan --pre-push` |

When a repository has `.pre-commit-config.yaml`, `tokenhound hook install` writes
nothing and prints the block to add instead. The framework then owns the hooks.

For the pre-commit hook, add to `.pre-commit-config.yaml`:

```yaml
repos:
  - repo: https://github.com/aiagentpro/tokenhound
    rev: v1.0.0
    hooks:
      - id: tokenhound
```

For the pre-push hook, add:

```yaml
repos:
  - repo: https://github.com/aiagentpro/tokenhound
    rev: v1.0.0
    hooks:
      - id: tokenhound-pre-push
```

List both ids under one `repos:` entry to use both. The framework installs only the
pre-commit hook by default; add this at the top level of the config so
`pre-commit install` also installs the pre-push hook:

```yaml
default_install_hook_types: [pre-commit, pre-push]
```

For pre-push the framework sets `PRE_COMMIT_FROM_REF` and `PRE_COMMIT_TO_REF`;
`scan --pre-push` then scans that range and ignores standard input. The hooks build
TokenHound with `language: golang`, so Go must be available to the framework.

Skip the hooks once with `git commit --no-verify` or `git push --no-verify`
(or `SKIP=tokenhound`).
