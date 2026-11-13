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

[Unreleased]: https://github.com/aiagentpro/tokenhound/commits/main
