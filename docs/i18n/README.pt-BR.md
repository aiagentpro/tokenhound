<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="../assets/wordmark-dark.svg">
    <img alt="TokenHound" src="../assets/wordmark-light.svg" width="420">
  </picture>
</p>

<h3 align="center">Encontre as chaves de IA que seus agentes de programação espalharam, veja quais estão ativas e quanto custam, e impeça que se tornem públicas.</h3>

<p align="center">
  <a href="https://github.com/aiagentpro/tokenhound/releases/latest"><img alt="Versão" src="https://img.shields.io/github/v/release/aiagentpro/tokenhound?sort=semver"></a>
  <a href="https://github.com/aiagentpro/tokenhound/actions/workflows/ci.yml"><img alt="CI" src="https://github.com/aiagentpro/tokenhound/actions/workflows/ci.yml/badge.svg"></a>
  <a href="https://scorecard.dev/viewer/?uri=github.com/aiagentpro/tokenhound"><img alt="OpenSSF Scorecard" src="https://api.scorecard.dev/projects/github.com/aiagentpro/tokenhound/badge"></a>
  <a href="../../LICENSE"><img alt="Licença: Apache-2.0" src="https://img.shields.io/badge/licence-Apache--2.0-blue.svg"></a>
  <a href="https://www.npmjs.com/package/tokenhound"><img alt="Downloads do npm" src="https://img.shields.io/npm/dm/tokenhound?label=npm"></a>
  <a href="https://pypi.org/project/tokenhound/"><img alt="Downloads do PyPI" src="https://img.shields.io/pypi/dm/tokenhound?label=PyPI"></a>
  <a href="https://pkg.go.dev/github.com/aiagentpro/tokenhound/pkg/tokenhound"><img alt="Go Reference" src="https://pkg.go.dev/badge/github.com/aiagentpro/tokenhound/pkg/tokenhound.svg"></a>
  <a href="https://github.com/aiagentpro/tokenhound/discussions"><img alt="Discussões" src="https://img.shields.io/github/discussions/aiagentpro/tokenhound"></a>
</p>

<p align="center">
  <b>Funciona com</b>
  <a href="#hooks">Claude Code</a> ·
  <a href="#mcp-server-and-agent-skill">Codex</a> ·
  <a href="#mcp-server-and-agent-skill">Cursor</a> ·
  <a href="#mcp-server-and-agent-skill">VS Code</a> ·
  <a href="#github-action">GitHub Actions</a> ·
  <a href="#hooks">git hooks e pre-commit</a>
</p>

<p align="center">
  <a href="../../README.md">English</a> ·
  <a href="README.zh-CN.md">简体中文</a> ·
  <a href="README.ja.md">日本語</a> ·
  <a href="README.ko.md">한국어</a> ·
  <a href="README.es.md">Español</a> ·
  <b>Português (Brasil)</b> ·
  <a href="README.de.md">Deutsch</a> ·
  <a href="README.fr.md">Français</a>
</p>

Esta é uma tradução da comunidade; o [README em inglês](../../README.md) é a fonte de referência e pode estar mais atualizado, por exemplo nos resultados do benchmark e nos comandos de instalação.

Agentes de programação copiam chaves de API para arquivos de configuração, arquivos `.env`, notebooks, o histórico do shell
e transcrições de sessão. O TokenHound é um scanner local feito para isso:

- **Encontrar** as chaves de provedores de IA que seus agentes espalharam, nos arquivos de todos os
  agentes desta máquina e no histórico completo do git dos seus repositórios.
- **Provar** quais chaves ainda estão ativas com uma única chamada somente leitura por chave, quanto cada
  uma coloca em risco em **dólares por dia** e uma **nota de A a F** para cada repositório e cada
  máquina.
- **Prevenir** novos vazamentos: o hook do Claude Code bloqueia chaves ativas e de alta confiança antes que o
  Claude Code as grave ou as execute. Os git hooks e a GitHub Action fazem falhar o commit, push ou pull request
  que adiciona uma chave ativa, e também uma não verificada se você configurar `fail_on`.

Cada achado vem com um plano de correção passo a passo.

```text
$ npx tokenhound

  2 live keys, $29,227.68 a day at risk, grade F

  LIVE  OpenAI     sk-pro...TEST (56)   $28,800/day  .env:1
  LIVE  Groq       gsk_m3...TEST (56)   $427.68/day  app.py:2
  DEAD  Anthropic  sk-ant...H-AA (108)           $0  .env:2

  Why F: In repo app: 2 live keys, $29,227.68 a day at risk, at or over the $500.00 threshold.
  Next:  tokenhound fix th_676a05fa4d1c9bb1
```
<sub>Exemplo de saída com chaves de teste sintéticas. As chaves só são exibidas de forma ofuscada.</sub>

## Por que não simplesmente perguntar ao seu agente?

"Verifique este repositório em busca de chaves de API vazadas" é um prompt razoável, mas não dá conta deste trabalho:

| | Perguntar ao seu agente | TokenHound |
| --- | --- | --- |
| **As próprias chaves** | O agente precisa ler cada chave que verifica, então todas vão parar no contexto dele, na transcrição e nos logs do provedor do modelo. Procurar um vazamento gera outro. | Ofusca cada chave ao lê-la. Nenhuma chave chega a um modelo. |
| **Onde procura** | No projeto em que está trabalhando, com `grep`. | Na configuração, nas transcrições e no histórico do shell de todos os agentes de programação da máquina, além dos repositórios e do histórico completo do git, decodificando base64, codificação de URL, escapes de JSON e notebooks. |
| **Ativa ou inativa** | Precisa rodar `curl` com a chave por conta própria, o que a registra de novo, e adivinhar um endpoint seguro. | Uma chamada somente leitura por chave a um endpoint revisado do [registro](../../registry/), para os 14 provedores que oferecem suporte. |
| **O que está em risco** | Não há como saber. | Dólares em risco por dia e uma nota de A a F. |
| **A mesma resposta duas vezes** | Varia de uma execução para outra; "parece limpo" não prova nada. | Determinístico, com precisão e recall publicados em um [benchmark aberto](../benchmark.md). |
| **Novos vazamentos** | Só são pegos quando alguém lembra de perguntar. | Os hooks bloqueiam chaves antes que sejam gravadas, executadas ou commitadas; a Action verifica cada pull request. |
| **Custo** | Tokens e minutos a cada varredura. | Segundos, de graça e totalmente offline com `--no-verify`. |

Você ainda pode usar seu agente: o [servidor MCP e a skill de agente](#mcp-server-and-agent-skill)
permitem que ele rode o TokenHound e receba resultados ofuscados em vez das chaves brutas.

## Início rápido

```sh
npx tokenhound                                  # scan this machine's agent files and the current repo
npx tokenhound fix <finding-id>                 # step-by-step fix plan for one key
npx tokenhound hook install --claude-code --command "npx tokenhound"   # block live keys before Claude Code writes or runs them
```

Sem conta, sem cadastro e sem telemetria. Prefere outro gerenciador de pacotes? Veja
[Instalação](#install).

## Benchmark

A precisão e o recall verificados no
[benchmark aberto de vazamentos de agentes](../benchmark.md) são publicados a cada release.

## O que ele analisa

- **Os arquivos dos seus agentes de programação** nesta máquina: configurações e transcrições do Claude Code,
  Codex, Cursor, Gemini CLI, Windsurf, Claude Desktop, a configuração MCP do VS Code, Jupyter,
  `.npmrc` e afins, e o histórico do Bash, Zsh, Fish e PowerShell.
- **Repositórios**: a árvore de trabalho, as alterações na área de stage e, com `--history`, todos os
  commits, incluindo chaves escondidas em base64, codificação de URL, escapes de JSON e notebooks.
- **A entrada padrão**, arquivos avulsos e relatórios salvos.

| Superfície de agente | Arquivos lidos |
| --- | --- |
| Claude Code | `~/.claude/settings*.json`, `~/.claude.json`, transcrições em `~/.claude/projects/` |
| Codex | `~/.codex/config.toml`, `~/.codex/auth.json`, transcrições de sessão |
| Cursor | `~/.cursor/mcp.json`, `.cursor/mcp.json` do projeto, configurações do Cursor |
| Gemini CLI | `~/.gemini/settings.json`, `~/.gemini/.env` |
| Windsurf, Claude Desktop, VS Code MCP | as configurações de servidores MCP deles |
| Jupyter | checkpoints de notebooks, `~/.jupyter/*.json` |
| Histórico do shell | Bash, Zsh, Fish, PowerShell |
| Arquivos de pacotes e de ambiente | `.npmrc`, `.yarnrc`, `.pypirc`, arquivos `.env` |

A lista completa de caminhos por sistema operacional: `tokenhound providers --surfaces` e
[docs/surfaces.md](../surfaces.md).

| Verificados como ativos ou inativos | Detectados |
| --- | --- |
| OpenAI, Anthropic, Google Gemini, Google Vertex AI, Azure OpenAI, AWS (Bedrock), Mistral AI, Cohere, Groq, xAI, DeepSeek, OpenRouter, Perplexity, Hugging Face | Together AI, Fireworks AI, Replicate, ElevenLabs, Stability AI, Voyage AI, Jina AI, Pinecone, LangSmith, Langfuse, Helicone, Cerebras |

`tokenhound providers` lista todos os provedores e detectores do seu binário. Faltou algum?
[Adicione em 10 minutos](#contributing).

### Qual é a diferença

| | TokenHound | Scanners de segredos genéricos |
| --- | --- | --- |
| Lê arquivos e transcrições de agentes de programação na sua máquina | Nativo | Você precisa apontar os caminhos manualmente |
| Verificação de chave ativa ou inativa | Uma chamada somente leitura por chave | Varia conforme a ferramenta e o detector |
| Dólares em risco por dia e nota de A a F | Sim | Não |
| Bloqueia chaves em chamadas de ferramentas do agente antes de serem executadas | Hook do Claude Code | Não |
| Plano de correção com etapas de revogar, substituir, remover do histórico e conferir o uso | Sim | Não |

O TokenHound é focado em chaves de provedores de IA. Mantenha seu scanner de segredos genérico para
todo o resto; os dois funcionam lado a lado.

### Como a verificação permanece segura

- Cada chave recebe **uma única chamada somente leitura** ao seu próprio provedor (`GET`/`HEAD`, ou um `POST`
  documentado como livre de efeitos colaterais), nunca uma chamada de geração, cobrança ou escrita.
- O TokenHound **nunca revoga** uma chave e nunca chama uma URL de revogação. `fix --open` apenas
  abre a página de revogação no seu navegador.
- As chamadas de verificação vão somente para o host do provedor no [registry](../../registry/), passando por
  seu proxy e seu bundle de CA, se você os configurou. `--no-verify` não faz nenhuma chamada de rede.
- Nenhuma saída, log, relatório ou erro contém mais do que a forma ofuscada
  `sk-pro...a1b2 (51)`. Um teste de vazamento verifica todos os formatos de saída em cada build.

Detalhes: [docs/verification.md](../verification.md).

<a id="install"></a>
## Instalação

| Canal | Comando |
| --- | --- |
| npm (sem instalar) | `npx tokenhound` |
| PyPI | `uvx tokenhound`, `pipx run tokenhound` ou `pip install tokenhound` |
| Homebrew (macOS, Linux) | `brew install aiagentpro/tap/tokenhound` |
| Scoop (Windows) | `scoop bucket add aiagentpro https://github.com/aiagentpro/scoop-bucket` e depois `scoop install tokenhound` |
| Go | `go install github.com/aiagentpro/tokenhound/cmd/tokenhound@latest` |
| Binários | macOS, Linux e Windows, amd64 e arm64, em [Releases](https://github.com/aiagentpro/tokenhound/releases) |

Cada release é construído de forma reproduzível e vem com um `checksums.txt` assinado com cosign
e um SBOM SPDX por arquivo; os pacotes do npm e do PyPI trazem provenance. Como verificar um
download: [docs/releasing.md](../releasing.md).

<a id="github-action"></a>
### GitHub Action

Faça falhar os pull requests que adicionam uma chave de IA ativa, com um único comentário de PR atualizado, anotações
de linha e SARIF no code scanning:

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

Em produção, fixe as duas actions pelo SHA do commit. Entradas e saídas:
[dist/github-action](../../dist/github-action/README.md). Outros sistemas de CI executam
`tokenhound scan --format sarif` ou `--format json` e usam o código de saída.

<a id="hooks"></a>
### Hooks

```sh
tokenhound hook install --claude-code   # Claude Code: PreToolUse block plus a session-end scan
tokenhound hook install --pre-commit    # git pre-commit (or --pre-push)
```

O framework pre-commit, o husky e o lefthook também são suportados: veja
[docs/hooks](../hooks/).

#### O que ele previne e o que não previne

O hook do Claude Code impede que chaves ativas e de alta confiança em comandos Bash, gravações
de arquivos, edições, edições de notebooks e chamadas MCP sejam executadas ou gravadas, e evita que um comando bloqueado
seja salvo na lista de permissões de «não perguntar novamente» do Claude Code.

Ele não enxerga chaves que o agente lê para o seu contexto (por exemplo, ao abrir um arquivo `.env`),
chaves coladas em um prompt, chaves com aviso (inativas ou de menor confiança) que você deixou
passar, nem nada com `hook.mode: warn`, que apenas avisa. A análise ao fim da sessão
reporta chaves como essas depois que a sessão termina; ela reporta, não previne. Política
completa: [docs/hooks/policy.md](../hooks/policy.md).

<a id="mcp-server-and-agent-skill"></a>
### Servidor MCP e skill de agente

```sh
claude mcp add tokenhound -- tokenhound mcp
```

O servidor MCP dá a qualquer agente as ferramentas `scan`, `verify_status`, `fix_plan` e `report`,
que só retornam chaves ofuscadas. Configuração para Codex, Cursor, Claude Desktop e
VS Code: [docs/mcp.md](../mcp.md). A [skill de agente](../../skills/tokenhound/SKILL.md)
ensina o Claude Code, o Codex e o Cursor quando e como executar o TokenHound:
[docs/skill.md](../skill.md).

## Como funciona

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

Cada etapa é um pacote separado, com fronteiras impostas pelo linter; provedores e superfícies
de agentes são dados YAML em [`registry/`](../../registry/), não código. Veja as
[regras de arquitetura](../adr/0001-architecture-rules.md),
a [detecção](../detection.md), o [modelo de gastos](../spend.md) e o
[modelo de ameaças](../threat-model.md).

### Privacidade

O TokenHound roda na sua máquina. Ele não envia nada a lugar nenhum, exceto a chamada somente leitura de
verificação por chave ao provedor dessa própria chave, e nenhuma com `--no-verify`. Não há
telemetria, conta nem comunicação com servidores externos. As chaves brutas ficam apenas na memória durante a análise
que está sendo verificada e nunca aparecem em nenhuma saída, log ou relatório.

### Corrigir e rotacionar

`tokenhound fix <id>` imprime um plano que você pode copiar e colar: revogar a chave (com a página de
revogação do provedor), substituí-la em todos os lugares onde é usada (com o nome convencional da variável
de ambiente), removê-la do histórico do git se ela foi commitada e conferir o uso em busca de abuso. Formatos de saída,
flags e códigos de saída: [docs/cli.md](../cli.md). Arquivo de configuração e variáveis de
ambiente: [docs/configuration.md](../configuration.md). Biblioteca Go:
[docs/library.md](../library.md).

<a id="contributing"></a>
## Contribuindo

**Adicione um provedor em 10 minutos:** cada provedor é um único arquivo YAML. Copie
`registry/providers/_template.yaml`, preencha o padrão e a chamada de verificação somente leitura,
rode `make registry-test` e abra um pull request. Todo o resto, incluindo como
rodar localmente todos os gates de CI com `make ci`, está em [CONTRIBUTING.md](../../CONTRIBUTING.md).

## Comunidade

- Perguntas e ideias: [GitHub Discussions](https://github.com/aiagentpro/tokenhound/discussions)
- Bugs, falsos positivos e pedidos de provedores: [issues](https://github.com/aiagentpro/tokenhound/issues/new/choose)
- Relatos de segurança: em particular, por meio de [SECURITY.md](../../SECURITY.md)
- Todos seguem o [Código de Conduta](../../CODE_OF_CONDUCT.md); como as decisões são tomadas:
  [GOVERNANCE.md](../../GOVERNANCE.md)

## Licença

Código: [Apache License 2.0](../../LICENSE). Dados do registry em [`registry/`](../../registry/):
[CC0 1.0](../../registry/LICENSE), domínio público. Veja [NOTICE](../../NOTICE).

## Histórico de estrelas

<a href="https://star-history.com/#aiagentpro/tokenhound&Date">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="https://api.star-history.com/svg?repos=aiagentpro/tokenhound&type=Date&theme=dark">
    <img alt="Gráfico do histórico de estrelas" src="https://api.star-history.com/svg?repos=aiagentpro/tokenhound&type=Date" width="600">
  </picture>
</a>
