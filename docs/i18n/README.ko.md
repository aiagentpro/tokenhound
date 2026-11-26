<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="../assets/wordmark-dark.svg">
    <img alt="TokenHound" src="../assets/wordmark-light.svg" width="420">
  </picture>
</p>

<h3 align="center">코딩 에이전트가 여기저기 흘린 AI 키를 찾고, 어떤 키가 아직 유효한지와 얼마의 비용이 드는지 확인하며, 공개되기 전에 막으세요.</h3>

<p align="center">
  <a href="https://github.com/aiagentpro/tokenhound/releases/latest"><img alt="릴리스" src="https://img.shields.io/github/v/release/aiagentpro/tokenhound?sort=semver"></a>
  <a href="https://github.com/aiagentpro/tokenhound/actions/workflows/ci.yml"><img alt="CI" src="https://github.com/aiagentpro/tokenhound/actions/workflows/ci.yml/badge.svg"></a>
  <a href="https://scorecard.dev/viewer/?uri=github.com/aiagentpro/tokenhound"><img alt="OpenSSF Scorecard" src="https://api.scorecard.dev/projects/github.com/aiagentpro/tokenhound/badge"></a>
  <a href="../../LICENSE"><img alt="라이선스: Apache-2.0" src="https://img.shields.io/badge/licence-Apache--2.0-blue.svg"></a>
  <a href="https://www.npmjs.com/package/tokenhound"><img alt="npm 다운로드 수" src="https://img.shields.io/npm/dm/tokenhound?label=npm"></a>
  <a href="https://pypi.org/project/tokenhound/"><img alt="PyPI 다운로드 수" src="https://img.shields.io/pypi/dm/tokenhound?label=PyPI"></a>
  <a href="https://pkg.go.dev/github.com/aiagentpro/tokenhound/pkg/tokenhound"><img alt="Go 레퍼런스" src="https://pkg.go.dev/badge/github.com/aiagentpro/tokenhound/pkg/tokenhound.svg"></a>
  <a href="https://github.com/aiagentpro/tokenhound/discussions"><img alt="토론" src="https://img.shields.io/github/discussions/aiagentpro/tokenhound"></a>
</p>

<p align="center">
  <b>지원 환경</b>
  <a href="#hooks">Claude Code</a> ·
  <a href="#mcp-server-and-agent-skill">Codex</a> ·
  <a href="#mcp-server-and-agent-skill">Cursor</a> ·
  <a href="#mcp-server-and-agent-skill">VS Code</a> ·
  <a href="#github-action">GitHub Actions</a> ·
  <a href="#hooks">git hooks 및 pre-commit</a>
</p>

<p align="center">
  <a href="../../README.md">English</a> ·
  <a href="README.zh-CN.md">简体中文</a> ·
  <a href="README.ja.md">日本語</a> ·
  <b>한국어</b> ·
  <a href="README.es.md">Español</a> ·
  <a href="README.pt-BR.md">Português (Brasil)</a> ·
  <a href="README.de.md">Deutsch</a> ·
  <a href="README.fr.md">Français</a>
</p>

이 문서는 커뮤니티가 번역한 것이며, 기준 문서는 [영문 README](../../README.md)입니다. 벤치마크 결과와 설치 명령 등은 영문 README가 더 최신일 수 있습니다.

코딩 에이전트는 API 키를 설정 파일, `.env` 파일, 노트북, 셸 히스토리, 세션 트랜스크립트에 복사해 둡니다. TokenHound는 바로 이 문제를 위해 만든 로컬 스캐너입니다.

- **찾기**: 에이전트가 여기저기 퍼뜨린 AI 제공업체 키를 이 머신에 있는 모든 에이전트의 파일과 저장소의 전체 git 이력에서 찾아냅니다.
- **증명하기**: 키마다 읽기 전용 호출 한 번으로 어떤 키가 아직 유효한지 확인하고, 각 키가 **하루에 얼마(달러)**를 위험에 빠뜨리는지 보여 주며, 모든 저장소와 머신에 **A부터 F까지의 등급**을 매깁니다.
- **막기**: 새로운 유출을 막습니다. Claude Code 훅은 유효한 키와 신뢰도가 높은 키를 Claude Code가 작성하거나 실행하기 전에 차단합니다. git 훅과 GitHub Action은 유효한 키를 추가하는 커밋, 푸시, 풀 리퀘스트를 실패 처리하며, `fail_on`을 설정하면 확인되지 않은 키도 실패 처리합니다.

모든 발견 항목에는 단계별 조치 계획이 함께 제공됩니다.

```text
$ npx tokenhound

  2 live keys, $29,227.68 a day at risk, grade F

  LIVE  OpenAI     sk-pro...TEST (56)   $28,800/day  .env:1
  LIVE  Groq       gsk_m3...TEST (56)   $427.68/day  app.py:2
  DEAD  Anthropic  sk-ant...H-AA (108)           $0  .env:2

  Why F: In repo app: 2 live keys, $29,227.68 a day at risk, at or over the $500.00 threshold.
  Next:  tokenhound fix th_676a05fa4d1c9bb1
```
<sub>합성한 테스트 키로 만든 출력 예시입니다. 키는 항상 마스킹된 형태로만 표시됩니다.</sub>

## 그냥 에이전트에게 물어보면 안 되나요?

"이 저장소에 유출된 API 키가 있는지 확인해 줘"는 합리적인 프롬프트지만, 에이전트는 이 일을 제대로 해낼 수 없습니다.

| | 에이전트에게 물어보기 | TokenHound |
| --- | --- | --- |
| **키 자체** | 에이전트는 확인하는 키를 모두 읽어야 하므로, 모든 키가 컨텍스트, 트랜스크립트, 모델 제공업체의 로그에 남습니다. 유출을 찾다가 또 다른 유출이 생깁니다. | 키를 읽는 즉시 마스킹합니다. 어떤 키도 모델에 전달되지 않습니다. |
| **찾는 범위** | 작업 중인 프로젝트만 `grep`으로 찾습니다. | 이 머신에 있는 모든 코딩 에이전트의 설정, 트랜스크립트, 셸 히스토리와 함께 저장소와 그 전체 git 이력까지 검사하며, base64, URL 인코딩, JSON 이스케이프, 노트북도 디코딩합니다. |
| **유효 여부** | 직접 키로 `curl`을 호출해야 해서 로그에 또 남고, 안전한 엔드포인트도 짐작해야 합니다. | 이를 지원하는 14개 제공업체에 대해, [레지스트리](../../registry/)의 검증된 엔드포인트로 키당 읽기 전용 호출을 1회 보냅니다. |
| **위험 규모** | 알 방법이 없습니다. | 하루 위험 금액과 A부터 F까지의 등급. |
| **매번 같은 답** | 실행할 때마다 결과가 달라지고, "깨끗해 보인다"는 아무것도 증명하지 못합니다. | 결정적으로 동작하며, 정밀도와 재현율을 [공개 벤치마크](../benchmark.md)에 공개합니다. |
| **새로운 유출** | 누군가 기억하고 물어볼 때만 잡힙니다. | 훅이 키가 작성, 실행, 커밋되기 전에 차단하고, Action이 모든 풀 리퀘스트를 검사합니다. |
| **비용** | 스캔할 때마다 토큰과 시간이 듭니다. | 몇 초면 끝나고, 무료이며, `--no-verify`를 쓰면 완전히 오프라인으로 동작합니다. |

에이전트를 계속 써도 됩니다. [MCP 서버와 에이전트 스킬](#mcp-server-and-agent-skill)을 사용하면 에이전트가 TokenHound를 실행하고 원본 키 대신 마스킹된 결과를 받아 볼 수 있습니다.

## 빠른 시작

```sh
npx tokenhound                                  # scan this machine's agent files and the current repo
npx tokenhound fix <finding-id>                 # step-by-step fix plan for one key
npx tokenhound hook install --claude-code --command "npx tokenhound"   # block live keys before Claude Code writes or runs them
```

계정도, 가입도 필요 없고 텔레메트리도 없습니다. 다른 패키지 매니저를 쓰고 싶다면 [설치](#install)를 참고하세요.

## 벤치마크

공개된 [에이전트 유출 벤치마크](../benchmark.md)에서 검증한 정밀도와 재현율은 릴리스마다 함께 공개됩니다.

## 스캔 대상

- 이 머신에 있는 **코딩 에이전트의 파일**: Claude Code 설정과 트랜스크립트, Codex, Cursor, Gemini CLI, Windsurf, Claude Desktop, VS Code의 MCP 설정, Jupyter, `.npmrc` 같은 파일, 그리고 Bash, Zsh, Fish, PowerShell 히스토리.
- **저장소**: 작업 트리, 스테이징된 변경 사항, 그리고 `--history`를 쓰면 모든 커밋까지 검사합니다. base64, URL 인코딩, JSON 이스케이프, 노트북 안에 숨겨진 키도 포함됩니다.
- **표준 입력**, 개별 파일, 저장된 리포트.

| 에이전트 대상 | 읽는 파일 |
| --- | --- |
| Claude Code | `~/.claude/settings*.json`, `~/.claude.json`, `~/.claude/projects/` 아래의 트랜스크립트 |
| Codex | `~/.codex/config.toml`, `~/.codex/auth.json`, 세션 트랜스크립트 |
| Cursor | `~/.cursor/mcp.json`, 프로젝트의 `.cursor/mcp.json`, Cursor 설정 |
| Gemini CLI | `~/.gemini/settings.json`, `~/.gemini/.env` |
| Windsurf, Claude Desktop, VS Code MCP | 각 도구의 MCP 서버 설정 |
| Jupyter | 노트북 체크포인트, `~/.jupyter/*.json` |
| 셸 히스토리 | Bash, Zsh, Fish, PowerShell |
| 패키지 및 env 파일 | `.npmrc`, `.yarnrc`, `.pypirc`, `.env` 파일 |

OS별 전체 경로 목록은 `tokenhound providers --surfaces`와 [docs/surfaces.md](../surfaces.md)에서 확인할 수 있습니다.

| 유효 여부까지 검증 | 탐지만 지원 |
| --- | --- |
| OpenAI, Anthropic, Google Gemini, Google Vertex AI, Azure OpenAI, AWS (Bedrock), Mistral AI, Cohere, Groq, xAI, DeepSeek, OpenRouter, Perplexity, Hugging Face | Together AI, Fireworks AI, Replicate, ElevenLabs, Stability AI, Voyage AI, Jina AI, Pinecone, LangSmith, Langfuse, Helicone, Cerebras |

`tokenhound providers`를 실행하면 사용 중인 바이너리에 들어 있는 모든 제공업체와 탐지기가 나열됩니다. 빠진 것이 있나요? [10분이면 추가할 수 있습니다](#contributing).

### 무엇이 다른가

| | TokenHound | 범용 시크릿 스캐너 |
| --- | --- | --- |
| 이 머신의 코딩 에이전트 파일과 트랜스크립트 읽기 | 기본 제공 | 경로를 직접 지정해야 함 |
| 유효 여부 확인 | 키당 읽기 전용 호출 1회 | 도구와 탐지기에 따라 다름 |
| 하루 위험 금액과 A부터 F까지의 등급 | 지원 | 미지원 |
| 에이전트의 도구 호출에 든 키를 실행 전에 차단 | Claude Code 훅 | 미지원 |
| 폐기, 교체, 이력 삭제, 사용량 확인 단계가 담긴 조치 계획 | 지원 | 미지원 |

TokenHound는 AI 제공업체의 키에 집중합니다. 그 밖의 시크릿에는 기존에 쓰던 범용 시크릿 스캐너를 계속 사용하세요. 둘은 나란히 함께 쓸 수 있습니다.

### 검증이 안전한 이유

- 각 키마다 해당 키의 제공업체에 **읽기 전용 호출을 딱 한 번**만 보냅니다(`GET`/`HEAD`, 또는 부작용이 없다고 문서화된 `POST`). 생성, 결제, 쓰기 호출은 절대 하지 않습니다.
- TokenHound는 키를 **절대 폐기하지 않으며** 폐기 URL도 호출하지 않습니다. `fix --open`은 브라우저에서 폐기 페이지를 열어 줄 뿐입니다.
- 검증 호출은 [레지스트리](../../registry/)에 등록된 제공업체 호스트로만 가며, 프록시와 CA 번들을 설정했다면 그것을 거칩니다. `--no-verify`를 쓰면 네트워크 호출을 전혀 하지 않습니다.
- 어떤 출력, 로그, 리포트, 오류에도 마스킹된 형태 `sk-pro...a1b2 (51)` 이상의 정보는 들어가지 않습니다. 유출 테스트가 빌드마다 모든 출력 형식을 검사합니다.

자세한 내용: [docs/verification.md](../verification.md).

<a id="install"></a>
## 설치

| 방법 | 명령 |
| --- | --- |
| npm (설치 없이 실행) | `npx tokenhound` |
| PyPI | `uvx tokenhound`, `pipx run tokenhound` 또는 `pip install tokenhound` |
| Homebrew (macOS, Linux) | `brew install aiagentpro/tap/tokenhound` |
| Scoop (Windows) | `scoop bucket add aiagentpro https://github.com/aiagentpro/scoop-bucket` 실행 후 `scoop install tokenhound` |
| Go | `go install github.com/aiagentpro/tokenhound/cmd/tokenhound@latest` |
| 바이너리 | macOS, Linux, Windows용(amd64, arm64). [Releases](https://github.com/aiagentpro/tokenhound/releases)에서 받을 수 있습니다 |

모든 릴리스는 재현 가능한 방식으로 빌드되며, cosign으로 서명된 `checksums.txt`와 아카이브별 SPDX SBOM이 함께 제공됩니다. npm과 PyPI 패키지에는 provenance가 포함됩니다. 다운로드한 파일을 검증하는 방법: [docs/releasing.md](../releasing.md).

<a id="github-action"></a>
### GitHub Action

유효한 AI 키를 추가하는 풀 리퀘스트를 실패 처리합니다. 계속 갱신되는 PR 댓글 하나, 줄 단위 어노테이션, 코드 스캐닝용 SARIF도 함께 제공합니다.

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

프로덕션에서는 두 액션 모두 커밋 SHA로 고정하세요. 입력과 출력은 [dist/github-action](../../dist/github-action/README.md)에서 확인할 수 있습니다. 다른 CI 시스템에서는 `tokenhound scan --format sarif` 또는 `--format json`을 실행하고 종료 코드를 사용하면 됩니다.

<a id="hooks"></a>
### 훅

```sh
tokenhound hook install --claude-code   # Claude Code: PreToolUse block plus a session-end scan
tokenhound hook install --pre-commit    # git pre-commit (or --pre-push)
```

pre-commit 프레임워크, husky, lefthook도 지원합니다. [docs/hooks](../hooks/)를 참고하세요.

#### 막을 수 있는 것과 막을 수 없는 것

Claude Code 훅은 Bash 명령, 파일 쓰기, 편집, 노트북 편집, MCP 호출에 포함된 유효한 키와 신뢰도가 높은 키가 실행되거나 작성되는 것을 막고, 차단된 명령이 Claude Code의 "다시 묻지 않음" 허용 목록에 저장되는 것도 막습니다.

반면 에이전트가 컨텍스트로 읽어 들인 키(예: `.env` 파일을 열 때), 프롬프트에 붙여 넣은 키, 사용자가 통과시킨 경고 수준의 키(폐기되었거나 신뢰도가 낮은 키), 그리고 경고만 하는 `hook.mode: warn` 상태에서의 모든 동작은 감지하지 못합니다. 세션 종료 시 스캔은 이런 키를 세션이 끝난 뒤에 보고하지만, 이는 보고일 뿐 예방은 아닙니다. 전체 정책: [docs/hooks/policy.md](../hooks/policy.md).

<a id="mcp-server-and-agent-skill"></a>
### MCP 서버와 에이전트 스킬

```sh
claude mcp add tokenhound -- tokenhound mcp
```

MCP 서버는 모든 에이전트에게 `scan`, `verify_status`, `fix_plan`, `report` 도구를 제공하며, 이 도구들은 항상 마스킹된 키만 반환합니다. Codex, Cursor, Claude Desktop, VS Code 설정 방법: [docs/mcp.md](../mcp.md). [에이전트 스킬](../../skills/tokenhound/SKILL.md)은 Claude Code, Codex, Cursor에게 TokenHound를 언제 어떻게 실행해야 하는지 알려 줍니다: [docs/skill.md](../skill.md).

## 동작 방식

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

각 단계는 독립된 패키지이며 경계는 린트로 강제됩니다. 제공업체와 에이전트 대상은 코드가 아니라 [`registry/`](../../registry/)에 있는 YAML 데이터입니다. [아키텍처 규칙](../adr/0001-architecture-rules.md), [탐지](../detection.md), [비용 모델](../spend.md), [위협 모델](../threat-model.md)도 참고하세요.

### 개인정보 보호

TokenHound는 사용자의 머신에서 실행됩니다. 키마다 해당 키의 제공업체에 보내는 읽기 전용 검증 호출 한 번을 제외하면 어디에도 아무것도 전송하지 않으며, `--no-verify`를 쓰면 그것마저 하지 않습니다. 텔레메트리도, 계정도, 외부 전송도 없습니다. 원본 키는 검증 중인 스캔 동안에만 메모리에 보관되며, 어떤 출력, 로그, 리포트에도 나타나지 않습니다.

### 수정과 교체

`tokenhound fix <id>`는 그대로 붙여 넣어 쓸 수 있는 계획을 출력합니다. 키를 폐기하고(제공업체의 폐기 페이지 안내 포함), 사용 중인 모든 곳에서 교체하고(관례적인 환경 변수 이름 안내 포함), 커밋된 적이 있다면 git 히스토리에서 제거하고, 악용된 흔적이 없는지 사용량을 확인하는 순서입니다. 출력 형식, 플래그, 종료 코드: [docs/cli.md](../cli.md). 설정 파일과 환경 변수: [docs/configuration.md](../configuration.md). Go 라이브러리: [docs/library.md](../library.md).

<a id="contributing"></a>
## 기여하기

**10분 만에 제공업체 추가하기:** 제공업체는 YAML 파일 하나로 정의됩니다. `registry/providers/_template.yaml`을 복사해 패턴과 읽기 전용 검증 호출을 채우고, `make registry-test`를 실행한 뒤 풀 리퀘스트를 여세요. `make ci`로 모든 CI 게이트를 로컬에서 실행하는 방법을 비롯한 나머지 내용은 [CONTRIBUTING.md](../../CONTRIBUTING.md)에 있습니다.

## 커뮤니티

- 질문과 아이디어: [GitHub Discussions](https://github.com/aiagentpro/tokenhound/discussions)
- 버그, 오탐, 제공업체 추가 요청: [issues](https://github.com/aiagentpro/tokenhound/issues/new/choose)
- 보안 제보: [SECURITY.md](../../SECURITY.md)를 통해 비공개로 보내 주세요
- 모두가 [행동 강령](../../CODE_OF_CONDUCT.md)을 따릅니다. 의사 결정 방식: [GOVERNANCE.md](../../GOVERNANCE.md)

## 라이선스

코드: [Apache License 2.0](../../LICENSE). [`registry/`](../../registry/)의 레지스트리 데이터: [CC0 1.0](../../registry/LICENSE), 퍼블릭 도메인. [NOTICE](../../NOTICE)를 참고하세요.

## Star 히스토리

<a href="https://star-history.com/#aiagentpro/tokenhound&Date">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="https://api.star-history.com/svg?repos=aiagentpro/tokenhound&type=Date&theme=dark">
    <img alt="Star 히스토리 차트" src="https://api.star-history.com/svg?repos=aiagentpro/tokenhound&type=Date" width="600">
  </picture>
</a>
