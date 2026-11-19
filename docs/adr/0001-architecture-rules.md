# ADR 0001: Architecture rules enforced in code

Status: accepted

## Context

TokenHound handles leaked credentials. A single careless log line, a stray HTTP
client or a shortcut between internal packages could print a key, send it somewhere
unexpected or let two parts of the code disagree about a result. These rules keep
that from happening, and most of them are checked by linters so they cannot drift.
Lint messages cite the rule ids below.

## Decisions

### AD-1: Pipeline stages are isolated

A scan is a pipeline of stages: source, decode, detect, suppress, verify, enrich,
grade and fixplan. Each stage talks to the next only through shared model types, and
only `internal/engine` connects the stages and decides their order.

- Stages never import each other, and never import the engine.
- Only `internal/engine` imports stage packages. One exception: `internal/agenthook`
  imports `internal/source/surface` (and no other stage) to resolve the Claude Code
  surface paths when it checks that Claude Code is installed.

Enforced by depguard rules `only-engine-imports-stages`, `agenthook-imports-only-surface`
and `stage-<name>`.

### AD-3: Key material is opaque, and error text stays out of output

Detected keys live only inside `secret.Secret`, whose printing, formatting and JSON
methods all return a redacted form (a short prefix and suffix plus the length).

- `Secret.Reveal()` may be called only in `internal/verify`, `internal/detect`,
  `internal/netx` and `internal/gitx`, where a request or a fingerprint needs the
  real value (forbidigo).
- `internal/secret` imports nothing else from TokenHound (depguard
  `secret-is-a-leaf`).
- Warnings carry only codes and locations, built with `warnx.From(err)`. Text from
  foreign errors (HTTP, URL, parser and git errors can echo request data) never
  reaches warnings or logs. Outside `internal/warnx`, `err.Error()` is not called
  (forbidigo), and error values are not passed to fmt print functions or to `log` and
  `log/slog` (`tools/errtextlint`). Wrapping with `fmt.Errorf("...: %w", err)` is
  fine.

### AD-7: All networking goes through `internal/netx`

`internal/netx` is the only package that builds HTTP clients or transports, dials
connections or builds proxies. It accepts HTTPS only, tags every call with a fixed
purpose, sends verification requests only to hosts declared in the registry, and
never follows redirects for verification.

Purposes: `verify, registry, forge, alert, image, git, ping`. Allowlists hold literal
hosts or one-label `*` templates with two or more literal labels after it, checked in the
RoundTripper before any dial. Errors are `*netx.Error` codes (`dns, tls, timeout, refused,
redirect, host_not_allowed, http_scheme, canceled, network, purpose, config`); `netx.Dials()`
counts dials for NFR7 tests; `internal/netx/netxtest` has a test CA, TLS server and proxy.

Outside `internal/netx`, forbidigo bans `http.DefaultClient`, `http.DefaultTransport`,
`http.Get`, `http.Head`, `http.Post`, `http.PostForm`, the `http.Client` and
`http.Transport` types, `net.Dial*` and `net.Dialer`, `tls.Dial`,
`tls.DialWithDialer` and `tls.Dialer`, and `httputil.ReverseProxy` and
`httputil.NewSingleHostReverseProxy`.

### AD-14: Only `internal/gitx` runs processes

`internal/gitx` is the only package that starts the `git` binary. It uses
`exec.CommandContext` with argument slices, never a shell; passes `-c core.fsmonitor=false`,
`-c core.hooksPath=<null device>`, `-c core.quotePath=false` and, for `log` and `diff`,
`--no-ext-diff --no-textconv --no-color`; builds the child environment from a short
allowlist plus `GIT_CONFIG_NOSYSTEM=1`, `GIT_TERMINAL_PROMPT=0` and `GIT_PAGER=cat`; and
validates every user-supplied ref. The one other process TokenHound starts is the OS
browser opener of `tokenhound fix --open` (`open`, `xdg-open` or `rundll32
url.dll,FileProtocolHandler`), in `internal/browser`, with an argument slice and only
for an https revoke URL. Outside `internal/gitx`, `internal/browser` and `tools/`,
forbidigo bans `exec.Command` and `exec.CommandContext` (`AD-14 exec`). A test
repository with hostile `core.fsmonitor`, `diff.external`, textconv and hooks config
proves none runs.

### AD-12 and AD-24: Config is resolved once, in trust tiers

Configuration is resolved once per run by `internal/config` (reached through the
public `config.Load`), with precedence flags, `TOKENHOUND_*` environment, the user
file, the project `tokenhound.yaml`, then defaults, into one `tokenhound.Options` that
carries parsed values only (a CA bundle as bytes, never a path). The public
`tokenhound.Scan` never reads config files or the environment; it uses only Options.

The project file may come from a hostile repository, so `network.*`, `alerts.*`,
`hook.*` and `ping` are honoured only from the user tier (detail `project_tier`); a
project file cannot disable verification, set `timeout`, lower a `limits.*` value or
`verify.timeout`, or raise `grade.f_threshold_usd_per_day` or
`verify.max_concurrency` (detail `gate_loosening`); it may raise a limit only to 4x
its default (detail `project_limit_cap`; the schema caps every `limits.*` key and
`verify.max_concurrency` in every tier); a project `fail_on` may only tighten
(unioned on top of every other layer, flags included; detail `fail_on_loosening`);
and project paths must stay inside the project root. Every ignored value is an
`untrusted_config_key` or `config_path_outside_root` warning naming the key, never
the value. `${NAME}` expands only in the user tier: in the project tier the value is
kept as a literal, with an `untrusted_config_key` warning (detail `env_reference`). Config errors and
warnings carry no config values, environment values or foreign error text (AD-3).

Enforced by tests: `internal/config` and `config` table tests for every layer, every
untrusted key, `${NAME}`, path containment and fail_on loosening, a fuzz target over
the loader, a root test that a zero-policy `Scan` ignores `TOKENHOUND_*`, `CI` and a
`tokenhound.yaml` in the scanned tree, and an import test that keeps `internal/config`
to the standard library, `model`, `internal/warnx`, `internal/yamlschema`, the
embedded schema package and the JSON Schema library. depguard
`internal-uses-model-not-root` keeps it off the library package (`pkg/tokenhound`), and
`registry-imports-model-and-data` allows the registry only the shared
`internal/yamlschema` machinery.

### AD-13: Front doors use the public API

The CLI and every other entry point call the public `tokenhound` package (the root
package), which is the only importer of `internal/engine`. Front doors and shared
packages (`cmd`, `config`, `report`, `scripts` and the non-stage `internal`
packages) never import the engine, so the library and the CLI cannot drift apart.

Enforced by depguard rule `front-doors-use-public-api`; stage imports from these
packages are already blocked by `only-engine-imports-stages`.

Related import limits: the Finding and Report model lives in the public `model`
package, which imports only the standard library (depguard `model-is-a-leaf`); the
library package re-exports it with type aliases, so `tokenhound.Finding` and
`model.Finding` are the same type. Internal packages import `model`, never the root
package (depguard `internal-uses-model-not-root`; `internal/cli`, `internal/hook` and
`internal/mcpserver` are front doors and call the library package (`pkg/tokenhound`)). `internal/warnx`
imports only `model`; `internal/registry` imports only `model`, the embed-only
`registry` data package and `internal/yamlschema`; `internal/netx` and `internal/gitx` import only `model` and
`internal/secret`; `report` imports only the library package (`pkg/tokenhound`), `model`, the standard
library, `internal/netx` and `internal/report/social` (a dependency-free hook through which
`tools/socialpreview` reaches the share card renderer without a public API, Story 4.14).

### AD-16: Test fixtures never contain realistic keys

No real or realistic-looking key is ever committed, not even a revoked one. Fixtures
are templates that expand at test time into synthetic keys carrying a
`TOKENHOUNDTEST` marker, so scanners (including TokenHound itself and GitHub push
protection) do not flag the repository, and findings from test keys are suppressed
by default.

## Consequences

- Every forbidigo pattern and depguard rule has a violating fixture under
  `internal/lintcheck/testdata/src`; `make lint-selftest` proves each rule still
  fires and that allowed packages stay clean.
- Changing a rule means changing its fixture and `internal/lintcheck/testdata/expect.txt`
  in the same pull request, and updating this record.
