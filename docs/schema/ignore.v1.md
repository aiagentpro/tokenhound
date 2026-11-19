# Ignore file grammar, version 1

TokenHound silences false positives and accepted findings with ignore files and inline
`tokenhound:allow` comments. Suppressed findings stay in the Report with
`suppressed: true` and a `suppression_reason`, are never verified
(`status: not-verified`, `status_reason: suppressed`), sort after every other finding,
are left out of the grade, the dollars at risk and `fail_on`, and appear in the
terminal summary only as one count line, `<n> suppressed (see --format json)`.

## Files

| File | Tier | Scope |
| --- | --- | --- |
| `<scan root>/.tokenhound-ignore` | project | project locations |
| the file named by `ignore_file` in `tokenhound.yaml`, the user config or flags | that tier | project locations |
| `<user config dir>/tokenhound/ignore` | user | machine locations |

`<user config dir>` is `os.UserConfigDir()`: `~/.config` on Linux,
`~/Library/Application Support` on macOS and `%AppData%` on Windows.

- `ignore_file` replaces the default project file. A project-tier `ignore_file` must
  stay inside the scan root (an absolute path or a `..` segment is dropped with a
  `config_path_outside_root` warning, and the default file is used instead), and a
  project ignore file that resolves through a symlink to a place outside the root is
  a config error.
- An explicitly configured file that is missing or cannot be read is a config error
  (exit code 2). The default file and the user file being absent is silent.
- A file is read as UTF-8 text of at most 1 MiB. A leading UTF-8 byte order mark is
  skipped and lines may end in `\n` or `\r\n`; the same file gives the same rules on
  every OS.

## Rules

One rule per line. Leading and trailing whitespace is trimmed; blank lines and lines
whose first non-space character is `#` are skipped. A rule is a kind, a colon and a
value:

| Rule | Matches | Level |
| --- | --- | --- |
| `path:<glob>` | locations whose path matches the glob | location |
| `loc:<path>:<line>` | locations with exactly this path and line | location |
| `id:<id>` | the finding with this id (`th_` plus 16 lowercase hex characters) | finding |
| `detector:<id>` | findings whose winning detector is this id, for example `openai.project` | finding |

- `id:` matches the finding's final id and the id it had when first seen (they differ
  only when a better detector wins on a later sighting).
- `detector:` matches the winning `detector` only, never `also_matched_by`.
- `loc:` splits at the last colon; the line is a positive decimal integer.

### Paths

Paths and globs use forward slashes on every OS and are matched case-sensitively
against the Location path convention of the Report: forward slashes, `~/` for
machine paths and `!/` between an archive and its member.

Globs: `*` matches any run of characters within one segment, `?` one character,
`[...]` a character class (`[^...]` negated); `**` as a whole segment matches zero
or more segments. A trailing `/` means `/**`, so `path:config/` and `path:config/**`
are the same rule. In a file, `.` segments and repeated slashes are dropped; a rule a
library caller builds must not contain them. A backslash is an error ("path must use
forward slashes"), also on Windows.

Project file patterns are relative to the directory of the ignore file: in a
subdirectory of the scan root, its root-relative path is prepended (`path:*.env` in
`sub/.tokenhound-ignore` is `sub/*.env`). An ignore file outside the root (configured
through the user tier) has root-relative patterns. Project patterns match only
locations whose target is not the machine.

The user file's `path:` and `loc:` patterns match only machine locations. A pattern
that does not start with `~/` gets it prepended, so `path:.cursor/**` and
`path:~/.cursor/**` are the same rule. `id:` and `detector:` rules from either file
apply to every target.

### Errors

A malformed line fails the whole run with exit code 2 and one line per problem:

```
Error: .tokenhound-ignore:3: unknown rule kind (want path:, id:, detector: or loc:)
```

Errors: an unknown kind, an empty value, an `id:` that is not `th_` plus 16 lowercase
hex characters, a `detector:` with whitespace, a `loc:` without a positive decimal
line, an absolute path (leading `/`, `\` or a drive letter), a backslash, a `..`
segment and an invalid glob. Messages never repeat the rule value, because a pasted key must not be
printed.

## Inline allow comments

A `tokenhound:allow` marker on the line of a match, or on the line directly above it,
allows the finding at that location:

```python
OPENAI_API_KEY = "sk-..."  # tokenhound:allow
# tokenhound:allow th_0123456789abcdef
OTHER = "..."
```

- The bare marker (followed by the end of the line, whitespace or any other
  non-identifier character) allows any finding at that location.
- The id form, the marker followed by an optional `:` or `=`, whitespace and
  `th_<16 lowercase hex>`, allows only that id (final or first-sight). A marker
  followed by a word that starts like an id (`th_` or `th-`, any case) but is not a
  valid id allows nothing, so a mistyped id never allows everything.
  `tokenhound:allow: some reason` is a bare marker; `tokenhound:allowed` is not a
  marker.
- Markers are read from the source text: working tree files, standard input, the
  added lines of staged and history diffs (other lines are not part of the diff),
  notebook cells (lines are cell-relative) and agent surface files. For a key found
  in decoded content (base64, percent-encoding), the lines are those of the original
  content where the encoded form starts.

## Location-level and finding-level rules

`id:` and `detector:` rules and the generated test key marker suppress the whole
finding. `path:`, `loc:` and inline allow markers are location-level: a finding is
suppressed only when every one of its locations is covered by at least one of them. A
key that is also present in an unignored location stays active and is verified.

## Reasons

`suppression_reason` is the first of these that matched, in this order:

| Reason | Cause |
| --- | --- |
| `ignore_id` | an `id:` rule |
| `ignore_detector` | a `detector:` rule |
| `ignore_path` | every location covered, at least one by a `path:` rule |
| `ignore_loc` | every location covered, at least one by a `loc:` rule |
| `inline_allow` | every location covered by inline allow markers |
| `test_marker` | a generated test key (unless `--include-test-keys`) |
| `imported_allowlist` | reserved for imported gitleaks and TruffleHog allowlists |

## Example

```
# accepted fixtures
path:testdata/**
id:th_0123456789abcdef
detector:generic.high-entropy
loc:src/app.py:12
```
