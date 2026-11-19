## What and why

<!-- What does this change do, and why? Link the issue or ticket (e.g. TH-1.2). -->

## How it was tested

<!-- Tests added or changed, commands run. -->

## Checklist

- [ ] Tests cover the change (bug fixes start with a failing test)
- [ ] Docs updated (`docs/`, `README.md`, `CONTRIBUTING.md` or the CLI help), and
      `CHANGELOG.md` has an `Unreleased` entry for user-visible changes
- [ ] Commit messages follow Conventional Commits with the ticket,
      `feat: ... [TH-<epic>.<story>]`
- [ ] No full key, token or credential in any output, log, fixture or test name
      (fixtures use `{{key "<id>"}}` templates; output shows only the redacted form)
- [ ] No em or en dashes or ellipsis characters (`make dash-lint`)
- [ ] `make ci` passes locally (or at least `make lint lint-selftest dash-lint test`)
