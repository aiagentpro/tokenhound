<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="../assets/wordmark-dark.svg">
    <img alt="TokenHound" src="../assets/wordmark-light.svg" width="420">
  </picture>
</p>

<h3 align="center">找出编码智能体散落各处的 AI 密钥，看清哪些仍然有效、会造成多少损失，并阻止它们被公开。</h3>

<p align="center">
  <a href="https://github.com/aiagentpro/tokenhound/releases/latest"><img alt="版本" src="https://img.shields.io/github/v/release/aiagentpro/tokenhound?sort=semver"></a>
  <a href="https://github.com/aiagentpro/tokenhound/actions/workflows/ci.yml"><img alt="CI" src="https://github.com/aiagentpro/tokenhound/actions/workflows/ci.yml/badge.svg"></a>
  <a href="https://scorecard.dev/viewer/?uri=github.com/aiagentpro/tokenhound"><img alt="OpenSSF Scorecard" src="https://api.scorecard.dev/projects/github.com/aiagentpro/tokenhound/badge"></a>
  <a href="../../LICENSE"><img alt="许可证：Apache-2.0" src="https://img.shields.io/badge/licence-Apache--2.0-blue.svg"></a>
  <a href="https://www.npmjs.com/package/tokenhound"><img alt="npm 下载量" src="https://img.shields.io/npm/dm/tokenhound?label=npm"></a>
  <a href="https://pypi.org/project/tokenhound/"><img alt="PyPI 下载量" src="https://img.shields.io/pypi/dm/tokenhound?label=PyPI"></a>
  <a href="https://pkg.go.dev/github.com/aiagentpro/tokenhound/pkg/tokenhound"><img alt="Go 参考文档" src="https://pkg.go.dev/badge/github.com/aiagentpro/tokenhound/pkg/tokenhound.svg"></a>
  <a href="https://github.com/aiagentpro/tokenhound/discussions"><img alt="讨论区" src="https://img.shields.io/github/discussions/aiagentpro/tokenhound"></a>
</p>

<p align="center">
  <b>支持</b>
  <a href="#hooks">Claude Code</a> ·
  <a href="#mcp-server-and-agent-skill">Codex</a> ·
  <a href="#mcp-server-and-agent-skill">Cursor</a> ·
  <a href="#mcp-server-and-agent-skill">VS Code</a> ·
  <a href="#github-action">GitHub Actions</a> ·
  <a href="#hooks">git hooks 与 pre-commit</a>
</p>

<p align="center">
  <a href="../../README.md">English</a> ·
  <b>简体中文</b> ·
  <a href="README.ja.md">日本語</a> ·
  <a href="README.ko.md">한국어</a> ·
  <a href="README.es.md">Español</a> ·
  <a href="README.pt-BR.md">Português (Brasil)</a> ·
  <a href="README.de.md">Deutsch</a> ·
  <a href="README.fr.md">Français</a>
</p>

本文是社区翻译版本，内容以[英文 README](../../README.md) 为准；基准测试结果、安装命令等内容，英文版可能更新。

编码智能体会把 API 密钥复制到配置文件、`.env` 文件、notebook、shell 历史和会话记录里。TokenHound 正是为此打造的本地扫描器：

- **发现**智能体四处散落的 AI 服务商密钥，覆盖本机上每个智能体的文件，以及你的仓库的完整 git 历史。
- **证明**哪些密钥仍然有效（每个密钥只做一次只读调用），每个密钥的**每日风险金额（美元）**是多少，并给每个仓库和每台机器打出 **A 到 F 的评级**。
- **预防**新的泄露：Claude Code hook 会在 Claude Code 写入或运行之前拦截有效密钥和高置信度密钥。git hooks 和 GitHub Action 会让新增有效密钥的提交、推送或 pull request 失败；设置 `fail_on` 后，未验证的密钥也会让它们失败。

每一项发现都附带分步骤的修复方案。

```text
$ npx tokenhound

  2 live keys, $29,227.68 a day at risk, grade F

  LIVE  OpenAI     sk-pro...TEST (56)   $28,800/day  .env:1
  LIVE  Groq       gsk_m3...TEST (56)   $427.68/day  app.py:2
  DEAD  Anthropic  sk-ant...H-AA (108)           $0  .env:2

  Why F: In repo app: 2 live keys, $29,227.68 a day at risk, at or over the $500.00 threshold.
  Next:  tokenhound fix th_676a05fa4d1c9bb1
```
<sub>示例输出基于合成的测试密钥。密钥始终只以脱敏形式显示。</sub>

## 为什么不直接让智能体来找？

“帮我检查这个仓库有没有泄露的 API 密钥”是个合理的提示词，但智能体做不好这件事：

| | 让智能体来找 | TokenHound |
| --- | --- | --- |
| **密钥本身** | 智能体每检查一个密钥都得先读取它，于是每个密钥都会进入它的上下文、会话记录和模型服务商的日志。找泄露的过程本身又造成了一次泄露。 | 读取时就对每个密钥脱敏，任何密钥都不会到达模型。 |
| **查找范围** | 只是它当前所在的项目，用 `grep` 搜索。 | 本机上每个编码智能体的配置、会话记录和 shell 历史，以及各个仓库和它们的完整 git 历史，并能解码 base64、URL 编码、JSON 转义和 notebook。 |
| **有效还是失效** | 只能自己用 `curl` 调用密钥，这会再记录一次日志，还得猜一个安全的接口。 | 对支持验证的 14 家服务商，每个密钥向[注册表](../../registry/)中经过审核的接口发起一次只读调用。 |
| **风险有多大** | 无从得知。 | 每日风险金额和 A 到 F 的评级。 |
| **结果是否一致** | 每次运行结果都可能不同，“看起来没问题”什么也证明不了。 | 结果确定，精确率和召回率公开发布在[开放基准](../benchmark.md)上。 |
| **新的泄露** | 只有在有人想起来去问时才会发现。 | hooks 会在密钥被写入、运行或提交之前拦截；Action 会检查每一个 pull request。 |
| **成本** | 每次扫描都要消耗 token 和时间。 | 几秒钟，免费，使用 `--no-verify` 时完全离线。 |

你仍然可以使用你的智能体：[MCP 服务器与智能体 skill](#mcp-server-and-agent-skill) 让它能够运行 TokenHound，拿到的是脱敏后的结果，而不是原始密钥。

## 快速开始

```sh
npx tokenhound                                  # scan this machine's agent files and the current repo
npx tokenhound fix <finding-id>                 # step-by-step fix plan for one key
npx tokenhound hook install --claude-code --command "npx tokenhound"   # block live keys before Claude Code writes or runs them
```

无需账号，无需注册，也没有遥测。想用其他包管理器？请看[安装](#install)。

## 基准测试

在开放的[智能体泄露基准](../benchmark.md)上经过验证的精确率和召回率，会随每个版本一同发布。

## 扫描范围

- 本机上**编码智能体的文件**：Claude Code 的设置和会话记录、Codex、Cursor、Gemini CLI、Windsurf、Claude Desktop、VS Code 的 MCP 配置、Jupyter、`.npmrc` 等文件，以及 Bash、Zsh、Fish 和 PowerShell 的历史记录。
- **代码仓库**：工作区、暂存的改动，以及在使用 `--history` 时扫描每一次提交，包括藏在 base64、URL 编码、JSON 转义和 notebook 里的密钥。
- **标准输入**、单个文件和已保存的报告。

| 智能体来源 | 读取的文件 |
| --- | --- |
| Claude Code | `~/.claude/settings*.json`，`~/.claude.json`，以及 `~/.claude/projects/` 下的会话记录 |
| Codex | `~/.codex/config.toml`，`~/.codex/auth.json`，会话记录 |
| Cursor | `~/.cursor/mcp.json`，项目内的 `.cursor/mcp.json`，Cursor 设置 |
| Gemini CLI | `~/.gemini/settings.json`，`~/.gemini/.env` |
| Windsurf、Claude Desktop、VS Code MCP | 它们各自的 MCP 服务器配置 |
| Jupyter | notebook 检查点，`~/.jupyter/*.json` |
| Shell 历史 | Bash、Zsh、Fish、PowerShell |
| 包管理与环境变量文件 | `.npmrc`，`.yarnrc`，`.pypirc`，`.env` 文件 |

各操作系统下的完整路径列表见 `tokenhound providers --surfaces` 和 [docs/surfaces.md](../surfaces.md)。

| 已验证有效或失效 | 仅检测 |
| --- | --- |
| OpenAI, Anthropic, Google Gemini, Google Vertex AI, Azure OpenAI, AWS (Bedrock), Mistral AI, Cohere, Groq, xAI, DeepSeek, OpenRouter, Perplexity, Hugging Face | Together AI, Fireworks AI, Replicate, ElevenLabs, Stability AI, Voyage AI, Jina AI, Pinecone, LangSmith, Langfuse, Helicone, Cerebras |

`tokenhound providers` 会列出你所用二进制文件中的全部服务商和检测器。缺了某个服务商？[10 分钟即可添加](#contributing)。

### 与众不同之处

| | TokenHound | 通用密钥扫描器 |
| --- | --- | --- |
| 读取本机上编码智能体的文件和会话记录 | 内置 | 需要你自己指定路径 |
| 有效或失效检查 | 每个密钥一次只读调用 | 因工具和检测器而异 |
| 每日风险金额和 A 到 F 评级 | 有 | 没有 |
| 在智能体工具调用执行前拦截密钥 | Claude Code hook | 没有 |
| 包含吊销、替换、清除和用量检查步骤的修复方案 | 有 | 没有 |

TokenHound 专注于 AI 服务商的密钥。其他类型的密钥仍然交给你的通用密钥扫描器，两者可以并行使用。

### 验证为何是安全的

- 每个密钥只会向其所属服务商发起**一次只读调用**（`GET`/`HEAD`，或文档中注明无副作用的 `POST`），绝不会发起生成、计费或写入类调用。
- TokenHound **从不吊销**密钥，也从不调用吊销 URL。`fix --open` 只会在浏览器中打开吊销页面。
- 验证调用只会发往[注册表](../../registry/)中列出的服务商主机，并且会使用你设置的代理和 CA 证书包。`--no-verify` 完全不发起任何网络调用。
- 任何输出、日志、报告或错误信息中，最多只会出现脱敏形式 `sk-pro...a1b2 (51)`。每次构建都会用泄露测试检查所有输出格式。

详情见：[docs/verification.md](../verification.md)。

<a id="install"></a>
## 安装

| 渠道 | 命令 |
| --- | --- |
| npm（无需安装） | `npx tokenhound` |
| PyPI | `uvx tokenhound`、`pipx run tokenhound` 或 `pip install tokenhound` |
| Homebrew（macOS、Linux） | `brew install aiagentpro/tap/tokenhound` |
| Scoop（Windows） | `scoop bucket add aiagentpro https://github.com/aiagentpro/scoop-bucket`，然后 `scoop install tokenhound` |
| Go | `go install github.com/aiagentpro/tokenhound/cmd/tokenhound@latest` |
| 二进制文件 | 适用于 macOS、Linux 和 Windows（amd64 与 arm64），请到 [Releases](https://github.com/aiagentpro/tokenhound/releases) 下载 |

每个版本都是可复现构建，并附带经 cosign 签名的 `checksums.txt`，每个压缩包还附带一份 SPDX SBOM；npm 和 PyPI 软件包带有 provenance 证明。如何验证下载的文件：[docs/releasing.md](../releasing.md)。

<a id="github-action"></a>
### GitHub Action

当 PR 新增了有效的 AI 密钥时让检查失败，并给出一条持续更新的 PR 评论、行内标注，以及上传到代码扫描的 SARIF：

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
      - uses: aiagentpro/tokenhound/dist/github-action@v1.0.1
        with:
          new-only: true      # fail only on keys that are not in the baseline
```

在生产环境中请用 commit SHA 固定这两个 action。输入与输出说明见 [dist/github-action](../../dist/github-action/README.md)。其他 CI 系统可以运行 `tokenhound scan --format sarif` 或 `--format json`，并根据退出码判断结果。

<a id="hooks"></a>
### Hooks

```sh
tokenhound hook install --claude-code   # Claude Code: PreToolUse block plus a session-end scan
tokenhound hook install --pre-commit    # git pre-commit (or --pre-push)
```

同样支持 pre-commit 框架、husky 和 lefthook：见 [docs/hooks](../hooks/)。

#### 能防止什么，不能防止什么

Claude Code hook 能阻止 Bash 命令、文件写入、编辑、notebook 编辑和 MCP 调用中的有效密钥及高置信度密钥被执行或写入，并避免被拦截的命令被保存到 Claude Code 的“不再询问”允许列表中。

它看不到智能体读入上下文的密钥（例如打开 `.env` 文件时）、粘贴进提示词的密钥、你选择放行的警告级密钥（已失效或置信度较低），也无法处理 `hook.mode: warn` 下的任何情况，该模式只会发出警告。会话结束后的扫描会报告这类密钥，但它只是报告，并不能阻止。完整策略见：[docs/hooks/policy.md](../hooks/policy.md)。

<a id="mcp-server-and-agent-skill"></a>
### MCP 服务器与智能体 skill

```sh
claude mcp add tokenhound -- tokenhound mcp
```

MCP 服务器为任何智能体提供 `scan`、`verify_status`、`fix_plan` 和 `report` 工具，这些工具返回的密钥始终是脱敏的。Codex、Cursor、Claude Desktop 和 VS Code 的配置方法见：[docs/mcp.md](../mcp.md)。[智能体 skill](../../skills/tokenhound/SKILL.md) 会教 Claude Code、Codex 和 Cursor 在什么时候、如何运行 TokenHound：[docs/skill.md](../skill.md)。

## 工作原理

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

每个阶段都是独立的包，边界由 lint 强制检查；服务商和智能体来源都是 [`registry/`](../../registry/) 中的 YAML 数据，而不是代码。参见[架构规则](../adr/0001-architecture-rules.md)、[检测](../detection.md)、[花费模型](../spend.md)和[威胁模型](../threat-model.md)。

### 隐私

TokenHound 在你的机器上运行。除了对每个密钥向其所属服务商发起的那一次只读验证调用（使用 `--no-verify` 则连这一次也没有），它不会向任何地方发送任何数据。没有遥测，没有账号，也不会回传数据。原始密钥只在扫描期间的内存中保存，用于验证，绝不会出现在任何输出、日志或报告中。

### 修复与轮换

`tokenhound fix <id>` 会输出一份可以直接粘贴使用的方案：吊销该密钥（附带服务商的吊销页面）、在所有使用它的地方替换掉它（附带约定俗成的环境变量名）、如果它被提交过就从 git 历史中清除，并检查是否存在滥用的用量。输出格式、参数和退出码见：[docs/cli.md](../cli.md)。配置文件和环境变量见：[docs/configuration.md](../configuration.md)。Go 库见：[docs/library.md](../library.md)。

<a id="contributing"></a>
## 参与贡献

**10 分钟添加一个服务商：**每个服务商只需一个 YAML 文件。复制 `registry/providers/_template.yaml`，填写匹配模式和只读验证调用，运行 `make registry-test`，然后提交 pull request。其余所有内容，包括如何用 `make ci` 在本地运行全部 CI 关卡，都在 [CONTRIBUTING.md](../../CONTRIBUTING.md) 中。

## 社区

- 提问与交流想法：[GitHub Discussions](https://github.com/aiagentpro/tokenhound/discussions)
- 缺陷、误报和服务商请求：[issues](https://github.com/aiagentpro/tokenhound/issues/new/choose)
- 安全问题报告：请通过 [SECURITY.md](../../SECURITY.md) 私下提交
- 所有人都应遵守[行为准则](../../CODE_OF_CONDUCT.md)；决策方式见：[GOVERNANCE.md](../../GOVERNANCE.md)

## 许可证

代码：[Apache License 2.0](../../LICENSE)。[`registry/`](../../registry/) 中的注册表数据：[CC0 1.0](../../registry/LICENSE)，属于公有领域。参见 [NOTICE](../../NOTICE)。

## Star 历史

<a href="https://star-history.com/#aiagentpro/tokenhound&Date">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="https://api.star-history.com/svg?repos=aiagentpro/tokenhound&type=Date&theme=dark">
    <img alt="Star 历史曲线图" src="https://api.star-history.com/svg?repos=aiagentpro/tokenhound&type=Date" width="600">
  </picture>
</a>
