# Repository layout

Where things live, and where new code goes. Follow this for every change.

| Path | What it holds |
| --- | --- |
| `*.go` at the root | The public library API only (`package tokenhound`): `doc.go`, `options.go`, `scan.go`, `model.go` (type aliases). Nothing else; only the two white-box tests (`model_test.go`, `scan_internal_test.go`) and the godoc examples (`example_test.go`) sit beside them. |
| `cmd/tokenhound/` | The `main` package: flag wiring only, delegates to `internal/cli`. |
| `internal/` | Everything private: pipeline stages (`source`, `decode`, `detect`, `suppress`, `verify`, `enrich`, `grade`, `fixplan`), `engine`, `cli`, and helpers. New features land here. |
| `model/`, `report/`, `config/` | Public packages with stable contracts (types, report rendering, config resolution). |
| `registry/` | CC0 data (providers, surfaces, spend) plus its embed package. |
| `docs/` | Documentation, `adr/` decisions, `schema/` JSON schemas (including `bench-truth.v1.json`, the ground truth of the benchmark build described in `benchmark.md`), `data/` data files for generated docs (`badges.yaml`), `threat-model.md` and the maintainer checklist `security-setup.md`. |
| `tools/` | Go programs used for development and CI (linters, gates, test-key generator), including the release helpers `workflowcheck` (pinned actions, least-privilege permissions, no npm token outside `npm-bootstrap.yml`, no PyPI token anywhere), `changelogrelease` (cut and print CHANGELOG.md sections), `releasecredits` (registry contributor credits), `scoopmanifest` (Scoop manifest from `checksums.txt`), `channelcheck` (Homebrew cask and Scoop manifest against a `dist/`) and `threatmodelcheck` (every test, job, lint rule and file `docs/threat-model.md` cites exists), with their shared code in `tools/internal/channel`. Tap and bucket tokens are allowed only in the `tap-publish` job of `release.yml`. |
| `packaging/npm/` | npm packaging (Node, no dependencies): `build.mjs` (seven packages from a release's verified archives), `publish.mjs` (publish order, re-run skip, backport tag, name bootstrap), `lib.mjs`, `templates/`, the main package source `tokenhound/` (launcher `bin/tokenhound.js` and README) and `test/` (`node --test`). Built packages go to `bin/npm/`. |
| `packaging/pypi/` | PyPI packaging (Python stdlib only, no build backend): `build_wheels.py` (eight `py3-none` platform wheels from a release's verified archives), the launcher package `tokenhound/` (`__main__.py`, `__init__.py`, `README.md` used as the PyPI description) and `tests/` (`python3 -m unittest`, with a fake binary under `tests/testdata/`). `requirements-tools.txt` pins `twine` and `check-wheel-contents` for the release checks (Dependabot updates it). Built wheels go to `bin/pypi/`. |
| `packaging/scoop/` | The Scoop manifest template `tokenhound.json.tmpl`, rendered by `tools/scoopmanifest`. The Homebrew cask is rendered by GoReleaser (`homebrew_casks` in `.goreleaser.yaml`) to `dist/homebrew/Casks/tokenhound.rb`. |
| `scripts/` | Shell scripts only (`lint-selftest.sh`, `fuzz.sh`, `cover-library.sh`, `reproducible-build.sh`, `reproducible-build-selftest.sh`, `npm-e2e.sh`, `pypi-e2e.sh`, `tap-publish.sh`, `tap-publish-selftest.sh`, `tag-signature.sh`, `tag-signature-selftest.sh`, `tool-pins.sh`, `tool-pins-selftest.sh`, `go-install-check.sh`, `no-benchmark-tag.sh`, `no-benchmark-tag-selftest.sh`). |
| `action/` | The GitHub Action (`aiagentpro/tokenhound-action`): `action.yml`, bash scripts in `scripts/`, README, LICENSE and its own self-test workflow. Staged here and copied to the root of the Action repository; outside the Go build, and its nested `.github/` never runs in this repository. |
| `tests/` | Black-box tests that use only the public API (`tests/api`), the Action scripts (`tests/action`), plus future end-to-end suites. |
| `testdata/` | Fixtures and goldens live inside the package that uses them, never at the root. |
| `.github/` | Workflows (`ci.yml`, `codeql.yml`, `scorecard.yml`, `release.yml`, `npm-bootstrap.yml`), templates, Dependabot. |
| `.pre-commit-hooks.yaml` | The pre-commit framework manifest (`tokenhound`, `tokenhound-pre-push`); fixed commands only, no logic. |
| `.goreleaser.yaml`, `release-please-config.json`, `.release-please-manifest.json` | The release chain: GoReleaser build, SBOM and signing config, and release-please config and version manifest. See `RELEASING.md`. |
| `RELEASING.md` | How releases are cut, maintainer setup and how to verify a release. |

Benchmark build: code that exists only in `go build -tags benchmark` lives in files named
`*_benchmark.go` with `//go:build benchmark`, each paired with a `*_release.go` no-op
under `//go:build !benchmark` (`internal/netx/transport_*`, `internal/verify/bench_*`,
`internal/cli/benchmark_*`); `internal/benchtruth` (the ground truth loader shared by
the CLI and verify setup) holds only benchmark-tagged code. Tests of the real verify transport carry
`//go:build !benchmark`. See `docs/benchmark.md`.

Rules: no new Go files at the root unless they extend the public API; build output goes
to `bin/`; generated files (coverage, dist) are never committed; planning documents
never enter this repository.
