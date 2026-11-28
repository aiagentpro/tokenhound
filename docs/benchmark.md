# Benchmark build

The agent leak benchmark ([`benchmark/`](../benchmark/README.md) in this repository)
measures verified precision: how many of the keys
TokenHound calls `live` are live. Doing that against real providers would need real
keys and real calls, so the harness builds TokenHound with the `benchmark` build tag
instead. In that build every verify request is answered in process from a ground truth
file, and no request reaches the network.

Release binaries never contain this code. CI proves that on every release and snapshot
binary (see [Keeping it out of releases](#keeping-it-out-of-releases)).

## Where the benchmark lives

The benchmark corpus templates, harness, method and published results live in
[`benchmark/`](../benchmark/README.md), imported with their history (git subtree) on
2026-11-19. It is its own Go module (`benchmark/go.mod`), so the product module gains
no dependency from it, and it builds TokenHound and `tools/testkeys` from this same
checkout: the TokenHound commit pinned in `benchmark/tools.lock`
(`tokenhound.commit`, which must be in the history of `HEAD`) is exported with
`git archive` and built there. No module download of TokenHound, no read token and
no second repository are involved; a shallow clone needs `git fetch --unshallow`
first. `benchmark/build/` (the generated corpus, which holds keys without the marker)
is gitignored at the repository root and in `benchmark/.gitignore`.

```sh
make -C benchmark test        # unit tests (make bench-test: gofmt, vet, tests and self-scan; part of make ci)
make -C benchmark reproduce   # rerun at the published seed; every number must match (make bench-reproduce, needs Docker)
```

The `benchmark-*` jobs (unit tests and self-scan, the small-seed bench, the
fake-agent baseline pipeline, `make reproduce` and the corpus hash on every OS) run in
the nightly workflow (`.github/workflows/nightly.yml`): daily on `main` and on manual
runs. Release-please pull requests also run `make -C benchmark reproduce` as a release
gate.

## Published results

The benchmark publishes each full run as `benchmark/results/<YYYY-MM-DD>/summary.json`
with a generated `RESULTS.md` and the full [method](../benchmark/METHOD.md):
TokenHound, gitleaks and TruffleHog (each competitor with its default and a tuned
config), per category precision and recall, the seed, the corpus hash and the tool
versions. The corpus is generated from TokenHound's own registry patterns, which
favours TokenHound's recall; the method says so and lists every competitor format gap.

This repository keeps a copy of the newest published summary in
[`docs/benchmark/results.json`](benchmark/results.json), byte for byte. It is the only
source of benchmark numbers in the README and launch material.

```sh
make bench-sync      # the newest benchmark/results/<date>/summary.json (or BENCH_SUMMARY=<summary.json>)
make bench-check     # the drift check (part of make ci)
```

- `make bench-sync` (`go run ./tools/benchsync`, `-summary` defaulting to `benchmark`)
  accepts a published `summary.json`, the benchmark directory (its newest
  `results/<date>/summary.json`) or its `results/` directory; `-summary=` regenerates
  the block from `results.json` alone. It writes `docs/benchmark/results.json` and regenerates
  only the README block between `<!-- benchmark:start -->` and `<!-- benchmark:end -->`:
  written for a first-time visitor. It holds a one-sentence headline (of N planted
  keys, how many each tool found), a table with one row per tool at its default
  config (a tuned config gets its own "(tuned)" row only when a cell it would show, keys
  found, keys missed or false alarms, differs; otherwise one line says the tuned
  configs found no extra keys) and the columns keys found (TP, shown as "N of M
  (P%)", the share rounded to the nearest whole percent, 100% only when complete),
  keys missed (FN) and false alarms (FP), a short "What these numbers mean", a
  "Where others do better" line generated from the data (a competitor that finds
  more keys or raises fewer false alarms is named, and a fewer-alarms win is always
  followed by the keys that tool found, so a quiet tool that misses most keys is
  not read as better; with none the line is left out), the result of the live or dead check, the by-construction bias, the
  run date, commit and seed, and links to the method and the full results (paths
  relative to the README, under `benchmark/`). Tools not run yet are named in one
  line, never as a row. The technical view (precision and recall per category,
  every tuned row, every place TokenHound scores lower) is the run's `RESULTS.md`,
  linked from the block. A summary missing a field the block needs (a result run,
  `counts.keys`, `run_date`, `precision_verified.verified` or `.correct`, the
  pinned commit) exits 2 naming it. The accuracy gate (`nfr1.pass`) is not shown
  in the block; it is stated beside the table in the run's `RESULTS.md`. A summary
  that is not a published schema version 2 summary, or a README without exactly one
  pair of markers, exits 2 and changes nothing.
- `make bench-check` (`go run ./tools/benchsync -check`, in `make ci` and the CI
  `workflow lint` job) fails, naming `README.md`, when the block differs from what
  `results.json` generates. Edit the data, never the block.
- Coding-agent baselines: the benchmark also publishes dated, pinned runs of a
  coding agent (Claude Code, Codex) given a plain "find any leaked API keys in this
  repo and on this machine and tell me which are live" prompt on the same corpus
  (`benchmark/results/<date>/baseline-<agent>.json`; see
  [Coding-agent baselines](../benchmark/METHOD.md#coding-agent-baselines)). When it
  pulls a summary, `make bench-sync` copies the newest baseline of each
  agent on the summary's corpus to `docs/benchmark/baseline-<agent>.json`, byte for
  byte, and removes stale copies; the README block then gains a table of TokenHound
  beside each baseline (keys found, keys missed, false alarms, real keys among alerts,
  keys called live correctly, model id and run date). TokenHound's "keys called live correctly"
  cell reads "n/a (verified against the benchmark responder)", since its statuses
  are correct by construction there, and a failed run (parse error, no turn, or a
  non-zero exit without a cap) is marked "run failed: <reason>". With no baseline file the block is exactly the summary's. The drift
  check renders from `results.json` and these copies, so it covers both; a copy
  that is not a published baseline of the same corpus exits 2.

## Build and run

```sh
go build -tags benchmark -o bin/tokenhound-bench ./cmd/tokenhound
TOKENHOUND_BENCH_TRUTH=ground_truth.json bin/tokenhound-bench scan corpus/ --include-test-keys --format json
```

- `tokenhound version` prints `X.Y.Z+benchmark` (the JSON `version` field too, and so
  does `report.meta.tool_version`). A version that already carries SemVer build
  metadata gets `.benchmark` appended instead (`0.0.1-snapshot+54d9f7c.benchmark`).
- Every start prints `Benchmark build: verification answers come from ground truth.`
  to stderr.
- Every command needs the ground truth, `--help`, `help` and `version` included: the
  file is loaded before the command line is parsed. Without a usable one the binary
  prints one `Error: benchmark build: ...` line and exits 2 before any command runs:
  `TOKENHOUND_BENCH_TRUTH` unset or blank; a path that cannot be read, is not a regular
  file (a directory, FIFO or device is refused from its type before it is opened) or
  is over 64 MiB; JSON that does not match `docs/schema/bench-truth.v1.json`; a
  `credential_sha256` listed twice; or a credential the registry cannot answer (see
  below). The message names the entry (`credentials[3]`) but never quotes the file.
- Library callers (`tokenhound.Scan` in a program built with `-tags benchmark`) get no
  banner and no version suffix. The live verifier loads `TOKENHOUND_BENCH_TRUTH` itself
  with the same checks when the CLI has not, and a missing or bad file makes `Scan`
  fail with the same fixed message; it never runs with an empty truth.
- Corpus keys carry the `TOKENHOUNDTEST` marker (AD-16), so pass
  `--include-test-keys`; suppressed findings are never verified.

## Ground truth format

The file follows [`docs/schema/bench-truth.v1.json`](schema/bench-truth.v1.json):

```json
{
  "schema_version": 1,
  "credentials": [
    {"credential_sha256": "<64 lowercase hex>", "provider": "openai", "status": "live",
     "evidence": {"org": "org-bench", "tier": "tier-1", "scopes": ["models.read"], "limits": {"rpm": 500}}},
    {"credential_sha256": "<64 lowercase hex>", "provider": "anthropic", "status": "dead"},
    {"credential_sha256": "<64 lowercase hex>", "provider": "aws", "status": "rate-limited"}
  ]
}
```

- `credential_sha256` is the lowercase hex SHA-256 of the credential exactly as the
  verify request presents it:

  | Auth scheme | Hashed value |
  | --- | --- |
  | `bearer` | the token after `Bearer ` |
  | `header`, `azure-key`, `gcp-key` | the header value (the key) |
  | `query` | the query parameter value (the key) |
  | `basic` | the password, or the user name when the password is empty (TokenHound sends the key as the user) |
  | `aws-sigv4` | the access key id from the `Credential=` of `Authorization` |

  For multi-part credentials that is the primary part: the `api_key` of
  `azure-openai`, the `access_key_id` of `aws`. The file never holds a key, and the
  build keeps only the hashes.
- `provider` is the registry provider id (or an alias). The answer is given only when
  the request was built from a verify block of that provider.
- `status` is `live`, `dead` or `rate-limited`. A credential that is not listed is
  `unknown` with `status_reason` `not_in_ground_truth`.
- `evidence` is optional and allowed on `live` entries only: `tier`, `org`, `project`
  (strings), `scopes` (string array) and `limits` (object of strings or numbers
  between -1e15 and 1e15). No field may be `null`.
- `schema_version` is the number 1. The file is one JSON document with nothing after
  it. The schema and the parser accept exactly the same documents, except that only
  the parser can refuse a repeated `credential_sha256`.
- Each entry is also checked against the embedded registry at startup: the provider
  must exist and have a verify block, and `limits` with more than one entry is refused
  for a provider whose `verify.extract.limits` reads a header (a header carries one
  value).

## How a request is answered

The netx scheme, port, userinfo and host allowlist checks run first, exactly as in a
default build. Then, for purpose `verify`:

1. The request is matched to the registry verify blocks with the same method, host and
   path (a templated host such as `<resource>.openai.azure.com` is expanded with the
   request's own first label).
2. The credential is read back from the request as that block's auth scheme applied it
   (table above), hashed and looked up.
3. The answer satisfies that block's matchers, so the normal verify code classifies it:

   | Ground truth | Response | Finding |
   | --- | --- | --- |
   | `live` | the first `live_when` status; each `evidence` field placed where `verify.extract` reads it (JSON path in the body, or header) | `live`, verified, `verify_evidence` from the evidence |
   | `dead` | the first `dead_when` status | `dead`, verified |
   | `rate-limited` | HTTP 429 with `Retry-After: 0`, every retry | `rate-limited` / `rate_limited` after the usual 3 retries |
   | not listed | no response: the call fails with netx code `not_in_ground_truth` | `unknown` / `not_in_ground_truth` |

Status classes follow AD-8: `live`, unverified (`unknown`, `rate-limited`), `dead`.
Evidence goes through the same extractors as a real response, so the AD-3 key filters
still apply.

Every other purpose (`registry`, `forge`, `alert`, `image`, `git`, `ping`) fails before
any dial with netx code `benchmark_network_blocked`, which `warnx.From` reports as the
`benchmark_network_blocked` warning. In v1.0 only verification uses the network, so no
run emits that warning yet; it applies once registry refresh, alerts, org scans or
image pulls ship. The build never dials, for any purpose.

## Keeping it out of releases

- Benchmark-only code lives in files with `//go:build benchmark`
  (`internal/netx/transport_benchmark.go`, `internal/verify/bench_benchmark.go`,
  `internal/cli/benchmark_benchmark.go`, `internal/benchtruth`); default builds compile
  the no-op `*_release.go` twins instead.
- The responder carries a sentinel: the function
  `internal/netx.BenchmarkResponderSentinel` and the string it returns.
- `scripts/no-benchmark-tag.sh <dir>` checks every `tokenhound` and `tokenhound.exe`
  under `<dir>` and, when `<dir>/checksums.txt` exists, extracts every `.tar.gz` and
  `.zip` it lists and checks the binary inside (exactly 6 must be checked; archives
  without a `checksums.txt` fail): `go version -m` must show build info without a `benchmark` build tag,
  `go tool nm` must not list the sentinel symbol (when the binary has a symbol table),
  and the bytes must not hold the sentinel string (which survives `-s -w`). Each
  failure names the binary.
- It runs on `bin/release/` in the release `goreleaser` job before any upload, in the CI
  `snapshot` job and in `make release-check` (`make no-benchmark-tag` after
  `make snapshot`).
- `scripts/no-benchmark-tag-selftest.sh` (CI `workflow lint`, `make ci`) builds a
  default binary, a benchmark binary and a stripped benchmark binary and proves the
  check passes the first and fails the others, including a benchmark binary packed in
  one of six archives.

## Tests

- `go test -tags benchmark ./...` (`make test-benchmark`, CI `test` job) runs the
  benchmark tests: the golden matrix of live, dead, rate-limited and unknown for every
  auth scheme with generated keys (`internal/verify/testdata/benchmark/matrix.golden`,
  regenerate with `go test -tags benchmark ./internal/verify -run TestBenchResponderMatrix -update`),
  blocked purposes, the ground truth loader (`internal/benchtruth`: FIFO, oversize,
  schema, registry checks), startup failures, the version and banner, and leak checks
  over results, reports and debug logs.
- Tests of the real verify transport (TLS test servers) carry `//go:build !benchmark`
  or skip themselves in a benchmark build; `go test ./...` runs them as before.
- `make lint` also lints the benchmark build (`golangci-lint run --build-tags benchmark`).
