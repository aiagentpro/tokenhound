# Go library

TokenHound is also a Go library: `github.com/aiagentpro/tokenhound/pkg/tokenhound`. The CLI, the
git and agent hooks and the MCP server all call this package; none of them reach the
scanning engine any other way, so the library sees every capability the CLI has.

## Status: experimental

The Go API is experimental. It may change in a minor release until the library gets
a semver guarantee and an API compatibility gate (Story 5.15). Every change to the
exported surface is visible in review: `tests/api/testdata/exported.golden` lists
every exported identifier of the library package, and a test fails when it changes.

The stable v1.0 contracts are:

- the CLI verbs, their flags and their exit codes;
- the JSON Report, `schema_version: 1` (`docs/schema/report.v1.json`).

If you need stability today, run the CLI with `--format json` and read the Report.

## Install

```sh
go get github.com/aiagentpro/tokenhound/pkg/tokenhound
```

The module needs Go 1.27 or newer. Import the library as
`github.com/aiagentpro/tokenhound/pkg/tokenhound` and, for config resolution, the
`github.com/aiagentpro/tokenhound/pkg/config` package.

## Example

```go
results, err := tokenhound.Scan(ctx, tokenhound.Options{
	Sources: []tokenhound.Source{tokenhound.AgentSurfaces(), tokenhound.Path(".")},
})
if err != nil {
	return err // errors.Is(err, tokenhound.ErrInvalidOptions) for bad Options
}
for f := range results.Findings {
	plan := tokenhound.FixPlan(f)
	fmt.Println(f.Provider, f.Status, f.Redacted, plan.Steps[0].Title)
}
```

Verification is on by default (`Options.Verify` is a `VerifyOptions` whose zero value
verifies); set `Verify: tokenhound.VerifyOptions{Disabled: true}` for an offline scan
that makes no network call. `DollarsAtRiskPerDay` is a `*USD`: set for verified keys,
nil otherwise. Runnable versions are the package examples (`Example_scan`,
`ExampleResults_Events`, `ExampleResults_Wait`, `ExampleFixPlan` and
`config.ExampleLoad`); they run in `go test` against generated test keys and a
loopback verification server.

## Sources

| Constructor | Scans |
| --- | --- |
| `Path(p)` | the directory `p` as a working tree (inside git: what git would commit), or the single file `p` |
| `Staged(repo)` | the added lines of the staged changes |
| `History(repo, HistoryOptions{Since: ref})` | the added lines of every commit, or of the commits after `ref` |
| `History(repo, HistoryOptions{Since: a, Until: b})` | the commits reachable from `b` but not from `a` (`Until` alone: every ancestor of `b`) |
| `History(repo, HistoryOptions{Until: b, ExcludeRemotes: true})` | the commits of `b` (HEAD when empty) that no `refs/remotes/*` ref has: what a push of a new branch adds |
| `Since(repo, ref)` | the same as `History(repo, HistoryOptions{Since: ref})` |
| `AgentSurfaces()` | the agent files in the home directory (same as `MachineSurfaces()`) |
| `ProjectSurfaces(root)` | the agent files below a project root (`.env`, `.claude/settings.local.json` and so on) |
| `SurfaceFiles(surface, files...)` | exactly `files`, parsed with the format and fields of registry surface `surface` (for example `"claude-code"`, `"claude-code-transcripts"`); no walk, missing files skipped, machine target, locations of kind surface with the absolute path |
| `Stdin()` | standard input |
| `Reader(name, r)` | any `io.Reader`, reported under `name` |

The zero `Source` is invalid. `SurfaceFiles` with an unknown surface id or no files
makes `Scan` return an error matching `ErrInvalidOptions` and `ErrInvalidSource`; a
`jsonl` file over `Limits.MaxFileBytes` is skipped whole with `file_too_large`. `docs/surfaces.md` lists the agent surfaces and
`docs/git.md` the git sources.

## Options

`Options` holds parsed values only. The library reads no config file and no
environment variable on its own, and it makes network calls only to verify keys,
through `Options.Network`. The proxy environment variables (`HTTPS_PROXY`,
`NO_PROXY`) are read only when `Network.FromEnv` is true.

| Field | Meaning |
| --- | --- |
| `Sources` | what to scan; at least one |
| `Verify` | `Disabled`, `MaxConcurrency`, `Timeout` of one call |
| `Network` | `HTTPSProxy`, `NoProxy`, `CABundle` (PEM bytes), `AllowHosts`, `FromEnv` |
| `Timeout` | stop the scan and return partial results; 0 means none |
| `Limits` | `MaxFileBytes`, `DecodeMaxDepth` and the archive bounds |
| `Ignore` | suppression rules (`docs/schema/ignore.v1.md`) |
| `Baseline` | accepted findings (`docs/schema/baseline.v1.json`); sets `NewVsBaseline` |
| `IncludeTestKeys` | keep findings from generated test keys unsuppressed |
| `IncludeIgnored` | walk files `.gitignore` excludes |
| `Deterministic`, `Now`, `ToolVersion` | pin the Report metadata |
| `FailOn`, `Grade`, `Hook`, `Alerts`, `Ping`, `Warnings` | policy carried for front doors |

There is no `Verify: true` switch and no `Suppressions` field: verification is
`Verify` (on unless `Verify.Disabled`), and suppressions are `Ignore` plus
`Baseline`.

To resolve options the way the CLI does (flags, `TOKENHOUND_*` variables, the user
config file and the project `tokenhound.yaml`, with the project tier unable to loosen
anything), call `config.Load` and then set `Sources`:

```go
opts, err := config.Load(config.Input{Root: "."})
if err != nil {
	return err // *config.Error lists every issue
}
opts.Sources = []tokenhound.Source{tokenhound.Path(".")}
```

## Events and the Report barrier

`Scan` returns at once. A scan has two outputs:

- `results.Events()` streams progress. Only three kinds are sent:
  `finding-detected` (first sighting of a credential), `location-added` (every later
  sighting) and `status-updated` (verification changed the status). Events are
  progress, never final: a finding may still be suppressed, merged or re-ranked.
  Events carry the redacted key only.
- `results.Wait()` blocks until the scan is done and returns the single final
  `*Report`, built once at the barrier, with findings in final sorted order. Every
  call returns the same Report. `results.Findings` is an `iter.Seq[Finding]` over the
  same findings; it waits for the barrier before it yields anything.

Events are queued without bound. A caller that never calls `Events()`, or calls it
and never receives, never blocks or slows the scan; a test proves this on a
10,000-file tree.

## Cancellation and timeout

When `ctx` is cancelled or `Options.Timeout` expires, the scan stops. `Scan` has
already returned, and `Wait` returns the partial Report: everything found so far plus
one `timeout` warning per incomplete source. No error is returned for it.

## Errors

`Scan` checks `Options` before it starts any work. Invalid options return nil
Results and an error that matches `ErrInvalidOptions` with `errors.Is`, and also the
specific sentinel when there is one:

| Cause | Also matches |
| --- | --- |
| no sources | `ErrNoSources` |
| a zero, empty or unscannable Source | `ErrInvalidSource` |
| a negative `Timeout`, `Limits.*`, `Verify.MaxConcurrency`, `Verify.Timeout` or `Grade.FThresholdUSDPerDay` | (the message names the field) |
| an invalid ignore rule | `ErrInvalidIgnoreRule` |
| an invalid or newer baseline | `ErrInvalidBaseline` |

Other errors: `ErrInvalidRef` (a `Since` or `Until` ref that does not resolve), `ErrGitNotFound`,
`ErrNotGitRepo` and `ErrRegistry` (a defect of the build). Error messages name a
field or an index, never a value, so they cannot carry a key.

## Redaction guarantee

No type of this package holds key material. `Finding`, `Event` and `CredentialPart`
carry only the redacted form, for example `sk-pro...a1b2 (51)` (prefix, suffix and
length), and `Location` never carries file content. Formatting any of them, or a
whole `Report`, with `%v`, `%+v`, `%#v`, `encoding/json` or the `log/slog` text and
JSON handlers shows only redacted forms; `tests/api/redaction_test.go` proves it for
single-part and multi-part credentials. `FixPlan(f)` never makes a network call and
never reads key material.
