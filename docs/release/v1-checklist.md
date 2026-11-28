# v1.0 release checklist

The v1 release gate (NFR11) asks that every adoption blocker the PRD names works end to
end and every non-functional requirement is met. This checklist ties each promise to
the test or gate job that proves it. v1.0.0 is cut only when every `v1.0` row below is
green on `main` (see [Cutting v1.0.0](../releasing.md#cutting-v100)).

- **v1.0** rows ship in v1.0.0. An adoption-blocker row cites its end-to-end test in
  [`e2e/adoption/`](../../e2e/adoption), run by `make e2e-adoption` and by the
  `e2e-adoption` job of the nightly workflow (`.github/workflows/nightly.yml`) on
  ubuntu, macOS and Windows, so its latest passing run is a nightly run on `main`. The
  release gates run the same suite on the release commit on all three operating
  systems (`golden-inventory:e2e-<os>`).
- **v1.x** rows are deferred to the fast-follow and name the Epic 5 story that closes
  them; Story 5.23 proves each one with the same suite and removes the `v1.x` mark.

`go run ./tools/checklistcheck` (`make checklist-check`, also in `make ci` and the CI
`workflow-lint` job) fails if a PRD blocker or NFR1 to NFR10 has no row, a `v1.0` row
cites no evidence, a blocker row cites no adoption test, a cited test, job or file does
not exist, a blocker row cites an adoption test that proves another blocker (each
test names its blocker in its `row(t, ...)` call), a `v1.x` row names no story, or a
test of the adoption suite is cited by no row. The suite never skips: a missing `sh`,
`bash` or `jq` fails the row that needs it. A failing adoption test names its row and promise in the log
(`ADOPTION ROW FAILED: "<blocker>": <promise>`).

Evidence references: a `test:` reference names a Go test function as directory, dot
and function name; a `job:` reference names a workflow file under `.github/workflows`,
a slash and a job id; a `file:` reference names a file in this repository.

## Adoption blockers

| Blocker | Promise | Scope | Evidence | Latest passing run |
| --- | --- | --- | --- | --- |
| Too many false positives, CI goes red on day one | Verification by default: a dead key is reported, only a live key fails | v1.0 | `test:e2e/adoption.TestFalsePositivesVerificationByDefault` | [Nightly on main](https://github.com/aiagentpro/tokenhound/actions/workflows/nightly.yml?query=branch%3Amain+is%3Asuccess) |
| Too many false positives, CI goes red on day one | Confidence levels (high, medium, low) on every finding | v1.0 | `test:e2e/adoption.TestFalsePositivesConfidence` | [Nightly on main](https://github.com/aiagentpro/tokenhound/actions/workflows/nightly.yml?query=branch%3Amain+is%3Asuccess) |
| Too many false positives, CI goes red on day one | `.tokenhound-ignore` suppresses an accepted finding | v1.0 | `test:e2e/adoption.TestFalsePositivesIgnoreFile`, `test:tests/api.TestScanIgnoreRules` | [Nightly on main](https://github.com/aiagentpro/tokenhound/actions/workflows/nightly.yml?query=branch%3Amain+is%3Asuccess) |
| Too many false positives, CI goes red on day one | Inline `tokenhound:allow` suppresses one location | v1.0 | `test:e2e/adoption.TestFalsePositivesInlineAllow` | [Nightly on main](https://github.com/aiagentpro/tokenhound/actions/workflows/nightly.yml?query=branch%3Amain+is%3Asuccess) |
| Too many false positives, CI goes red on day one | A baseline file records existing findings, byte-identical and key-free | v1.0 | `test:e2e/adoption.TestFalsePositivesBaseline`, `test:tests/api.TestScanBaseline` | [Nightly on main](https://github.com/aiagentpro/tokenhound/actions/workflows/nightly.yml?query=branch%3Amain+is%3Asuccess) |
| Too many false positives, CI goes red on day one | `--new-only` keeps CI green on day one and still fails on a new leak | v1.0 | `test:e2e/adoption.TestFalsePositivesNewOnlyKeepsCIGreen` | [Nightly on main](https://github.com/aiagentpro/tokenhound/actions/workflows/nightly.yml?query=branch%3Amain+is%3Asuccess) |
| It only scans the working tree | Staged files | v1.0 | `test:e2e/adoption.TestBeyondWorkTreeStaged` | [Nightly on main](https://github.com/aiagentpro/tokenhound/actions/workflows/nightly.yml?query=branch%3Amain+is%3Asuccess) |
| It only scans the working tree | Full git history on all branches, with commit, author and date | v1.0 | `test:e2e/adoption.TestBeyondWorkTreeHistoryAllBranches` | [Nightly on main](https://github.com/aiagentpro/tokenhound/actions/workflows/nightly.yml?query=branch%3Amain+is%3Asuccess) |
| It only scans the working tree | `--since <commit>` | v1.0 | `test:e2e/adoption.TestBeyondWorkTreeSince` | [Nightly on main](https://github.com/aiagentpro/tokenhound/actions/workflows/nightly.yml?query=branch%3Amain+is%3Asuccess) |
| It only scans the working tree | Notebooks, located by cell | v1.0 | `test:e2e/adoption.TestBeyondWorkTreeNotebooks` | [Nightly on main](https://github.com/aiagentpro/tokenhound/actions/workflows/nightly.yml?query=branch%3Amain+is%3Asuccess) |
| It only scans the working tree | Agent surfaces in the home directory | v1.0 | `test:e2e/adoption.TestBeyondWorkTreeAgentSurfaces` | [Nightly on main](https://github.com/aiagentpro/tokenhound/actions/workflows/nightly.yml?query=branch%3Amain+is%3Asuccess) |
| It only scans the working tree | Archives (zip, tar, nested) | v1.x | Story 5.5 | - |
| It only scans the working tree | Container images and image tarballs | v1.x | Story 5.6 | - |
| Verification is scary | Only registry-declared read-only verify hosts are contacted, GET or HEAD with no body | v1.0 | `test:e2e/adoption.TestVerificationOnlyRegistryHosts` | [Nightly on main](https://github.com/aiagentpro/tokenhound/actions/workflows/nightly.yml?query=branch%3Amain+is%3Asuccess) |
| Verification is scary | Rate limits: one call per key, at most three retries on 429, reported as rate-limited | v1.0 | `test:e2e/adoption.TestVerificationRateLimits` | [Nightly on main](https://github.com/aiagentpro/tokenhound/actions/workflows/nightly.yml?query=branch%3Amain+is%3Asuccess) |
| Verification is scary | `--no-verify` makes zero network calls (CLI and library) | v1.0 | `test:e2e/adoption.TestVerificationNoVerifyMakesZeroNetworkCalls` | [Nightly on main](https://github.com/aiagentpro/tokenhound/actions/workflows/nightly.yml?query=branch%3Amain+is%3Asuccess) |
| Verification is scary | No full key in any output, log or written file | v1.0 | `test:e2e/adoption.TestVerificationNoFullKeyInAnyOutput`, `job:ci.yml/leak-test` | [Nightly on main](https://github.com/aiagentpro/tokenhound/actions/workflows/nightly.yml?query=branch%3Amain+is%3Asuccess) |
| It finds the leak but not what to do | Fix plan per finding: revoke page, replace everywhere, `git filter-repo` purge, dollars at risk with the arithmetic | v1.0 | `test:e2e/adoption.TestWhatToDoFixPlan` | [Nightly on main](https://github.com/aiagentpro/tokenhound/actions/workflows/nightly.yml?query=branch%3Amain+is%3Asuccess) |
| We already run gitleaks or TruffleHog | SARIF 2.1.0 for code scanning | v1.0 | `test:e2e/adoption.TestInteropSARIF` | [Nightly on main](https://github.com/aiagentpro/tokenhound/actions/workflows/nightly.yml?query=branch%3Amain+is%3Asuccess) |
| We already run gitleaks or TruffleHog | JSON Report valid against `docs/schema/report.v1.json` | v1.0 | `test:e2e/adoption.TestInteropJSON` | [Nightly on main](https://github.com/aiagentpro/tokenhound/actions/workflows/nightly.yml?query=branch%3Amain+is%3Asuccess) |
| We already run gitleaks or TruffleHog | GitHub Actions annotations | v1.0 | `test:e2e/adoption.TestInteropGitHubAnnotations` | [Nightly on main](https://github.com/aiagentpro/tokenhound/actions/workflows/nightly.yml?query=branch%3Amain+is%3Asuccess) |
| We already run gitleaks or TruffleHog | Import gitleaks and TruffleHog configs and ignore files | v1.x | Story 5.9 | - |
| We already run gitleaks or TruffleHog | CSV and JUnit reports | v1.x | Story 5.10 | - |
| We already run gitleaks or TruffleHog | GitLab secret-detection format | v1.x | Story 5.11 | - |
| We have dozens of repos | `tokenhound org` over a GitHub org or GitLab group with a clone cache | v1.x | Story 5.7 | - |
| Our internal gateway keys are custom | Custom YAML detectors with a verification URL | v1.x | Story 5.2 | - |
| Agents keep writing keys into config | Claude Code pre-tool hook denies a live key before the tool call runs | v1.0 | `test:e2e/adoption.TestAgentsClaudeCodePreToolHook`, `test:tests/claudehook.TestClaudeHookEndToEnd` | [Nightly on main](https://github.com/aiagentpro/tokenhound/actions/workflows/nightly.yml?query=branch%3Amain+is%3Asuccess) |
| Agents keep writing keys into config | Session-end scan of the agent's files | v1.0 | `test:e2e/adoption.TestAgentsSessionEndScan` | [Nightly on main](https://github.com/aiagentpro/tokenhound/actions/workflows/nightly.yml?query=branch%3Amain+is%3Asuccess) |
| Agents keep writing keys into config | MCP server: scan, verify status, fix plan and report with redacted keys only | v1.0 | `test:e2e/adoption.TestAgentsMCPServer` | [Nightly on main](https://github.com/aiagentpro/tokenhound/actions/workflows/nightly.yml?query=branch%3Amain+is%3Asuccess) |
| Agents keep writing keys into config | Agent skill: its commands and MCP tools work as written | v1.0 | `test:e2e/adoption.TestAgentsSkill` | [Nightly on main](https://github.com/aiagentpro/tokenhound/actions/workflows/nightly.yml?query=branch%3Amain+is%3Asuccess) |
| Agents keep writing keys into config | Codex and Cursor pre-tool hooks | v1.x | Story 5.1 | - |
| Agents keep writing keys into config | Read guard that keeps secret files out of the agent's context | v1.x | Story 5.24 | - |
| It does not fit our CI or OS | GitHub Action (in this repository, `aiagentpro/tokenhound/dist/github-action@v1.0.0`) on ubuntu, macOS and Windows | v1.0 | `test:e2e/adoption.TestCIFitGitHubAction`, `job:ci.yml/action-selftest`, `job:nightly.yml/action-selftest`, `job:nightly.yml/e2e-adoption` | [Nightly on main](https://github.com/aiagentpro/tokenhound/actions/workflows/nightly.yml?query=branch%3Amain+is%3Asuccess) |
| It does not fit our CI or OS | pre-commit framework hooks | v1.0 | `test:e2e/adoption.TestCIFitPreCommitFramework`, `job:nightly.yml/e2e-adoption` | [Nightly on main](https://github.com/aiagentpro/tokenhound/actions/workflows/nightly.yml?query=branch%3Amain+is%3Asuccess) |
| It does not fit our CI or OS | Husky | v1.0 | `test:e2e/adoption.TestCIFitHusky`, `job:nightly.yml/e2e-adoption`; on Windows the test runs the printed `.husky/pre-commit` line directly, and the commit through git and the hook (which needs a POSIX shim on PATH) runs on Linux and macOS only | [Nightly on main](https://github.com/aiagentpro/tokenhound/actions/workflows/nightly.yml?query=branch%3Amain+is%3Asuccess) |
| It does not fit our CI or OS | lefthook | v1.0 | `test:e2e/adoption.TestCIFitLefthook`, `test:tests/githook.TestManagerSnippetsEndToEnd`, `job:nightly.yml/e2e-adoption` | [Nightly on main](https://github.com/aiagentpro/tokenhound/actions/workflows/nightly.yml?query=branch%3Amain+is%3Asuccess) |
| It does not fit our CI or OS | GitLab CI, Azure Pipelines, CircleCI and Jenkins templates | v1.x | Story 5.14 | - |
| It does not fit our CI or OS | winget, Nix and cargo-binstall channels | v1.x | Story 5.18 | - |
| Slow on our monorepo | Under 10 seconds on 100k files, enforced by a performance gate | v1.x | Story 5.8 | - |
| Nobody sees the results | README badge with the grade | v1.0 | `test:e2e/adoption.TestVisibilityBadge` | [Nightly on main](https://github.com/aiagentpro/tokenhound/actions/workflows/nightly.yml?query=branch%3Amain+is%3Asuccess) |
| Nobody sees the results | PNG share card with totals only and its alt text | v1.0 | `test:e2e/adoption.TestVisibilityCard` | [Nightly on main](https://github.com/aiagentpro/tokenhound/actions/workflows/nightly.yml?query=branch%3Amain+is%3Asuccess) |
| Nobody sees the results | Slack, Teams and webhook alerts | v1.x | Story 5.13 | - |
| Nobody sees the results | Single-file HTML report | v1.x | Story 5.12 | - |
| Our data cannot leave | The egress recorder sees only the issuing provider's verify host, no telemetry or ping, and nothing from offline commands, `tokenhound mcp --no-verify` or the hook with verification off | v1.0 | `test:e2e/adoption.TestDataCannotLeave` | [Nightly on main](https://github.com/aiagentpro/tokenhound/actions/workflows/nightly.yml?query=branch%3Amain+is%3Asuccess) |
| Our data cannot leave | The opt-in usage ping (off by default, counts only) | v1.x | Story 5.22 | - |

## Non-functional requirements

| NFR | Requirement | Scope | Evidence | Latest passing run |
| --- | --- | --- | --- | --- |
| NFR1 | Accuracy: verified precision of 95% or better, recall at or above the gitleaks and TruffleHog union, reproduced from a clean checkout | v1.0 | `job:release-gates.yml/benchmark`, `job:release-gates.yml/release-gates`, `test:tools/gates.TestThresholdEdges`, `test:tools/gates.TestEvaluateRecallThresholdNamesTheUnion`, `job:nightly.yml/benchmark-reproduce` | [Release gates](https://github.com/aiagentpro/tokenhound/actions/workflows/release-gates.yml?query=is%3Asuccess) |
| NFR2 | Performance: under 10 s for 100k files, 1,000 commits per second, under 500 MB | v1.x | Story 5.8 | - |
| NFR3 | Safety: read-only verification only, never a generation call, never revoke, never a full key in any output | v1.0 | `test:e2e/adoption.TestVerificationOnlyRegistryHosts`, `test:e2e/adoption.TestVerificationNoFullKeyInAnyOutput`, `job:ci.yml/leak-test`, `job:release-gates.yml/checks` | [Nightly on main](https://github.com/aiagentpro/tokenhound/actions/workflows/nightly.yml?query=branch%3Amain+is%3Asuccess) |
| NFR4 | Reliability: deterministic output, graceful corrupt, huge and binary files, partial results on timeout | v1.0 | `test:internal/engine.TestDeterministicCorpusGolden`, `test:internal/cli.TestScanTimeoutPartialResults`, `test:internal/cli.TestScanOversizeAndBinaryFiles`, `job:nightly.yml/fuzz-short` | [Nightly on main](https://github.com/aiagentpro/tokenhound/actions/workflows/nightly.yml?query=branch%3Amain+is%3Asuccess) |
| NFR5 | Compatibility: macOS, Linux and Windows on amd64 and arm64, every v1.0 package channel, versioned config schema | v1.0 | `job:ci.yml/test`, `job:nightly.yml/test`, `job:nightly.yml/e2e-adoption`, `job:post-publish.yml/install`, `test:tools/gates.TestInstallMatrixCoversV10Channels`, `test:internal/config.TestVersion` | [Nightly on main](https://github.com/aiagentpro/tokenhound/actions/workflows/nightly.yml?query=branch%3Amain+is%3Asuccess) |
| NFR5 | Compatibility: library and CLI semver guarantee with an API compatibility gate | v1.x | Story 5.15 | - |
| NFR6 | Security: signed releases, SBOM, CodeQL, fuzzing on parsers, private vulnerability reporting | v1.0 | `job:release.yml/goreleaser`, `job:release.yml/tag-signature`, `job:codeql.yml/analyze`, `job:nightly.yml/fuzz-short`, `test:internal/fuzzcheck.TestFuzzInventory`, `file:SECURITY.md` | [Release](https://github.com/aiagentpro/tokenhound/actions/workflows/release.yml?query=is%3Asuccess) |
| NFR6 | Security: SLSA provenance and an OpenSSF Scorecard of 8 or above (recorded, not enforced, in v1.0: `job:scorecard.yml/analysis`) | v1.x | Story 5.16 | - |
| NFR7 | Privacy: no telemetry, no network calls except verification and explicit integrations | v1.0 | `test:e2e/adoption.TestDataCannotLeave`, `test:e2e/adoption.TestVerificationNoVerifyMakesZeroNetworkCalls` | [Nightly on main](https://github.com/aiagentpro/tokenhound/actions/workflows/nightly.yml?query=branch%3Amain+is%3Asuccess) |
| NFR8 | Quality: 85% coverage on core packages, golden tests for every detector and surface, end-to-end tests on all three OSes | v1.0 | `job:nightly.yml/coverage`, `test:tools/gates.TestGoldenInventoryRepo`, `job:nightly.yml/e2e-adoption`, `job:release-gates.yml/e2e`, `job:release-gates.yml/release-gates` | [Release gates](https://github.com/aiagentpro/tokenhound/actions/workflows/release-gates.yml?query=is%3Asuccess) |
| NFR9 | Support policy: latest minor supported, security fixes backported to the previous minor for 6 months (`release/vX.Y` branches) | v1.x | Story 5.16 | - |
| NFR10 | Definition of done: tests, docs, changelog entry, no full key in any output, no em or en dashes | v1.0 | `job:ci.yml/test`, `job:ci.yml/leak-test`, `job:release-gates.yml/checks`, `job:ci.yml/workflow-lint`, `file:CONTRIBUTING.md`, `file:CHANGELOG.md` | [CI on main](https://github.com/aiagentpro/tokenhound/actions/workflows/ci.yml?query=branch%3Amain+is%3Asuccess) |
| NFR11 | v1 release gate: every row above, install verified on every v1.0 channel and OS, benchmark reproducible | v1.0 | `job:release-gates.yml/release-gates`, `job:post-publish.yml/report`, `job:nightly.yml/e2e-adoption`, `file:docs/releasing.md` | [Post-publish](https://github.com/aiagentpro/tokenhound/actions/workflows/post-publish.yml?query=is%3Asuccess) |
