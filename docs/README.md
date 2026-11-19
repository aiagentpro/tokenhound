# TokenHound documentation

Start with the [README](../README.md). Everything else:

## Using TokenHound

- [CLI reference](cli.md): commands, flags, output formats and exit codes
- [Configuration](configuration.md): `tokenhound.yaml`, user config, environment variables and trust tiers
- [Agent surfaces](surfaces.md): which coding agent files are read, per OS
- [Detection](detection.md): encodings, confidence and the generic detector
- [Verification](verification.md): how keys are checked with read-only calls
- [Spend model](spend.md): how dollars at risk per day are computed
- [Git scanning](git.md): working tree, staged changes and history

## Integrations

- [Hooks](hooks/): [Claude Code](hooks/claude-code.md), [git](hooks/git.md),
  [pre-commit](hooks/pre-commit.md), [husky](hooks/husky.md),
  [lefthook](hooks/lefthook.md) and the [agent hook policy](hooks/policy.md)
- [GitHub Action](../dist/github-action/README.md)
- [MCP server](mcp.md)
- [Agent skill](skill.md)
- [Go library](library.md)

## Project

- [Benchmark build](benchmark.md)
- [Launch artefacts](launch/README.md): benchmark write-up, "What your coding agent
  remembers", video script and post drafts
- [Threat model](threat-model.md)
- [Architecture decisions](adr/)
- [Repository layout](repo-layout.md)
- [Releasing and verifying a release](releasing.md)
- [v1.0 release checklist](release/v1-checklist.md): every adoption blocker and NFR
  with its end-to-end test, gate job or `v1.x` story
- [Maintainer security setup](security-setup.md)
- [Translations](i18n/README.md)
- JSON schemas: [report](schema/report.v1.json), [config](schema/config.v1.json),
  [baseline](schema/baseline.v1.json), [ignore file](schema/ignore.v1.md)
