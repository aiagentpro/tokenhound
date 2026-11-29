<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="../assets/wordmark-dark.svg">
    <img alt="TokenHound" src="../assets/wordmark-light.svg" width="420">
  </picture>
</p>

<h3 align="center">Finde die KI-Schlüssel, die deine Coding-Agenten verstreut haben, sieh, welche aktiv sind und was sie kosten, und verhindere, dass sie öffentlich werden.</h3>

<p align="center">
  <a href="https://github.com/aiagentpro/tokenhound/releases/latest"><img alt="Release" src="https://img.shields.io/github/v/release/aiagentpro/tokenhound?sort=semver"></a>
  <a href="https://github.com/aiagentpro/tokenhound/actions/workflows/ci.yml"><img alt="CI" src="https://github.com/aiagentpro/tokenhound/actions/workflows/ci.yml/badge.svg"></a>
  <a href="https://scorecard.dev/viewer/?uri=github.com/aiagentpro/tokenhound"><img alt="OpenSSF Scorecard" src="https://api.scorecard.dev/projects/github.com/aiagentpro/tokenhound/badge"></a>
  <a href="../../LICENSE"><img alt="Lizenz: Apache-2.0" src="https://img.shields.io/badge/licence-Apache--2.0-blue.svg"></a>
  <a href="https://www.npmjs.com/package/tokenhound"><img alt="npm-Downloads" src="https://img.shields.io/npm/dm/tokenhound?label=npm"></a>
  <a href="https://pypi.org/project/tokenhound/"><img alt="PyPI-Downloads" src="https://img.shields.io/pypi/dm/tokenhound?label=PyPI"></a>
  <a href="https://pkg.go.dev/github.com/aiagentpro/tokenhound/pkg/tokenhound"><img alt="Go Reference" src="https://pkg.go.dev/badge/github.com/aiagentpro/tokenhound/pkg/tokenhound.svg"></a>
  <a href="https://github.com/aiagentpro/tokenhound/discussions"><img alt="Discussions" src="https://img.shields.io/github/discussions/aiagentpro/tokenhound"></a>
</p>

<p align="center">
  <b>Funktioniert mit</b>
  <a href="#hooks">Claude Code</a> ·
  <a href="#mcp-server-and-agent-skill">Codex</a> ·
  <a href="#mcp-server-and-agent-skill">Cursor</a> ·
  <a href="#mcp-server-and-agent-skill">VS Code</a> ·
  <a href="#github-action">GitHub Actions</a> ·
  <a href="#hooks">Git-Hooks und pre-commit</a>
</p>

<p align="center">
  <a href="../../README.md">English</a> ·
  <a href="README.zh-CN.md">简体中文</a> ·
  <a href="README.ja.md">日本語</a> ·
  <a href="README.ko.md">한국어</a> ·
  <a href="README.es.md">Español</a> ·
  <a href="README.pt-BR.md">Português (Brasil)</a> ·
  <b>Deutsch</b> ·
  <a href="README.fr.md">Français</a>
</p>

Dies ist eine Community-Übersetzung; maßgeblich ist das [englische README](../../README.md), das aktueller sein kann, etwa bei den Benchmark-Ergebnissen und den Installationsbefehlen.

Coding-Agenten kopieren API-Schlüssel in Konfigurationsdateien, `.env`-Dateien, Notebooks, die Shell-Historie
und Sitzungsprotokolle. TokenHound ist ein lokaler Scanner, der genau dafür gebaut ist:

- **Finden**: die Schlüssel von KI-Anbietern, die deine Agenten verteilt haben, in den Dateien aller Agenten
  auf diesem Rechner und in der vollständigen Git-Historie deiner Repositorys.
- **Belegen**: welche Schlüssel noch aktiv sind, mit genau einem schreibgeschützten Aufruf pro Schlüssel, was
  jeder einzelne in **Dollar pro Tag** riskiert, und eine **Note von A bis F** für jedes Repository und
  jeden Rechner.
- **Verhindern**: neue Leaks. Der Claude-Code-Hook blockiert aktive und sehr wahrscheinliche Schlüssel, bevor
  Claude Code sie schreibt oder ausführt. Git-Hooks und die GitHub Action lassen einen Commit, Push oder Pull
  Request fehlschlagen, der einen aktiven Schlüssel hinzufügt, mit `fail_on` auch einen nicht geprüften.

Zu jedem Fund gibt es einen Schritt-für-Schritt-Behebungsplan.

```text
$ npx tokenhound

  2 live keys, $29,227.68 a day at risk, grade F

  LIVE  OpenAI     sk-pro...TEST (56)   $28,800/day  .env:1
  LIVE  Groq       gsk_m3...TEST (56)   $427.68/day  app.py:2
  DEAD  Anthropic  sk-ant...H-AA (108)           $0  .env:2

  Why F: In repo app: 2 live keys, $29,227.68 a day at risk, at or over the $500.00 threshold.
  Next:  tokenhound fix th_676a05fa4d1c9bb1
```
<sub>Beispielausgabe mit synthetischen Testschlüsseln. Schlüssel werden grundsätzlich nur geschwärzt angezeigt.</sub>

## Warum nicht einfach den Agenten fragen?

„Prüf dieses Repo auf geleakte API-Schlüssel“ ist ein vernünftiger Prompt, aber für diese Aufgabe taugt er nicht:

| | Den Agenten fragen | TokenHound |
| --- | --- | --- |
| **Die Schlüssel selbst** | Der Agent muss jeden Schlüssel lesen, den er prüft, also landet jeder in seinem Kontext, seinem Protokoll und den Logs des Modellanbieters. Die Suche nach einem Leak erzeugt einen neuen. | Schwärzt jeden Schlüssel schon beim Lesen. Kein Schlüssel erreicht jemals ein Modell. |
| **Wo gesucht wird** | Im Projekt, in dem er gerade arbeitet, mit `grep`. | In Konfiguration, Protokollen und Shell-Historie aller Coding-Agenten auf dem Rechner, dazu in Repositorys samt vollständiger Git-Historie, inklusive Dekodierung von Base64, URL-Kodierung, JSON-Escapes und Notebooks. |
| **Aktiv oder inaktiv** | Muss den Schlüssel selbst per `curl` aufrufen, wodurch er erneut geloggt wird, und einen sicheren Endpunkt raten. | Ein schreibgeschützter Aufruf pro Schlüssel an einen geprüften Endpunkt aus der [Registry](../../registry/), für die 14 Anbieter, die das unterstützen. |
| **Was auf dem Spiel steht** | Nicht feststellbar. | Dollar Risiko pro Tag und eine Note von A bis F. |
| **Zweimal dieselbe Antwort** | Schwankt von Lauf zu Lauf; „sieht sauber aus“ beweist nichts. | Deterministisch, mit Precision und Recall, veröffentlicht in einem [offenen Benchmark](../benchmark.md). |
| **Neue Leaks** | Werden nur entdeckt, wenn jemand daran denkt, zu fragen. | Hooks blockieren Schlüssel, bevor sie geschrieben, ausgeführt oder committet werden; die Action prüft jeden Pull Request. |
| **Kosten** | Tokens und Minuten für jeden Scan. | Sekunden, kostenlos und mit `--no-verify` komplett offline. |

Du kannst deinen Agenten trotzdem nutzen: Mit dem [MCP-Server und Agent-Skill](#mcp-server-and-agent-skill)
führt er TokenHound aus und bekommt geschwärzte Ergebnisse statt roher Schlüssel zurück.

## Schnellstart

```sh
npx tokenhound                                  # scan this machine's agent files and the current repo
npx tokenhound fix <finding-id>                 # step-by-step fix plan for one key
npx tokenhound hook install --claude-code --command "npx tokenhound"   # block live keys before Claude Code writes or runs them
```

Kein Konto, keine Anmeldung und keine Telemetrie. Du bevorzugst einen anderen Paketmanager? Siehe
[Installation](#install).

## Benchmark

Die verifizierte Precision und der Recall im offenen
[Agent-Leak-Benchmark](../benchmark.md) werden mit jedem Release veröffentlicht.

## Was gescannt wird

- **Die Dateien deiner Coding-Agenten** auf diesem Rechner: Claude-Code-Einstellungen und -Protokolle,
  Codex, Cursor, Gemini CLI, Windsurf, Claude Desktop, die MCP-Konfiguration von VS Code, Jupyter,
  `.npmrc` und Ähnliches sowie die Historie von Bash, Zsh, Fish und PowerShell.
- **Repositories**: den Arbeitsbaum, gestagte Änderungen und mit `--history` jeden
  Commit, einschließlich Schlüsseln, die in Base64, URL-Kodierung, JSON-Escapes und Notebooks versteckt sind.
- **Standardeingabe**, einzelne Dateien und gespeicherte Berichte.

| Agent-Oberfläche | Gelesene Dateien |
| --- | --- |
| Claude Code | `~/.claude/settings*.json`, `~/.claude.json`, Protokolle unter `~/.claude/projects/` |
| Codex | `~/.codex/config.toml`, `~/.codex/auth.json`, Sitzungsprotokolle |
| Cursor | `~/.cursor/mcp.json`, projektbezogene `.cursor/mcp.json`, Cursor-Einstellungen |
| Gemini CLI | `~/.gemini/settings.json`, `~/.gemini/.env` |
| Windsurf, Claude Desktop, VS Code MCP | deren MCP-Server-Konfigurationen |
| Jupyter | Notebook-Checkpoints, `~/.jupyter/*.json` |
| Shell-Historie | Bash, Zsh, Fish, PowerShell |
| Paket- und Env-Dateien | `.npmrc`, `.yarnrc`, `.pypirc`, `.env`-Dateien |

Die vollständige Pfadliste pro Betriebssystem: `tokenhound providers --surfaces` und
[docs/surfaces.md](../surfaces.md).

| Als aktiv oder inaktiv verifiziert | Erkannt |
| --- | --- |
| OpenAI, Anthropic, Google Gemini, Google Vertex AI, Azure OpenAI, AWS (Bedrock), Mistral AI, Cohere, Groq, xAI, DeepSeek, OpenRouter, Perplexity, Hugging Face | Together AI, Fireworks AI, Replicate, ElevenLabs, Stability AI, Voyage AI, Jina AI, Pinecone, LangSmith, Langfuse, Helicone, Cerebras |

`tokenhound providers` listet jeden Anbieter und Detektor in deinem Binary auf. Es fehlt einer?
[Füge ihn in 10 Minuten hinzu](#contributing).

### Worin es sich unterscheidet

| | TokenHound | Allgemeine Secret-Scanner |
| --- | --- | --- |
| Liest Dateien und Protokolle von Coding-Agenten auf deinem Rechner | Eingebaut | Du musst ihnen die Pfade selbst vorgeben |
| Prüfung auf aktiv oder inaktiv | Ein schreibgeschützter Aufruf pro Schlüssel | Je nach Tool und Detektor unterschiedlich |
| Dollar Risiko pro Tag und eine Note von A bis F | Ja | Nein |
| Blockiert Schlüssel in Tool-Aufrufen des Agenten, bevor sie ausgeführt werden | Claude-Code-Hook | Nein |
| Behebungsplan mit Schritten zum Widerrufen, Ersetzen, Bereinigen und Prüfen der Nutzung | Ja | Nein |

TokenHound konzentriert sich auf Schlüssel von KI-Anbietern. Behalte deinen allgemeinen Secret-Scanner für
alles andere; beide arbeiten Seite an Seite.

### Warum die Verifizierung sicher bleibt

- Jeder Schlüssel erhält **einen schreibgeschützten Aufruf** an seinen eigenen Anbieter (`GET`/`HEAD` oder ein `POST`,
  der als frei von Seiteneffekten dokumentiert ist), niemals einen Generierungs-, Abrechnungs- oder Schreibaufruf.
- TokenHound **widerruft nie** einen Schlüssel und ruft nie eine Widerrufs-URL auf. `fix --open` öffnet
  die Widerrufsseite nur in deinem Browser.
- Verifizierungsaufrufe gehen ausschließlich an den Anbieter-Host aus der [Registry](../../registry/), über
  deinen Proxy und dein CA-Bundle, falls gesetzt. `--no-verify` führt überhaupt keinen Netzwerkaufruf aus.
- Keine Ausgabe, kein Log, kein Bericht und kein Fehler enthält jemals mehr als die geschwärzte Form
  `sk-pro...a1b2 (51)`. Ein Leak-Test prüft bei jedem Build jedes Ausgabeformat.

Details: [docs/verification.md](../verification.md).

<a id="install"></a>
## Installation

| Kanal | Befehl |
| --- | --- |
| npm (ohne Installation) | `npx tokenhound` |
| PyPI | `uvx tokenhound`, `pipx run tokenhound` oder `pip install tokenhound` |
| Homebrew (macOS, Linux) | `brew install aiagentpro/tap/tokenhound` |
| Scoop (Windows) | `scoop bucket add aiagentpro https://github.com/aiagentpro/scoop-bucket`, dann `scoop install tokenhound` |
| Go | `go install github.com/aiagentpro/tokenhound/cmd/tokenhound@latest` |
| Binaries | macOS, Linux und Windows, amd64 und arm64, von [Releases](https://github.com/aiagentpro/tokenhound/releases) |

Jedes Release wird reproduzierbar gebaut und enthält eine mit cosign signierte `checksums.txt`
sowie ein SPDX-SBOM pro Archiv; npm- und PyPI-Pakete tragen Provenance. So verifizierst du einen
Download: [docs/releasing.md](../releasing.md).

<a id="github-action"></a>
### GitHub Action

Lass Pull Requests fehlschlagen, die einen aktiven KI-Schlüssel hinzufügen, mit einem einzigen aktualisierten PR-Kommentar, Zeilen-
Annotationen und SARIF im Code Scanning:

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

Pinne in Produktion beide Actions per Commit-SHA. Ein- und Ausgaben:
[dist/github-action](../../dist/github-action/README.md). Andere CI-Systeme führen
`tokenhound scan --format sarif` oder `--format json` aus und werten den Exit-Code aus.

<a id="hooks"></a>
### Hooks

```sh
tokenhound hook install --claude-code   # Claude Code: PreToolUse block plus a session-end scan
tokenhound hook install --pre-commit    # git pre-commit (or --pre-push)
```

Das pre-commit-Framework, husky und lefthook werden ebenfalls unterstützt: siehe
[docs/hooks](../hooks/).

#### Was er verhindert und was nicht

Der Claude-Code-Hook verhindert, dass aktive und hochsichere Schlüssel in Bash-Befehlen, Datei-
Schreibvorgängen, Bearbeitungen, Notebook-Bearbeitungen und MCP-Aufrufen ausgeführt oder geschrieben werden, und sorgt dafür,
dass ein blockierter Befehl nicht in der Allowlist «Nicht erneut fragen» von Claude Code gespeichert wird.

Er sieht keine Schlüssel, die der Agent in seinen Kontext liest (zum Beispiel beim Öffnen einer `.env`-
Datei), keine in einen Prompt eingefügten Schlüssel, keine gewarnten Schlüssel (inaktiv oder mit geringerer Sicherheit), die du
durchwinkst, und nichts mit `hook.mode: warn`, der nur warnt. Der Scan am Sitzungsende
meldet solche Schlüssel, nachdem die Sitzung beendet ist; er meldet, er verhindert nicht. Die vollständige
Richtlinie: [docs/hooks/policy.md](../hooks/policy.md).

<a id="mcp-server-and-agent-skill"></a>
### MCP-Server und Agent-Skill

```sh
claude mcp add tokenhound -- tokenhound mcp
```

Der MCP-Server gibt jedem Agenten die Tools `scan`, `verify_status`, `fix_plan` und `report`,
die ausschließlich geschwärzte Schlüssel zurückgeben. Einrichtung für Codex, Cursor, Claude Desktop und
VS Code: [docs/mcp.md](../mcp.md). Der [Agent-Skill](../../skills/tokenhound/SKILL.md)
bringt Claude Code, Codex und Cursor bei, wann und wie TokenHound auszuführen ist:
[docs/skill.md](../skill.md).

## So funktioniert es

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

Jede Stufe ist ein eigenes Paket mit per Linter erzwungenen Grenzen; Anbieter und Agent-
Oberflächen sind YAML-Daten in [`registry/`](../../registry/), kein Code. Siehe die
[Architekturregeln](../adr/0001-architecture-rules.md),
die [Erkennung](../detection.md), das [Kostenmodell](../spend.md) und das
[Bedrohungsmodell](../threat-model.md).

### Datenschutz

TokenHound läuft auf deinem Rechner. Es sendet nirgendwohin etwas, außer dem einen schreibgeschützten
Verifizierungsaufruf pro Schlüssel an den Anbieter dieses Schlüssels, und mit `--no-verify` nicht einmal das. Es gibt
keine Telemetrie, kein Konto und kein Nach-Hause-Telefonieren. Rohe Schlüssel liegen nur während des gerade verifizierten
Scans im Arbeitsspeicher und erscheinen nie in einer Ausgabe, einem Log oder einem Bericht.

### Beheben und rotieren

`tokenhound fix <id>` gibt einen Plan zum Einfügen aus: den Schlüssel widerrufen (mit der Widerrufsseite
des Anbieters), ihn überall ersetzen, wo er verwendet wird (mit dem üblichen Namen der Umgebungsvariable),
ihn aus der Git-Historie entfernen, falls er committet wurde, und die Nutzung auf Missbrauch prüfen. Ausgabeformate,
Flags und Exit-Codes: [docs/cli.md](../cli.md). Konfigurationsdatei und Umgebungs-
variablen: [docs/configuration.md](../configuration.md). Go-Bibliothek:
[docs/library.md](../library.md).

<a id="contributing"></a>
## Mitwirken

**Füge in 10 Minuten einen Anbieter hinzu:** Jeder Anbieter ist eine einzige YAML-Datei. Kopiere
`registry/providers/_template.yaml`, trage das Muster und den schreibgeschützten Verifizierungsaufruf ein,
führe `make registry-test` aus und öffne einen Pull Request. Alles Weitere, auch wie du
jedes CI-Gate lokal mit `make ci` ausführst, steht in [CONTRIBUTING.md](../../CONTRIBUTING.md).

## Community

- Fragen und Ideen: [GitHub Discussions](https://github.com/aiagentpro/tokenhound/discussions)
- Bugs, False Positives und Anbieterwünsche: [Issues](https://github.com/aiagentpro/tokenhound/issues/new/choose)
- Sicherheitsmeldungen: vertraulich über [SECURITY.md](../../SECURITY.md)
- Alle halten sich an den [Verhaltenskodex](../../CODE_OF_CONDUCT.md); wie Entscheidungen getroffen werden:
  [GOVERNANCE.md](../../GOVERNANCE.md)

## Lizenz

Code: [Apache License 2.0](../../LICENSE). Registry-Daten in [`registry/`](../../registry/):
[CC0 1.0](../../registry/LICENSE), gemeinfrei. Siehe [NOTICE](../../NOTICE).

## Star-Verlauf

<a href="https://star-history.com/#aiagentpro/tokenhound&Date">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="https://api.star-history.com/svg?repos=aiagentpro/tokenhound&type=Date&theme=dark">
    <img alt="Diagramm des Star-Verlaufs" src="https://api.star-history.com/svg?repos=aiagentpro/tokenhound&type=Date" width="600">
  </picture>
</a>
