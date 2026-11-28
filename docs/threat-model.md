# TokenHound threat model

TokenHound reads leaked credentials on developer machines and in CI. This document
lists what it protects, where untrusted input crosses into it, and, for each threat,
the architecture rule (AD-N, see `docs/adr/0001-architecture-rules.md`) that
mitigates it and the test, lint rule or CI job that proves the mitigation holds.

Report a gap privately as described in [SECURITY.md](../SECURITY.md).

## How to read and maintain this file

- Threats are grouped by trust boundary (B1 to B7) and tagged with STRIDE:
  **S**poofing, **T**ampering, **R**epudiation, **I**nformation disclosure,
  **D**enial of service, **E**levation of privilege.
- Evidence is written as backticked references with a kind prefix: `test:` then
  `<dir>.<TestName>`, `job:` then `<workflow>/<job id>`, `lint:` then a forbidigo tag
  or depguard rule from `.golangci.yml` (proved by `make lint-selftest`), and `file:`
  then a repository path.
- `go run ./tools/threatmodelcheck` (in `make ci` and the CI `workflow-lint` job)
  fails if any cited test, job, lint rule or file is renamed or removed, or if a
  threat row lacks an AD rule or evidence. Update this file in the same change that
  renames the evidence.
- Planned mitigations that have no code in this tree yet are named in plain text with
  the story that delivers them, never as evidence.

## Assets

| Asset | Why it matters |
| --- | --- |
| Detected keys | Every finding is a credential someone leaked. TokenHound must never make the leak worse by printing, logging, caching or sending the full key. |
| TokenHound-held credentials | Proxy credentials today; forge tokens and alert webhook URLs when those features ship. Held in the same opaque type as detected keys (AD-3). |
| The user machine | TokenHound runs with the user's privileges over hostile repositories and agent transcripts. It must not execute code from what it scans. |
| CI tokens | In CI it runs next to `GITHUB_TOKEN` and other secrets. The release workflow holds the OIDC identity that signs and publishes every release. |

## Trust boundaries

| ID | Boundary | Untrusted side |
| --- | --- | --- |
| B1 | Scanned content and hostile repositories | Files, git history, git config and attributes, notebooks, agent surfaces and transcripts |
| B2 | Project-tier config | `tokenhound.yaml` and other files committed to the scanned repository |
| B3 | Registry data and refresh | Provider, surface and spend YAML; a downloaded snapshot once refresh ships |
| B4 | Network and proxies | Verification endpoints, proxies, DNS, TLS |
| B5 | Agent hook stdin | The JSON an agent sends to `tokenhound hook run` |
| B6 | MCP clients | Tool calls from an MCP client to `tokenhound mcp` |
| B7 | Release supply chain | Dependencies, GitHub Actions, the release workflow, tags and distribution channels |

## B1: Scanned content and hostile repositories

| ID | STRIDE | Threat | Mitigation | Evidence |
| --- | --- | --- | --- | --- |
| B1.1 | I | A key found in a file is printed in full by a reporter, a log line or a warning. | AD-3: keys live only in `secret.Secret`, whose every print path is redacted; only four packages may call `Reveal`; foreign error text never reaches output. | `test:internal/secret.TestEveryPrintPath`, `test:internal/cli.TestLeakEveryOutput`, `test:internal/engine.TestNoKeyLeak`, `lint:AD-3 reveal`, `lint:AD-3 errtext`, `job:ci.yml/leak-test` |
| B1.2 | I | Content crafted to make a parser fail quotes the key or line text in a warning. | AD-3: warnings carry codes only, built through `warnx.From`; every fuzz target fails when a warning, issue or message repeats 8 or more bytes of its input. | `test:internal/warnx.TestNoLeak`, `test:internal/source/surface/parse.TestErrorsCarryNoContent`, `test:internal/engine.TestLeakCorpusHardening`, `file:tools/errtextlint`, `file:internal/fuzzcheck/fuzzcheck.go`, `job:nightly.yml/fuzz-short` |
| B1.3 | E | A hostile repository's git config (`core.fsmonitor`, hooks, textconv, external diff) runs code during a history scan. | AD-14: only `internal/gitx` runs git, with hardened flags, `GIT_CONFIG_NOSYSTEM=1` and an allowlisted environment; a `GIT_CONFIG_GLOBAL` file (passed only when set, as the container image does) cannot re-enable a program. | `test:internal/gitx.TestMaliciousConfigNeverRuns`, `test:internal/gitx.TestEnvIsAllowlisted`, `test:internal/gitx.TestGlobalConfigIsReadButCannotRunPrograms`, `test:internal/gitx.TestEnvGitConfigGlobal`, `lint:AD-14 exec` |
| B1.4 | T | `.gitattributes` or diff config hides added lines from the history scan. | AD-14: `--no-ext-diff --no-textconv` and fixed diff options on every call. | `test:internal/gitx.TestAttributesAndInterHunkConfigDoNotHideLines` |
| B1.5 | E | A user-supplied ref such as `--since` is parsed by git as an option. | AD-14: argument slices only, and refs are validated with `git check-ref-format` first. | `test:internal/gitx.TestValidateRef`, `test:internal/cli.TestScanGitFlagErrors` |
| B1.6 | I | A symlink in the scanned tree points outside it and TokenHound reads, and reports on, files the user did not ask to scan. | AD-5: surface and project paths resolve only under the scan root; symlinked directories are not followed. | `test:internal/engine.TestSurfaceProjectSymlinkEscape`, `test:internal/source/fs.TestSymlinkedParentDirectoryIsNotFollowed`, `test:internal/source/surface.TestSymlinkedGlobPrefixOutsideHomeIsNotRead` |
| B1.7 | D | Deeply nested encodings, huge files or pathological JSON, YAML or notebooks exhaust memory or CPU. | AD-26 and AD-11: decode depth and size budgets, parser node caps and file size limits that end in a warning, never a crash. Every parser and decoder has a fuzz target that checks these limits, and the fuzz inventory fails when a registered decoder or parse format has none. | `test:internal/decode.TestDepthLimit`, `test:internal/decode.TestSizeBudget`, `test:internal/source/surface/parse.TestDepthAndNodeCaps`, `test:internal/decode.FuzzDecode`, `test:internal/source/surface/parse.FuzzParseTOML`, `test:internal/source/surface/parse.TestKeyCutAfterReplacing`, `test:internal/gitx.FuzzParseDiff`, `test:internal/fuzzcheck.TestFuzzInventory`, `job:nightly.yml/fuzz-short` |
| B1.8 | S | Scanned content supplies the host a found key is verified against, so the key is sent to an attacker. | AD-7: verification goes only to registry-declared hosts; anything else is refused before a dial. | `test:internal/netx.TestSSRFRefusedBeforeDial`, `test:internal/verify.TestLiveHostNotInAllowlist` |
| B1.9 | R | A finding cannot be traced to the commit and author that introduced it, so nobody owns the rotation. | AD-14 and AD-2: history sources set commit, author and date on every Location, and enrich records the earliest as `first_seen`. | `test:tests/api.TestHistoryFindsDeletedKeyWithFirstSeenAndAge`, `test:internal/enrich.TestApplyFirstSeenEarliestAndAge` |
| B1.10 | T | Generated test keys in this repository are mistaken for leaks, or a real key slips in next to them. | AD-16: fixtures carry the `TOKENHOUNDTEST` marker and are suppressed by marker only; CI scans the whole history and fails on any other finding. | `test:internal/suppress.TestTestKeys`, `job:ci.yml/self-scan`, `file:tools/selfscan` |

## B2: Project-tier config

| ID | STRIDE | Threat | Mitigation | Evidence |
| --- | --- | --- | --- | --- |
| B2.1 | I | A committed `tokenhound.yaml` sets a proxy, CA bundle or allowed hosts so that machine keys are sent to an attacker. | AD-24: `network.*`, custom verifiers, `hook.*`, `alerts.*` and `ping` are honoured only from the user tier; project values are dropped with an `untrusted_config_key` warning. | `test:internal/config.TestUntrustedKeys`, `test:pkg/config.TestUntrustedProjectKeysNeverReachOptions`, `test:internal/cli.TestProjectConfigWarnings` |
| B2.2 | T | A pull request loosens `fail_on`, disables verification or raises limits to neuter the CI gate. | AD-24: a project `fail_on` can only tighten; project limits are capped; verification cannot be switched off from the project tier. | `test:internal/config.TestGateLoosening`, `test:internal/config.TestFailOnTightenAndLoosen`, `test:internal/config.TestProjectLimitCap` |
| B2.3 | I | A project value such as `${GITHUB_TOKEN}` expands an environment secret into a path or a request. | AD-12: `${NAME}` references expand only in user-tier values and stay literal in project values. | `test:internal/config.TestEnvReferences` |
| B2.4 | E | Project-tier file paths (ignore file, baseline) point outside the repository. | AD-24: project paths resolve inside the project root. | `test:internal/config.TestPathContainment` |
| B2.5 | D | A malformed or hostile config file crashes the loader or hangs on a FIFO. | AD-12 and AD-11: bounded regular-file reads, schema validation, exit 2 with a reason naming the file and line. | `test:internal/config.FuzzParse`, `test:internal/config.FuzzIgnore`, `test:internal/config.FuzzParseBaseline`, `test:internal/config.TestFIFOConfig`, `test:internal/config.TestReadBoundedRegularOnly` |
| B2.6 | S | A library caller is surprised by config the scanned tree injects. | AD-12: the public library reads no config files or environment; only `config.Load` does. | `test:tests/api.TestScanNeverReadsConfig`, `test:pkg/config.TestOptionsCarryNoPaths` |

## B3: Registry data and refresh

The registry ships embedded in the signed binary. `tokenhound providers --refresh`
(download and cosign verification of a newer snapshot, AD-6) is not built in v1.0; it
ships with Story 5.17, and its signature, identity and digest tests will be cited here
then. Until then no verb makes a registry network call.

| ID | STRIDE | Threat | Mitigation | Evidence |
| --- | --- | --- | --- | --- |
| B3.1 | T | A tampered registry snapshot changes detection or verification. | AD-6: the snapshot is embedded with `go:embed` and validated at build time, so it is covered by the release signature; refresh verification ships with Story 5.17. | `test:internal/registry.TestEmbeddedRegistryValid`, `job:release.yml/goreleaser` |
| B3.2 | E | A registry entry declares a generation endpoint or a write request, so verification spends the victim's money or changes their account. | AD-8: only `GET` and `HEAD`, or `POST` flagged `read_only` with a reviewer note; generation endpoints are denied. | `test:internal/registry.TestPostWithoutReadOnlyFailsAtMethod`, `test:internal/verify.TestVerifyBlocksAreReadOnly`, `test:internal/registry.TestVerifyURLDenylist` |
| B3.3 | S | A templated verify host such as `<resource>.openai.azure.com` is filled with a label that points elsewhere. | AD-7: template labels match `[a-z0-9-]{1,63}` and the result must match the registry suffix allowlist. | `test:internal/netx.TestTemplatedHosts`, `test:internal/registry.TestTemplateLabelMatchesSchema`, `test:internal/registry.TestHostPatternsAllowlist` |
| B3.4 | D | An entry with an unknown auth scheme or parse format bricks every run. | AD-6: the entry is skipped with a warning and the rest loads. | `test:internal/registry.TestUnknownSchemeSkipsProviderOnly`, `test:internal/registry.TestSurfaceUnknownParseFormatIsSkippedWithWarning`, `test:internal/registry.FuzzLoad` |
| B3.5 | T | A registry pull request renames or removes a released id, silently breaking baselines and ignore files. | AD-4: ids are permanent; the nightly run and `make ci` compare against the latest release. | `job:nightly.yml/ids`, `test:tools/registryids.TestCompare` |

## B4: Network and proxies

| ID | STRIDE | Threat | Mitigation | Evidence |
| --- | --- | --- | --- | --- |
| B4.1 | I | Code outside `netx` builds its own HTTP client and skips the host allowlist, proxy or TLS settings. | AD-7: only `internal/netx` may build clients, transports or dial. | `lint:AD-7 http`, `lint:AD-7 dial` |
| B4.2 | I | A verification endpoint redirects and the key follows the redirect. | AD-7: purpose `verify` never follows redirects; a redirect yields `unknown`. | `test:internal/netx.TestRedirectVerifyNotFollowed`, `test:internal/netx.TestRedirectHopLimit` |
| B4.3 | S | A man in the middle reads keys over plain HTTP, old TLS or a wrong certificate. | AD-7: HTTPS only, TLS 1.2 or later, normal certificate checks with an optional user-tier CA bundle. | `test:internal/netx.TestHTTPSchemeRefused`, `test:internal/netx.TestTLSBelow12Refused`, `test:internal/netx.TestWrongHostCertificate`, `test:internal/netx.TestCABundle` |
| B4.4 | I | Proxy credentials or the key appear in a network error message. | AD-3 and AD-7: credentials and query strings are stripped from every error, and error text never reaches warnings. | `test:internal/netx.TestLeakEveryErrorPath`, `test:internal/netx.TestErrorFormatting` |
| B4.5 | D | Verification hammers a provider and gets the user's key or IP rate-limited or banned. | AD-8: per-provider token bucket, a per-run concurrency cap and bounded backoff on 429. | `test:internal/verify.TestLivePerProviderRateLimit`, `test:internal/verify.TestLiveConcurrencyCap`, `test:internal/verify.TestLive429Forever` |
| B4.6 | I | Verification results or keys persist on disk or in a cache. | AD-8: results are cached in memory by finding id only, never with the key. | `test:internal/verify.TestLiveCacheHoldsNoKey`, `test:internal/verify.TestEvidenceDropsKeyParts` |
| B4.7 | I | `--no-verify` or a suppressed finding still makes a network call. | AD-7, AD-8 and AD-20: verification off means zero dials; suppressed candidates are never verified. | `test:internal/cli.TestNoVerifyAndConfigAndEnvMakeZeroDials`, `test:internal/engine.TestVerifyOffMakesNoDials`, `test:internal/cli.TestLiveScanSuppressedMakesNoCall` |

## B5: Agent hook stdin

`tokenhound hook run` reads the agent's pre-tool JSON from stdin (AD-18). The shared
policy and the Claude Code adapter live in `internal/hook` (Story 3.3) with per-agent
protocol golden tests; the rows below also cite the stdin and redaction guards the
hook is built on.

| ID | STRIDE | Threat | Mitigation | Evidence |
| --- | --- | --- | --- | --- |
| B5.1 | D | An agent sends an endless or huge payload and the hook stalls the agent. | AD-11 and AD-18: stdin reads are size-bounded and stop at the deadline with partial results. | `test:internal/source/stdin.TestMaxBytes`, `test:internal/source/stdin.TestBlockingReaderStopsAtDeadline`, `test:internal/cli.TestScanTimeoutPartialResults` |
| B5.2 | I | The block message shown to the agent, and so to the model provider, contains the key. | AD-3 and AD-18: hook output is built from the redacted Report only. | `test:internal/cli.TestLeakEveryOutput`, `test:internal/secret.TestEveryPrintPath`, `lint:AD-3 reveal` |
| B5.3 | E | The hook bypasses the public API and grows its own detection rules that disagree with the CLI. | AD-13: front doors call `tokenhound.Scan` and never import the engine or stages. | `lint:front-doors-use-public-api`, `lint:only-engine-imports-stages` |
| B5.4 | T | Malformed or hostile hook JSON crashes the adapter or is read as allow. | AD-18: per-agent protocol golden tests for allow, block and error; `hook.on_error` defaults to `warn-allow`. | `test:internal/hook.TestClaudeCodeInvalidPayloads`, `test:internal/hook.TestClaudeCodeProtocol`, `test:internal/hook.TestRunOutcomes`, `test:internal/hook.FuzzClaudeCodeHook`, `test:internal/hook.FuzzSessionEnd` |
| B5.5 | T | Inline `tokenhound:allow` in proposed content silences the hook. | AD-18: `hook run` does not honour inline allow. | `test:internal/hook.TestScanOptions` |

## B6: MCP clients

`tokenhound mcp` serves scan, verify status, fix plan and report tools to an MCP
client (Story 3.8, `internal/mcpserver`).

| ID | STRIDE | Threat | Mitigation | Evidence |
| --- | --- | --- | --- | --- |
| B6.1 | I | A tool result puts a full key into the model's context, transcript and provider logs. | AD-3: MCP output renders from the redacted Report; the leak tests cover MCP config surfaces and every MCP tool. | `test:internal/engine.TestLeakNotebookAndMCPScan`, `test:internal/mcpserver.TestLeakMCP`, `test:internal/cli.TestLeakEveryOutput`, `lint:AD-3 reveal` |
| B6.2 | E | An MCP server grows a second scan path that skips suppression or trust tiers. | AD-13 and AD-23: the server calls the public API and keeps only the last Report in memory. | `lint:front-doors-use-public-api` |
| B6.3 | I | An MCP tool result or error carries key material or foreign error text. | AD-3: MCP leak test over every tool; tool errors and every JSON-RPC error response, whichever method or SDK layer produced it, are fixed lines without data that never echo client input. | `test:internal/mcpserver.TestLeakMCP`, `test:internal/mcpserver.TestUnknownToolNotEchoed`, `test:internal/mcpserver.TestFixedErrorWriter`, `test:internal/mcpserver.FuzzServe` |
| B6.4 | E | A client scans outside the roots it was granted. | AD-23 and AD-24: scans are confined to the client roots. | `test:internal/mcpserver.TestRoots`, `test:internal/mcpserver.TestGitTopOutsideRoots`, `test:internal/mcpserver.TestSessionsIsolated` |

## B7: Release supply chain

| ID | STRIDE | Threat | Mitigation | Evidence |
| --- | --- | --- | --- | --- |
| B7.1 | T | A compromised or retagged GitHub Action runs in CI or release. | AD-27: every third-party action is pinned by full commit SHA; Dependabot proposes updates. | `test:tools/workflowcheck.TestRepoWorkflows`, `job:ci.yml/workflow-lint`, `file:.github/dependabot.yml` |
| B7.2 | E | A workflow token has more scope than its job needs, so a compromised step can push or publish. | AD-27: top-level `contents: read`, write scopes per job only, `id-token: write` only on signing and publishing jobs. | `test:tools/workflowcheck.TestCheck`, `job:ci.yml/workflow-lint` |
| B7.3 | I | A long-lived npm, PyPI or tap credential leaks from CI. | AD-17: npm and PyPI publish through OIDC trusted publishing with no stored token; the tap and bucket push credentials (one write deploy key per repository, SSH with pinned GitHub host keys; a fine-grained token only as fallback) live only in the protected `tap-publish` job. | `test:tools/workflowcheck.TestCheckNPMToken`, `test:tools/workflowcheck.TestCheckPyPIToken`, `test:tools/workflowcheck.TestCheckTapTokens`, `file:scripts/tap-publish-selftest.sh`, `file:scripts/github-known-hosts` |
| B7.4 | S | Someone pushes a release tag that does not come from the reviewed, signed merge on `main`. | AD-27: the `tag-signature` job requires the tag to resolve to the run's commit (`GITHUB_SHA`) and that commit to carry a GitHub-verified signature; `workflowcheck` requires every build and publish job to depend on it. | `job:release.yml/tag-signature`, `file:scripts/tag-signature-selftest.sh`, `test:tools/workflowcheck.TestTagSignatureGate` |
| B7.5 | T | Release artefacts are swapped between build and download. | AD-27: cosign keyless signature over `checksums.txt`, verified in the release before upload and again by every publishing job. | `job:release.yml/goreleaser`, `job:release.yml/npm-publish`, `job:release.yml/pypi-publish`, `job:release.yml/tap-publish` |
| B7.6 | T | A build differs from the source it claims, so nobody can check the binary. | AD-27: two independent reproducible builds must produce identical binaries. | `job:nightly.yml/reproducible-compare`, `file:scripts/reproducible-build-selftest.sh` |
| B7.7 | I | A release asset ships a key or a realistic test key. | AD-16: `bin/release/` is self-scanned before upload in the release and in the nightly snapshot. | `job:release.yml/goreleaser`, `job:nightly.yml/snapshot` |
| B7.8 | T | A vulnerable or tampered Go dependency is pulled in. | AD-27: `go mod verify`, `go mod tidy -diff` and govulncheck on every nightly run (the first two also in `make ci`); CodeQL on Go, JavaScript and Python. | `job:nightly.yml/supply-chain`, `job:codeql.yml/analyze` |
| B7.9 | R | Nobody can tell later whether the repository's security posture slipped. | AD-28: the OpenSSF Scorecard runs weekly and on `main` and publishes its score (the 8.0 gate is Story 5.16). | `job:scorecard.yml/analysis`, `file:docs/security-setup.md` |
| B7.10 | S | A release binary is a benchmark build, so verification answers come from a local ground truth file instead of the provider and a leaked key can be reported dead. | AD-28 and AD-7: the benchmark responder exists only under `-tags benchmark`; `scripts/no-benchmark-tag.sh` fails any release or snapshot binary, loose or inside the six archives listed in `checksums.txt`, whose build info lists the `benchmark` tag or that holds the responder's sentinel symbol or string, and its self-test builds a benchmark binary and proves it fails. In a benchmark build every non-verify purpose fails before any dial (`benchmark_network_blocked`; no v1.0 run uses one yet) and an unlisted credential stays `unknown` with `not_in_ground_truth`; the `ci.yml` `test` job runs these tests with `-tags benchmark`. | `file:scripts/no-benchmark-tag.sh`, `file:scripts/no-benchmark-tag-selftest.sh`, `job:release.yml/goreleaser`, `job:nightly.yml/snapshot`, `job:ci.yml/workflow-lint`, `job:ci.yml/test`, `test:internal/netx.TestDefaultBuildUsesRealTransport`, `test:internal/netx.TestBenchOtherPurposesBlocked`, `test:internal/verify.TestBenchResponderMatrix` |
| B7.11 | T | The container image or its MCP registry listing ships something other than the signed release: a swapped binary, a moved base image tag, a root user, a weakened git, or a listing in our name pointing at someone else's package. | AD-17, AD-14 and AD-27: the `docker-publish` job builds only from release archives whose sha256 matches the cosign-verified `checksums.txt`, on the Chainguard git image pinned by digest (Dependabot proposes updates), pushes by digest only, smoke-tests that digest (labels, nonroot user, entrypoint, version, history scan of a repository owned by another uid, also with `HOME` overridden, which the image's read-only `GIT_CONFIG_GLOBAL` file trusts without weakening `gitx` flags; the arm64 config from the registry), signs and verifies the multi-arch index digest with cosign keyless, and only then tags it; it is the only job with `packages: write`. Tags never move backward: `latest` and `X` only on the newest stable line, recomputed in the job so a re-run after a newer release fails. Pre-releases are not listed in the MCP registry, and the listing waits until the image is anonymously pullable. The `mcp-registry` job renders `server.json` from the tag, validated against the registry schema, publishes with GitHub OIDC (no token) only after npm, PyPI and Docker, and reads the registry API back; every package carries the server name as an ownership marker. | `job:release.yml/docker-publish`, `job:release.yml/mcp-registry`, `job:nightly.yml/docker`, `file:scripts/docker-smoke.sh`, `file:scripts/docker-smoke-selftest.sh`, `test:tools/workflowcheck.TestCheckPackagesWrite`, `test:tools/workflowcheck.TestDependabotDocker`, `test:tools/serverjson.TestRenderRelease`, `test:tools/serverjson.TestVerify`, `test:tools/serverjson.TestOwnershipMarkers` |
| B7.12 | T | A release ships that misses a v1.0 bar (benchmark accuracy, coverage, leak test, reproducibility, golden inventory) or cannot actually be installed from a channel, so users get an unproven or broken binary. | AD-28 and AD-17: the `release-gates` job evaluates every gate on the release-please pull request with `tools/gates` (thresholds tested just above and just below each one) and is a required check, so no tag is created while a gate fails or is pending; after publishing, `post-publish.yml` installs exactly the version from every v1.0 row of the install matrix on its runners, checks `version` and a fixture history scan, verifies direct downloads with `cosign verify-blob` before running them, never marks a pending row passed, and opens a `release-blocker` issue. Both workflows hold no write scope but `issues: write` for that issue. | `job:release-gates.yml/release-gates`, `job:post-publish.yml/install`, `job:post-publish.yml/report`, `test:tools/gates.TestThresholdEdges`, `test:tools/gates.TestInstallMatrixCoversV10Channels`, `test:tools/gates.TestReportMergesRuns`, `file:scripts/post-publish-install-selftest.sh`, `test:tools/workflowcheck.TestCheckGateWorkflowScopes` |

SLSA provenance (`actions/attest` in an isolated reusable workflow, AD-27) ships with
Story 5.16; `gh attestation verify` applies from then.
