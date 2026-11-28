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

`make ci` covers both GitHub tiers, so run it before you push. GitHub CI runs only for
pull requests into `main`, pushes to `main` and manual runs, and runs the fast tier
(`.github/workflows/ci.yml`, about ten minutes): `go test -race` on ubuntu, macOS and
Windows, lint, the leak test, the self-scan, workflow lint, community files, npm and
PyPI packaging on ubuntu and the Action self-test on ubuntu and Windows. Everything
else, such as the arm64 legs, fuzzing, the benchmark, the adoption suite, coverage and
the reproducible build, runs nightly on `main` (`.github/workflows/nightly.yml`), and a
failure there opens or updates one issue labelled `ci-nightly`.

- **Tests ship with the change.** Bug fixes start with a failing test. Features cover
  the happy path and at least one edge case. Parsers and decoders get fuzz targets
  that use the shared `internal/fuzzcheck` assertions and an entry in its inventory;
  `go test ./...` fails when a registered decoder or parse format has none. List the
  targets with `make fuzz-list` and run one with `sh scripts/fuzz.sh <dir> <FuzzName>`.
- **A change to a v1.0 promise keeps its adoption test green.** `make e2e-adoption`
  (part of `make ci`) runs `e2e/adoption/`, one end-to-end test per adoption-blocker
  promise in [docs/release/v1-checklist.md](docs/release/v1-checklist.md). A new
  test there needs a checklist row (`make checklist-check`).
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

## Add a provider in 10 minutes

You need the tools from [Getting started](#getting-started). Run every command from
the repository root, in a POSIX shell (on Windows, Git Bash). The commands below
are checked: the nightly `docs-walkthrough` job (`sh scripts/docs-walkthrough.sh`) runs them
in a copy of the repository, exactly as written with only `ID=` changed to a
throwaway provider id, and fails if they stop working or take longer than 10 minutes.

<!-- docs-walkthrough:start -->

**1. Name it.** Pick the provider id (lowercase kebab-case, **permanent** once
released), its display name and the environment variable its key usually lives in.

```sh
ID=acme
NAME="Acme AI"
KEYVAR=ACME_API_KEY
```

**2. Copy the templates.** This copies `registry/providers/_template.yaml` and
`registry/spend/_template.yaml` with every `example` placeholder renamed. The copies
load as they are, so you can check your work at any step.

```sh
sed -e "s/example/$ID/g" -e "s/negative_${ID}s/negative_examples/" -e "s/EXAMPLE_API_KEY/$KEYVAR/g" -e "s/Example AI/$NAME/g" registry/providers/_template.yaml > "registry/providers/$ID.yaml"
sed -e "s/example/$ID/g" -e "s/Example AI/$NAME/g" registry/spend/_template.yaml > "registry/spend/$ID.yaml"
```

**3. Fill the fields.** Open both files and follow their comments:

- `registry/providers/<id>.yaml` (schema `registry/schema/provider.json`): the
  `regex`, `prefix` (replace the `xmpl_` placeholder with the provider's real key
  prefix), `keywords`, `entropy` and `test_marker` of each pattern, at
  least one `negative_examples` entry (a placeholder or look-alike, never a real
  key), the four `https` links and a read-only `verify` block (see the rules below).
- `registry/spend/<id>.yaml` (schema `registry/schema/spend.json`): the rate limit
  tiers, the most expensive model each tier reaches and its price, the `as_of` date,
  and the `UNCONFIRMED` header naming that date (a test requires it).

**4. Add a golden fixture.** Fixtures never hold a key. They hold a template that
the test expands into a synthetic key with the `TOKENHOUNDTEST` marker (AD-16), so
nothing realistic is ever committed:

```sh
printf '%s={{key "%s"}}\n' "$KEYVAR" "$ID" > "internal/engine/testdata/frontier/$ID.env.tmpl"
```

**5. Bump the snapshot and record the goldens.** Registry data changed, so
`snapshot_version` in `registry/snapshot.yaml` moves to today, and the golden files
that list providers, detectors and fixture findings are rewritten:

```sh
sed "s/^snapshot_version: .*/snapshot_version: \"$(date -u +%Y.%m.%d)\"/" registry/snapshot.yaml > snapshot.yaml.tmp && mv snapshot.yaml.tmp registry/snapshot.yaml
go test ./internal/registry/ ./internal/detect/ ./internal/engine/ ./internal/cli/ ./internal/mcpserver/ ./tools/testkeys/keygen -update
```

**6. Test.** `make registry-test` validates every registry file, generates a
synthetic key for every pattern, checks each key matches its own regex, records which
detectors match it, and checks that every `negative_examples` entry matches nothing.
Then run the whole suite:

```sh
make registry-test
make readme-gen launch-render
go test ./...
```

<!-- docs-walkthrough:end -->

Schema and loader errors are printed as `file:line: field: message`, for example
`registry/providers/acme.yaml:12: patterns[0].confidence: value must be one of high, medium, low`.
Fix the line it names and run `make registry-test` again.

**7. Open the pull request.** Commit the two YAML files, the fixture template,
`registry/snapshot.yaml`, `README.md` and `docs/launch/` (`make readme-gen launch-render`
adds the provider to the README providers table and the provider counts) and the rewritten goldens (`git status` lists them), with a
message like `feat: add the Acme AI provider [TH-<epic>.<story>]`. CI fails if a
provider has no golden section. Run `make ci` once before you push. Registry pull
requests are reviewed by the registry reviewers in [CODEOWNERS](.github/CODEOWNERS)
under the rules in [GOVERNANCE.md](GOVERNANCE.md#registry-review), and every merged
registry contributor is credited in the release notes.

### Registry rules

The schema and the loader enforce these:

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
- `env_vars` lists the conventional environment variable names of the key
  (`^[A-Z][A-Z0-9_]*$`, unique), one per credential part in part order for a
  multi-part credential. Fix plans suggest them in the replace step.
- Every provider has exactly one spend file with the same id.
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
