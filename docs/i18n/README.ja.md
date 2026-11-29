<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="../assets/wordmark-dark.svg">
    <img alt="TokenHound" src="../assets/wordmark-light.svg" width="420">
  </picture>
</p>

<h3 align="center">コーディングエージェントがばらまいた AI キーを見つけ、どれが有効でいくらの被害になりうるかを把握し、公開される前に止めます。</h3>

<p align="center">
  <a href="https://github.com/aiagentpro/tokenhound/releases/latest"><img alt="リリース" src="https://img.shields.io/github/v/release/aiagentpro/tokenhound?sort=semver"></a>
  <a href="https://github.com/aiagentpro/tokenhound/actions/workflows/ci.yml"><img alt="CI" src="https://github.com/aiagentpro/tokenhound/actions/workflows/ci.yml/badge.svg"></a>
  <a href="https://scorecard.dev/viewer/?uri=github.com/aiagentpro/tokenhound"><img alt="OpenSSF Scorecard" src="https://api.scorecard.dev/projects/github.com/aiagentpro/tokenhound/badge"></a>
  <a href="../../LICENSE"><img alt="ライセンス: Apache-2.0" src="https://img.shields.io/badge/licence-Apache--2.0-blue.svg"></a>
  <a href="https://www.npmjs.com/package/tokenhound"><img alt="npm ダウンロード数" src="https://img.shields.io/npm/dm/tokenhound?label=npm"></a>
  <a href="https://pypi.org/project/tokenhound/"><img alt="PyPI ダウンロード数" src="https://img.shields.io/pypi/dm/tokenhound?label=PyPI"></a>
  <a href="https://pkg.go.dev/github.com/aiagentpro/tokenhound/pkg/tokenhound"><img alt="Go リファレンス" src="https://pkg.go.dev/badge/github.com/aiagentpro/tokenhound/pkg/tokenhound.svg"></a>
  <a href="https://github.com/aiagentpro/tokenhound/discussions"><img alt="ディスカッション" src="https://img.shields.io/github/discussions/aiagentpro/tokenhound"></a>
</p>

<p align="center">
  <b>対応環境</b>
  <a href="#hooks">Claude Code</a> ·
  <a href="#mcp-server-and-agent-skill">Codex</a> ·
  <a href="#mcp-server-and-agent-skill">Cursor</a> ·
  <a href="#mcp-server-and-agent-skill">VS Code</a> ·
  <a href="#github-action">GitHub Actions</a> ·
  <a href="#hooks">git hooks と pre-commit</a>
</p>

<p align="center">
  <a href="../../README.md">English</a> ·
  <a href="README.zh-CN.md">简体中文</a> ·
  <b>日本語</b> ·
  <a href="README.ko.md">한국어</a> ·
  <a href="README.es.md">Español</a> ·
  <a href="README.pt-BR.md">Português (Brasil)</a> ·
  <a href="README.de.md">Deutsch</a> ·
  <a href="README.fr.md">Français</a>
</p>

これはコミュニティによる翻訳です。内容の正本は[英語版 README](../../README.md) で、ベンチマーク結果やインストール手順などは英語版のほうが新しい場合があります。

コーディングエージェントは、API キーを設定ファイル、`.env` ファイル、ノートブック、シェルの履歴、セッションのトランスクリプトにコピーしてしまいます。TokenHound は、この問題のために作られたローカルスキャナーです。

- **見つける**: エージェントがばらまいた AI プロバイダーのキーを、このマシン上のすべてのエージェントのファイルと、リポジトリの git 履歴全体から見つけます。
- **証明する**: キーごとに 1 回の読み取り専用の呼び出しでまだ有効かどうかを確認し、それぞれの**1 日あたりの危険額（ドル）**を示し、リポジトリとマシンのそれぞれに **A から F の評価**を付けます。
- **防ぐ**: 新たな漏えいを防ぎます。Claude Code のフックは、有効なキーと確度の高いキーを Claude Code が書き込んだり実行したりする前にブロックします。git フックと GitHub Action は、有効なキーを追加するコミット、プッシュ、プルリクエストを失敗させます。`fail_on` を設定すれば未確認のキーも対象にできます。

すべての検出結果には、手順を追った修正プランが付いています。

```text
$ npx tokenhound

  2 live keys, $29,227.68 a day at risk, grade F

  LIVE  OpenAI     sk-pro...TEST (56)   $28,800/day  .env:1
  LIVE  Groq       gsk_m3...TEST (56)   $427.68/day  app.py:2
  DEAD  Anthropic  sk-ant...H-AA (108)           $0  .env:2

  Why F: In repo app: 2 live keys, $29,227.68 a day at risk, at or over the $500.00 threshold.
  Next:  tokenhound fix th_676a05fa4d1c9bb1
```
<sub>合成したテスト用キーによる出力例です。キーは常にマスクした形でのみ表示されます。</sub>

## エージェントに頼めば十分では?

「このリポジトリに漏えいした API キーがないか確認して」というのは妥当なプロンプトですが、この仕事には向いていません。

| | エージェントに頼む | TokenHound |
| --- | --- | --- |
| **キーそのもの** | エージェントは確認するキーをすべて読む必要があるため、どのキーもコンテキスト、トランスクリプト、モデルプロバイダーのログに残ります。漏えいを探すことで、新たな漏えいが生まれます。 | 読み取った時点で各キーをマスクします。キーがモデルに届くことはありません。 |
| **探す範囲** | 作業中のプロジェクトだけを `grep` で探します。 | このマシン上のすべてのコーディングエージェントの設定、トランスクリプト、シェルの履歴に加え、リポジトリとその git 履歴全体を対象とし、base64、URL エンコード、JSON エスケープ、ノートブックもデコードします。 |
| **有効か無効か** | 自分でキーを `curl` するしかなく、そこでまたログに残り、安全なエンドポイントも推測頼みです。 | 対応している 14 のプロバイダーについて、[レジストリ](../../registry/)にある検証済みのエンドポイントへ、キーごとに 1 回の読み取り専用の呼び出しを行います。 |
| **何が危険にさらされているか** | 知る方法がありません。 | 1 日あたりの危険額と A から F の評価。 |
| **毎回同じ答えか** | 実行ごとに結果が変わり、「問題なさそう」は何の証明にもなりません。 | 決定的に動作し、適合率と再現率を[オープンなベンチマーク](../benchmark.md)で公開しています。 |
| **新たな漏えい** | 誰かが思い出して頼んだときにしか見つかりません。 | フックがキーの書き込み、実行、コミットの前にブロックし、Action がすべてのプルリクエストをチェックします。 |
| **コスト** | スキャンのたびにトークンと時間がかかります。 | 数秒で済み、無料で、`--no-verify` を使えば完全にオフラインです。 |

エージェントを使うこともできます。[MCP サーバーとエージェントスキル](#mcp-server-and-agent-skill)を使えば、エージェントが TokenHound を実行し、生のキーではなくマスク済みの結果を受け取れます。

## クイックスタート

```sh
npx tokenhound                                  # scan this machine's agent files and the current repo
npx tokenhound fix <finding-id>                 # step-by-step fix plan for one key
npx tokenhound hook install --claude-code --command "npx tokenhound"   # block live keys before Claude Code writes or runs them
```

アカウントもサインアップも不要で、テレメトリもありません。別のパッケージマネージャーを使いたい場合は、[インストール](#install)をご覧ください。

## ベンチマーク

オープンな[エージェント漏えいベンチマーク](../benchmark.md)での検証済みの適合率と再現率は、リリースごとに公開されます。

## スキャン対象

- このマシン上の**コーディングエージェントのファイル**: Claude Code の設定とトランスクリプト、Codex、Cursor、Gemini CLI、Windsurf、Claude Desktop、VS Code の MCP 設定、Jupyter、`.npmrc` などのほか、Bash、Zsh、Fish、PowerShell の履歴。
- **リポジトリ**: 作業ツリー、ステージ済みの変更、そして `--history` を付けた場合はすべてのコミット。base64、URL エンコード、JSON エスケープ、ノートブックの中に隠れたキーも対象です。
- **標準入力**、個別のファイル、保存済みのレポート。

| エージェントの対象 | 読み取るファイル |
| --- | --- |
| Claude Code | `~/.claude/settings*.json`、`~/.claude.json`、`~/.claude/projects/` 配下のトランスクリプト |
| Codex | `~/.codex/config.toml`、`~/.codex/auth.json`、セッションのトランスクリプト |
| Cursor | `~/.cursor/mcp.json`、プロジェクトの `.cursor/mcp.json`、Cursor の設定 |
| Gemini CLI | `~/.gemini/settings.json`、`~/.gemini/.env` |
| Windsurf、Claude Desktop、VS Code MCP | それぞれの MCP サーバー設定 |
| Jupyter | ノートブックのチェックポイント、`~/.jupyter/*.json` |
| シェルの履歴 | Bash、Zsh、Fish、PowerShell |
| パッケージ関連ファイルと env ファイル | `.npmrc`、`.yarnrc`、`.pypirc`、`.env` ファイル |

OS ごとの完全なパス一覧は、`tokenhound providers --surfaces` と [docs/surfaces.md](../surfaces.md) をご覧ください。

| 有効か無効かまで検証 | 検出のみ |
| --- | --- |
| OpenAI, Anthropic, Google Gemini, Google Vertex AI, Azure OpenAI, AWS (Bedrock), Mistral AI, Cohere, Groq, xAI, DeepSeek, OpenRouter, Perplexity, Hugging Face | Together AI, Fireworks AI, Replicate, ElevenLabs, Stability AI, Voyage AI, Jina AI, Pinecone, LangSmith, Langfuse, Helicone, Cerebras |

`tokenhound providers` を実行すると、お使いのバイナリに含まれるすべてのプロバイダーと検出器が一覧表示されます。足りないものがあれば、[10 分で追加できます](#contributing)。

### 一般的なツールとの違い

| | TokenHound | 汎用のシークレットスキャナー |
| --- | --- | --- |
| このマシン上のコーディングエージェントのファイルとトランスクリプトを読む | 標準搭載 | パスを自分で指定する必要あり |
| 有効か無効かの確認 | キーごとに読み取り専用の呼び出しを 1 回 | ツールや検出器によって異なる |
| 1 日あたりの危険額と A から F の評価 | あり | なし |
| エージェントのツール呼び出しに含まれるキーを実行前にブロック | Claude Code フック | なし |
| 失効、交換、履歴からの削除、利用状況の確認までを含む修正手順 | あり | なし |

TokenHound が対象とするのは AI プロバイダーのキーに絞られています。それ以外のシークレットには、これまでの汎用スキャナーをそのままお使いください。両者は並べて使えます。

### 検証が安全である理由

- 各キーに対して、そのキー自身のプロバイダーへ**読み取り専用の呼び出しを 1 回**だけ行います（`GET`/`HEAD`、または副作用がないと文書化されている `POST`）。生成、課金、書き込みの呼び出しは行いません。
- TokenHound はキーを**決して失効させず**、失効用 URL も呼び出しません。`fix --open` は、失効ページをブラウザーで開くだけです。
- 検証の呼び出し先は、[レジストリ](../../registry/)にあるプロバイダーのホストだけです。プロキシや CA バンドルを設定していれば、それらを経由します。`--no-verify` を指定すると、ネットワーク呼び出しは一切行いません。
- 出力、ログ、レポート、エラーのどれにも、マスクした形式 `sk-pro...a1b2 (51)` 以上の情報は含まれません。リークテストが、ビルドのたびにすべての出力形式を検査します。

詳細: [docs/verification.md](../verification.md)。

<a id="install"></a>
## インストール

| 方法 | コマンド |
| --- | --- |
| npm (インストール不要) | `npx tokenhound` |
| PyPI | `uvx tokenhound`、`pipx run tokenhound`、または `pip install tokenhound` |
| Homebrew (macOS、Linux) | `brew install aiagentpro/tap/tokenhound` |
| Scoop (Windows) | `scoop bucket add aiagentpro https://github.com/aiagentpro/scoop-bucket` の後に `scoop install tokenhound` |
| Go | `go install github.com/aiagentpro/tokenhound/cmd/tokenhound@latest` |
| バイナリ | macOS、Linux、Windows 向け (amd64 と arm64)。[Releases](https://github.com/aiagentpro/tokenhound/releases) から入手できます |

すべてのリリースは再現可能な形でビルドされ、cosign で署名された `checksums.txt` と、アーカイブごとの SPDX SBOM が付属します。npm と PyPI のパッケージには provenance が付いています。ダウンロードしたファイルの検証方法: [docs/releasing.md](../releasing.md)。

<a id="github-action"></a>
### GitHub Action

有効な AI キーを追加するプルリクエストを失敗させます。更新され続ける 1 件の PR コメント、行ごとのアノテーション、コードスキャンへの SARIF も出力します。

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

本番環境では、両方のアクションをコミット SHA で固定してください。入力と出力については [dist/github-action](../../dist/github-action/README.md) をご覧ください。ほかの CI システムでは、`tokenhound scan --format sarif` または `--format json` を実行し、終了コードで判定します。

<a id="hooks"></a>
### フック

```sh
tokenhound hook install --claude-code   # Claude Code: PreToolUse block plus a session-end scan
tokenhound hook install --pre-commit    # git pre-commit (or --pre-push)
```

pre-commit フレームワーク、husky、lefthook にも対応しています。詳しくは [docs/hooks](../hooks/) をご覧ください。

#### 防げることと防げないこと

Claude Code のフックは、Bash コマンド、ファイルの書き込み、編集、ノートブックの編集、MCP 呼び出しに含まれる、有効なキーと確信度の高いキーが実行されたり書き込まれたりするのを防ぎます。また、ブロックされたコマンドが Claude Code の「今後は確認しない」許可リストに保存されることも防ぎます。

一方で、エージェントがコンテキストに読み込んだキー（たとえば `.env` ファイルを開いた場合）、プロンプトに貼り付けられたキー、あなたが許可した警告扱いのキー（無効なもの、または確信度の低いもの）、そして警告のみを行う `hook.mode: warn` での動作は検知できません。セッション終了時のスキャンは、こうしたキーをセッション後に報告しますが、それはあくまで報告であり、防止ではありません。ポリシーの全文: [docs/hooks/policy.md](../hooks/policy.md)。

<a id="mcp-server-and-agent-skill"></a>
### MCP サーバーとエージェントスキル

```sh
claude mcp add tokenhound -- tokenhound mcp
```

MCP サーバーは、あらゆるエージェントに `scan`、`verify_status`、`fix_plan`、`report` の各ツールを提供します。これらのツールが返すキーは常にマスクされています。Codex、Cursor、Claude Desktop、VS Code の設定方法: [docs/mcp.md](../mcp.md)。[エージェントスキル](../../skills/tokenhound/SKILL.md)は、Claude Code、Codex、Cursor に、TokenHound をいつどのように実行すべきかを教えます: [docs/skill.md](../skill.md)。

## 仕組み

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

各ステージは独立したパッケージで、境界は lint で強制されています。プロバイダーとエージェントの対象はコードではなく、[`registry/`](../../registry/) にある YAML データです。[アーキテクチャルール](../adr/0001-architecture-rules.md)、[検出](../detection.md)、[コストモデル](../spend.md)、[脅威モデル](../threat-model.md)もご覧ください。

### プライバシー

TokenHound はあなたのマシン上で動作します。キーごとにそのキー自身のプロバイダーへ行う読み取り専用の検証呼び出しを除いて、どこにも何も送信しません（`--no-verify` を指定すればそれも行いません）。テレメトリも、アカウントも、外部への通信もありません。生のキーは、検証中のスキャンの間だけメモリ上に保持され、出力、ログ、レポートには一切現れません。

### 修正とローテーション

`tokenhound fix <id>` は、そのまま貼り付けて使える手順を出力します。キーを失効させ（プロバイダーの失効ページを案内します）、使われているすべての場所で置き換え（慣例的な環境変数名を案内します）、コミットされていた場合は git 履歴から削除し、不正利用がないか利用状況を確認する、という流れです。出力形式、フラグ、終了コード: [docs/cli.md](../cli.md)。設定ファイルと環境変数: [docs/configuration.md](../configuration.md)。Go ライブラリ: [docs/library.md](../library.md)。

<a id="contributing"></a>
## コントリビュート

**10 分でプロバイダーを追加できます。** プロバイダーは 1 つにつき 1 つの YAML ファイルです。`registry/providers/_template.yaml` をコピーし、パターンと読み取り専用の検証呼び出しを記入して、`make registry-test` を実行し、プルリクエストを開いてください。`make ci` で CI のすべてのゲートをローカルで実行する方法を含め、そのほかのことは [CONTRIBUTING.md](../../CONTRIBUTING.md) に書かれています。

## コミュニティ

- 質問やアイデア: [GitHub Discussions](https://github.com/aiagentpro/tokenhound/discussions)
- バグ、誤検知、プロバイダーのリクエスト: [issues](https://github.com/aiagentpro/tokenhound/issues/new/choose)
- セキュリティに関する報告: [SECURITY.md](../../SECURITY.md) に従い、非公開でお寄せください
- 全員が[行動規範](../../CODE_OF_CONDUCT.md)に従います。意思決定の方法: [GOVERNANCE.md](../../GOVERNANCE.md)

## ライセンス

コード: [Apache License 2.0](../../LICENSE)。[`registry/`](../../registry/) のレジストリデータ: [CC0 1.0](../../registry/LICENSE)（パブリックドメイン）。[NOTICE](../../NOTICE) もご覧ください。

## Star 履歴

<a href="https://star-history.com/#aiagentpro/tokenhound&Date">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="https://api.star-history.com/svg?repos=aiagentpro/tokenhound&type=Date&theme=dark">
    <img alt="Star 履歴のグラフ" src="https://api.star-history.com/svg?repos=aiagentpro/tokenhound&type=Date" width="600">
  </picture>
</a>
