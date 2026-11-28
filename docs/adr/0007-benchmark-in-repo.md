# ADR 0007: The agent leak benchmark lives in benchmark/ and builds TokenHound from the same checkout

Status: accepted

## Context

Until 19 Nov 2026 the agent leak benchmark (corpus templates, harness, method and
published results) was a second private repository. It fetched TokenHound as a Go
module at a pinned commit, so it needed `GOPRIVATE`, a read-only token in CI
(`TOKENHOUND_READ_TOKEN`), a module checksum rule in `tools.lock`, and the README
linked results in another repository. Launch would have meant making two repositories
public and keeping their links in step.

## Decision

- The benchmark lives in `benchmark/` of this repository, imported with
  `git subtree add` so its history is kept.
- `benchmark/` stays its own Go module (`benchmark/go.mod`,
  `github.com/aiagentpro/tokenhound/benchmark`). Go leaves a nested module out of the
  parent module, so the product module and its releases gain no dependency and no
  file from it.
- The benchmark never imports TokenHound (`tools/testkeys` imports internal
  packages). It pins a TokenHound commit of this repository in `benchmark/tools.lock`
  (`tokenhound.commit`). The harness checks that the commit is in the history of
  `HEAD`, exports its tree with `git archive` into a fresh per-run temporary
  directory (never reused; symlinks refused; the file list must equal
  `git ls-tree -r --name-only` of the commit) and runs `tools/testkeys`, the
  registry reader and `go build -tags benchmark ./cmd/tokenhound` there. No module download, token or second clone is involved.
- It builds the pinned commit, not the work tree: a published result keeps
  reproducing exactly after TokenHound changes (the 2026-11-18 results still match
  at commit `feecd1927feb`). Benchmarking a newer TokenHound is an explicit, committed
  pin change followed by `make publish`.
- Its CI jobs (`benchmark-*`) live in `.github/workflows/ci.yml` under the same
  triggers as the rest of CI (since Story 4.29 they run in
  `.github/workflows/nightly.yml`, daily on `main`), and check out the full history (enforced by
  `tools/workflowcheck`), since a shallow clone does not hold the pinned commit.

## Consequences

- One repository to make public; README benchmark links are relative paths
  (`benchmark/results/<date>/RESULTS.md`, `benchmark/METHOD.md`), and
  `make bench-sync` reads `benchmark/results/` by default.
- Repository-wide gates (self-scan with `--history`, dash lint, workflow checks) now
  cover the benchmark, its history included. `benchmark/build/`, which holds keys
  without the marker, is gitignored at the root and in `benchmark/.gitignore`.
- A shallow clone cannot run the benchmark: the harness says so and names
  `git fetch --unshallow`; its unit tests that need the pinned tree skip.
- The old private repository is no longer used; what happens to it is the
  maintainer's decision.
