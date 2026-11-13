# Changelog

All notable changes to this project are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Added

- Repository skeleton: Go module, package layout, `tokenhound --help`.
- Apache-2.0 licence for the code and CC0-1.0 for registry data; contributing,
  security, governance and code of conduct documents.
- Lint gates for architecture rules (secret reveal, HTTP clients, error text, stage
  imports) with a self-test, a dash lint, a cross-OS CI matrix, CodeQL and GoReleaser
  snapshot builds.
- Provider registry: JSON Schema (`registry/schema/provider.json`), embedded snapshot
  `2026.11.13` with OpenAI (project, service account, admin and legacy user keys) and
  Anthropic (API and admin keys), a validating loader that reports
  `file:line: field: message`, `_template.yaml`, the `tools/testkeys` generator,
  `make registry-test` and the `make registry-ids` id stability check.
- CLI root with global flags (`--format`, `--config`, `--no-verify`, `--deterministic`,
  `--no-color`, `--plain`, `--quiet`, `-v/--verbose`, `--log-format text|json`),
  `log/slog` logging to stderr and one-line usage errors with the correct form (exit 2).
- `tokenhound version` shows the version, commit, build date, registry snapshot and
  schema version; `tokenhound providers` lists every provider with its detectors,
  verify host and revoke URL. Both support `--format json`.
- Finding and Report model in the root package (statuses with live, unverified and
  dead classes, confidence, grades, locations, targets, warnings) and the JSON Schema
  `docs/schema/report.v1.json` (`schema_version: 1`, USD with two decimals, RFC 3339
  UTC times).
- `internal/secret.Secret`, an opaque key type whose every print, marshal and log
  path shows only the redacted form (`sk-pro...a1b2 (51)`), never more than half of
  a key; the `th_` fingerprint id; `internal/warnx` warnings built from error codes
  without error text; and the internal detect-to-verify candidate envelope.
- Library scan API: `tokenhound.Scan(ctx, Options)` with `Path`, `Stdin` and `Reader`
  sources, `Results.Events()` progress events (`finding-detected`, `location-added`),
  `Results.Wait()` for the final Report and `Results.Findings` for range loops;
  `Options.Timeout` returns partial results with a `timeout` warning per incomplete
  source, and `Options.Deterministic` pins the generated time and duration.
- Scan engine: source, decode (pass-through for now), detect, suppress, verify
  (verification off for now), enrich, grade and fix plan stages over bounded
  channels with `GOMAXPROCS` workers; each stage has one interface and an adapter
  registry. The working tree source skips `.git`, never follows symlinks inside the
  tree, reads plain files only (no archive expansion) and names the target after the normalised `origin` remote;
  unreadable files become `file_unreadable` warnings. Detect matches every registry
  pattern, dedupes each key into one finding with every location, picks one winning
  detector (keyword context, then confidence, then id) and lists the others in
  `also_matched_by`. Generated test keys are suppressed as `test_key` unless
  `IncludeTestKeys` is set. Findings, locations, targets and warnings are sorted
  deterministically.
- `tokenhound scan [path|-]` scans a directory, a file or standard input and prints
  the JSON Report (`--format json`) or a minimal terminal summary (meta line, count
  line, one row per finding with status word, provider, redacted key and first
  location). `--include-test-keys` keeps generated test keys unsuppressed; `-o`
  writes one format to a file, or several formats (`--format json,terminal`) to a
  directory as `tokenhound.json` with the summary on stdout. When stdout carries JSON
  or everything goes to files, the summary goes to stderr unless `--quiet`. Exit
  codes: 0 nothing matched `fail_on` (default: unsuppressed live keys), 1 something
  did, 2 usage or fatal error.
- `report.Render(w, format, *Report)` with the `json` and `terminal` reporters;
  `meta.files_scanned` in the Report and its schema; `tokenhound.ErrRegistry` for a
  broken embedded registry.
- `make leak-test` (also a CI job on Linux, macOS and Windows) fails if any output or
  debug log contains more than 10 characters of a generated key; `make self-scan`
  (also a CI job) scans this repository and fails on any unsuppressed finding.

### Changed

- The Finding and Report model moved to the public `model` package; the root
  package re-exports every identifier with type aliases, so existing code compiles
  unchanged. New lint rules keep `model` a leaf and keep internal packages off the
  root package.

[Unreleased]: https://github.com/aiagentpro/tokenhound/commits/main
