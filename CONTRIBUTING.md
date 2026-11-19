# Contributing to TokenHound

Thanks for helping. This guide covers what a pull request needs to be merged.

## Ground rules

- Be kind. Everyone here follows the [Code of Conduct](CODE_OF_CONDUCT.md).
- Never commit a real key, token or credential, not even a revoked one. Test fixtures
  use synthetic keys generated at test time from templates; realistic key literals do
  not belong in the repository.
- Report security problems privately, never in a public issue. See
  [SECURITY.md](SECURITY.md).

See [docs/repo-layout.md](docs/repo-layout.md) for where code and files belong: public Go
packages under `pkg/`, everything private under `internal/`, nothing at the root.

## Getting started

You need Go 1.27 or later, git and GNU make (on Windows, use Git Bash).

```sh
make tools   # pinned golangci-lint
make build
make test
```

## Before you open a pull request

Run every CI gate locally (this includes a Linux and Windows vet and compile check):

```sh
make ci
```

GitHub CI runs only for pull requests into `main`, pushes to `main` and manual runs.

- **Tests ship with the change.** Bug fixes start with a failing test. Features cover
  the happy path and at least one edge case. Parsers and decoders get fuzz targets
  that use the shared `internal/fuzzcheck` assertions and an entry in its inventory;
  `go test ./...` fails when a registered decoder or parse format has none. List the
  targets with `make fuzz-list` and run one with `sh scripts/fuzz.sh <dir> <FuzzName>`.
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
  - `tools/errtextlint`: error values are never passed to fmt print functions or to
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

### Adding a provider

1. Copy `registry/providers/_template.yaml` to `registry/providers/<id>.yaml` and
   follow its comments. The schema is `registry/schema/provider.json`.
2. Run `make registry-test`. It validates every registry file, generates a synthetic
   key for every pattern, checks each key matches its own regex, records which
   detectors match it, and checks that every `negative_examples` entry matches
   nothing. Errors are printed as `file:line: field: message`, for example
   `registry/providers/foo.yaml:12: patterns[0].confidence: value must be one of high, medium, low`.
3. Record the golden output for your provider with
   `go test ./internal/registry/... ./tools/testkeys/keygen -update` and commit
   `internal/registry/testdata` and `tools/testkeys/keygen/testdata`.
   CI fails when a provider has no golden section.
4. Bump `snapshot_version` in `registry/snapshot.yaml`.

Rules the schema and loader enforce:

- Provider `id` and pattern `name` are lowercase kebab-case and **permanent** once
  released. `make registry-ids` (and CI) fails if an id present in the latest `v*`
  tag (or `main` before the first tag) disappears. To rename a provider, keep the
  old id in `aliases[]`; to retire one, set `deprecated: true`.
- Regexes are RE2 (Go `regexp`): no lookarounds or backreferences, and every repeat
  is bounded (`{m}` or `{m,n}`, never `*`, `+` or `{m,}`).
- `verify` is read-only: `GET` or `HEAD` only, or `POST` with `read_only: true` and
  a `read_only_note` explaining why the call has no side effects. Never a
  generation, billing or write call. Auth schemes are `bearer`, `header`, `query`,
  `basic`, `aws-sigv4`, `azure-key` and `gcp-key`; a file naming any other scheme is
  skipped with a `registry_entry_skipped` warning.
- Links (`docs_url`, `revoke_url`, `rotate_doc`, `usage_url`) are `https` URLs.
  TokenHound never calls revoke or rotate URLs; it only shows them.
- `env_vars` (optional) lists the conventional environment variable names of the
  key (`^[A-Z][A-Z0-9_]*$`, unique), one per credential part in part order for a
  multi-part credential. Fix plans suggest them in the replace step.
- `snapshot.yaml` holds `links.scopekeeper`, the https link that ends every fix plan.
- Files whose names start with `_` are never embedded or loaded.

### Test keys

Fixtures never contain real or realistic keys. Tests write templates such as
`{{key "openai"}}` (the provider's first pattern) or `{{key "openai.project-key"}}`
and expand them at test time with `tools/testkeys/keygen`. Every generated key
matches its pattern and carries the `TOKENHOUNDTEST` marker, placed as the pattern's
`test_marker` declares (`position: start | end`, `encoding: plain | hex` for
hex-only alphabets). To look at keys locally:

```sh
go run ./tools/testkeys --seed 7          # one key per detector
go run ./tools/testkeys fixture.tmpl      # expand a template to stdout
```

The same seed gives byte-identical output on every OS. Never commit the output.

### Leak gate

`make leak-test` runs every `TestLeak*` test. Its cross-reporter harness
(`internal/cli/leakgate_test.go`) iterates `report.Formats()`, so a new format is
covered automatically (and the gate fails if it renders no output from a Report with
findings). Every output goes through `tools/testkeys/leakcheck`, which flags more of a
key than its redacted form raw, JSON-escaped, URL-encoded or base64-encoded. New
output kinds (alerts, archives, image sources) extend the harness corpus.

## Translations

README translations live in `docs/i18n/`. To fix or add one, follow
[docs/i18n/README.md](docs/i18n/README.md). Translate prose only; keep commands, code
and links as in the English README, which stays the source of truth.

## Licensing

By contributing, you agree that your contributions are licensed under the
[Apache License 2.0](LICENSE), except contributions to `registry/`, which are
dedicated to the public domain under [CC0 1.0](registry/LICENSE).
