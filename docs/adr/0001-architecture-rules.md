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
- Only `internal/engine` imports stage packages.

Enforced by depguard rules `only-engine-imports-stages` and `stage-<name>`.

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
  `log/slog` (`scripts/errtextlint`). Wrapping with `fmt.Errorf("...: %w", err)` is
  fine.

### AD-7: All networking goes through `internal/netx`

`internal/netx` is the only package that builds HTTP clients or transports, dials
connections or builds proxies. It accepts HTTPS only, tags every call with a fixed
purpose, sends verification requests only to hosts declared in the registry, and
never follows redirects for verification.

Outside `internal/netx`, forbidigo bans `http.DefaultClient`, `http.DefaultTransport`,
`http.Get`, `http.Head`, `http.Post`, `http.PostForm`, the `http.Client` and
`http.Transport` types, `net.Dial*` and `net.Dialer`, `tls.Dial`,
`tls.DialWithDialer` and `tls.Dialer`, and `httputil.ReverseProxy` and
`httputil.NewSingleHostReverseProxy`.

### AD-13: Front doors use the public API

The CLI and every other entry point call the public `tokenhound` package (the root
package), which is the only importer of `internal/engine`. Front doors and shared
packages (`cmd`, `config`, `report`, `scripts` and the non-stage `internal`
packages) never import the engine, so the library and the CLI cannot drift apart.

Enforced by depguard rule `front-doors-use-public-api`; stage imports from these
packages are already blocked by `only-engine-imports-stages`.

Related import limits: the Finding and Report model lives in the public `model`
package, which imports only the standard library (depguard `model-is-a-leaf`); the
root package re-exports it with type aliases, so `tokenhound.Finding` and
`model.Finding` are the same type. Internal packages import `model`, never the root
package (depguard `internal-uses-model-not-root`; `internal/cli`, `internal/hook` and
`internal/mcpserver` are front doors and call the root package). `internal/warnx`
imports only `model`; `internal/registry` imports only `model` and the embed-only
`registry` data package; `internal/netx` and `internal/gitx` import only `model` and
`internal/secret`; `report` imports only the root package, `model`, the standard
library and `internal/netx`.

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
