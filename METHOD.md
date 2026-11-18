# Method

How the agent leak benchmark is built, run and scored, and what it does not
show. The numbers are in [RESULTS.md](RESULTS.md); the summary behind them is the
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
[GitHub secret scanning](#github-secret-scanning),
[Reproducing](#reproducing), [Review](#review).

## Corpus generation

- The corpus is generated at run time from a seed and the CC0 templates in
  `templates/`, and is never committed. Published runs use seed `20261113` at
  full scale (`make publish`).
- Keys come from TokenHound's `tools/testkeys` at the commit pinned in
  `tools.lock`. Each generated key matches its TokenHound registry pattern and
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
- The only steps that use the network are the image pulls and the module
  download for the TokenHound build, both before any scan.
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

## GitHub secret scanning

GitHub secret scanning is part of the method but is shown as **not run yet
(Story 5.19)**. It scans only pushed repositories, so it needs a published
corpus repository (with the marker kept, so no realistic key is ever pushed) and
a separate run outside `--network none`.

## Reproducing

```sh
make reproduce
```

From a clean build directory this regenerates the corpus at the newest published
summary's seed and scale, reruns every tool and scores them, then requires the
corpus hash and every number to equal that summary. A mismatch exits 1 naming
the first differing field. The run date is the only field that is not compared.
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
