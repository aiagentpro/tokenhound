# Repository layout

Where things live, and where new code goes. Follow this for every change. The
decision behind it is [ADR 0006](adr/0006-repository-layout.md).

```text
tokenhound/
├── cmd/tokenhound/      the CLI binary (main package)
├── pkg/                 public Go packages (importable, documented)
│   ├── tokenhound/      the library API: Scan, Options, Sources, FixPlan
│   ├── model/           Finding, Report and the other shared types
│   ├── report/          renderers: terminal, JSON, SARIF, gha, card, badge
│   └── config/          tokenhound.yaml, user config and TOKENHOUND_* resolution
├── internal/            everything private: pipeline stages, engine, CLI, hooks, MCP
├── registry/            provider, surface and spend data (CC0) and its embed package
├── skills/tokenhound/   the agent skill (SKILL.md)
├── dist/                distribution channel sources (not build output): npm, PyPI, Scoop, Docker, the GitHub Action
├── docs/                user docs, ADRs, JSON schemas, threat model, translations, media
├── examples/            copy-paste examples: GitHub Actions, pre-commit, Claude Code hook, Go library
├── tests/               black-box tests through the public API, hooks and the Action
├── tools/               Go programs for development and CI (linters, gates)
├── scripts/             POSIX shell scripts used by make and CI
├── benchmark/           the agent leak benchmark: its own Go module, corpus templates (CC0), harness, method and published results
└── .github/             CI workflows, issue templates, labels, release-please config
```

| Path | What it holds |
| --- | --- |
| `cmd/tokenhound/` | The `main` package: flag wiring only, delegates to `internal/cli`. |
| `pkg/tokenhound/` | The public library API (`package tokenhound`): `doc.go`, `options.go`, `scan.go`, `model.go` (type aliases of `pkg/model`), their white-box tests and the godoc examples (`example_test.go`). |
| `pkg/model/`, `pkg/report/`, `pkg/config/` | Public packages with stable contracts (types, report rendering, config resolution). |
| `internal/` | Everything private: pipeline stages (`source`, `decode`, `detect`, `suppress`, `verify`, `enrich`, `grade`, `fixplan`), `engine`, `cli`, `hook`, `githook`, `agenthook`, `mcpserver` and helpers, including `fuzzcheck` (the assertions every fuzz target shares and the fuzz inventory, imported by tests only). New features land here. |
| `registry/` | CC0 data (providers, surfaces, spend) plus its embed package. |
| `skills/tokenhound/` | The agent skill (`SKILL.md`), checked by `make skill-lint`. |
| `docs/` | Documentation: `cli.md` and `configuration.md` (the reference), `adr/` decisions, `schema/` JSON schemas (including `bench-truth.v1.json`, the ground truth of the benchmark build described in `benchmark.md`), `data/` data files for generated docs (`badges.yaml` and `install-matrix.yaml`, read by `tools/readmegen`), `benchmark/results.json` (the published benchmark summary the README benchmark block is generated from), `hooks/` hook guides, `i18n/` README translations, `threat-model.md`, the maintainer checklist `security-setup.md`, `releasing.md` (how releases are cut and verified, and the manual repository settings), `media/social-preview.png` (the repository social preview, rendered by `tools/socialpreview`), `media/demo.tape` and `media/README-recording.md` (the README demo GIF tape and the maintainer's recording checklist; the recorded `demo.gif` and its tape output log `demo.txt` live there too) and this file. |
| `tools/` | Go programs used for development and CI (linters, gates, test-key generator), including the release helpers `workflowcheck` (pinned actions, least-privilege permissions, no npm token outside `npm-bootstrap.yml`, no PyPI token anywhere, no private-module token or model provider key, full history for jobs that run in `benchmark/`), `changelogrelease` (cut and print CHANGELOG.md sections), `releasecredits` (registry contributor credits), `scoopmanifest` (Scoop manifest from `checksums.txt`), `channelcheck` (Homebrew cask and Scoop manifest against GoReleaser's output in `bin/release/`) `threatmodelcheck` (every test, job, lint rule and file `docs/threat-model.md` cites exists) `serverjson` (renders `server.json` for a release from the tag, validated against the MCP registry schema, and checks the registry's answer after publishing) `communitycheck` (issue forms, labels, `CITATION.cff`, `.all-contributorsrc`, CODEOWNERS, the pull request template and the examples), `labelsync` (syncs `.github/labels.yml` with `gh`), `issueguard` (the issue-guard decision: does an issue or comment body hold a key), `socialpreview` (renders and drift-checks `docs/media/social-preview.png` through `internal/report/social`, the hook `pkg/report` registers its unexported poster renderer with) `readmegen` (generates the README badge, demo, surfaces, providers and install-matrix blocks; `-check` is the drift, section order, quickstart, prevention claims, leak and demo media check), `linkcheck` (offline relative link and anchor check of the tracked Markdown files) and `benchsync` (pulls the newest published summary under `benchmark/results/` into `docs/benchmark/results.json`, and any published coding-agent baselines into `docs/benchmark/baseline-<agent>.json` and generates the README benchmark block; `-check` is the drift check), with their shared code in `tools/internal/channel` and `tools/internal/labels`. Tap and bucket tokens are allowed only in the `tap-publish` job of `release.yml`, and `packages: write` only in its `docker-publish` job. |
| `dist/npm/` | npm packaging (Node, no dependencies): `build.mjs` (seven packages from a release's verified archives), `publish.mjs` (publish order, re-run skip, backport tag, name bootstrap), `lib.mjs`, `templates/`, the main package source `tokenhound/` (launcher `bin/tokenhound.js` and README) and `test/` (`node --test`). Built packages go to `bin/npm/`. |
| `dist/pypi/` | PyPI packaging (Python stdlib only, no build backend): `build_wheels.py` (eight `py3-none` platform wheels from a release's verified archives), the launcher package `tokenhound/` (`__main__.py`, `__init__.py`, `README.md` used as the PyPI description) and `tests/` (`python3 -m unittest`, with a fake binary under `tests/testdata/`). `requirements-tools.txt` pins `twine` and `check-wheel-contents` for the release checks (Dependabot updates it). Built wheels go to `bin/pypi/`. |
| `dist/scoop/` | The Scoop manifest template `tokenhound.json.tmpl`, rendered by `tools/scoopmanifest`. The Homebrew cask is rendered by GoReleaser (`homebrew_casks` in `.goreleaser.yaml`) to `bin/release/homebrew/Casks/tokenhound.rb`. |
| `dist/docker/` | The container image: `Dockerfile` (Chainguard git base pinned by digest, the release binary per architecture, OCI labels, nonroot user) and `gitconfig` (installed read-only as `/etc/tokenhound.gitconfig` and named by `GIT_CONFIG_GLOBAL`, so mounted repositories pass git's ownership check). `scripts/docker-smoke.sh context` writes its build context to `bin/docker/`. |
| `dist/github-action/` | The GitHub Action, used by path from this repository (`uses: aiagentpro/tokenhound/dist/github-action@vX.Y.Z`, or a commit SHA): `action.yml`, bash scripts in `scripts/`, README and LICENSE. It is a distribution channel, not this repository's automation, so it is not under `.github/`; its self-test is the `action-selftest` job of `.github/workflows/ci.yml` (`uses: ./dist/github-action`). There is no separate Action repository and no Marketplace listing, which needs `action.yml` at a repository root. |
| `scripts/` | Shell scripts only (`lint-selftest.sh`, `fuzz.sh`, `fuzz-selftest.sh`, `cover-library.sh`, `reproducible-build.sh`, `reproducible-build-selftest.sh`, `npm-e2e.sh`, `pypi-e2e.sh`, `tap-publish.sh`, `tap-publish-selftest.sh`, `tag-signature.sh`, `tag-signature-selftest.sh`, `tool-pins.sh`, `tool-pins-selftest.sh`, `go-install-check.sh`, `no-benchmark-tag.sh`, `no-benchmark-tag-selftest.sh`, `docker-smoke.sh`, `docker-smoke-selftest.sh`, `docs-walkthrough.sh` (runs the CONTRIBUTING.md provider guide), `examples-run.sh`, `repo-settings.sh` (manual repository settings, run by the maintainer), `repo-settings-selftest.sh`, `demo-env.sh` (the README demo recording sandbox, run by the maintainer) and `demo-env-selftest.sh`). |
| `examples/` | Copy-paste examples, checked in CI: `github-actions/tokenhound.yml`, `pre-commit/.pre-commit-config.yaml`, `claude-code/` (hook settings) and `library/` (a Go program using `pkg/tokenhound`, run on generated fixtures). |
| `tests/` | Black-box tests that use only the public API (`tests/api`), the Action scripts (`tests/action`), the hooks (`tests/githook`, `tests/claudehook`) and the schemas (`tests/schema`). |
| `benchmark/` | The agent leak benchmark, imported with its history (git subtree): its own Go module (`benchmark/go.mod`, so the product module gains no dependency), with its own `Makefile`, `README.md`, `METHOD.md`, `RESULTS.md`, harness (`cmd/`, `internal/`), CC0 corpus templates (`templates/`), tuned competitor configs (`configs/`), coding-agent baseline images (`agents/`), pins (`tools.lock`: the TokenHound commit it builds from this checkout, competitor and agent images) and published results (`results/<date>/`). Generated output goes to `benchmark/build/` (gitignored; it holds keys without the marker). Run it with `make -C benchmark <target>`; `make bench-test` and `make bench-reproduce` delegate to it. See `docs/benchmark.md`. |
| `testdata/` | Fixtures and goldens live inside the package that uses them, never at the root. |
| `.github/` | Workflows (`ci.yml`, `codeql.yml`, `scorecard.yml`, `release.yml`, `npm-bootstrap.yml`, `labels.yml`, `issue-guard.yml`), issue forms and the pull request template, `labels.yml` (repository labels), `CODEOWNERS`, `SUPPORT.md`, Dependabot, and the release-please files `release-please-config.json` and `.release-please-manifest.json`. |
| Root files | Only what GitHub, Go and package tooling expect at the root: `README.md`, `LICENSE`, `NOTICE`, `CHANGELOG.md`, `CONTRIBUTING.md`, `CODE_OF_CONDUCT.md`, `SECURITY.md`, `GOVERNANCE.md`, `MAINTAINERS.md`, `CITATION.cff`, `.all-contributorsrc`, `go.mod`, `go.sum`, `Makefile`, `.golangci.yml`, `.goreleaser.yaml`, `.pre-commit-hooks.yaml` (the pre-commit framework reads it from the root) and `server.json` (the MCP registry manifest template; `tools/serverjson` renders its versions at release time). |

Benchmark build: code that exists only in `go build -tags benchmark` lives in files named
`*_benchmark.go` with `//go:build benchmark`, each paired with a `*_release.go` no-op
under `//go:build !benchmark` (`internal/netx/transport_*`, `internal/verify/bench_*`,
`internal/cli/benchmark_*`); `internal/benchtruth` (the ground truth loader shared by
the CLI and verify setup) holds only benchmark-tagged code. Tests of the real verify transport carry
`//go:build !benchmark`. See `docs/benchmark.md`.

Rules: no `.go` file at the module root; a new public package goes under `pkg/` and
everything else under `internal/`; build output goes to `bin/`; generated files
(coverage, dist) are never committed; planning documents never enter this repository.
