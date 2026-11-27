<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="../assets/wordmark-dark.svg">
    <img alt="TokenHound" src="../assets/wordmark-light.svg" width="420">
  </picture>
</p>

<h3 align="center">Retrouvez les clés d'IA que vos agents de code ont disséminées, voyez lesquelles sont actives et ce qu'elles coûtent, et empêchez-les de devenir publiques.</h3>

<p align="center">
  <a href="https://github.com/aiagentpro/tokenhound/releases/latest"><img alt="Version" src="https://img.shields.io/github/v/release/aiagentpro/tokenhound?sort=semver"></a>
  <a href="https://github.com/aiagentpro/tokenhound/actions/workflows/ci.yml"><img alt="CI" src="https://github.com/aiagentpro/tokenhound/actions/workflows/ci.yml/badge.svg"></a>
  <a href="https://scorecard.dev/viewer/?uri=github.com/aiagentpro/tokenhound"><img alt="OpenSSF Scorecard" src="https://api.scorecard.dev/projects/github.com/aiagentpro/tokenhound/badge"></a>
  <a href="../../LICENSE"><img alt="Licence : Apache-2.0" src="https://img.shields.io/badge/licence-Apache--2.0-blue.svg"></a>
  <a href="https://www.npmjs.com/package/tokenhound"><img alt="Téléchargements npm" src="https://img.shields.io/npm/dm/tokenhound?label=npm"></a>
  <a href="https://pypi.org/project/tokenhound/"><img alt="Téléchargements PyPI" src="https://img.shields.io/pypi/dm/tokenhound?label=PyPI"></a>
  <a href="https://pkg.go.dev/github.com/aiagentpro/tokenhound/pkg/tokenhound"><img alt="Go Reference" src="https://pkg.go.dev/badge/github.com/aiagentpro/tokenhound/pkg/tokenhound.svg"></a>
  <a href="https://github.com/aiagentpro/tokenhound/discussions"><img alt="Discussions" src="https://img.shields.io/github/discussions/aiagentpro/tokenhound"></a>
</p>

<p align="center">
  <b>Compatible avec</b>
  <a href="#hooks">Claude Code</a> ·
  <a href="#mcp-server-and-agent-skill">Codex</a> ·
  <a href="#mcp-server-and-agent-skill">Cursor</a> ·
  <a href="#mcp-server-and-agent-skill">VS Code</a> ·
  <a href="#github-action">GitHub Actions</a> ·
  <a href="#hooks">hooks git et pre-commit</a>
</p>

<p align="center">
  <a href="../../README.md">English</a> ·
  <a href="README.zh-CN.md">简体中文</a> ·
  <a href="README.ja.md">日本語</a> ·
  <a href="README.ko.md">한국어</a> ·
  <a href="README.es.md">Español</a> ·
  <a href="README.pt-BR.md">Português (Brasil)</a> ·
  <a href="README.de.md">Deutsch</a> ·
  <b>Français</b>
</p>

Ceci est une traduction communautaire ; le [README en anglais](../../README.md) fait foi et peut être plus à jour, par exemple pour les résultats du benchmark et les commandes d'installation.

Les agents de code copient des clés d'API dans des fichiers de configuration, des fichiers `.env`, des notebooks, l'historique du shell
et les transcriptions de session. TokenHound est un scanner local conçu pour ce problème :

- **Trouver** les clés de fournisseurs d'IA que vos agents ont disséminées, dans les fichiers de tous les
  agents de cette machine et dans l'historique git complet de vos dépôts.
- **Prouver** quelles clés sont encore actives, avec un seul appel en lecture seule par clé, ce que chacune
  met en jeu en **dollars par jour**, et une **note de A à F** pour chaque dépôt et chaque
  machine.
- **Prévenir** les nouvelles fuites : le hook Claude Code bloque les clés actives et à haute confiance avant que
  Claude Code ne les écrive ou ne les exécute. Les hooks git et la GitHub Action font échouer le commit, le push
  ou la pull request qui ajoute une clé active, et aussi une clé non vérifiée si vous le réglez avec `fail_on`.

Chaque résultat s'accompagne d'un plan de correction étape par étape.

```text
$ npx tokenhound

  2 live keys, $29,227.68 a day at risk, grade F

  LIVE  OpenAI     sk-pro...TEST (56)   $28,800/day  .env:1
  LIVE  Groq       gsk_m3...TEST (56)   $427.68/day  app.py:2
  DEAD  Anthropic  sk-ant...H-AA (108)           $0  .env:2

  Why F: In repo app: 2 live keys, $29,227.68 a day at risk, at or over the $500.00 threshold.
  Next:  tokenhound fix th_676a05fa4d1c9bb1
```
<sub>Exemple de sortie sur des clés de test synthétiques. Les clés ne sont jamais affichées qu'expurgées.</sub>

## Pourquoi ne pas simplement demander à votre agent ?

« Vérifie ce dépôt à la recherche de clés d'API qui ont fuité » est un prompt raisonnable, mais il ne peut pas faire ce travail :

| | Demander à votre agent | TokenHound |
| --- | --- | --- |
| **Les clés elles-mêmes** | L'agent doit lire chaque clé qu'il vérifie, si bien que chacune se retrouve dans son contexte, sa transcription et les journaux du fournisseur du modèle. Chercher une fuite en crée une autre. | Expurge chaque clé dès qu'il la lit. Aucune clé n'atteint jamais un modèle. |
| **Où il cherche** | Dans le projet sur lequel il travaille, avec `grep`. | Dans la configuration, les transcriptions et l'historique du shell de tous les agents de code de la machine, ainsi que dans les dépôts et leur historique git complet, en décodant base64, l'encodage URL, les échappements JSON et les notebooks. |
| **Active ou inactive** | Doit lancer `curl` avec la clé lui-même, ce qui la journalise à nouveau, et deviner un endpoint sûr. | Un appel en lecture seule par clé vers un endpoint vérifié du [registre](../../registry/), pour les 14 fournisseurs qui le permettent. |
| **Ce qui est en jeu** | Impossible à savoir. | Dollars à risque par jour et note de A à F. |
| **La même réponse deux fois** | Varie d'une exécution à l'autre ; « ça a l'air propre » ne prouve rien. | Déterministe, avec une précision et un rappel publiés sur un [benchmark ouvert](../benchmark.md). |
| **Nouvelles fuites** | Repérées seulement quand quelqu'un pense à demander. | Les hooks bloquent les clés avant qu'elles ne soient écrites, exécutées ou commitées ; l'Action vérifie chaque pull request. |
| **Coût** | Des tokens et des minutes à chaque analyse. | Quelques secondes, gratuit et entièrement hors ligne avec `--no-verify`. |

Vous pouvez toujours utiliser votre agent : le [serveur MCP et la skill d'agent](#mcp-server-and-agent-skill)
lui permettent d'exécuter TokenHound et de récupérer des résultats expurgés plutôt que les clés brutes.

## Démarrage rapide

```sh
npx tokenhound                                  # scan this machine's agent files and the current repo
npx tokenhound fix <finding-id>                 # step-by-step fix plan for one key
npx tokenhound hook install --claude-code --command "npx tokenhound"   # block live keys before Claude Code writes or runs them
```

Aucun compte, aucune inscription et aucune télémétrie. Vous préférez un autre gestionnaire de paquets ? Voir
[Installation](#install).

## Benchmark

La précision et le rappel vérifiés sur le
[benchmark ouvert de fuites d'agents](../benchmark.md) sont publiés à chaque version.

## Ce qu'il analyse

- **Les fichiers de vos agents de code** sur cette machine : paramètres et transcriptions de Claude Code,
  Codex, Cursor, Gemini CLI, Windsurf, Claude Desktop, la configuration MCP de VS Code, Jupyter,
  `.npmrc` et consorts, ainsi que l'historique de Bash, Zsh, Fish et PowerShell.
- **Les dépôts** : l'arbre de travail, les modifications indexées et, avec `--history`, chaque
  commit, y compris les clés dissimulées en base64, en encodage URL, en échappements JSON et dans des notebooks.
- **L'entrée standard**, des fichiers isolés et des rapports enregistrés.

| Surface d'agent | Fichiers lus |
| --- | --- |
| Claude Code | `~/.claude/settings*.json`, `~/.claude.json`, transcriptions sous `~/.claude/projects/` |
| Codex | `~/.codex/config.toml`, `~/.codex/auth.json`, transcriptions de session |
| Cursor | `~/.cursor/mcp.json`, `.cursor/mcp.json` du projet, paramètres de Cursor |
| Gemini CLI | `~/.gemini/settings.json`, `~/.gemini/.env` |
| Windsurf, Claude Desktop, VS Code MCP | leurs configurations de serveurs MCP |
| Jupyter | checkpoints de notebooks, `~/.jupyter/*.json` |
| Historique du shell | Bash, Zsh, Fish, PowerShell |
| Fichiers de paquets et d'environnement | `.npmrc`, `.yarnrc`, `.pypirc`, fichiers `.env` |

La liste complète des chemins par système d'exploitation : `tokenhound providers --surfaces` et
[docs/surfaces.md](../surfaces.md).

| Vérifiés actifs ou inactifs | Détectés |
| --- | --- |
| OpenAI, Anthropic, Google Gemini, Google Vertex AI, Azure OpenAI, AWS (Bedrock), Mistral AI, Cohere, Groq, xAI, DeepSeek, OpenRouter, Perplexity, Hugging Face | Together AI, Fireworks AI, Replicate, ElevenLabs, Stability AI, Voyage AI, Jina AI, Pinecone, LangSmith, Langfuse, Helicone, Cerebras |

`tokenhound providers` liste chaque fournisseur et chaque détecteur de votre binaire. Il en manque un ?
[Ajoutez-le en 10 minutes](#contributing).

### En quoi il se distingue

| | TokenHound | Scanners de secrets généralistes |
| --- | --- | --- |
| Lit les fichiers et transcriptions des agents de code sur votre machine | Intégré | À vous de leur indiquer les chemins |
| Vérification actif ou inactif | Un appel en lecture seule par clé | Variable selon l'outil et le détecteur |
| Dollars à risque par jour et note de A à F | Oui | Non |
| Bloque les clés dans les appels d'outils de l'agent avant leur exécution | Hook Claude Code | Non |
| Plan de correction avec étapes de révocation, remplacement, purge et contrôle de l'usage | Oui | Non |

TokenHound se concentre sur les clés de fournisseurs d'IA. Gardez votre scanner de secrets généraliste pour
tout le reste ; les deux se complètent.

### Comment la vérification reste sûre

- Chaque clé reçoit **un seul appel en lecture seule** vers son propre fournisseur (`GET`/`HEAD`, ou un `POST`
  documenté comme sans effet de bord), jamais un appel de génération, de facturation ou d'écriture.
- TokenHound **ne révoque jamais** une clé et n'appelle jamais d'URL de révocation. `fix --open` se contente
  d'ouvrir la page de révocation dans votre navigateur.
- Les appels de vérification vont uniquement à l'hôte du fournisseur indiqué dans le [registre](../../registry/), via
  votre proxy et votre bundle d'AC si vous en avez défini. `--no-verify` n'effectue aucun appel réseau.
- Aucune sortie, aucun log, rapport ou message d'erreur ne contient jamais plus que la forme expurgée
  `sk-pro...a1b2 (51)`. Un test de fuite vérifie chaque format de sortie à chaque build.

Détails : [docs/verification.md](../verification.md).

<a id="install"></a>
## Installation

| Canal | Commande |
| --- | --- |
| npm (sans installation) | `npx tokenhound` |
| PyPI | `uvx tokenhound`, `pipx run tokenhound` ou `pip install tokenhound` |
| Homebrew (macOS, Linux) | `brew install aiagentpro/tap/tokenhound` |
| Scoop (Windows) | `scoop bucket add aiagentpro https://github.com/aiagentpro/scoop-bucket` puis `scoop install tokenhound` |
| Go | `go install github.com/aiagentpro/tokenhound/cmd/tokenhound@latest` |
| Binaires | macOS, Linux et Windows, amd64 et arm64, depuis [Releases](https://github.com/aiagentpro/tokenhound/releases) |

Chaque version est construite de façon reproductible et est livrée avec un `checksums.txt` signé avec cosign
et un SBOM SPDX par archive ; les paquets npm et PyPI portent une provenance. Comment vérifier un
téléchargement : [docs/releasing.md](../releasing.md).

<a id="github-action"></a>
### GitHub Action

Faites échouer les pull requests qui ajoutent une clé d'IA active, avec un seul commentaire de PR mis à jour, des annotations
de ligne et du SARIF dans le code scanning :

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

En production, épinglez les deux actions par SHA de commit. Entrées et sorties :
[dist/github-action](../../dist/github-action/README.md). Les autres systèmes de CI exécutent
`tokenhound scan --format sarif` ou `--format json` et exploitent le code de sortie.

<a id="hooks"></a>
### Hooks

```sh
tokenhound hook install --claude-code   # Claude Code: PreToolUse block plus a session-end scan
tokenhound hook install --pre-commit    # git pre-commit (or --pre-push)
```

Le framework pre-commit, husky et lefthook sont également pris en charge : voir
[docs/hooks](../hooks/).

#### Ce qu'il empêche et ce qu'il n'empêche pas

Le hook Claude Code empêche l'exécution ou l'écriture des clés actives et à haute confiance dans les commandes Bash, les écritures
de fichiers, les modifications, les modifications de notebooks et les appels MCP, et évite qu'une commande bloquée
soit enregistrée dans la liste d'autorisation « ne plus demander » de Claude Code.

Il ne voit pas les clés que l'agent lit dans son contexte (par exemple en ouvrant un fichier `.env`),
les clés collées dans un prompt, les clés signalées par un avertissement (inactives ou à moindre confiance) que vous laissez
passer, ni rien de ce qui est sous `hook.mode: warn`, qui se contente d'avertir. L'analyse de fin de session
signale de telles clés une fois la session terminée ; elle signale, elle n'empêche pas. Politique
complète : [docs/hooks/policy.md](../hooks/policy.md).

<a id="mcp-server-and-agent-skill"></a>
### Serveur MCP et skill d'agent

```sh
claude mcp add tokenhound -- tokenhound mcp
```

Le serveur MCP donne à n'importe quel agent les outils `scan`, `verify_status`, `fix_plan` et `report`,
qui ne renvoient jamais que des clés expurgées. Configuration pour Codex, Cursor, Claude Desktop et
VS Code : [docs/mcp.md](../mcp.md). Le [skill d'agent](../../skills/tokenhound/SKILL.md)
apprend à Claude Code, Codex et Cursor quand et comment lancer TokenHound :
[docs/skill.md](../skill.md).

## Fonctionnement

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

Chaque étape est un paquet distinct dont les frontières sont imposées par le linter ; les fournisseurs et les surfaces
d'agents sont des données YAML dans [`registry/`](../../registry/), pas du code. Voir les
[règles d'architecture](../adr/0001-architecture-rules.md),
la [détection](../detection.md), le [modèle de coûts](../spend.md) et le
[modèle de menaces](../threat-model.md).

### Confidentialité

TokenHound s'exécute sur votre machine. Il n'envoie rien nulle part, sauf l'unique appel de vérification en lecture seule
par clé vers le fournisseur de cette clé, et aucun avec `--no-verify`. Il n'y a
ni télémétrie, ni compte, ni communication avec un serveur distant. Les clés brutes ne sont conservées qu'en mémoire pendant l'analyse
en cours de vérification et n'apparaissent jamais dans une sortie, un log ou un rapport.

### Corriger et renouveler

`tokenhound fix <id>` affiche un plan que vous pouvez copier-coller : révoquer la clé (avec la page de
révocation du fournisseur), la remplacer partout où elle est utilisée (avec le nom de variable d'environnement
conventionnel), la purger de l'historique git si elle a été commitée et vérifier l'usage pour détecter un abus. Formats de sortie,
options et codes de sortie : [docs/cli.md](../cli.md). Fichier de configuration et variables
d'environnement : [docs/configuration.md](../configuration.md). Bibliothèque Go :
[docs/library.md](../library.md).

<a id="contributing"></a>
## Contribuer

**Ajoutez un fournisseur en 10 minutes :** chaque fournisseur tient dans un seul fichier YAML. Copiez
`registry/providers/_template.yaml`, renseignez le motif et l'appel de vérification en lecture seule,
lancez `make registry-test` et ouvrez une pull request. Tout le reste, y compris la façon de
lancer en local chaque barrière de CI avec `make ci`, se trouve dans [CONTRIBUTING.md](../../CONTRIBUTING.md).

## Communauté

- Questions et idées : [GitHub Discussions](https://github.com/aiagentpro/tokenhound/discussions)
- Bugs, faux positifs et demandes de fournisseurs : [issues](https://github.com/aiagentpro/tokenhound/issues/new/choose)
- Signalements de sécurité : en privé, via [SECURITY.md](../../SECURITY.md)
- Chacun respecte le [Code de conduite](../../CODE_OF_CONDUCT.md) ; la manière dont les décisions sont prises :
  [GOVERNANCE.md](../../GOVERNANCE.md)

## Licence

Code : [Apache License 2.0](../../LICENSE). Données du registre dans [`registry/`](../../registry/) :
[CC0 1.0](../../registry/LICENSE), domaine public. Voir [NOTICE](../../NOTICE).

## Historique des étoiles

<a href="https://star-history.com/#aiagentpro/tokenhound&Date">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="https://api.star-history.com/svg?repos=aiagentpro/tokenhound&type=Date&theme=dark">
    <img alt="Graphique de l'historique des étoiles" src="https://api.star-history.com/svg?repos=aiagentpro/tokenhound&type=Date" width="600">
  </picture>
</a>
