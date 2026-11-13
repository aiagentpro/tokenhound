# Contributing to TokenHound

Thanks for helping. This guide covers what a pull request needs to be merged.

## Ground rules

- Be kind. Everyone here follows the [Code of Conduct](CODE_OF_CONDUCT.md).
- Never commit a real key, token or credential, not even a revoked one. Test fixtures
  use synthetic keys generated at test time from templates; realistic key literals do
  not belong in the repository.
- Report security problems privately, never in a public issue. See
  [SECURITY.md](SECURITY.md).

## Getting started

You need Go 1.27 or later, git and GNU make (on Windows, use Git Bash).

```sh
make tools   # pinned golangci-lint
make build
make test
```

## Before you open a pull request

Run the same gates CI runs:

```sh
make lint lint-selftest dash-lint test
```

- **Tests ship with the change.** Bug fixes start with a failing test. Features cover
  the happy path and at least one edge case. Parsers and decoders get fuzz targets.
- **Architecture rules are lint rules.** They are summarised in
  [docs/adr/0001-architecture-rules.md](docs/adr/0001-architecture-rules.md) and
  enforced by `make lint`:
  - golangci-lint (`.golangci.yml`): only `internal/netx` builds HTTP clients and
    transports, dials or proxies; only `internal/verify`, `internal/detect`,
    `internal/netx` and `internal/gitx` call `secret.Secret.Reveal`; `err.Error()` is
    read only in `internal/warnx`; pipeline stages never import each other or the
    engine; only `internal/engine` imports stages; front doors and shared packages
    never import the engine; `secret`, `warnx`, `registry`, `netx`, `gitx` and
    `report` have limited imports.
  - `scripts/errtextlint`: error values are never passed to fmt print functions or to
    `log` / `log/slog` outside `internal/warnx` (`fmt.Errorf` with `%w` is fine).

  Every golangci-lint rule has a violating fixture under
  `internal/lintcheck/testdata/src`, listed in `internal/lintcheck/testdata/expect.txt`;
  `make lint-selftest` fails if a rule stops firing or fires on an allowed fixture. If
  you change a rule, change its fixture and `expect.txt` with it. `errtextlint` is
  covered by its own analysistest unit tests.
- **ASCII punctuation.** No em dashes, en dashes or ellipsis characters in any file;
  `make dash-lint` checks every tracked file.
- **Changelog.** Add a line under `Unreleased` in [CHANGELOG.md](CHANGELOG.md) for
  any user-visible change.

## Commits and pull requests

- Commit messages follow Conventional Commits with a ticket reference when one exists:
  `feat: add Groq provider [TH-1.11]`, `fix: ...`, `docs: ...`, `chore: ...`.
- Keep pull requests focused: one feature or fix per pull request.
- Pull requests target the integration branch `dev`, never `main`; `main` receives
  releases. Fill in the pull request template.

## Adding a provider or an agent surface

Providers and surfaces are data, not code: each is one YAML file under
`registry/providers/` or `registry/surfaces/`, validated by a JSON Schema. Registry
data is CC0, so by contributing it you dedicate it to the public domain. Open a
"Provider to add" or "Surface to add" issue first if you are unsure.

## Licensing

By contributing, you agree that your contributions are licensed under the
[Apache License 2.0](LICENSE), except contributions to `registry/`, which are
dedicated to the public domain under [CC0 1.0](registry/LICENSE).
