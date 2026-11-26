<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="../assets/wordmark-dark.svg">
    <img alt="TokenHound" src="../assets/wordmark-light.svg" width="420">
  </picture>
</p>

<h3 align="center">Encuentra las claves de IA que tus agentes de programación han ido dejando por ahí, comprueba cuáles siguen activas y cuánto cuestan, y evita que se hagan públicas.</h3>

<p align="center">
  <a href="https://github.com/aiagentpro/tokenhound/releases/latest"><img alt="Versión" src="https://img.shields.io/github/v/release/aiagentpro/tokenhound?sort=semver"></a>
  <a href="https://github.com/aiagentpro/tokenhound/actions/workflows/ci.yml"><img alt="CI" src="https://github.com/aiagentpro/tokenhound/actions/workflows/ci.yml/badge.svg"></a>
  <a href="https://scorecard.dev/viewer/?uri=github.com/aiagentpro/tokenhound"><img alt="OpenSSF Scorecard" src="https://api.scorecard.dev/projects/github.com/aiagentpro/tokenhound/badge"></a>
  <a href="../../LICENSE"><img alt="Licencia: Apache-2.0" src="https://img.shields.io/badge/licence-Apache--2.0-blue.svg"></a>
  <a href="https://www.npmjs.com/package/tokenhound"><img alt="Descargas de npm" src="https://img.shields.io/npm/dm/tokenhound?label=npm"></a>
  <a href="https://pypi.org/project/tokenhound/"><img alt="Descargas de PyPI" src="https://img.shields.io/pypi/dm/tokenhound?label=PyPI"></a>
  <a href="https://pkg.go.dev/github.com/aiagentpro/tokenhound/pkg/tokenhound"><img alt="Go Reference" src="https://pkg.go.dev/badge/github.com/aiagentpro/tokenhound/pkg/tokenhound.svg"></a>
  <a href="https://github.com/aiagentpro/tokenhound/discussions"><img alt="Discusiones" src="https://img.shields.io/github/discussions/aiagentpro/tokenhound"></a>
</p>

<p align="center">
  <b>Compatible con</b>
  <a href="#hooks">Claude Code</a> ·
  <a href="#mcp-server-and-agent-skill">Codex</a> ·
  <a href="#mcp-server-and-agent-skill">Cursor</a> ·
  <a href="#mcp-server-and-agent-skill">VS Code</a> ·
  <a href="#github-action">GitHub Actions</a> ·
  <a href="#hooks">git hooks y pre-commit</a>
</p>

<p align="center">
  <a href="../../README.md">English</a> ·
  <a href="README.zh-CN.md">简体中文</a> ·
  <a href="README.ja.md">日本語</a> ·
  <a href="README.ko.md">한국어</a> ·
  <b>Español</b> ·
  <a href="README.pt-BR.md">Português (Brasil)</a> ·
  <a href="README.de.md">Deutsch</a> ·
  <a href="README.fr.md">Français</a>
</p>

Esta es una traducción de la comunidad; el [README en inglés](../../README.md) es la fuente de referencia y puede estar más actualizado, por ejemplo en los resultados del benchmark y los comandos de instalación.

Los agentes de programación copian claves de API en archivos de configuración, archivos `.env`, notebooks, el historial del shell
y las transcripciones de sesión. TokenHound es un escáner local creado para eso:

- **Encuentra** las claves de proveedores de IA que tus agentes han dejado repartidas, en los archivos de
  todos los agentes de esta máquina y en el historial de git completo de tus repositorios.
- **Demuestra** qué claves siguen activas con una sola llamada de solo lectura por clave, cuánto pone en
  riesgo cada una en **dólares por día** y una **nota de la A a la F** para cada repositorio y cada
  máquina.
- **Previene** nuevas fugas: el hook de Claude Code bloquea las claves activas y de alta confianza antes de que
  Claude Code las escriba o las ejecute. Los git hooks y la GitHub Action hacen fallar el commit, push o pull
  request que añada una clave activa, y también una sin verificar si lo configuras con `fail_on`.

Cada hallazgo incluye un plan de resolución paso a paso.

```text
$ npx tokenhound

  2 live keys, $29,227.68 a day at risk, grade F

  LIVE  OpenAI     sk-pro...TEST (56)   $28,800/day  .env:1
  LIVE  Groq       gsk_m3...TEST (56)   $427.68/day  app.py:2
  DEAD  Anthropic  sk-ant...H-AA (108)           $0  .env:2

  Why F: In repo app: 2 live keys, $29,227.68 a day at risk, at or over the $500.00 threshold.
  Next:  tokenhound fix th_676a05fa4d1c9bb1
```
<sub>Ejemplo de salida con claves de prueba sintéticas. Las claves solo se muestran siempre censuradas.</sub>

## ¿Por qué no preguntárselo simplemente a tu agente?

"Revisa este repositorio en busca de claves de API filtradas" es un prompt razonable, pero no sirve para este trabajo:

| | Preguntárselo a tu agente | TokenHound |
| --- | --- | --- |
| **Las propias claves** | El agente tiene que leer cada clave que revisa, así que todas acaban en su contexto, en su transcripción y en los registros del proveedor del modelo. Buscar una fuga provoca otra. | Censura cada clave al leerla. Ninguna clave llega nunca a un modelo. |
| **Dónde busca** | En el proyecto en el que está trabajando, con `grep`. | En la configuración, las transcripciones y el historial del shell de todos los agentes de programación de la máquina, además de los repositorios y su historial de git completo, decodificando base64, codificación URL, escapes JSON y notebooks. |
| **Activa o inactiva** | Tiene que hacer `curl` con la clave por su cuenta, lo que la vuelve a registrar, y adivinar un endpoint seguro. | Una llamada de solo lectura por clave a un endpoint revisado del [registro](../../registry/), para los 14 proveedores que lo admiten. |
| **Qué está en riesgo** | No hay forma de saberlo. | Dólares en riesgo por día y una nota de la A a la F. |
| **La misma respuesta dos veces** | Cambia de una ejecución a otra; "parece limpio" no demuestra nada. | Determinista, con la precisión y la exhaustividad publicadas en un [benchmark abierto](../benchmark.md). |
| **Fugas nuevas** | Solo se detectan cuando alguien se acuerda de preguntar. | Los hooks bloquean las claves antes de que se escriban, se ejecuten o se suban; la Action revisa cada pull request. |
| **Coste** | Tokens y minutos en cada análisis. | Segundos, gratis y totalmente sin conexión con `--no-verify`. |

Puedes seguir usando tu agente: el [servidor MCP y la skill de agente](#mcp-server-and-agent-skill)
le permiten ejecutar TokenHound y recibir resultados censurados en lugar de las claves en bruto.

## Inicio rápido

```sh
npx tokenhound                                  # scan this machine's agent files and the current repo
npx tokenhound fix <finding-id>                 # step-by-step fix plan for one key
npx tokenhound hook install --claude-code --command "npx tokenhound"   # block live keys before Claude Code writes or runs them
```

Sin cuenta, sin registro y sin telemetría. ¿Prefieres otro gestor de paquetes? Consulta
[Instalación](#install).

## Benchmark

La precisión y la exhaustividad verificadas en el
[benchmark abierto de fugas de agentes](../benchmark.md) se publican con cada versión.

## Qué analiza

- **Los archivos de tus agentes de programación** en esta máquina: ajustes y transcripciones de Claude Code,
  Codex, Cursor, Gemini CLI, Windsurf, Claude Desktop, la configuración MCP de VS Code, Jupyter,
  `.npmrc` y similares, y el historial de Bash, Zsh, Fish y PowerShell.
- **Repositorios**: el árbol de trabajo, los cambios en el área de preparación y, con `--history`, todos los
  commits, incluidas las claves ocultas en base64, codificación URL, escapes JSON y notebooks.
- **La entrada estándar**, archivos individuales e informes guardados.

| Superficie de agente | Archivos que lee |
| --- | --- |
| Claude Code | `~/.claude/settings*.json`, `~/.claude.json`, transcripciones en `~/.claude/projects/` |
| Codex | `~/.codex/config.toml`, `~/.codex/auth.json`, transcripciones de sesión |
| Cursor | `~/.cursor/mcp.json`, `.cursor/mcp.json` del proyecto, ajustes de Cursor |
| Gemini CLI | `~/.gemini/settings.json`, `~/.gemini/.env` |
| Windsurf, Claude Desktop, VS Code MCP | sus configuraciones de servidores MCP |
| Jupyter | checkpoints de notebooks, `~/.jupyter/*.json` |
| Historial del shell | Bash, Zsh, Fish, PowerShell |
| Archivos de paquetes y de entorno | `.npmrc`, `.yarnrc`, `.pypirc`, archivos `.env` |

La lista completa de rutas por sistema operativo: `tokenhound providers --surfaces` y
[docs/surfaces.md](../surfaces.md).

| Verificadas como activas o inactivas | Detectadas |
| --- | --- |
| OpenAI, Anthropic, Google Gemini, Google Vertex AI, Azure OpenAI, AWS (Bedrock), Mistral AI, Cohere, Groq, xAI, DeepSeek, OpenRouter, Perplexity, Hugging Face | Together AI, Fireworks AI, Replicate, ElevenLabs, Stability AI, Voyage AI, Jina AI, Pinecone, LangSmith, Langfuse, Helicone, Cerebras |

`tokenhound providers` lista todos los proveedores y detectores de tu binario. ¿Falta alguno?
[Añádelo en 10 minutos](#contributing).

### En qué se diferencia

| | TokenHound | Escáneres de secretos generales |
| --- | --- | --- |
| Lee los archivos y transcripciones de los agentes de programación de tu máquina | Integrado | Hay que indicarles las rutas a mano |
| Comprobación de clave activa o inactiva | Una llamada de solo lectura por clave | Depende de la herramienta y del detector |
| Dólares en riesgo por día y nota de la A a la F | Sí | No |
| Bloquea claves en las llamadas a herramientas del agente antes de que se ejecuten | Hook de Claude Code | No |
| Plan de resolución con pasos de revocar, reemplazar, purgar y revisar el uso | Sí | No |

TokenHound se centra en las claves de proveedores de IA. Conserva tu escáner de secretos general para
todo lo demás; ambos funcionan en paralelo.

### Cómo se garantiza una verificación segura

- Cada clave recibe **una sola llamada de solo lectura** a su propio proveedor (`GET`/`HEAD`, o un `POST`
  documentado como libre de efectos secundarios), nunca una llamada de generación, facturación o escritura.
- TokenHound **nunca revoca** una clave ni llama a una URL de revocación. `fix --open` solo
  abre la página de revocación en tu navegador.
- Las llamadas de verificación van únicamente al host del proveedor indicado en el [registro](../../registry/), a través de
  tu proxy y tu paquete de CA si los has configurado. `--no-verify` no realiza ninguna llamada de red.
- Ninguna salida, log, informe o error contiene nunca más que la forma censurada
  `sk-pro...a1b2 (51)`. Una prueba de fugas comprueba cada formato de salida en cada compilación.

Detalles: [docs/verification.md](../verification.md).

<a id="install"></a>
## Instalación

| Canal | Comando |
| --- | --- |
| npm (sin instalar) | `npx tokenhound` |
| PyPI | `uvx tokenhound`, `pipx run tokenhound` o `pip install tokenhound` |
| Homebrew (macOS, Linux) | `brew install aiagentpro/tap/tokenhound` |
| Scoop (Windows) | `scoop bucket add aiagentpro https://github.com/aiagentpro/scoop-bucket` y después `scoop install tokenhound` |
| Go | `go install github.com/aiagentpro/tokenhound/cmd/tokenhound@latest` |
| Binarios | macOS, Linux y Windows, amd64 y arm64, desde [Releases](https://github.com/aiagentpro/tokenhound/releases) |

Cada versión se compila de forma reproducible y se publica con un `checksums.txt` firmado con cosign
y un SBOM SPDX por archivo; los paquetes de npm y PyPI incluyen procedencia (provenance). Cómo verificar una
descarga: [docs/releasing.md](../releasing.md).

<a id="github-action"></a>
### GitHub Action

Haz fallar los pull requests que añadan una clave de IA activa, con un único comentario de PR actualizado, anotaciones
de línea y SARIF en code scanning:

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

En producción, fija ambas actions por SHA de commit. Entradas y salidas:
[dist/github-action](../../dist/github-action/README.md). Otros sistemas de CI ejecutan
`tokenhound scan --format sarif` o `--format json` y usan el código de salida.

<a id="hooks"></a>
### Hooks

```sh
tokenhound hook install --claude-code   # Claude Code: PreToolUse block plus a session-end scan
tokenhound hook install --pre-commit    # git pre-commit (or --pre-push)
```

También se admiten el framework pre-commit, husky y lefthook: consulta
[docs/hooks](../hooks/).

#### Qué evita y qué no

El hook de Claude Code impide que se ejecuten o se escriban claves activas y de alta confianza en comandos de Bash, escrituras
de archivos, ediciones, ediciones de notebooks y llamadas MCP, y evita que un comando bloqueado se guarde
en la lista de permitidos de «no volver a preguntar» de Claude Code.

No ve las claves que el agente lee en su contexto (por ejemplo, al abrir un archivo `.env`),
las claves pegadas en un prompt, las claves con advertencia (inactivas o de menor confianza) que dejes
pasar, ni nada con `hook.mode: warn`, que solo advierte. El análisis al final de la sesión
informa de claves como estas cuando termina la sesión; informa, no previene. Política
completa: [docs/hooks/policy.md](../hooks/policy.md).

<a id="mcp-server-and-agent-skill"></a>
### Servidor MCP y skill de agente

```sh
claude mcp add tokenhound -- tokenhound mcp
```

El servidor MCP ofrece a cualquier agente las herramientas `scan`, `verify_status`, `fix_plan` y `report`,
que solo devuelven claves censuradas. Configuración para Codex, Cursor, Claude Desktop y
VS Code: [docs/mcp.md](../mcp.md). La [skill de agente](../../skills/tokenhound/SKILL.md)
enseña a Claude Code, Codex y Cursor cuándo y cómo ejecutar TokenHound:
[docs/skill.md](../skill.md).

## Cómo funciona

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

Cada etapa es un paquete independiente con límites impuestos por el linter; los proveedores y las superficies
de agentes son datos YAML en [`registry/`](../../registry/), no código. Consulta las
[reglas de arquitectura](../adr/0001-architecture-rules.md),
la [detección](../detection.md), el [modelo de gasto](../spend.md) y el
[modelo de amenazas](../threat-model.md).

### Privacidad

TokenHound se ejecuta en tu máquina. No envía nada a ninguna parte salvo la llamada de solo lectura de
verificación por clave al proveedor de esa clave, y ninguna con `--no-verify`. No hay
telemetría, ni cuenta, ni comunicación con servidores externos. Las claves sin censurar solo se mantienen en memoria durante el análisis
que se está verificando y nunca aparecen en ninguna salida, log o informe.

### Resolver y rotar

`tokenhound fix <id>` imprime un plan que puedes copiar y pegar: revocar la clave (con la página de
revocación del proveedor), reemplazarla en todos los sitios donde se use (con el nombre de variable de entorno
convencional), purgarla del historial de git si se subió en un commit y revisar el uso en busca de abusos. Formatos de salida,
flags y códigos de salida: [docs/cli.md](../cli.md). Archivo de configuración y variables de
entorno: [docs/configuration.md](../configuration.md). Biblioteca de Go:
[docs/library.md](../library.md).

<a id="contributing"></a>
## Contribuir

**Añade un proveedor en 10 minutos:** cada proveedor es un único archivo YAML. Copia
`registry/providers/_template.yaml`, rellena el patrón y la llamada de verificación de solo lectura,
ejecuta `make registry-test` y abre un pull request. Todo lo demás, incluida la forma de
ejecutar en local todas las puertas de CI con `make ci`, está en [CONTRIBUTING.md](../../CONTRIBUTING.md).

## Comunidad

- Preguntas e ideas: [GitHub Discussions](https://github.com/aiagentpro/tokenhound/discussions)
- Bugs, falsos positivos y solicitudes de proveedores: [issues](https://github.com/aiagentpro/tokenhound/issues/new/choose)
- Informes de seguridad: en privado, a través de [SECURITY.md](../../SECURITY.md)
- Todos seguimos el [Código de conducta](../../CODE_OF_CONDUCT.md); cómo se toman las decisiones:
  [GOVERNANCE.md](../../GOVERNANCE.md)

## Licencia

Código: [Apache License 2.0](../../LICENSE). Datos del registro en [`registry/`](../../registry/):
[CC0 1.0](../../registry/LICENSE), dominio público. Consulta [NOTICE](../../NOTICE).

## Historial de estrellas

<a href="https://star-history.com/#aiagentpro/tokenhound&Date">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="https://api.star-history.com/svg?repos=aiagentpro/tokenhound&type=Date&theme=dark">
    <img alt="Gráfico del historial de estrellas" src="https://api.star-history.com/svg?repos=aiagentpro/tokenhound&type=Date" width="600">
  </picture>
</a>
