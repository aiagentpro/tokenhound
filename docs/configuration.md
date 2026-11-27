# Configuration

How every command resolves its configuration: flags, `TOKENHOUND_*` environment
variables, the user file and the project file `tokenhound.yaml`. For the commands and
flags see [cli.md](cli.md).

Every command resolves its configuration once, from these layers (highest first):

1. flags: `--no-verify` and `--verify` (`--verify` turns verification on over
   `verify: false` and `TOKENHOUND_VERIFY=false`; `--no-verify=false` and
   `--verify=false` change nothing; both together are a usage error), `--config`, and on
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
files. The schema is [`docs/schema/config.v1.json`](schema/config.v1.json); a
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

This release resolves and validates every key. `alerts`, `ping`, `import`,
`custom_detectors` and the archive `limits` are resolved and validated now and used
by a later release; every other key changes what TokenHound does today. Integer keys accept integral floats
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

Two variables outside this table are read by other programs, not by the
configuration: the git hook script TokenHound installs reads
`TOKENHOUND_HOOK_MISSING` (`allow` lets a commit or push through, with a warning,
when `tokenhound` is not on `PATH`; the hook blocks otherwise, see
[hooks/git.md](hooks/git.md)), and the Claude Code paths follow Claude Code's own
`CLAUDE_CONFIG_DIR` (see [hooks/claude-code.md](hooks/claude-code.md#claude_config_dir)).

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

