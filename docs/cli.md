# CLI reference

Every verb, flag, output format and exit code. For the configuration file and
environment variables see [configuration.md](configuration.md).

## Commands

```sh
tokenhound                             # this machine's agent files, plus the current repo (see surfaces.md)
tokenhound agents                      # only the agent files: Claude Code, Codex, Cursor, shell history, .npmrc
tokenhound scan                        # scan the current directory
tokenhound scan path/to/repo           # scan a directory or one file
echo "$TEXT" | tokenhound scan -       # scan standard input
tokenhound scan --history              # also every commit's added lines, with first commit and age
tokenhound scan --since v1.2.0         # history after a tag, branch or commit
tokenhound scan --staged               # also the staged changes (see docs/git.md)
tokenhound scan --format json          # the JSON Report on stdout, summary on stderr
tokenhound scan --format json -o r.json             # the JSON Report to a file
tokenhound scan --format json,terminal -o reports   # reports/tokenhound.json, summary on stdout
tokenhound scan --format gha           # GitHub Actions annotations on stdout, summary on stderr
tokenhound report --from r.json        # re-render a saved Report: ./tokenhound.json, no scan, no network
tokenhound report --from r.json --format terminal   # the summary of a saved Report
tokenhound report --format json,terminal -o reports # scan . and route like scan
tokenhound fix th_3f9a0c1d2e4b5a69     # the fix plan of one finding (re-scans .; add a path or scan flags)
tokenhound fix <id> --from r.json      # the fix plan from a saved JSON Report, no scan, no network
tokenhound fix <id> --open             # also open the revoke page in your browser
tokenhound baseline                    # record today's findings in .tokenhound-baseline.json
tokenhound scan --new-only             # fail only on findings that are not in the baseline
tokenhound scan --no-verify            # offline: no key is verified
tokenhound scan --verify               # verify even when the config or TOKENHOUND_VERIFY turns it off
tokenhound version                     # version, build and registry snapshot
tokenhound providers                   # providers and detectors this binary knows
tokenhound providers --format json     # the same as JSON
tokenhound providers --spend           # spend tiers, limits and prices behind dollars at risk
tokenhound providers --surfaces        # the agent files each surface reads, per OS
tokenhound hook install --claude-code    # block live keys in Claude Code tool calls (docs/hooks/claude-code.md)
tokenhound hook install --pre-commit     # git pre-commit hook; --pre-push for pre-push (docs/hooks/git.md)
tokenhound hook uninstall --claude-code  # remove what install added
tokenhound mcp                         # MCP server on stdio for coding agents (docs/mcp.md)
```

Every command accepts `--format`, `--log-format text|json` and `-v` for debug logs.
`--no-verify` turns verification off and `--verify` turns it on for one run, over
`verify: false` in a config file and `TOKENHOUND_VERIFY=false`; giving both is a usage
error, and `--no-verify=false` or `--verify=false` changes nothing. The MCP server
ignores `--verify`: its `--no-verify` is a ceiling a tool call cannot lift.
A usage error prints one line saying what is wrong and the correct form, and exits 2.

Output routing is the same for `scan`, `agents`, `report` and the bare command. One
`--format` goes to stdout, or to the `-o` file. Several (`--format json,terminal`)
need `-o <dir>`; each is written there under its file name and `terminal` goes to
stdout. When stdout carries no terminal summary, the summary goes to stderr unless
`--quiet`. Written files have mode 0600. A binary format alone needs `-o` or a
redirect when stdout is a terminal.

| Format | File under `-o <dir>` |
| --- | --- |
| `terminal` | stdout |
| `json` | `tokenhound.json` |
| `sarif` | `tokenhound.sarif` |
| `gha` | `tokenhound.gha.txt` |
| `card` | `tokenhound.png` (binary PNG) |
| `badge` | `tokenhound.svg` |

A card also prints `Alt text: ...` and an `<img>` snippet on stderr, and `scan` and
`report` take `--card-label <text>` for its caption. The other formats (`csv`, `junit`, `gitlab`, `html`, `slack`, `teams`, `webhook`)
are planned for a later release; until then they exit 2 with `format <name> is not available in this
version`. `--format` takes the closed list
`terminal, json, csv, junit, sarif, gha, gitlab, html, card, badge, slack, teams,
webhook`; any other name exits 2.

`tokenhound report [path|-]` renders a Report in any of these formats. With
`--from <file>` (`-` for standard input) it re-renders a saved JSON Report, validated
against the schema, with no scan and no network call; otherwise it scans path with the
same flags as `scan`. Without `--format` it writes the JSON Report to `-o` (default
`./tokenhound.json`) and prints `Wrote <file>`. It exits 0 or 1 by `fail_on` on the
Report and 2 for a usage error or an unreadable, invalid or newer `--from` file.

The terminal summary opens with a meta line, then, after a blank line and indented
two spaces, one headline sentence such as `2 live keys, $3,100 a day at risk, grade
D`, then ranked rows (status word `LIVE`, `DEAD`, `UNKNOWN`, `RATE-LTD` or `UNVER`,
provider, redacted key, dollars right-aligned, first location), the reasons for the
grade (`Why D:`) and exactly one `Next:` line naming one command to run:
`tokenhound fix <id>` for the first live key, the same scan again when keys are
unverified, `tokenhound fix <id>` for a dead key
(preferring one still in history), and `tokenhound hook install` when the scan is clean.
When verification was off (`--no-verify`, `verify: false` or
`TOKENHOUND_VERIFY=false`), the scan again is the same command without `--no-verify`
and with `--verify` (a plain `tokenhound scan --verify` for `report --from`), after
the reason, so the command ends the line and can be pasted into any shell:
`Next:  verification was off; to check which keys are live run: tokenhound scan . --verify`.
When every key is dead the headline says where they are, by the scan's source:
`No live keys. 1 dead key staged, grade B.` for `scan --staged`, `in the working tree`
for a repository's files, `still in history` when one is in a commit, else `found`. Counts and dollars use
thousands separators. It shows 20 rows and `+N more findings`; `--all` shows every
row, `--quiet` prints only the headline, and `--plain` (or a terminal under 80
columns, from `COLUMNS` or the terminal size) stacks each row as `key: value` lines
without indentation. Colour follows a TTY and is off for `NO_COLOR`, `TERM=dumb`, `--no-color` and
`--plain`; words and grade letters are always printed. On a TTY, one updating
`scanning... N files, M commits` line goes to stderr (not when `CI=true` or with
`--quiet`).

`--format gha` prints one GitHub Actions workflow command per location of every
finding that is not suppressed, so the leak shows on the pull request line:
`::error` for a live key, `::warning` for an unverified high-confidence key and
`::notice` otherwise, with `file`, `line` and `col` for files and staged changes, a
title such as `Live OpenAI key ($2,880/day at risk)` and the redacted key plus the
first fix step as the message (history, image, surface, archive, notebook and stdin
locations are named in the message instead). With no findings it prints nothing.
When `GITHUB_ACTIONS=true` and the terminal summary goes to stdout, the summary is
printed in `--plain` style and the same annotations follow it on stdout (also with
`--quiet`), so a plain `tokenhound scan` step annotates the pull request.

Each target (repo, machine) gets a grade A to F with a reason, and the
overall grade is the worst: F for a live key over `grade.f_threshold_usd_per_day`
(default 500) of dollars at risk per day or in a public target, D for any live key, C
for an unverified high-confidence key, B for any other finding, A for none.

`tokenhound fix <id> [path|-]` prints one finding's fix plan: a header (status
word as in the summary, provider, redacted key, dollars per day), a `How:` line showing the dollars
arithmetic, and the numbered steps (revoke, replace, purge, check usage, ScopeKeeper)
with each command on its own line, ready to paste. The finding comes from a saved
Report (`--from r.json`, `-` for standard input; validated against the report schema)
or from a new scan of path with the same scan flags, which writes nothing.
`--format json` prints `{schema_version, id, provider, status, redacted, fix_plan}`.
TokenHound never revokes a key and never contacts a revoke page: `--open` only hands
the https revoke URL to your OS browser. `fix` exits 0 when the plan was printed and
2 for a bad or unknown id or an unreadable, invalid or newer `--from` file.

`scan` exit codes: `0` no unsuppressed finding matched `fail_on` (by default, no live
key) and no warning matched `fail_on.warnings`, `1` at least one did, `2` a usage
error, an invalid config, ignore or baseline file, a path that cannot be scanned or a fatal error. Findings from generated test keys are suppressed unless
`--include-test-keys` is given. The JSON Report follows
[`docs/schema/report.v1.json`](schema/report.v1.json) (schema version 1), and every
Report golden and end-to-end JSON output in this repository is validated against it.

Silence false positives and accepted findings with a `.tokenhound-ignore` file at the
scan root (or the file `ignore_file` names) and inline `tokenhound:allow` comments on
the match line or the line above it. Rules are `path:<glob>`, `loc:<path>:<line>`,
`id:th_<16 hex>` and `detector:<id>`; `<user config dir>/tokenhound/ignore` holds
rules for machine locations. `id:` and `detector:` suppress the whole finding;
`path:`, `loc:` and inline markers suppress it only when every location is covered,
so a key also present in an unignored file stays active. Suppressed findings are
never verified, sort last, are left out of the grade and `fail_on`, and the terminal
shows them as one `<n> suppressed (see --format json)` line. A malformed rule or a
missing configured ignore file exits 2. See
[`docs/schema/ignore.v1.md`](schema/ignore.v1.md).

Roll out on an existing repository without red CI on day one: `tokenhound baseline
[path]` scans like `scan` (keys are not verified, `fail_on` is not applied, any
existing baseline is never read) and writes every unsuppressed finding to
`.tokenhound-baseline.json` at the scan root, or to the `baseline` config path. The
file follows [`docs/schema/baseline.v1.json`](schema/baseline.v1.json):
`{schema_version: 1, tool_version, registry_snapshot, findings[{id, provider,
detector, redacted}]}` sorted by id, with no status, locations or timestamps, so an
unchanged repository gives a byte-identical file. It prints `Wrote 12 findings to
.tokenhound-baseline.json` (`--format json`: `{"path": ..., "count": ...}`). Commit
it. Every later scan sets `new_vs_baseline` on unsuppressed findings (`false` when
the id is in the baseline); baselined findings are still verified, graded and shown.
`scan --new-only` (or `new_only: true` in the user file, or `TOKENHOUND_NEW_ONLY`)
leaves them out of `fail_on`, and the terminal adds `12 baselined findings not counted
for failure (--new-only)`. Without a baseline file every finding counts and a
`baseline_missing` warning is added (it fails the run only when listed in
`fail_on.warnings`). An invalid baseline, or one with a newer `schema_version`, exits
2 with `<file>: <field>: <message>`. A project `tokenhound.yaml` cannot set
`new_only: true` (it would loosen the gate).

Inside a git repository `scan` reads what git would commit (tracked files plus
untracked files that are not ignored); `--include-ignored` walks everything. `--history`,
`--since <ref>` and `--staged` add commit and staged locations, and findings with commit
locations get `first_seen` and `age_days`. See [`docs/git.md`](git.md).

`scan` also finds keys hidden in base64 (standard and URL-safe), percent-encoding,
JSON escapes and env-file values, nested up to `limits.decode_max_depth` levels, and
reports them at the line and column where the encoded form starts. Every finding has
a `confidence` (`high`, `medium` or `low`) computed from the pattern, entropy,
keyword context and decoding; a built-in `generic.high-entropy` detector catches
high-entropy values assigned to `api_key`, `token` or `secret` names. The encodings,
the generic detector and the confidence rule table are documented in
[`docs/detection.md`](detection.md).

Providers detected today: OpenAI, Anthropic, Google Gemini, Google Vertex AI, Azure
OpenAI, AWS (access key pairs and Amazon Bedrock API keys), Mistral AI, Cohere, Groq,
xAI, DeepSeek, OpenRouter, Perplexity, Together AI, Fireworks AI, Hugging Face,
Replicate, ElevenLabs, Stability AI, Voyage AI, Jina AI, Pinecone, LangSmith,
Langfuse, Helicone and Cerebras (`tokenhound providers` lists them with their
detectors). In v1.0 verification covers OpenAI, Anthropic, the Story 1.10 frontier set and
Hugging Face; the other twelve (Together AI through Cerebras, without Hugging Face)
are detected only. Two-part credentials, an AWS access key id with its secret access
key, an Azure OpenAI key with its resource endpoint or a Langfuse secret key with its
public key, are reported as one finding when both parts are in the same file; a key id found without its secret is reported alone with
`confidence: low` and `status_reason: unpaired`.

