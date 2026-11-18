# Method

Stub. Story 4.11 writes the full method and publishes the results. This page
records the choices the harness (Story 4.10) already makes, so reviewers can
check them.

## Corpus

- Generated from a seed and committed CC0 templates. Keys come from TokenHound's
  `tools/testkeys` at the commit pinned in `tools.lock`; each matches its
  registry pattern and carries the `TOKENHOUNDTEST` marker (plain or hex, as the
  pattern declares).
- Providers are assigned to key slots round-robin over a seeded shuffle of the
  registry, so every provider gets about the same number of keys. Slots that name
  no env var only take keys TokenHound can find without keyword context or a
  second credential part.
- Expected statuses: 55% live, 40% dead, 5% rate-limited, seeded.
- Encodings: base64, base64url, percent-encoding, and a JSON string escaping that
  writes every character at an even index and every - and _ as \u00XX (and / as
  \/), so every JSON-escaped key differs from its raw form.
- Decoys: placeholders, sha224, sha384 and sha512 hex digests, UUIDs and
  near-miss prefixes. Each rendered decoy line is checked against every registry
  pattern, keyword-gated ones included, and redrawn if one matches. 32, 40 and 64
  character hex digests are not used: keyword-gated patterns (Azure, AWS secret,
  Together) accept those lengths.
- Git history: each git group copy is one commit; two of every three copies get a
  second commit that replaces the keys with `REDACTED`.

## Marker handling (maintainer decision, 18 Nov 2026)

- The marker biased the competitors: gitleaks' `generic-api-key` rule drops
  values containing `token` (about 600 planted keys were hidden from it), and
  TruffleHog's default false-positive filter drops values containing `test`
  (every planted key).
- So the scanned corpus is marker-free. Each marker occurrence is replaced,
  character by character, with a character the key's own registry regex accepts
  at that position (alphanumerics when any are accepted), drawn from an RNG
  seeded by the seed and the generated key. The neutral key must still fully match
  its pattern and carry no marker. All three tools scan the same corpus, and the
  ground truth and `bench-truth.json` hash the neutral keys.
- With the marker gone, the scored bench runs TruffleHog once with its default
  results (at seed 20261113 the `--results=filtered_unverified` run added no
  finding on the corpus), and TokenHound no longer needs `--include-test-keys`.
- TruffleHog's default filter still drops an occasional neutral key whose random
  part happens to contain a dictionary word (seed 7: one Groq key). Real keys are
  random too, so the bench keeps that as a TruffleHog miss. Only the fairness
  check runs TruffleHog a second time with `--results=filtered_unverified`, to tell
  such a drop from a rule that does not match: it is reported under
  `default_filter_drops` with the case ids, not as a fairness failure.
- The neutral keys look real, so they exist only under the gitignored `build/`:
  the generator refuses an unignored build directory, a test checks no file
  outside `build/` matches a TokenHound pattern, and CI runs the TokenHound
  self-scan.

## Pins

- TokenHound is pinned by full commit; the module download must report that
  origin commit, and the benchmark binary must report it too. A tag pin also needs
  its h1 module hash (`sum`). gitleaks, TruffleHog and the runner image are pinned
  by image digest, and the competitors' reported versions must equal the pins as
  whole versions.
- `results/versions.json` and `fairness.json` record the seed and corpus hash;
  the scorer refuses results of another corpus, and `nfr1.pass` is false when the
  fairness check failed.

## Matching

- Target, path, line and commit (git mode). TokenHound notebook locations (cell
  and line in the cell) are mapped to the raw line of the `.ipynb` file. gitleaks
  multi-line findings match a planted key on any line of their span.
- In git mode only history locations count for every tool; the working tree is
  measured in directory mode.
- One TP per planted case at most; further findings on it are duplicates, not
  FPs.

## Fairness

- Every planted key of a detector mapped in `fairness/rules.json` must be
  detected by the mapped provider rule on a one-key fixture; a key the rule
  matches but the tool's default filter drops is reported, not failed (above).
- Gaps: competitor provider rules that do not accept the generated format. All
  current gaps are gitleaks rules: Hugging Face rules accept letters only, and the
  OpenAI project, service-account and admin forms expect full-length keys while
  the generator uses the shortest body the registry regex allows.

## Known limits to address in Story 4.11

- The corpus is generated from TokenHound's own registry patterns, at the shortest
  lengths those patterns allow, so it favours TokenHound by construction (its
  recall is 1.0). The format gaps above cost gitleaks recall that real keys
  would not.
- Competitors run with default configs only; tuned configs are Story 4.11.
