# Detection: encodings, entropy, keywords, confidence and pairing

This page describes how TokenHound turns file content into findings: which encodings
the decode stage unwraps, how detect decides whether a match counts, and how the
`confidence` of every finding is computed. Everything here is deterministic: the same
input gives the same findings, locations and confidence on every run and OS.

## Decoding

The decode stage hands detect the original content first and then every piece it
could decode from it. Decoding happens in memory only; decoded content is never
printed, logged, written to the Report or put into a warning.

| Encoding | What is decoded |
|---|---|
| base64 | Runs of at least 16 characters of `A-Z a-z 0-9 + / _ -`, plus up to two trailing `=`. Standard (`+ /`) and URL-safe (`- _`) alphabets, padded or not; a run that mixes both alphabets is skipped. |
| percent | Runs of non-space, non-quote characters with at least one valid `%XX`. Invalid `%` signs are kept as they are; `+` stays `+`. |
| JSON escapes | Runs of non-space characters other than quotes that hold a backslash: `\uXXXX` (surrogate pairs combined) and `\/ \\ \" \b \f \n \r \t`. Invalid or truncated escapes are kept as they are. |
| env-file values | Lines `[export] NAME=value`. Single-quoted values are literal; double-quoted values unescape `\\ \" \$` and the backquote, and turn `\n \t \r` into control characters; bare values end at an inline ` #` comment. |

A decoded piece is kept only when it differs from its input, is valid UTF-8, is at
least 8 bytes long and at least 95% of its characters are printable (or tab and
newlines). Decoding a raw key or a hash as base64 gives binary noise, which is
dropped.

Every kept piece is decoded again with all four decoders, so `base64(base64(key))`
and `base64(percent(key))` are found. Nesting is bounded by
`limits.decode_max_depth` (default 3, at most 10). A piece nested deeper is not
decoded; instead the Report gets one `decode_depth_limit` warning with detail
`max_depth` for that file. The decoded bytes of one file are also capped at 4 times
its size (at least 64 KiB); past that, decoding of the file stops with a
`decode_depth_limit` warning with detail `size_budget`. Corrupt input (invalid
padding, `%G1`, a truncated `\u12`, binary bytes) is simply not decoded: no error,
no warning and the rest of the file is still scanned.

Archives are not expanded and hex is not decoded.

### Locations of encoded keys

A key found in decoded content is reported at the line and column (in characters,
1-based) of the original file where its encoded form starts. For a key that was
base64 encoded on line 3 starting at column 6, the location is line 3, column 6;
for a percent-encoded key it is the first `%` of the key; for an env value it is
the first character of the value. A key seen both as it is and decoded at the same
place is reported once.

## Matching

Each provider pattern in the registry is a regex. A match then has to pass:

- **Entropy gate.** When the pattern declares `entropy.min`, the Shannon entropy
  of the secret (bits per byte) must be at least that value; lower is dropped,
  equal or higher is kept.
- **Keyword context.** A match has keyword context when one of the pattern's
  `keywords` appears (case-insensitive) on the line of the match, the previous line
  or the next line, outside the match itself. For decoded content the same test is
  also applied to the original file around the encoded span, so
  `OPENAI_API_KEY=<base64 of a key>` has keyword context.
- **Required keywords.** A pattern with `requires_keywords: true` (meant for
  prefix-less formats) produces no finding without keyword context.

## The generic entropy detector

`generic.high-entropy` (provider `generic`) is built in; it has no registry file.
It looks for a value assigned to an identifier that contains `api_key`, `api-key`,
`apikey`, `token` or `secret` (case-insensitive), for example
`api_token = "..."`, `SECRET_KEY: ...` or `"client-secret": "..."`:

| Parameter | Value |
|---|---|
| assignment | an optional quote, then `:`, `=` or `:=`, then an optional quote |
| value | 20 to 256 characters of `A-Z a-z 0-9 + / = _ . ~ -`, not followed by another such character |
| value must hold | at least one letter and one digit |
| value must not hold | a placeholder word, in any case: `your`, `here`, `example`, `placeholder`, `changeme`, `replace`, `redacted`, `dummy`, `sample`, `xxxx` |
| minimum entropy | 3.5 bits per byte |
| medium confidence from | 4.5 bits per byte |

It runs on original and decoded content. It always loses to a provider detector
that matches the same secret: the provider detector wins and
`generic.high-entropy` is listed in `also_matched_by`. This also holds when the
generic value overlaps a provider match without being identical to it (for example
a trailing `.` or `~x`). A generic value that is the base64 or percent-encoding of
text a provider pattern matches is not a generic finding: the provider finding
comes from the decoded content instead.

Three precision rules drop shapes that are far more often a digest, an id or a
mistyped provider key than a credential. Each is a trade-off, so each is narrow:
it only applies to a generic value that overlaps no provider match, so a provider
detector still finds its keys whatever their shape (a 32-hex Azure OpenAI key in
Azure keyword context, for example), and the generic detector is still listed in
`also_matched_by` when it overlaps one. The identifier is the name the value is
assigned to, split into words at `_`, `.`, `-` and lower-to-upper case changes
(`tokenSha256` is `token`, `sha256`), compared in any case.

| Rule | A generic value is not a finding when |
|---|---|
| hex digest | it is only hex digits (any case) and 56, 96 or 128 long (sha224, sha384, sha512), whatever the name; or 32, 40 or 64 long (md5, sha1, sha256) and a word of the identifier is `sha`, `md5`, `hash`, `digest`, `checksum`, `integrity`, `etag` or `commit`, alone or followed by digits, `s`, `es` or `sum` (`token_sha256`, `secret_md5sum`) |
| id UUID | it is exactly `8-4-4-4-12` hex digits separated by `-`, in any case, and a word of the identifier is `id`, `uuid` or `guid`, or ends in `uuid` or `guid` (`token_id`, `tokenId`, `secretUuid`) |
| semantic version | it is exactly a semantic version, with an optional `v`, pre-release and build metadata (`v1.2.3`, `1.0.0-rc.1`, the Go pseudo-version `v0.3.1-0.20261119130823-c753058aceb8`, `0.3.1-snapshot+c753058`), whatever the name: a product name holding `token` (an SBOM's `cpe:2.3:a:aiagentpro:tokenhound:v0.3.1-...`) otherwise reads as an assigned token |
| truncated provider key | it starts with the `prefix` of a registry pattern, is shorter than that pattern's shortest match, and every byte after the prefix is in the pattern's first character class after the prefix (both derived from the pattern's regex) |

The truncated-key rule reads the prefixes and regexes from the loaded registry, so
a new provider with a `prefix` extends it with no code change. For example
`gsk_` followed by 30 letters and digits is a cut-short Groq key (Groq keys have
52), and `sk-ant-api03-` followed by 40 such characters is a cut-short Anthropic
key. A pattern whose body after the prefix does not start with a character class
(`lsv2_(?:pt|sk)_...`) takes no part.

Shapes deliberately still flagged, because real secrets use them:

- hex of 32, 40 or 64 characters under a name with no hash word, such as
  `JWT_SECRET`, `SESSION_SECRET`, `SHARED_SECRET` or `DD_API_KEY`, and hex of any
  other length;
- UUIDs under a name with no id word, such as `PINECONE_API_KEY` or
  `HEROKU_API_KEY`;
- values that share a registry prefix but have bytes outside that pattern's
  character class after it, or are long enough: Stripe `sk_live_` and `sk_test_`
  keys (the `_` after `live` is not hex, so the ElevenLabs `sk_` rule does not
  apply), proxy `sk-` keys with `-` or `_` in the body, and a `gsk_` value holding
  `-`;
- values that contain a prefix later on.

The rules are general shape rules; none is derived from a test or benchmark
corpus.

Claude Code `sk-ant-oat01-` OAuth tokens, Claude `sk-ant-sid01-` session keys and
OpenAI `sk-None-` keys have their own registry patterns (see
[Agent and account tokens](#agent-and-account-tokens)), so they are provider
findings. Their lengths are not documented, so their ranges start well below the
observed length: only a clearly cut-short value (fewer than 80 characters after
`sk-ant-oat01-`, or 60 after `sk-ant-sid01-`) is a truncated key under the rule above,
and each range ends past any plausible length, so a longer token is matched whole.

## Agent and account tokens

These patterns find credentials that coding-agent users leak most often and that are
not API keys from a key page. All three are `high` confidence, because the prefix is
distinctive, so the Claude Code hook blocks them even with verification off.

| Detector | Shape | Verified | Fix plan |
|---|---|---|---|
| `anthropic.oauth-token` | `sk-ant-oat01-` and 80 to 160 URL-safe characters (95, 108 in all, as observed in public sources; the length is not documented), from `claude setup-token`, usually in `CLAUDE_CODE_OAUTH_TOKEN` | no (detect only): the token can only make model requests, and TokenHound never makes a generation call | revoke in the Claude account that created it (claude.ai Settings, Claude Code) or its Claude Console organization; create a new one with `claude setup-token`; store it in `CLAUDE_CODE_OAUTH_TOKEN` |
| `anthropic.session-key` | `sk-ant-sid01-` and 60 to 200 URL-safe characters (the length is not documented), the claude.ai `sessionKey` browser cookie | never: it is a browser session credential | sign out of all sessions (claude.ai Settings, Account) |
| `openai.none-key` | `sk-None-`, a URL-safe body with the `T3BlbkFJ` marker, like project keys | yes, like every OpenAI key (read-only GET `/v1/models`) | the OpenAI plan |

A pattern is made detect only with `detect_only: true` in the registry (the schema
then refuses a pattern `verify` block), `unpriced: true` keeps it out of dollar
pricing, and a pattern `fix` block overrides the revoke link and wording, the replace
wording, the usage link and the environment variables of its fix plan. The Report
carries the override per detector (`detectors.<id>.revoke_url`, `env_var` and
`no_env_var`), which the SARIF rule help and the Claude Code hook message use: the
hook suggests `$CLAUDE_CODE_OAUTH_TOKEN` for an OAuth token and no variable for a
session key. The revoke links are the claude.ai settings page with the section named
in the wording, because Anthropic documents no deep link. No fix plan tells a user to
call an endpoint with the key.

## Confidence rule table

Confidence levels are integers (low 1, medium 2, high 3). The rules below are added
up and the result is clamped.

| Rule | Provider pattern | Generic |
|---|---|---|
| base | the pattern's declared `confidence` | low |
| entropy | gate only (see above) | +1 if entropy >= 4.5 |
| keyword context | +1 | none (the keyword is part of the match) |
| found in decoded content and the pattern has no `prefix` | -1 | -1 |
| clamp | low to high | low to medium |

Examples: a `medium` pattern with `OPENAI_API_KEY` on the previous line is `high`;
the same pattern without a keyword is `medium`; a prefix-less `medium` pattern found
only inside base64 with no keyword is `low`. A pattern with a literal `prefix`
(such as `sk-proj-`) keeps its confidence when found in decoded content.

## Which detector wins

When several detectors match the same secret, one wins and the others are listed in
`also_matched_by`. The winner is picked over every sighting of the secret, so it
does not depend on file order:

1. registry provider detectors before the generic detector;
2. then a detector with keyword context;
3. then the higher computed confidence;
4. then the lexically smaller detector id.

## Multi-part credentials and pairing

Some credentials only work as a set: an AWS access key id with its secret access key,
an Azure OpenAI key with the resource named in its endpoint, or a Langfuse secret key
with its public key (a lone public key is harmless and never reported). The registry declares
them under `credential.parts` (the first part is the primary) with a pairing scope:

| Scope | Pairs within |
|---|---|
| `same-file` | one source file (or one stdin stream) and everything decoded from it |
| `same-surface-entry` | one agent surface entry (surface id and field) of that file; on a plain file, which is a single entry, the whole file |

Matching, entropy, keywords, confidence and the winner rule work per chunk exactly as
above. A match whose winner is a part of such a credential is held back, and when the
file is done its parts are paired:

1. A part that fills a placeholder of the verify URL (the `resource` label of
   `https://<resource>.openai.azure.com/...`) is dropped unless it is one lowercase
   DNS label (`[a-z0-9-]{1,63}`).
2. For each non-primary part, every pair of a primary value and a part value is
   scored by the smallest line distance between any of their occurrences. Pairs are
   taken nearest first; ties go to the earlier primary, then the earlier part. Each
   value is used once.
3. A primary with every part assigned is one finding. Its id covers the provider
   and every part in declared order, its locations are those of the primary, its
   `redacted` form is the primary's, and its `also_matched_by` lists the other
   detectors that matched any of its parts (but not the provider's own part
   detectors).
4. A primary missing a part is its own finding with `confidence: low`; it cannot be
   verified, so its status is `not-verified` with `status_reason: unpaired`.
5. A non-primary part left over (a secret access key with no key id) is not
   reported.

Pairing depends only on the file's content, never on the order chunks are decoded
in. Parts in two different files never pair: an access key id in `a.env` and its
secret in `b.env` give one unpaired finding. A key id paired in one file and alone in
another gives two findings with different ids.

## Templated verify hosts

A verify URL may name a host per resource: its first host label is one placeholder
naming a credential part, followed by a literal suffix of two or more labels, and
`verify.host_suffixes` lists that suffix. Only the paired, validated part value can
fill the placeholder, and verification may only reach hosts of the form
`<label>.<suffix>` (the `netx` allowlist `*.openai.azure.com`). A pattern may also
carry its own `verify` block, which replaces the provider's for that pattern (AWS
Bedrock API keys use `bearer` while the access key pair uses `aws-sigv4`).

## Provider coverage and verification in v1.0

The registry holds 26 providers. Hugging Face, OpenAI, Anthropic and the frontier set
(Google Gemini, Google Vertex AI, Azure OpenAI, AWS, Mistral AI, Cohere, Groq, xAI,
DeepSeek, OpenRouter, Perplexity) carry a `verify` block. Together AI, Fireworks AI,
Replicate, ElevenLabs, Stability AI, Voyage AI, Jina AI, Pinecone, LangSmith,
Langfuse, Helicone and Cerebras are detect-only in v1.0: their findings carry no
verify spec, so they are never sent anywhere. Every verify URL is checked in CI
against a denylist of generation endpoints (`/chat/completions`, `/messages`,
`/embeddings` and similar), so verification stays read-only.

How each key is checked, the auth schemes and every verify endpoint are in
[verification.md](verification.md).
