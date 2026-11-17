# Repository layout

Where things live, and where new code goes. Follow this for every change.

| Path | What it holds |
| --- | --- |
| `*.go` at the root | The public library API only (`package tokenhound`): `doc.go`, `options.go`, `scan.go`, `model.go` (type aliases). Nothing else; only the two white-box tests (`model_test.go`, `scan_internal_test.go`) sit beside them. |
| `cmd/tokenhound/` | The `main` package: flag wiring only, delegates to `internal/cli`. |
| `internal/` | Everything private: pipeline stages (`source`, `decode`, `detect`, `suppress`, `verify`, `enrich`, `grade`, `fixplan`), `engine`, `cli`, and helpers. New features land here. |
| `model/`, `report/`, `config/` | Public packages with stable contracts (types, report rendering, config resolution). |
| `registry/` | CC0 data (providers, surfaces, spend) plus its embed package. |
| `docs/` | Documentation, `adr/` decisions and `schema/` JSON schemas. |
| `tools/` | Go programs used for development and CI (linters, gates, test-key generator), including the release helpers `workflowcheck` (pinned actions, least-privilege permissions), `changelogrelease` (cut and print CHANGELOG.md sections) and `releasecredits` (registry contributor credits). |
| `scripts/` | Shell scripts only (`lint-selftest.sh`, `fuzz.sh`, `reproducible-build.sh`, `reproducible-build-selftest.sh`). |
| `tests/` | Black-box tests that use only the public API (`tests/api`), plus future end-to-end suites. |
| `testdata/` | Fixtures and goldens live inside the package that uses them, never at the root. |
| `.github/` | Workflows (`ci.yml`, `codeql.yml`, `release.yml`), templates, Dependabot. |
| `.goreleaser.yaml`, `release-please-config.json`, `.release-please-manifest.json` | The release chain: GoReleaser build, SBOM and signing config, and release-please config and version manifest. See `RELEASING.md`. |
| `RELEASING.md` | How releases are cut, maintainer setup and how to verify a release. |

Rules: no new Go files at the root unless they extend the public API; build output goes
to `bin/`; generated files (coverage, dist) are never committed; planning documents
never enter this repository.
