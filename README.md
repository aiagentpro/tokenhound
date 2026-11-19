<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/wordmark-dark.svg">
    <img alt="TokenHound" src="docs/assets/wordmark-light.svg" width="420">
  </picture>
</p>

<h3 align="center">Find the AI keys your coding agents have spread, see which are live and what they cost, and stop them going public.</h3>

<!-- badges:start -->
<p align="center">
  <a href="https://github.com/aiagentpro/tokenhound/releases/latest"><img alt="Release" src="https://img.shields.io/github/v/release/aiagentpro/tokenhound?sort=semver"></a>
  <a href="https://github.com/aiagentpro/tokenhound/actions/workflows/ci.yml"><img alt="CI" src="https://github.com/aiagentpro/tokenhound/actions/workflows/ci.yml/badge.svg"></a>
  <a href="LICENSE"><img alt="Licence: Apache-2.0" src="https://img.shields.io/badge/licence-Apache--2.0-blue.svg"></a>
  <a href="https://www.npmjs.com/package/tokenhound"><img alt="npm downloads" src="https://img.shields.io/npm/dm/tokenhound?label=npm"></a>
  <a href="https://pypi.org/project/tokenhound/"><img alt="PyPI downloads" src="https://img.shields.io/pypi/dm/tokenhound?label=PyPI"></a>
  <a href="https://pkg.go.dev/github.com/aiagentpro/tokenhound/pkg/tokenhound"><img alt="Go Reference" src="https://pkg.go.dev/badge/github.com/aiagentpro/tokenhound/pkg/tokenhound.svg"></a>
  <a href="https://github.com/aiagentpro/tokenhound/discussions"><img alt="Discussions" src="https://img.shields.io/github/discussions/aiagentpro/tokenhound"></a>
</p>
<!-- badges:end -->

<p align="center">
  <b>Works with</b>
  <a href="#hooks">Claude Code</a> ·
  <a href="#mcp-server-and-agent-skill">Codex</a> ·
  <a href="#mcp-server-and-agent-skill">Cursor</a> ·
  <a href="#mcp-server-and-agent-skill">VS Code</a> ·
  <a href="#github-action">GitHub Actions</a> ·
  <a href="#hooks">git hooks and pre-commit</a>
</p>

<p align="center">
  <b>English</b> ·
  <a href="docs/i18n/README.zh-CN.md">简体中文</a> ·
  <a href="docs/i18n/README.ja.md">日本語</a> ·
  <a href="docs/i18n/README.ko.md">한국어</a> ·
  <a href="docs/i18n/README.es.md">Español</a> ·
  <a href="docs/i18n/README.pt-BR.md">Português (Brasil)</a> ·
  <a href="docs/i18n/README.de.md">Deutsch</a> ·
  <a href="docs/i18n/README.fr.md">Français</a>
</p>

Coding agents copy API keys into config files, `.env` files, notebooks, shell history
and session transcripts. TokenHound is a local scanner built for that:

- **Find** the AI provider keys your agents have spread, across every agent's files on
  this machine and your repositories' full git history.
- **Prove** which keys are still live with one read-only call each, what each one puts
  at risk in **dollars per day**, and an **A to F grade** for every repository and
  machine.
- **Prevent** new leaks: hooks block live and high-confidence keys before Claude Code
  writes or runs them or git commits them, and the GitHub Action fails pull requests
  that add one.

Every finding comes with a step-by-step fix plan.

<!-- demo:start -->
```text
$ npx tokenhound

  2 live keys, $29,227.68 a day at risk, grade F

  LIVE  OpenAI     sk-pro...TEST (56)   $28,800/day  .env:1
  LIVE  Groq       gsk_m3...TEST (56)   $427.68/day  app.py:2
  DEAD  Anthropic  sk-ant...H-AA (108)           $0  .env:2

  Why F: In repo app: 2 live keys, $29,227.68 a day at risk, at or over the $500.00 threshold.
  Next:  tokenhound fix th_676a05fa4d1c9bb1
```
<sub>Example output on synthetic test keys. Keys are only ever shown redacted.</sub>
<!-- demo:end -->

## Why not just ask your agent?

"Check this repo for leaked API keys" is a reasonable prompt, but it can't do this job:

| | Asking your agent | TokenHound |
| --- | --- | --- |
| **The keys themselves** | The agent has to read every key it checks, so each one lands in its context, its transcript and the model provider's logs. Looking for a leak makes another one. | Redacts each key as it reads it. No key ever reaches a model. |
| **Where it looks** | The project it is working in, with `grep`. | Every coding agent's config, transcripts and shell history on the machine, plus repositories and their full git history, decoding base64, URL encoding, JSON escapes and notebooks. |
| **Live or dead** | Has to `curl` the key itself, which logs it again, and guess a safe endpoint. | One read-only call per key to a vetted endpoint from the [registry](registry/), for the 14 providers that support it. |
| **What is at risk** | No way to know. | Dollars at risk per day and an A to F grade. |
| **Same answer twice** | Varies from run to run; "looks clean" proves nothing. | Deterministic, with precision and recall published on an [open benchmark](docs/benchmark.md). |
| **New leaks** | Caught only when someone remembers to ask. | Hooks block live and high-confidence keys before they are written, run or committed; the Action checks every pull request. |
| **Cost** | Tokens and minutes for every scan. | Seconds, free, and fully offline with `--no-verify`. |

You can still use your agent: the [MCP server and agent skill](#mcp-server-and-agent-skill)
let it run TokenHound and get back redacted results instead of raw keys.

## Quickstart

```sh
npx tokenhound                                  # scan this machine's agent files and the current repo
npx tokenhound fix <finding-id>                 # step-by-step fix plan for one key
npx tokenhound hook install --claude-code       # block live and high-confidence keys before Claude Code writes or runs them
```

No account, no sign-up and no telemetry. Prefer another package manager? See
[Install](#install).

## Benchmark

<!-- benchmark:start -->
Results of the open [agent leak benchmark](https://github.com/aiagentpro/agent-leak-benchmark/blob/main/results/2026-11-18/RESULTS.md), run on 2026-11-18 against TokenHound commit `feecd1927feb` at seed 20261113: 1,047 planted AI keys and 1,175 decoys in agent files, repository files, git history, encoded values and notebooks. The corpus is generated from TokenHound's own registry patterns, which favours TokenHound's recall; read the [method](https://github.com/aiagentpro/agent-leak-benchmark/blob/main/METHOD.md) before comparing.

| Tool | Precision | Recall | F1 | Keys missed | False alarms | AI keys in agent files found |
| --- | --- | --- | --- | --- | --- | --- |
| TokenHound | 93.15% | 100.00% | 96.45% | 0 | 77 | 416 of 416 |
| gitleaks (default config) | 80.87% | 79.56% | 80.21% | 214 | 197 | 339 of 416 |
| gitleaks (tuned config) | 80.87% | 79.56% | 80.21% | 214 | 197 | 339 of 416 |
| TruffleHog (default config) | 98.21% | 41.83% | 58.67% | 609 | 8 | 175 of 416 |
| TruffleHog (tuned config) | 98.21% | 41.93% | 58.77% | 608 | 8 | 176 of 416 |
| GitHub secret scanning | not run yet (Story 5.19) | - | - | - | - | - |

A missed live key is the expensive error, so recall matters most for leak scanning. gitleaks: tuned config found no additional key at this seed. Verified precision 100.00% (against the benchmark's ground-truth responder, not real providers). Accuracy gate (verified precision of 95% or more, recall at or above gitleaks and TruffleHog combined, and the fairness check passed) met: yes. Per-category results, including every category where TokenHound scores lower: [RESULTS.md](https://github.com/aiagentpro/agent-leak-benchmark/blob/main/results/2026-11-18/RESULTS.md); method: [METHOD.md](https://github.com/aiagentpro/agent-leak-benchmark/blob/main/METHOD.md); summary: [summary.json](https://github.com/aiagentpro/agent-leak-benchmark/blob/main/results/2026-11-18/summary.json). Data: [`docs/benchmark/results.json`](docs/benchmark/results.json).
<!-- benchmark:end -->

## What it scans

- **Your coding agents' files** on this machine: Claude Code settings and transcripts,
  Codex, Cursor, Gemini CLI, Windsurf, Claude Desktop, VS Code MCP config, Jupyter,
  `.npmrc` and friends, and Bash, Zsh, Fish and PowerShell history.
- **Repositories**: the working tree, staged changes and, with `--history`, every
  commit, including keys hidden in base64, URL encoding, JSON escapes and notebooks.
- **Standard input**, single files and saved reports.

<!-- surfaces:start -->
| Agent surface | Files read (macOS paths) |
| --- | --- |
| Claude Code | `~/.claude/settings.json`, `~/.claude/settings.local.json`, `~/.claude.json`, `**/.claude/settings.local.json`, `~/.claude/projects/**/*.jsonl` |
| Claude Desktop | `~/Library/Application Support/Claude/claude_desktop_config.json` |
| Codex | `~/.codex/config.toml`, `~/.codex/auth.json`, `~/.codex/sessions/**/*.jsonl` |
| Cursor | `~/.cursor/mcp.json`, `**/.cursor/mcp.json`, `~/Library/Application Support/Cursor/User/settings.json` |
| dotenv files | `**/.env`, `**/.env.*` |
| Gemini CLI | `~/.gemini/settings.json`, `**/.gemini/settings.json` |
| Gemini CLI .env | `~/.gemini/.env`, `**/.gemini/.env` |
| Jupyter notebooks | `**/.ipynb_checkpoints/*.ipynb` |
| Jupyter config | `~/.jupyter/*.json`, `**/.jupyter/*.json` |
| npmrc, yarnrc and pypirc | `~/.npmrc`, `**/.npmrc`, `~/.yarnrc`, `**/.yarnrc`, `~/.pypirc`, `**/.pypirc` |
| Bash history | `~/.bash_history` |
| Fish history | `~/.local/share/fish/fish_history` |
| PowerShell history | `~/.local/share/powershell/PSReadLine/ConsoleHost_history.txt` |
| Zsh history | `~/.zsh_history`, `~/.zhistory` |
| VS Code MCP | `~/Library/Application Support/Code/User/mcp.json`, `~/Library/Application Support/Code/User/settings.json`, `**/.vscode/mcp.json`, `**/.vscode/settings.json` |
| Windsurf | `~/.codeium/windsurf/mcp_config.json` |

macOS paths shown; Linux and Windows: `tokenhound providers --surfaces` and
[docs/surfaces.md](docs/surfaces.md).
<!-- surfaces:end -->

<!-- providers:start -->
| Verified live or dead (14) | Detected (12) |
| --- | --- |
| Anthropic, AWS (Amazon Bedrock), Azure OpenAI, Cohere, DeepSeek, Google Gemini, Google Vertex AI, Groq, Hugging Face, Mistral AI, OpenAI, OpenRouter, Perplexity, xAI | Cerebras, ElevenLabs, Fireworks AI, Helicone, Jina AI, Langfuse, LangSmith, Pinecone, Replicate, Stability AI, Together AI, Voyage AI |
<!-- providers:end -->

`tokenhound providers` lists every provider and detector in your binary. Missing one?
[Add it in 10 minutes](#contributing).

### How it is different

| | TokenHound | General secret scanners |
| --- | --- | --- |
| Reads coding agent files and transcripts on your machine | Built in | Point them at the paths yourself |
| Live or dead check | Read-only call per key | Varies by tool and detector |
| Dollars at risk per day and an A to F grade | Yes | No |
| Blocks live and high-confidence keys in agent tool calls before they run | Claude Code hook | No |
| Fix plan with revoke, replace, purge and usage-check steps | Yes | No |

TokenHound is focused on AI provider keys. Keep your general secret scanner for
everything else; the two work side by side.

### How verification stays safe

- Each key gets **one read-only call** to its own provider (`GET`/`HEAD`, or a `POST`
  documented as side-effect free), never a generation, billing or write call.
- TokenHound **never revokes** a key and never calls a revoke URL. `fix --open` only
  opens the revoke page in your browser.
- Verify calls go only to the provider host in the [registry](registry/), through
  your proxy and CA bundle if you set them. `--no-verify` makes no network call at all.
- No output, log, report or error ever holds more than the redacted form
  `sk-pro...a1b2 (51)`. A leak test checks every output format on every build.

Details: [docs/verification.md](docs/verification.md).

## Install

<!-- install-matrix:start -->
| Channel | Command | Platforms |
| --- | --- | --- |
| npm (no install) | `npx tokenhound` | macOS, Linux and Windows; amd64 and arm64 |
| PyPI | `uvx tokenhound`, `pipx run tokenhound` or `pip install tokenhound` | macOS, Linux and Windows; amd64 and arm64 |
| Homebrew | `brew install aiagentpro/tap/tokenhound` | macOS and Linux; amd64 and arm64 |
| Scoop | `scoop bucket add aiagentpro https://github.com/aiagentpro/scoop-bucket` then `scoop install tokenhound` | Windows; amd64 and arm64 |
| Docker | `docker run --rm -v "$PWD:/src" ghcr.io/aiagentpro/tokenhound scan /src` | Linux; amd64 and arm64 |
| Go | `go install github.com/aiagentpro/tokenhound/cmd/tokenhound@latest` | macOS, Linux and Windows; amd64 and arm64 |
| GitHub Action | `uses: aiagentpro/tokenhound/dist/github-action@v1.0.0` | macOS, Linux and Windows; amd64 and arm64 |
| Binaries | [Releases](https://github.com/aiagentpro/tokenhound/releases), with `checksums.txt` and its cosign bundle | macOS, Linux and Windows; amd64 and arm64 |
<!-- install-matrix:end -->

Every release is built reproducibly and ships with a cosign-signed `checksums.txt`
and an SPDX SBOM per archive; npm and PyPI packages carry provenance. How to verify a
download: [docs/releasing.md](docs/releasing.md).

### GitHub Action

Fail pull requests that add a live AI key, with one updated PR comment, line
annotations and SARIF in code scanning:

```yaml
on: pull_request
permissions:
  contents: read
jobs:
  tokenhound:
    runs-on: ubuntu-latest
    permissions:
      contents: read
      pull-requests: write    # the PR comment
      security-events: write  # the SARIF upload
    steps:
      - uses: actions/checkout@v5
        with:
          fetch-depth: 0
      - uses: aiagentpro/tokenhound/dist/github-action@v1.0.0
        with:
          new-only: true      # fail only on keys that are not in the baseline
```

Pin both actions by commit SHA in production. Inputs and outputs:
[dist/github-action](dist/github-action/README.md). Other CI systems run
`tokenhound scan --format sarif` or `--format json` and use the exit code.

### Hooks

```sh
tokenhound hook install --claude-code   # Claude Code: PreToolUse hook plus a session-end scan
tokenhound hook install --pre-commit    # git pre-commit (or --pre-push)
```

The pre-commit framework, husky and lefthook are supported too: see
[docs/hooks](docs/hooks/).

#### What it prevents and what it does not

The Claude Code hook prevents live and high-confidence keys in Bash commands, file
writes, edits, notebook edits and MCP calls from running or being written, and keeps
a blocked command from being saved to Claude Code's "don't ask again" allowlist.

It does not see:

- keys the agent reads into its context (for example by opening a `.env` file);
- keys pasted into a prompt;
- warned keys (dead or lower-confidence) that the user lets through, including with
  "don't ask again";
- anything with `hook.mode: warn`, which only warns.

The session-end scan reports keys like these after the session, when they end up in
Claude Code's settings files or the session's transcript. It reports; it does not
prevent. Full policy: [docs/hooks/policy.md](docs/hooks/policy.md).

### MCP server and agent skill

```sh
claude mcp add tokenhound -- tokenhound mcp
```

The MCP server gives any agent `scan`, `verify_status`, `fix_plan` and `report` tools
that only ever return redacted keys. Setup for Codex, Cursor, Claude Desktop and
VS Code: [docs/mcp.md](docs/mcp.md). The [agent skill](skills/tokenhound/SKILL.md)
teaches Claude Code, Codex and Cursor when and how to run TokenHound:
[docs/skill.md](docs/skill.md).

## How it works

```mermaid
flowchart LR
  A[Sources<br/>agent files, repo, history, stdin] --> B[Decode<br/>base64, URL, JSON, env]
  B --> C[Detect<br/>registry patterns, entropy]
  C --> D[Suppress<br/>ignore, baseline, test keys]
  D --> E[Verify<br/>one read-only call]
  E --> F[Enrich<br/>spend tier, dollars, first seen]
  F --> G[Grade<br/>A to F]
  G --> H[Report<br/>terminal, JSON, SARIF, gha, card, badge]
```

Every stage is a separate package with lint-enforced boundaries; providers and agent
surfaces are YAML data in [`registry/`](registry/), not code. See the
[architecture rules](docs/adr/0001-architecture-rules.md),
[detection](docs/detection.md), [spend model](docs/spend.md) and
[threat model](docs/threat-model.md).

### Privacy

TokenHound runs on your machine. It sends nothing anywhere except the one read-only
verify call per key to that key's own provider, and none with `--no-verify`. There is
no telemetry, no account and no phone-home. Raw keys are held only in memory during the scan
being verified and never appear in any output, log or report.

### Fix and rotate

`tokenhound fix <id>` prints a plan you can paste: revoke the key (with the provider's
revoke page), replace it everywhere it is used (with the conventional env var name),
purge it from git history when it was committed, and check usage for abuse. Output
formats, flags and exit codes: [docs/cli.md](docs/cli.md). Config file and environment
variables: [docs/configuration.md](docs/configuration.md). Go library:
[docs/library.md](docs/library.md).

## Contributing

**Add a provider in 10 minutes:** providers are one YAML file each. Copy
`registry/providers/_template.yaml`, fill in the pattern and the read-only verify call,
run `make registry-test`, and open a pull request. Everything else, including how to
run every CI gate locally with `make ci`, is in [CONTRIBUTING.md](CONTRIBUTING.md).

## Community

- Questions and ideas: [GitHub Discussions](https://github.com/aiagentpro/tokenhound/discussions)
- Bugs, false positives and provider requests: [issues](https://github.com/aiagentpro/tokenhound/issues/new/choose)
- Security reports: privately, through [SECURITY.md](SECURITY.md)
- Everyone follows the [Code of Conduct](CODE_OF_CONDUCT.md); how decisions are made:
  [GOVERNANCE.md](GOVERNANCE.md)

## Licence

Code: [Apache License 2.0](LICENSE). Registry data in [`registry/`](registry/):
[CC0 1.0](registry/LICENSE), public domain. See [NOTICE](NOTICE).

## Star history

<a href="https://star-history.com/#aiagentpro/tokenhound&Date">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="https://api.star-history.com/svg?repos=aiagentpro/tokenhound&type=Date&theme=dark">
    <img alt="Star history chart" src="https://api.star-history.com/svg?repos=aiagentpro/tokenhound&type=Date" width="600">
  </picture>
</a>
