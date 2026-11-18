# TokenHound

Find leaked AI keys before attackers do.

TokenHound finds leaked AI provider keys wherever developers and coding agents leave
them: agent configs and transcripts on your machine, the working tree, staged changes,
full git history, container images, archives, notebooks and whole GitHub orgs or
GitLab groups. It verifies each key safely with read-only calls, prices the exposure
in dollars at risk per day and rolls it all into an A to F grade.

> Status: early development. The repository skeleton is in place; scanning arrives in
> the next releases. See [CHANGELOG.md](CHANGELOG.md).

## Build from source

Requirements: Go 1.27 or later and git.

```sh
git clone https://github.com/aiagentpro/tokenhound.git
cd tokenhound
make build            # writes bin/tokenhound (bin/tokenhound.exe on Windows)
./bin/tokenhound --help
```

Or install straight into your `GOBIN`:

```sh
go install github.com/aiagentpro/tokenhound/cmd/tokenhound@latest
```

## Usage

```sh
tokenhound                             # this machine's agent files, plus the current repo (see docs/surfaces.md)
tokenhound agents                      # only the agent files: Claude Code, Codex, Cursor, shell history, .npmrc
tokenhound scan                        # scan the current directory
tokenhound scan path/to/repo           # scan a directory or one file
echo "$TEXT" | tokenhound scan -       # scan standard input
tokenhound scan --history              # also every commit's added lines, with first commit and age
tokenhound scan --since v1.2.0         # history after a tag, branch or commit
tokenhound scan --staged               # also the staged changes (see docs/git.md)
tokenhound scan --format json          # the JSON Report on stdout, summary on stderr
tokenhound scan --format json -o r.json             # the JSON Report to a file
tokenhound scan --format json,terminal -o reports   # reports/tokenhound.json, summary on stdout
tokenhound scan --format gha           # GitHub Actions annotations on stdout, summary on stderr
tokenhound report --from r.json        # re-render a saved Report: ./tokenhound.json, no scan, no network
tokenhound report --from r.json --format terminal   # the summary of a saved Report
tokenhound report --format json,terminal -o reports # scan . and route like scan
tokenhound fix th_3f9a0c1d2e4b5a69     # the fix plan of one finding (re-scans .; add a path or scan flags)
tokenhound fix <id> --from r.json      # the fix plan from a saved JSON Report, no scan, no network
tokenhound fix <id> --open             # also open the revoke page in your browser
tokenhound baseline                    # record today's findings in .tokenhound-baseline.json
tokenhound scan --new-only             # fail only on findings that are not in the baseline
tokenhound version                     # version, build and registry snapshot
tokenhound providers                   # providers and detectors this binary knows
tokenhound providers --format json     # the same as JSON
tokenhound providers --spend           # spend tiers, limits and prices behind dollars at risk
tokenhound providers --surfaces        # the agent files each surface reads, per OS
```

Every command accepts `--format`, `--log-format text|json` and `-v` for debug logs.
A usage error prints one line saying what is wrong and the correct form, and exits 2.

Output routing is the same for `scan`, `agents`, `report` and the bare command. One
`--format` goes to stdout, or to the `-o` file. Several (`--format json,terminal`)
need `-o <dir>`; each is written there under its file name and `terminal` goes to
stdout. When stdout carries no terminal summary, the summary goes to stderr unless
`--quiet`. Written files have mode 0600. A binary format alone needs `-o` or a
redirect when stdout is a terminal.

| Format | File under `-o <dir>` |
| --- | --- |
| `terminal` | stdout |
| `json` | `tokenhound.json` |
| `sarif` | `tokenhound.sarif` |
| `gha` | `tokenhound.gha.txt` |
| `card` | `tokenhound.png` (binary PNG) |
| `badge` | `tokenhound.svg` |

A card also prints `Alt text: ...` and an `<img>` snippet on stderr, and `scan` and
`report` take `--card-label <text>` for its caption. The other formats arrive with
their stories; until then they exit 2 with `format <name> is not available in this
version`. `--format` takes the closed list
`terminal, json, csv, junit, sarif, gha, gitlab, html, card, badge, slack, teams,
webhook`; any other name exits 2.

`tokenhound report [path|-]` renders a Report in any of these formats. With
`--from <file>` (`-` for standard input) it re-renders a saved JSON Report, validated
against the schema, with no scan and no network call; otherwise it scans path with the
same flags as `scan`. Without `--format` it writes the JSON Report to `-o` (default
`./tokenhound.json`) and prints `Wrote <file>`. It exits 0 or 1 by `fail_on` on the
Report and 2 for a usage error or an unreadable, invalid or newer `--from` file.

The terminal summary opens with a meta line, then, after a blank line and indented
two spaces, one headline sentence such as `2 live keys, $3,100 a day at risk, grade
D`, then ranked rows (status word `LIVE`, `DEAD`, `UNKNOWN`, `RATE-LTD` or `UNVER`,
provider, redacted key, dollars right-aligned, first location), the reasons for the
grade (`Why D:`) and exactly one `Next:` line naming one command to run:
`tokenhound fix <id>` for the first live key, the same scan again (without
`--no-verify`; a plain `tokenhound scan` for `report --from`) when keys are
unverified, `tokenhound fix <id>` for a dead key
(preferring one still in history), and `tokenhound hook install` when the scan is clean. Counts and dollars use
thousands separators. It shows 20 rows and `+N more findings`; `--all` shows every
row, `--quiet` prints only the headline, and `--plain` (or a terminal under 80
columns, from `COLUMNS` or the terminal size) stacks each row as `key: value` lines
without indentation. Colour follows a TTY and is off for `NO_COLOR`, `TERM=dumb`, `--no-color` and
`--plain`; words and grade letters are always printed. On a TTY, one updating
`scanning... N files, M commits` line goes to stderr (not when `CI=true` or with
`--quiet`).

`--format gha` prints one GitHub Actions workflow command per location of every
finding that is not suppressed, so the leak shows on the pull request line:
`::error` for a live key, `::warning` for an unverified high-confidence key and
`::notice` otherwise, with `file`, `line` and `col` for files and staged changes, a
title such as `Live OpenAI key ($2,880/day at risk)` and the redacted key plus the
first fix step as the message (history, image, surface, archive, notebook and stdin
locations are named in the message instead). With no findings it prints nothing.
When `GITHUB_ACTIONS=true` and the terminal summary goes to stdout, the summary is
printed in `--plain` style and the same annotations follow it on stdout (also with
`--quiet`), so a plain `tokenhound scan` step annotates the pull request.

Each target (repo, machine) gets a grade A to F with a reason, and the
overall grade is the worst: F for a live key over `grade.f_threshold_usd_per_day`
(default 500) of dollars at risk per day or in a public target, D for any live key, C
for an unverified high-confidence key, B for any other finding, A for none.

`tokenhound fix <id> [path|-]` prints one finding's fix plan: a header (status
word as in the summary, provider, redacted key, dollars per day), a `How:` line showing the dollars
arithmetic, and the numbered steps (revoke, replace, purge, check usage, ScopeKeeper)
with each command on its own line, ready to paste. The finding comes from a saved
Report (`--from r.json`, `-` for standard input; validated against the report schema)
or from a new scan of path with the same scan flags, which writes nothing.
`--format json` prints `{schema_version, id, provider, status, redacted, fix_plan}`.
TokenHound never revokes a key and never contacts a revoke page: `--open` only hands
the https revoke URL to your OS browser. `fix` exits 0 when the plan was printed and
2 for a bad or unknown id or an unreadable, invalid or newer `--from` file.

`scan` exit codes: `0` no unsuppressed finding matched `fail_on` (by default, no live
key) and no warning matched `fail_on.warnings`, `1` at least one did, `2` a usage
error, an invalid config, ignore or baseline file, a path that cannot be scanned or a fatal error. Findings from generated test keys are suppressed unless
`--include-test-keys` is given. The JSON Report follows
[`docs/schema/report.v1.json`](docs/schema/report.v1.json) (schema version 1), and every
Report golden and end-to-end JSON output in this repository is validated against it.

Silence false positives and accepted findings with a `.tokenhound-ignore` file at the
scan root (or the file `ignore_file` names) and inline `tokenhound:allow` comments on
the match line or the line above it. Rules are `path:<glob>`, `loc:<path>:<line>`,
`id:th_<16 hex>` and `detector:<id>`; `<user config dir>/tokenhound/ignore` holds
rules for machine locations. `id:` and `detector:` suppress the whole finding;
`path:`, `loc:` and inline markers suppress it only when every location is covered,
so a key also present in an unignored file stays active. Suppressed findings are
never verified, sort last, are left out of the grade and `fail_on`, and the terminal
shows them as one `<n> suppressed (see --format json)` line. A malformed rule or a
missing configured ignore file exits 2. See
[`docs/schema/ignore.v1.md`](docs/schema/ignore.v1.md).

Roll out on an existing repository without red CI on day one: `tokenhound baseline
[path]` scans like `scan` (keys are not verified, `fail_on` is not applied, any
existing baseline is never read) and writes every unsuppressed finding to
`.tokenhound-baseline.json` at the scan root, or to the `baseline` config path. The
file follows [`docs/schema/baseline.v1.json`](docs/schema/baseline.v1.json):
`{schema_version: 1, tool_version, registry_snapshot, findings[{id, provider,
detector, redacted}]}` sorted by id, with no status, locations or timestamps, so an
unchanged repository gives a byte-identical file. It prints `Wrote 12 findings to
.tokenhound-baseline.json` (`--format json`: `{"path": ..., "count": ...}`). Commit
it. Every later scan sets `new_vs_baseline` on unsuppressed findings (`false` when
the id is in the baseline); baselined findings are still verified, graded and shown.
`scan --new-only` (or `new_only: true` in the user file, or `TOKENHOUND_NEW_ONLY`)
leaves them out of `fail_on`, and the terminal adds `12 baselined findings not counted
for failure (--new-only)`. Without a baseline file every finding counts and a
`baseline_missing` warning is added (it fails the run only when listed in
`fail_on.warnings`). An invalid baseline, or one with a newer `schema_version`, exits
2 with `<file>: <field>: <message>`. A project `tokenhound.yaml` cannot set
`new_only: true` (it would loosen the gate).

Inside a git repository `scan` reads what git would commit (tracked files plus
untracked files that are not ignored); `--include-ignored` walks everything. `--history`,
`--since <ref>` and `--staged` add commit and staged locations, and findings with commit
locations get `first_seen` and `age_days`. See [`docs/git.md`](docs/git.md).

`scan` also finds keys hidden in base64 (standard and URL-safe), percent-encoding,
JSON escapes and env-file values, nested up to `limits.decode_max_depth` levels, and
reports them at the line and column where the encoded form starts. Every finding has
a `confidence` (`high`, `medium` or `low`) computed from the pattern, entropy,
keyword context and decoding; a built-in `generic.high-entropy` detector catches
high-entropy values assigned to `api_key`, `token` or `secret` names. The encodings,
the generic detector and the confidence rule table are documented in
[`docs/detection.md`](docs/detection.md).

Providers detected today: OpenAI, Anthropic, Google Gemini, Google Vertex AI, Azure
OpenAI, AWS (access key pairs and Amazon Bedrock API keys), Mistral AI, Cohere, Groq,
xAI, DeepSeek, OpenRouter, Perplexity, Together AI, Fireworks AI, Hugging Face,
Replicate, ElevenLabs, Stability AI, Voyage AI, Jina AI, Pinecone, LangSmith,
Langfuse, Helicone and Cerebras (`tokenhound providers` lists them with their
detectors). In v1.0 verification covers OpenAI, Anthropic, the Story 1.10 frontier set and
Hugging Face; the other twelve (Together AI through Cerebras, without Hugging Face)
are detected only. Two-part credentials, an AWS access key id with its secret access
key, an Azure OpenAI key with its resource endpoint or a Langfuse secret key with its
public key, are reported as one finding when both parts are in the same file; a key id found without its secret is reported alone with
`confidence: low` and `status_reason: unpaired`.

## Configuration

Every command resolves its configuration once, from these layers (highest first):

1. flags: `--no-verify` (`--no-verify=false` changes nothing), `--config`, and on
   `scan` `--fail-on-status`, `--fail-on-warnings`, `--fail-on-min-dollars` and
   `--timeout`;
2. `TOKENHOUND_*` environment variables;
3. the user file `<user config dir>/tokenhound/config.yaml` (for example
   `~/.config/tokenhound/config.yaml` on Linux);
4. the project file `tokenhound.yaml` at the scan root (`scan <dir>`, a scanned
   file's directory, or the working directory for `scan -` and other commands);
   `--config <file>` (relative to the working directory; also spelled
   `--project-config`) replaces it, and relative paths inside it resolve against the
   scan root;
5. defaults.

On `scan`, `report` and the bare command, `--ignore-file <file>` and
`--baseline <file>` (relative to the working directory) replace the project ignore
file and the baseline file. CI passes the base branch copies of all three files this
way (the GitHub Action does), so a pull request cannot silence its own leak.

Each set value replaces the one below it; lists replace whole. The exceptions are
the gate keys of the project file (see trust tiers below): a project `fail_on` is
unioned on top of every other layer, flags included, so it can only add statuses or
warning codes or lower the minimum; a project `limits.*` or `verify.timeout` value
applies only when it is higher than the value from the other layers (a limit at most
to 4x its default), and a project `grade.f_threshold_usd_per_day` or
`verify.max_concurrency` only when it is lower. Config files must be regular
files. The schema is [`docs/schema/config.v1.json`](docs/schema/config.v1.json); a
missing `version` means 1. An invalid config fails every command with exit 2 and one line per problem, for
example `tokenhound.yaml:7: fail_on.status[1]: value must be one of live, dead,
unknown, rate-limited, not-verified`.

```yaml
version: 1
verify: true                      # or {enabled, max_concurrency: 8, timeout: 10s}
fail_on: { status: [live], min_dollars_at_risk: 0, warnings: [] }
ignore_file: .tokenhound-ignore
baseline: .tokenhound-baseline.json
import: { gitleaks: .gitleaks.toml, trufflehog: .trufflehog-ignore }
custom_detectors: detectors/
timeout: 120s                     # absent: no timeout; not from tokenhound.yaml
grade: { f_threshold_usd_per_day: 500 }
new_only: false                   # true: baselined findings do not fail; not from tokenhound.yaml
limits: { max_file_bytes: 10485760, archive_max_bytes: 268435456, archive_max_depth: 5,
          archive_max_entries: 10000, decode_max_depth: 3 }
# User file only:
alerts: { slack_webhook_env: SLACK_WEBHOOK }
network:
  https_proxy: ${HTTPS_PROXY}
  no_proxy: internal.example
  ca_bundle: /etc/ssl/corp.pem
  allow_hosts: [llm.internal.example]
hook: { mode: block, on_error: warn-allow }
ping: false
```

This release resolves and validates every key, but only `fail_on`, `timeout`,
`ignore_file`, `baseline`, `new_only` and `limits.max_file_bytes` change what a scan does today. `verify`, `grade`, `network`,
`hook`, `alerts`, `ping`, `import` and `custom_detectors`
are resolved now and used by later releases. Integer keys accept integral floats
such as `8.0`. `${NAME}` may appear anywhere a string can, including inside a
one-line `{ ... }` mapping such as
`network: { https_proxy: ${HTTPS_PROXY}, ca_bundle: /etc/ssl/corp.pem }`.

Durations are Go duration strings such as `90s` or `2m30s`. `timeout`,
`verify.timeout` and `alerts.timeout` must be greater than 0, and `verify.timeout`
and `alerts.timeout` at most `5m`. `verify.max_concurrency` is at most 64.

Every tier, the project file included, is bounded by the schema maxima:
`limits.max_file_bytes` at most 1073741824 (1 GiB), `archive_max_bytes` at most
4294967296 (4 GiB), `archive_max_depth` at most 20, `archive_max_entries` at most
1000000 and `decode_max_depth` at most 10. A larger value is a config error. The
project file may raise a limit only to 4x its default: `max_file_bytes` 41943040
(40 MiB), `archive_max_bytes` 1073741824 (1 GiB), `archive_max_depth` 20,
`archive_max_entries` 40000 and `decode_max_depth` 10; a higher project value is
ignored with an `untrusted_config_key` warning (detail `project_limit_cap`).

These are the only environment variables read; other `TOKENHOUND_*` names are
ignored. A variable that is set but empty counts as unset, except
`TOKENHOUND_FAIL_ON_WARNINGS`, where empty means no warning codes. An empty
`--fail-on-status` is a usage error.

| Variable | Key |
| --- | --- |
| `TOKENHOUND_VERIFY` | `verify` (`true`, `false`, `1`, `0`) |
| `TOKENHOUND_VERIFY_MAX_CONCURRENCY` | `verify.max_concurrency` |
| `TOKENHOUND_VERIFY_TIMEOUT` | `verify.timeout` |
| `TOKENHOUND_FAIL_ON_STATUS` | `fail_on.status` (comma separated) |
| `TOKENHOUND_FAIL_ON_MIN_DOLLARS_AT_RISK` | `fail_on.min_dollars_at_risk` |
| `TOKENHOUND_FAIL_ON_WARNINGS` | `fail_on.warnings` (comma separated; empty means none) |
| `TOKENHOUND_TIMEOUT` | `timeout` |
| `TOKENHOUND_GRADE_F_THRESHOLD_USD_PER_DAY` | `grade.f_threshold_usd_per_day` |
| `TOKENHOUND_HOOK_MODE` | `hook.mode` |
| `TOKENHOUND_HOOK_ON_ERROR` | `hook.on_error` |
| `TOKENHOUND_PING` | `ping` |
| `TOKENHOUND_NETWORK_HTTPS_PROXY` | `network.https_proxy` |
| `TOKENHOUND_NETWORK_NO_PROXY` | `network.no_proxy` |
| `TOKENHOUND_NETWORK_CA_BUNDLE` | `network.ca_bundle` |
| `TOKENHOUND_NETWORK_ALLOW_HOSTS` | `network.allow_hosts` (comma separated) |
| `TOKENHOUND_LIMITS_MAX_FILE_BYTES` | `limits.max_file_bytes` |
| `TOKENHOUND_NEW_ONLY` | `new_only` (`true`, `false`, `1`, `0`) |

With `CI=true`, `fail_on.warnings` defaults to `[timeout, file_too_large]`, so a scan
cut short by its timeout, or one that skipped a file over `limits.max_file_bytes`
(a key in it would go unseen), fails the build. A project `tokenhound.yaml` cannot drop
either; set `TOKENHOUND_FAIL_ON_WARNINGS` or the flag in your own environment to change it.

Trust tiers: a repository can be hostile, so the project file cannot redirect network
traffic or weaken your gate. From `tokenhound.yaml`, `network.*`, `alerts.*`, `hook.*`
and `ping` are ignored; it cannot disable verification (`verify: false`), set
`new_only: true` or `timeout`, lower a `limits.*` value or `verify.timeout` (higher values apply, a limit
at most to 4x its default) or raise `grade.f_threshold_usd_per_day` or
`verify.max_concurrency` (lower values apply);
`fail_on` may only tighten (add statuses or warning codes, lower the minimum); and
paths must stay inside the project root. Each ignored value becomes an
`untrusted_config_key` warning (detail `project_tier`, `gate_loosening`,
`project_limit_cap` or `fail_on_loosening`) or a `config_path_outside_root` warning,
naming the key (never its value), logged and added to the Report. A `${NAME}`
reference in the project file is not expanded: the value is kept as a literal, with
an `untrusted_config_key` warning (detail `env_reference`). In the user file, `${NAME}` expands from the environment (an unset
name expands to nothing).

Files larger than `limits.max_file_bytes` (and stdin over it) are skipped with a
`file_too_large` warning and do not fail the run by default (they do under `CI=true`);
add `file_too_large` to `fail_on.warnings` to fail on it elsewhere. Files with a NUL byte
in their first 8 KiB are skipped as binary without a warning and counted in
`meta.binary_skipped`. For a `.ipynb` notebook the limit applies to the cell
text (image outputs do not count; the raw file may be up to 8 times larger).

With `--deterministic` the JSON Report is byte-identical across runs and operating
systems: paths use forward slashes (machine paths start with `~/`), output uses LF only,
and every list and map is sorted with a total order (byte order of the full key, no
locale, no file system order). A corpus test pins this against a golden on macOS, Linux
and Windows. If `--timeout` expires, the Report holds what was found, one `timeout`
warning per incomplete source and the terminal line "Partial results: scan stopped at Ns.
N sources incomplete."; the exit code follows `fail_on` (`1` when `fail_on.warnings` lists
`timeout`, the default under `CI=true`).

## Development

```sh
make help             # list targets
make tools            # install the pinned golangci-lint
make release-tools    # install the pinned goreleaser (for make snapshot)
make test             # unit tests with the race detector
make lint             # golangci-lint, including the architecture rules
make lint-selftest    # prove every architecture lint rule still fires
make dash-lint        # no em dashes, en dashes or ellipsis characters
make leak-test        # no output ever shows more of a key than its redacted form
make self-scan        # scan this repository; fails on any unsuppressed finding
make cover            # per-package coverage
make cover-core       # fails if a core package is below COVER_MIN (default 85) percent
make cover-library    # fails if the public Go library is below COVER_MIN (default 85) percent
make snapshot         # local cross-builds into dist/, nothing is published
```

See [CONTRIBUTING.md](CONTRIBUTING.md) before opening a pull request.

## Security

Please report vulnerabilities privately through
[GitHub security advisories](https://github.com/aiagentpro/tokenhound/security/advisories/new).
See [SECURITY.md](SECURITY.md).

## License

TokenHound is licensed under the [Apache License 2.0](LICENSE). The registry data
under [`registry/`](registry/) is dedicated to the public domain under
[CC0 1.0](registry/LICENSE). See [NOTICE](NOTICE).
