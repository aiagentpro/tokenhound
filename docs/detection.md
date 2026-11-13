# Detection: encodings, entropy, keywords and confidence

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
