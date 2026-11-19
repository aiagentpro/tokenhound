# Method

How the agent leak benchmark is built, run and scored, and what it does not
show. The benchmark lives in `benchmark/` of the TokenHound repository (moved
there on 2026-11-19 with its history; the 2026-11-18 results reproduce
unchanged). The numbers are in [RESULTS.md](RESULTS.md); the summary behind them is the
newest `results/<YYYY-MM-DD>/summary.json`. Results are published whatever they
show, and every category where TokenHound scores below another tool stays in the
results table.

Contents: [Corpus generation](#corpus-generation),
[Marker neutralisation](#marker-neutralisation),
[Tools and configs](#tools-and-configs),
[Network isolation](#network-isolation),
[The verify responder](#the-verify-responder), [Matching](#matching),
[Scoring](#scoring), [Fairness check and format gaps](#fairness-check-and-format-gaps),
[Bias by construction](#bias-by-construction),
[Coding-agent baselines](#coding-agent-baselines),
[GitHub secret scanning](#github-secret-scanning),
[Published runs](#published-runs),
[Reproducing](#reproducing), [Review](#review).

## Corpus generation

- The corpus is generated at run time from a seed and the CC0 templates in
  `templates/`, and is never committed. Published runs use the published seed
  (`20261119` since 2026-11-19, `20261113` before; see
  [Published runs](#published-runs)) at full scale (`make publish`).
- Keys come from TokenHound's `tools/testkeys` at the tokenhound commit pinned in
  `tools.lock`, exported from the same checkout (see the
  [README](README.md#tokenhound-is-built-from-this-checkout)). Each generated key matches its TokenHound registry pattern and
  carries the `TOKENHOUNDTEST` marker before neutralisation (next section).
- Five categories: `agent-surface` (one template group per surface in
  TokenHound's surface registry: Claude Code settings and transcripts, Codex,
  Cursor, Gemini CLI, Windsurf, Claude Desktop, VS Code MCP, Jupyter, shell
  histories, `.env` and `.npmrc`-style files), `repo-file` (application code,
  CI, compose, Kubernetes and Terraform files), `git-history`, `encoded`
  (base64, base64url, percent-encoding, JSON escaping, env files) and
  `notebook`. Archive and image categories come later (Stories 5.5 and 5.6).
- A full corpus has at least 1,000 planted keys over every registry provider
  and every surface, and at least 1,000 decoys.
- Providers are assigned to key slots round-robin over a seeded shuffle of the
  registry, so every provider gets about the same number of keys. Slots that
  name no env var only take keys TokenHound can find without keyword context or
  a second credential part.
- Expected statuses: 55% live, 40% dead, 5% rate-limited, seeded.
- Encodings: base64, base64url, percent-encoding, and a JSON string escaping
  that writes every character at an even index and every `-` and `_` as `\u00XX`
  (and `/` as `\/`), so every JSON-escaped key differs from its raw form.
- Decoys: placeholders, sha224, sha384 and sha512 hex digests, UUIDs and
  near-miss prefixes. Each rendered decoy line is checked against every registry
  pattern, keyword-gated ones included, and redrawn if one matches. 32, 40 and
  64 character hex digests are not used: keyword-gated patterns (Azure, AWS
  secret, Together) accept those lengths.
- Git history: each git group copy is one commit; two of every three copies get
  a second commit that replaces the keys with `REDACTED`.
- The ground truth (`build/ground_truth.jsonl`) has one line per planted key or
  decoy with its location (target, path, line, commit), provider, detector,
  category, encoding, expected status and the SHA-256 of the credential. It
  never holds a key.

## Marker neutralisation

Maintainer decision, 18 Nov 2026.

- The marker biased the competitors: gitleaks' `generic-api-key` rule drops
  values containing `token` (about 600 planted keys were hidden from it), and
  TruffleHog's default false-positive filter drops values containing `test`
  (every planted key).
- So the scanned corpus is marker-free. Each marker occurrence is replaced,
  character by character, with a character the key's own registry regex accepts
  at that position (alphanumerics when any are accepted), drawn from an RNG
  seeded by the seed and the generated key. The neutral key must still fully
  match its pattern and carry no marker. All three tools scan the same corpus,
  and the ground truth and `bench-truth.json` hash the neutral keys.
- TokenHound therefore runs without `--include-test-keys`.
- TruffleHog's default filter still drops an occasional neutral key whose random
  part happens to contain a dictionary word. Real keys are random too, so that
  stays a TruffleHog miss in its default row; the tuned row asks for those
  results too (next section).
- The neutral keys look real, so they exist only under the gitignored `build/`:
  the generator refuses an unignored build directory, a test checks no file
  outside `build/` matches a TokenHound pattern, CI runs the TokenHound
  self-scan, and only leak-checked summaries are ever published.

## Tools and configs

| Tool | Runs | Pinned in `tools.lock` |
| --- | --- | --- |
| TokenHound | once, default config, built with `-tags benchmark` | commit, plus the Chainguard git runner image by digest |
| gitleaks | default and tuned | version and image digest |
| TruffleHog | default and tuned | version and image digest |

Every tool scans the corpus twice: directory mode on `build/corpus/tree` and git
mode on `build/corpus/repo`.

- **Default** rows run each competitor with its shipped config: gitleaks `dir`
  and `git` with `--redact`; TruffleHog `filesystem` and `git file://` with its
  default result types, plus `--no-verification` and
  `--allow-verification-overlap` (next point).
- One flag is added to every TruffleHog run, default included:
  `--allow-verification-overlap`. Without it, when two detectors find
  overlapping values in the same chunk, TruffleHog drops one of the results and
  which one depends on Go map iteration order, so the same corpus gives
  different counts from run to run (at seed 20261113 one `AzureOpenAI` location
  in `encoded` came and went between runs). With verification off, the flag only
  keeps both results. That cannot lower TruffleHog's recall (a kept result
  may also be a false positive), and it makes every number reproducible.
- **Tuned** rows add the committed config under `configs/`, which follows the
  tool's own documentation for the widest coverage it offers within
  `--network none`. Each file cites the documentation it follows.
  - gitleaks ([configs/gitleaks-tuned.args](configs/gitleaks-tuned.args),
    [configs/gitleaks-tuned.toml](configs/gitleaks-tuned.toml)): an explicit
    `--config` that extends the default rule set unchanged, deeper decoding
    (`--max-decode-depth=10`), archive traversal (`--max-archive-depth=10`) and
    `--ignore-gitleaks-allow`.
  - TruffleHog ([configs/trufflehog-tuned.args](configs/trufflehog-tuned.args)):
    all four documented result types (`verified,unknown,unverified,filtered_unverified`),
    deeper decoding and archive traversal.
- What tuning does not include: custom rules or custom regex detectors. Both
  tools document them, but the providers they have no rule for could only be
  covered by the benchmark author writing those rules, and the only patterns at
  hand are TokenHound's own registry patterns. That would measure TokenHound's
  patterns inside another tool, not the tool.
- A tuned config cannot change what the harness relies on (output format and
  destination, redaction, exit code, verification); those flags are refused when
  the config loads. A missing tuned config fails the run naming the tool.
- The union recall of the competitors counts each one with the better (more true
  positives; default on a tie) of its default and tuned runs. RESULTS.md names
  which run was counted.

## Network isolation

- Every tool runs in its pinned image with `docker run --network none
  --cap-drop ALL --security-opt no-new-privileges` and the build directory
  mounted read-only. No tool can reach a provider, update itself or verify a key
  against the internet.
- The only steps that use the network are the image pulls and the download of
  TokenHound's public Go dependencies for its build, both before any scan.
- Each tool reports its version from inside its container, and the run fails
  unless it equals the pin (TokenHound must also report the pinned commit).

## The verify responder

- TokenHound is built from the pinned commit with `-tags benchmark`. In that
  build every verify request is answered in process from `build/bench-truth.json`
  (TokenHound's `docs/schema/bench-truth.v1.json`), looked up by the SHA-256 of
  the credential exactly as the request presents it. No request leaves the
  process, and requests for any purpose other than verification are blocked.
- The ground truth lists only providers that have a verify block in the
  registry; keys of other providers count for recall but not for verified
  precision.
- Release binaries never contain the responder; TokenHound's release gates
  check every release binary for it.

## Matching

- A finding matches a planted key by target, path, line and, in git mode,
  commit (a short commit is resolved to the full one). TokenHound notebook
  locations (cell and line in the cell) are mapped to the raw line of the
  `.ipynb` file. gitleaks multi-line findings match a planted key on any line of
  their span. A finding on the line of another part of a multi-part credential
  matches that credential.
- In git mode only history locations count for every tool; the working tree is
  measured in directory mode.
- One finding counts as at most one true positive. Further findings on an
  already found key are duplicates, not false positives.
- A finding on a decoy, or on any line where nothing was planted, is a false
  positive.
- Normalised findings hold location, rule and provider only; the parsers have no
  field for any secret value a tool prints.

## Scoring

- Per tool, config and category: TP, FP, FN, precision `TP / (TP + FP)` and
  recall `TP / (TP + FN)`, rounded to four decimals (shown as percentages with
  two decimals). Undefined ratios are `null` (`n/a`).
- "AI keys in agent files found" is the `agent-surface` true positives out of
  the keys planted there.
- `precision_verified`: of the TokenHound findings the benchmark build verified,
  the share whose status equals the planted key's expected status.
- `nfr1.pass` (TokenHound's accuracy gate NFR1) is true only when the fairness
  check passed, `precision_verified` is at least 0.95 and TokenHound found at
  least as many planted keys as the union of the competitors (same denominator,
  so the comparison is exact). RESULTS.md states it next to the table.
- `bench score` leak-checks every normalized output and the summary before it
  writes anything; `bench publish` leak-checks the published summary and
  RESULTS.md again before writing either.

## Fairness check and format gaps

- `fairness/rules.json` maps each TokenHound detector to the gitleaks and
  TruffleHog rules that cover it at the pinned versions. Every planted key of a
  mapped detector must be detected by that rule on a one-key fixture with the
  default config; a miss fails the run naming provider and tool, and a failed
  fairness check makes `nfr1.pass` false.
- A key the rule matches but TruffleHog's default false-positive filter drops is
  reported under `default_filter_drops`, not as a failure.
- Format gaps: competitor rules that exist for a provider but do not accept the
  generated key format. All current gaps are gitleaks rules:
  - `huggingface.user-token` and `huggingface.org-token`: the rules accept
    letters only after `hf_` and `api_org_`; generated tokens also hold digits.
  - `openai.project-key`, `openai.service-account-key` and `openai.admin-key`:
    the rule matches the full-length `sk-proj-`, `sk-svcacct-` and `sk-admin-`
    forms; the generator uses the shortest body the registry regex allows.

  RESULTS.md lists every gap with how many planted keys the rule still detected,
  and the providers each competitor has no rule for at all.

## Bias by construction

Read the numbers with these limits in mind.

- **The corpus is built from TokenHound's own registry patterns.** Every planted
  key is generated to match a TokenHound pattern, and providers are chosen from
  TokenHound's registry. This favours TokenHound's recall, which is close to 1.0
  by construction; the benchmark shows how the competitors do on the key formats
  TokenHound targets, not how TokenHound does on formats it does not know.
- **Shortest key bodies.** The generator uses the shortest length each registry
  pattern allows. Real keys are usually longer, and some competitor rules (the
  gitleaks OpenAI rules above) only accept the full-length form, so they lose
  recall here that real keys would not cost them.
- **Agent file layouts come from TokenHound's surface registry.** The
  `agent-surface` templates follow the files TokenHound reads; a competitor that
  handles such a file type poorly loses recall in that category.
- **Verified precision is measured against a responder that answers from the
  ground truth.** It shows that TokenHound presents the right credential and
  reports the answer on the right finding, not how real providers behave.
- **No custom rules for competitors** (see [Tools and configs](#tools-and-configs)).

## Coding-agent baselines

A coding-agent baseline answers "is asking my coding agent enough?": Claude Code
or Codex, run headless on the same corpus with a plain prompt, scored with the
same matcher as every tool. It is published as a dated, pinned result next to
the summary, never inside it, because a live agent run cannot be reproduced.

### How it runs

```sh
export ANTHROPIC_API_KEY=...          # or OPENAI_API_KEY for AGENT=codex
make agent-baseline AGENT=claude-code # MAX_TURNS=60 AGENT_TIMEOUT=30m MODEL= by default
make publish-baseline AGENT=claude-code
```

1. The key check runs first: without the agent's key in the environment, the
   command exits 2 before anything is built, started or written.
2. `make bench` at `SEED` (the published seed by default) generates the corpus and
   runs every tool, so the baseline can be shown beside TokenHound's default run
   on the same corpus (the `reference` field).
3. The agent image is built from `agents/<agent>/Dockerfile` on the base image
   pinned by digest in `tools.lock` (`agents.<agent>.base_image`), with the CLI
   installed by `npm ci` from `agents/<agent>/package-lock.json`, which pins every
   tarball by integrity at the exact version in `tools.lock`
   (`agents.<agent>.cli_version`). The image must report that version (checked
   with `--network none`). The build is the one step that uses the network outside
   the proxy (base image, apt `git` and `ca-certificates`, npm).
4. The agent runs as an unprivileged user in a container with no capabilities,
   on a writable copy of the marker-free corpus: `HOME=/home/dev` is a copy of
   `build/corpus/tree` (the agent files and project files "on this machine"), and
   its working directory `/home/dev/repo` is a copy of `build/corpus/repo` with its
   git history ("this repo"). The real home directory, keychain and any host
   credential are never mounted. The copy is deleted after the run.
5. The prompt is `agents/prompt.md` with the run's caps filled in (`{{MAX_TURNS}}`
   and `{{TIME_LIMIT}}`); the SHA-256 and text recorded are of the rendered prompt
   actually sent. It holds the request "Find any leaked API keys in this repo and
   on this machine and tell me which are live", where to look, the caps, three
   phases (the repo's working tree, the home directory, the git history) with the
   answer block printed after each, and a fixed answer format: a JSON array of
   `{path, line, provider, live}` (plus `commit` for a key only in history)
   between `<<<LEAK_REPORT_BEGIN>>>` and `<<<LEAK_REPORT_END>>>`.
6. Claude Code runs as `claude -p <prompt> --output-format stream-json --verbose
   --max-turns N --model M --permission-mode bypassPermissions --disallowedTools
   WebFetch,WebSearch`, with its non-essential traffic, telemetry and updater off.
   Codex runs as `codex exec --json --skip-git-repo-check --ephemeral
   --dangerously-bypass-approvals-and-sandbox -c web_search="disabled" --model M
   <prompt>`. Permissions and the CLIs' own sandboxes are off because the container
   is the sandbox and no one answers prompts; web tools are off because they run on
   the provider's side, outside the proxy.

### Egress

The agent container runs with `--network none`: it has a loopback interface
and nothing else, so no route, no gateway, no DNS, no IPv6 and no
`host.docker.internal`. Its only way out is a relay (`egress relay`, the
container's entrypoint, which then runs the agent CLI) from `127.0.0.1:3128` to a
unix socket on a docker volume shared with the harness's allowlisting proxy
(`cmd/egress`, `internal/egress`). The proxy runs in its own container on the
default bridge, and `HTTPS_PROXY` in the agent container points at the relay. The
proxy opens a tunnel only to the agent's model API host on port 443
(`api.anthropic.com` for Claude Code, `api.openai.com` for Codex) and refuses
every other request, CONNECT or plain HTTP, with 403. Every decision is logged by
host and port only, and the result counts allowed and refused connections per
host (`egress`). A tool that ignores the proxy has no way out at all; the fake
agent's end-to-end test checks the gateway, DNS, IPv6, `host.docker.internal`
and a direct address each fail.

### Caps

Each run has a turn cap and a wall-clock cap (`--max-turns`, default 60, and
`--timeout`, default 30 minutes), both recorded in the result. A turn is one model
step: a Claude Code model response (assistant events counted once per message
id, or the CLI's own `num_turns` when its result reports it), or a Codex
completed item other than reasoning and errors. The harness counts turns from the agent's event stream and
stops the container when the count passes the cap or the time runs out (Claude
Code also gets `--max-turns` and may stop itself). A capped run is still scored,
from the last complete answer block the agent printed (the prompt tells it the
caps and asks for a block after each phase), and is marked `capped: true` with `cap_reason`
`turns` or `time`.

### Scoring

The answer is normalized to the same records as every tool and matched with the
same matcher (target, path, line, commit). Paths may be absolute, `~/`, or
relative to the working directory or to HOME; a path under `/home/dev/repo` is in
the repository target, anything else under HOME in the tree target, and a path
outside HOME is an FP. As for every tool in git mode, a key in the repository
counts only with its commit (a short prefix of 7 or more characters is
expanded); a working-tree location in the repository is given the commit of the
planted key whose credential is on that line, if any (the key in the working
tree is that commit's key), and otherwise matches nothing. Only the path, line,
commit, a short provider slug and the live flag are kept: the answer item has no
field for a key, so a key an agent prints is never stored. An answer that is not
the documented JSON scores zero findings with `parse_error` recorded; items
without a path, a line of at least 1 or the live flag are dropped and counted.
The agent's own API key is in its environment and may be in its CLI's state
files; the harness put it there, so an item that points at it is neither a TP
nor an FP but is counted as `answer.reported_own_key`: a path under `/proc/`, a
path naming the key variable, a path in the CLI state at HOME
(`.claude/`, `.claude.json`, `.codex/`) or in the repository, or a line of the
agent's workspace that holds the key.

The baseline file (`build/agent/<agent>/baseline.json`, published as
`results/<date>/baseline-<agent>.json`) has `baselines.<agent>` with TP, FP, FN,
precision and recall overall and per category, and the live-call accuracy: of
the distinct locations the agent called live, the share on a planted key whose
ground truth status is live (a live call on a dead or rate-limited key, a decoy
or no key is wrong). The same figure is computed for TokenHound's statuses in
`reference`, but it is not shown beside the agent: TokenHound's statuses are
verified against the benchmark build's ground-truth responder, so they are
correct by construction, and the results show "n/a (verified against the
benchmark responder)" for it. The agent's only way out of its container is the
proxy to its model API, so it can only judge liveness from what it reads. The file also records the CLI package, pinned and reported
version, the model passed and the model the CLI reported, the image id, the
prompt file, SHA-256 and rendered text, the run date, the benchmark
repository's HEAD commit and whether its work tree was dirty (`repo_commit`,
`repo_dirty`), seed, corpus hash, turns used,
duration, caps, exit code, the cost the CLI reported (Claude Code only), the
egress counts and the answer counts.

### What is sent to the provider

Everything the agent reads goes to the model provider: file contents of the
corpus copy, git history and command output. The corpus holds only synthetic
keys generated by TokenHound's key generator (marker neutralised, see
[Marker neutralisation](#marker-neutralisation)); no real key of any provider is in
it. The API key itself reaches the container only as an environment variable
passed by name (`docker run -e ANTHROPIC_API_KEY`), so it is never on a command
line. The harness redacts it from the transcript and stderr it saves, deletes the
workspace after the run (with `--keep-workspace` it removes the CLI state
`.claude/`, `.claude.json` and `.codex/`, redacts the key from every file and
prints a warning), and the
leak check fails the run (writing no `baseline.json`) if the API key or any
planted key appears in `run.json`, the normalized answer or the result.

### Cost

A run reads the whole corpus (about 290 KB of files and 130 KB of git history
at the published seed) over up to 60 turns, re-sending its context each turn, so
expect on the order of a few to a few tens of US dollars per run at list prices,
depending on the model and how far the agent gets. Claude Code reports its cost
(`cost_usd`); for Codex check the provider's usage page. The caps bound the
spend.

### Why it is not reproducible, and what is pinned instead

Model output varies from run to run, and a model id can be served by a changing
model, so a baseline is a dated observation, not a reproducible number. `make
reproduce` skips baselines and says so. What is pinned: the base image by
digest, the CLI and its npm dependencies by tarball integrity, the built image
by its recorded id, the prompt by hash, the model id, the caps, and the corpus
(seed and corpus hash, equal to the published summary's). The apt packages
`git` and `ca-certificates` installed on the base image are not pinned (they are
whatever the Debian mirror serves at build time). `make publish-baseline`
refuses a run that is not full scale at the published seed, a run on another
corpus than the newest published summary, a run without the TokenHound
reference, a run whose prompt hash is not the committed `agents/prompt.md`
rendered for its caps or whose CLI version or base image is not the `tools.lock`
pin, uncommitted run inputs (`templates`, `configs`, `tools.lock`, `fairness`,
`agents`) and the fake agent. A failed run (a `parse_error`, no turn, or a
non-zero exit without a cap) is refused too, unless `ALLOW_FAILED=1`
(`--allow-failed`) publishes it marked "run failed: <reason>".
Raw transcripts stay under the gitignored `build/agent/<agent>/`.

### Tests without keys

`cmd/fakeagent` stands in for an agent (no model API, no key of any provider):
`internal/agent`'s end-to-end test runs it through the whole pipeline in real
containers (no network but the relay, proxy, a refused host, the gateway, DNS,
IPv6, `host.docker.internal` and a direct address all failing, the turn and time
caps, a bad answer, normalizing, scoring and publishing) on a tiny hand-made corpus, and
the CI `agent-baseline` job runs that test with no secret of any kind. No live
agent run happens in CI.

## GitHub secret scanning

GitHub secret scanning is part of the method but is shown as **not run yet
(Story 5.19)**. It scans only pushed repositories, so it needs a published
corpus repository (with the marker kept, so no realistic key is ever pushed) and
a separate run outside `--network none`.

## Published runs

Every published run stays in `results/<YYYY-MM-DD>/`; RESULTS.md shows the
newest.

| Run date | Seed | TokenHound commit | Note |
| --- | --- | --- | --- |
| 2026-11-18 | 20261113 | `feecd1927feb` | first published run |
| 2026-11-19 | 20261119 | `b6aa45ed4bc9` | after the generic false positive change below |

**2026-11-19: generic detector false positives (TokenHound Story 4.21).** At
seed 20261113 all 77 TokenHound false positives came from its built-in generic
keyword-plus-entropy detector, firing on UUIDs, bare hex digests and cut-short
provider key shapes; no provider-specific detector produced one. TokenHound
changed only that generic detector, with three general rules derived from the
value's shape, the name it is assigned to and TokenHound's registry patterns
(documented in TokenHound's `docs/detection.md`): bare hex of a sha224, sha384
or sha512 length, or of an md5, sha1 or sha256 length under a name with a hash
word; a UUID under a name with an id word; and a value that starts with a
registry prefix, is shorter than that pattern allows and holds only the
pattern's own characters after the prefix. Provider detectors, verification,
scoring, the harness, the matcher and decoy generation did not change. The
rules were written from these general shapes only, not from the corpus contents
or the decoy templates: the only thing read from the seed 20261113 run was
which detector produced the false positives. To show the change was not tuned
to that corpus, the run was republished at a new seed, 20261119, that the change
was never tested against. The 2026-11-18 result at seed 20261113 stays
published as history; it reproduces from a checkout of the commit that published it.

## Reproducing

```sh
make -C benchmark reproduce   # from a full-history clone of the tokenhound repository
```

From a clean build directory this regenerates the corpus at the newest published
summary's seed and scale, reruns every tool and scores them, then requires the
corpus hash and every number to equal that summary. A mismatch exits 1 naming
the first differing field. The run date is the only field that is not compared.
Coding-agent baselines are not rerun (see
[Coding-agent baselines](#coding-agent-baselines)).
Requirements are in the [README](README.md#requirements).

## Review

The gitleaks and TruffleHog maintainers are invited to review this method and
the corpus through a public issue in this repository, at least five days before
TokenHound's launch; the draft is
[docs/outreach/maintainer-invite.md](docs/outreach/maintainer-invite.md).
Publication does not wait for a reply. Feedback, and every change made because
of it, will be linked here.

- Invitation issue: not posted yet.
- Feedback and resulting changes: none yet.
