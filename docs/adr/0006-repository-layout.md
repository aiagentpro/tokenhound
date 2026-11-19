# ADR 0006: Public Go packages live under pkg/, distribution channels under dist/

Status: accepted

## Context

Until 18 Nov 2026 the public Go library was the module root package: seven `.go` files
(`doc.go`, `options.go`, `scan.go`, `model.go` and their tests) sat next to the README,
licence and governance files, and the public `model`, `report` and `config` packages
were top-level directories beside `internal/`, `cmd/` and the data directories. The
GitHub Action was staged in a top-level `action/` directory, and the release-please
files sat at the root.

A first-time visitor sees the root first. Large Go projects that ship a CLI and a
library (Kubernetes, Helm, TruffleHog) keep the root for project files and group the
importable packages under `pkg/`. Moving import paths is a breaking change, so it has
to happen before the first public release, not after.

## Decision

- The public Go packages live under `pkg/`: the library entry point
  `github.com/aiagentpro/tokenhound/pkg/tokenhound` (package `tokenhound`, so caller
  code still reads `tokenhound.Scan`), and `pkg/model`, `pkg/report` and `pkg/config`.
  No `.go` file sits at the module root.
- `internal/` keeps everything private; `cmd/tokenhound` stays the only `main`.
- The GitHub Action source lives in `dist/github-action/`, next to the npm, PyPI
  and Scoop channels, because it is a distribution channel of the released binary.
  It is not under `.github/`: that directory holds this repository's own automation.
  Users reference it by path in this repository,
  `uses: aiagentpro/tokenhound/dist/github-action@vX.Y.Z` (or a commit SHA); there is
  no separate Action repository and no moving major tag. GitHub Marketplace lists only
  actions whose `action.yml` sits at a repository root, so the Action is not listed
  there. Its self-test runs from `.github/workflows/ci.yml` with
  `uses: ./dist/github-action`.
- `dist/` holds the source of each distribution channel (npm, PyPI, Scoop, the
  GitHub Action), not build output. GoReleaser writes its build output to
  `bin/release/` (set by `dist:` in `.goreleaser.yaml`), which is gitignored with
  the rest of `bin/`.
- `release-please-config.json` and `.release-please-manifest.json` live in `.github/`.
- The root keeps only what GitHub, Go and package tooling expect there: README,
  licence, NOTICE, changelog, community and governance files, `go.mod`, `go.sum`,
  `Makefile`, tool configs (`.golangci.yml`, `.goreleaser.yaml`,
  `.pre-commit-hooks.yaml`) and the MCP registry manifest `server.json`.
- README translations live in `docs/i18n/`.

## Consequences

- Library users import `github.com/aiagentpro/tokenhound/pkg/tokenhound`. The CLI,
  the JSON Report and the exit codes, which are the v1.0 stable contracts, do not
  change.
- Lint rules, the lint self-test fixtures, the threat-model evidence paths, coverage
  gates and the exported-surface golden name the new paths.
- `docs/repo-layout.md` is the reference for where new code goes.
