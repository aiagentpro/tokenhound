# Agent surfaces

Coding agents copy keys into their own files: Claude Code settings, the "don't ask again"
allowlist, MCP config, session transcripts, shell histories, `.env` and `.npmrc` files.
TokenHound describes those files in a surface registry (`registry/surfaces/<id>.yaml`,
validated by `registry/schema/surface.json`, embedded in the binary) and reads them with the
`surface` source adapter.

This page covers the registry format, the parse formats, how entries become findings, and the
commands that use surfaces: `tokenhound agents`, the bare `tokenhound` scan and
`tokenhound providers --surfaces`.

## Commands

- `tokenhound agents` scans the machine surfaces only (`tokenhound.MachineSurfaces()`): no
  repository and no git history. The terminal output starts with an "Agents checked" table of
  every machine surface (id, name, and `found`, `not installed` or `unreadable`), followed by
  the normal scan summary, so a missing agent never looks like a clean result. `--format json`
  is the Report with `surfaces_checked`. It takes `--no-verify`, `--deterministic`,
  `--include-test-keys`, `-o`, `--fail-on-*` and `--timeout` like `scan`, with the same exit
  codes.
- `tokenhound` with no command scans the machine surfaces plus the current repository. Inside a
  git work tree (checked from the working directory) it adds the project surfaces
  (`tokenhound.ProjectSurfaces(".")`) and the working tree (`Path(".")`); history is scanned only
  with `--history` (and `--since`, `--staged`), so the meta line says `history not scanned: add
  --history`. Project config (`tokenhound.yaml`) is resolved from the working directory under the
  usual trust tiers. Outside a git repo it scans the machine surfaces only, prints `Not in a git
  repo: scanned this machine's agent surfaces only.` to stderr (not with `--quiet`) and the meta
  line says `repo not scanned`. It takes the flags of `scan`; `--format` is `terminal` or `json`.
  `tokenhound --help` and `tokenhound help` still print help.
- `tokenhound providers --surfaces` lists each surface id, name, parse format and its path
  patterns for macOS, Linux and Windows, sorted by id; `--format json` prints
  `{"surfaces": [{"id", "name", "parse", "paths": {"macos", "linux", "windows"}}]}`. It cannot
  be combined with `--spend`.

## surfaces_checked

A scan with a surface source adds `surfaces_checked` to the Report (`docs/schema/report.v1.json`,
still schema version 1): `[{"surface_id": "codex", "status": "found"}]`, sorted by id and
omitted when no surface was scanned. A surface is:

- `found` when at least one of its files exists and was opened (a file that failed to parse or
  was too large is still found);
- `unreadable` when a file exists but none could be read: a permission error, or a symlink or
  other non-regular file where a file is expected (never followed; one `file_unreadable`
  warning, detail `permission_denied` or `not_regular_file`);
- `not_installed` otherwise (every pattern of the surface was listed and no file exists);
- `not_visited` when the scan stopped (timeout or cancel) before the surface was looked for.
  Every surface starts as `not_visited` and becomes one of the three above only once its
  patterns were listed, so an early stop never reports an unvisited agent as not installed. A
  completed scan has none. `tokenhound agents` prints it as `not visited`.

Machine and project scopes merge per surface id: found beats unreadable beats not installed
beats not visited.

## A surface entry

```yaml
id: claude-code            # kebab case, its own namespace (not a provider id), permanent
name: Claude Code
paths:                     # required for macos, linux and windows
  macos:   ["~/.claude/settings.json", "**/.claude/settings.local.json"]
  linux:   ["~/.claude/settings.json", "**/.claude/settings.local.json"]
  windows: ['%USERPROFILE%\.claude\settings.json', "**/.claude/settings.local.json"]
parse: json                # json, jsonc, toml, yaml, ini, dotenv, shell-history, jsonl or ipynb
fields: ["permissions.allow[]", "env.*"]
docs_url: https://docs.claude.com/en/docs/claude-code/settings
note: optional
tested_version: optional
```

One entry has one parse format, so an agent with two formats has two entries that share a
prefix: `claude-code` (json files) and `claude-code-transcripts` (jsonl). The file name is the
id. Errors print as `registry/surfaces/<file>:<line>: <field>: <message>`. A `parse` value the
binary has never heard of skips that entry with a `registry_entry_skipped` warning (detail
`unknown_parse_format`), so an older binary can read a newer snapshot.

## Paths

- A pattern starting with `~` is machine tier: `~` is the home directory. Windows entries use
  `%USERPROFILE%`, `%APPDATA%` and `%LOCALAPPDATA%`. A pattern that does not resolve to an
  absolute path for that OS (an unset `%APPDATA%`, say) is skipped silently.
- A pattern starting with `**/` is project tier, matched below the scan root. A project scan
  whose root is the home directory is skipped (the machine scope already reads it).
- `**` matches any number of directories and only expands below the literal prefix of its
  pattern, never up or outside it. Symlinks are never followed and only regular files are read.
- Machine locations are reported `~/`-prefixed with forward slashes on every OS, relative to the
  home directory (a resolved file outside home is skipped). Project locations are relative to
  the scan root.
- `CLAUDE_CONFIG_DIR` moves Claude Code's machine files the way Claude Code reads them: when it
  is set to an absolute path, a machine path `~/.claude/<rest>` becomes
  `$CLAUDE_CONFIG_DIR/<rest>` and `~/.claude.json` becomes `$CLAUDE_CONFIG_DIR/.claude.json`
  (a relative value is ignored, with a `surface_parse_failed` warning, location
  `CLAUDE_CONFIG_DIR`, detail `config_dir_relative`). Files there are read even outside home and are located as
  `$CLAUDE_CONFIG_DIR/<rest>` (as `~/...` when the directory is inside home). See
  [hooks/claude-code.md](hooks/claude-code.md#claude_config_dir).
- Project-tier files are listed and opened through `os.OpenRoot(scanRoot)`, so a symlink or `..`
  cannot leave the root; the walk skips `.git`, `node_modules` and symlinks, and walks the tree
  once for all surfaces. All walks of a run (the project tree and every machine `**` pattern, of
  the machine and project sources together) share one budget of 200000 directory entries; past it
  the walks stop with one `surface_parse_failed` warning per source, detail `walk_limit`, and what
  was found is kept. Machine-tier files are opened by absolute path after an `Lstat`
  regular-file check.
- Every surface file is read once per run: files are deduped by resolved path (symbolic links
  evaluated; `os.SameFile` when a path cannot be resolved), across surfaces and across the machine
  and project sources, and the first reader wins. A second path to the same file (a symlinked
  scan root, a root inside a machine pattern) yields no duplicate chunks.

## Field selectors

| Selector | Takes |
|----------|-------|
| `a.b` | the string at key `b` of object `a` |
| `list[]` | every string element of array `list` |
| `env.*` | every string member of object `env` |
| `mcpServers.*.env.*` | `*` in the middle visits every key; a final `*` takes the members |
| `message.content.**` | every string at any depth below `content` (last part only) |

Only strings are extracted; for toml, ini, dotenv and yaml, numbers and booleans are read as
their text. Values shorter than 8 bytes that stand alone (array elements, named keys, `**`
leaves) are skipped, since no supported key is that short.

## Chunks and locations

- An array element, a named key or a `**` leaf is one chunk. Its `field` is the concrete path
  (`permissions.allow[3]`) and its data is the whole string, so an allowlist command is scanned
  whole.
- A final `*` gives one chunk per parent object, with `field` set to the parent path
  (`mcpServers.github.env`). Its data has one `KEY=value` line per entry, so both parts of a
  two-part credential in one `env` block pair under `same-surface-entry`, while parts split
  across two servers do not.
- Every Location is `{target, kind: surface, surface_id, path, line, field}`; a notebook adds `cell`
  (see "Notebooks"). `line` is the real
  line of the value in the file (for jsonl, the line of the record). Line breaks inside a value
  are read as spaces. `column` is not the file column (it is 1).
- A file the working tree source also reads (a `.env` below the scan root) is reported by both
  sources. When the target, path, line, commit, layer and cell are the same, the two locations
  collapse into one that keeps `kind: surface`, `surface_id` and `field`, whichever source
  arrives first. The column is not compared, because a surface location has no file column.
  Other kind pairs (staged, commit, archive) never collapse.
- Machine surfaces use the target `{kind: machine, id: local, visibility: unknown}`. Project
  surfaces use the repo target the working tree source computes for the same root.

## Limits and warnings

- One surface source reads at most 64 times `limits.max_file_bytes` of surface files in total
  (a constant derived from that limit, not a setting; a file that is skipped for its size costs
  nothing). Past it the remaining files are not read, and one `surface_parse_failed` warning with
  detail `budget` is reported (location `~` for the machine source, `.` for the project source).
  What was read stays; every surface is still listed, so statuses stay complete.
- A file whose first 8 KiB contain a NUL byte is binary: it is skipped without a warning and
  counted in `meta.binary_skipped`, not in `meta.files_scanned`. A notebook is parsed by the
  notebook reader instead.
- A file larger than `limits.max_file_bytes` is skipped with a `file_too_large` warning. jsonl is
  streamed one record at a time and never held whole; an overlong line is skipped and one
  `file_too_large` warning covers the file.
- A corrupt file (or, for jsonl, any malformed line) gives one `surface_parse_failed` warning
  with detail `parse_error`, located at the display path; a notebook that is not JSON or has no
  `cells` array is corrupt in this sense (in the working tree the same notebook is scanned as
  text with a `notebook_parse_failed` warning instead). A surface whose format has no parser in this binary
  (none today) gives `surface_parse_failed` with detail `unsupported_format`, located at the
  surface id.
- A dotenv file skips the lines that are not `KEY=value` (a bare `KEY`, an unterminated quote,
  text after a closing quote), still emits the entries it parsed and gives one
  `surface_parse_failed` warning with detail `partial_parse`. The toml and ini parsers are
  strict and reject the whole file with `parse_error`. A `.yarnrc` in yarn classic's
  `key value` form therefore gives `parse_error`.
- Warnings never carry file content or parser error text. A missing agent gives no output and no
  warning. The scan always continues.
- Parsers cap nesting at 64 levels and a file at about a million values, and every parser has a
  fuzz target (`make fuzz`).

## Shell history

The `shell-history` format has one tolerant per-line grammar for every shell, so each dialect
keeps its own surface id and file but shares one reader. The parse result is one object with the
array `commands`; every command is one string with the real 1-based line it starts on, and its
field is `commands[N]` (N is the command index, not the line).

| Dialect | Lines read |
|---------|------------|
| bash | plain lines; a `#<digits>` timestamp line is skipped |
| zsh | `: <ts>:<elapsed>;cmd` (prefix stripped) and plain lines |
| fish | `- cmd: <text>` (`\\` and `\n` unescaped); `when:`, `paths:` and the path list under an entry are skipped |
| PowerShell | plain lines |

A line ending in an odd number of backslashes continues on the next line; the lines join into
one command that keeps the first line number. Malformed lines (a NUL byte, over 1 MiB, an empty
command) are skipped and never fail the file. Only the default paths are read, never `$HISTFILE`
or another environment-derived path.

## Notebooks

The `ipynb` format reads Jupyter notebook JSON (nbformat). The parse result is one object
`{cells: [{source: [...], outputs: [...]}]}` in which every array element is one text line with
its line break removed:

- `source` is the cell source, given as a string or an array of strings in the file (array
  pieces are joined as written, then split into lines); the `line` of an element is its 1-based
  line within the cell source.
- `outputs` is the text of the cell's outputs in order: `text` (stream output),
  `data["text/plain"]` and `traceback`, each a string or an array; every output starts on a new
  line, and the `line` of an element is its 1-based line within these joined outputs.
- A cell keeps its position in `cells` even when it is empty or malformed; a cell that is not an
  object, or a field of the wrong type, is skipped without an error. Binary outputs (images and
  any `data` member other than `text/plain`), `metadata` and `attachments` are never read or
  retained. ANSI escape sequences (CSI and OSC) are removed from output text; line numbers do not
  change. A file that is not JSON or has no `cells` array gives `parse_error`; nesting and size
  are capped like every other parser and a BOM is tolerated.
- The reader is streaming and shared with the notebook source below. `limits.max_file_bytes`
  applies to the retained text (cell source and output text together), not to the raw file,
  which may be up to 8 times larger (a derived constant, not a setting); a larger raw file gives
  `file_too_large`, and text beyond the limit is dropped with one `file_too_large` warning while
  the cells read before it are kept.

The surface source runs the entry's selectors once per cell, relative to the cell object, so the
fields of the `jupyter` entry are `source[]` and `outputs[]` and a Location reads
`{kind: surface, surface_id: jupyter, path, cell: 3, line: 2, field: source[1]}`: `cell` is the
1-based index of the cell in the notebook, `line` is the line within the cell source or the
cell outputs, and `field` is the index of the line in that array (`source[1]` is line 2). Each
line is one value, so a key split across lines is not found and the 8-byte minimum applies to
each line. The Location kind stays `surface` here; the `notebook` kind belongs to the notebook
source, described next.

### Notebooks in the working tree

The working tree source (`fs`) hands every file whose name ends in `.ipynb` (any case) to the
same reader instead of emitting it as one text chunk. Each cell yields up to two chunks: the
cell source as written (real line breaks) and the cell outputs (the same joined text the surface
parser builds). The Location is `{kind: notebook, path, cell, line}`: `cell` is the 1-based
index in `cells` (empty and malformed cells keep their index) and `line` is the 1-based line
within that cell's source, or within that cell's joined outputs. The text is not split per line,
so a key broken across a line break inside one cell is handled exactly as in a plain text file.
A notebook has no file-kind location.

- A notebook that is not JSON, not an object, has no `cells` array or is truncated is scanned
  as one plain text file (kind `file`) and gives one `notebook_parse_failed` warning, detail
  `parse_error`, located at the file path.
- The same cell and line reached by the notebook source and a surface (a checkpoint read by the
  working tree and by `jupyter`) is one location of kind `surface`; notebook locations of
  different cells never merge.
- The git history and staged sources still read `.ipynb` as text. A notebook with several
  non-empty cells counts as several files in `meta.files_scanned`, as every chunk does.
- A key in the cell source and the same key at the same line number of the same cell's outputs
  share one location, since both have the same kind, path, cell and line.

## Claude Code, Codex, Cursor and the rest

`tested_version` values come from vendor docs, not from an install, and are unconfirmed. That
includes the Claude Code value `2.0`.

| Surface id | Files | Format | Fields |
|------------|-------|--------|--------|
| `claude-code` | `~/.claude/settings.json`, `~/.claude/settings.local.json`, `**/.claude/settings.local.json` (project) | json | `permissions.allow[]`, `env.*`, `apiKeyHelper`, `mcpServers.*.env.*` |
| `claude-code` | `~/.claude.json` | json | `mcpServers.*.env.*`, `.headers.*`, `.args[]`, and the same under `projects.*` |
| `claude-code-transcripts` | `~/.claude/projects/**/*.jsonl` | jsonl | `message.content.**` |
| `codex` | `~/.codex/config.toml` | toml | `mcp_servers.*.env.*`, `.args[]`, `.http_headers.*`, `.bearer_token` |
| `codex-auth` | `~/.codex/auth.json` | json | `OPENAI_API_KEY`, `tokens.**` |
| `codex-transcripts` | `~/.codex/sessions/**/*.jsonl` | jsonl | `payload.**` |
| `cursor` | `~/.cursor/mcp.json`, `**/.cursor/mcp.json` (project) | json | `mcpServers.*.env.*`, `.headers.*`, `.args[]` |
| `cursor-settings` | user `settings.json`: `~/Library/Application Support/Cursor/User` (macOS), `~/.config/Cursor/User` (Linux), `%APPDATA%\Cursor\User` (Windows) | jsonc | `**` (every string) |
| `shell-history-bash` | `~/.bash_history` | shell-history | `commands[]` |
| `shell-history-zsh` | `~/.zsh_history`, `~/.zhistory` | shell-history | `commands[]` |
| `shell-history-fish` | `~/.local/share/fish/fish_history` | shell-history | `commands[]` |
| `shell-history-powershell` | `%APPDATA%\Microsoft\Windows\PowerShell\PSReadLine\ConsoleHost_history.txt` (Windows), `~/.local/share/powershell/PSReadLine/ConsoleHost_history.txt` (macOS, Linux) | shell-history | `commands[]` |
| `dotenv` | `**/.env`, `**/.env.*` (project tier, every OS) | dotenv | `*` |
| `claude-desktop` | `claude_desktop_config.json` in `~/Library/Application Support/Claude` (macOS), `~/.config/Claude` (Linux), `%APPDATA%\Claude` (Windows) | json | `mcpServers.*.env.*`, `.headers.*`, `.args[]` |
| `vscode-mcp` | `mcp.json` and `settings.json` in the VS Code user directory (`~/Library/Application Support/Code/User`, `~/.config/Code/User`, `%APPDATA%\Code\User`), and `**/.vscode/mcp.json`, `**/.vscode/settings.json` (project) | jsonc | `servers.*.env.*`, `.headers.*`, `.args[]`, and the same three under `mcp.servers.*` |
| `gemini-cli` | `~/.gemini/settings.json`, `**/.gemini/settings.json` (project) | jsonc | `mcpServers.*.env.*`, `.headers.*`, `.args[]` |
| `gemini-cli-env` | `~/.gemini/.env`, `**/.gemini/.env` (project) | dotenv | `*` |
| `windsurf` | `~/.codeium/windsurf/mcp_config.json` | json | `mcpServers.*.env.*`, `.headers.*`, `.args[]` |
| `jupyter` | `**/.ipynb_checkpoints/*.ipynb` (project tier, every OS) | ipynb | `source[]`, `outputs[]` |
| `jupyter-config` | `~/.jupyter/*.json`, `**/.jupyter/*.json` (project) | json | `**` (every string) |
| `npmrc` | `~/.npmrc`, `~/.yarnrc`, `~/.pypirc` and `**/` of each (project tier) | ini | `*` and `*.*` (top-level and per-section values) |

Jupyter has two ids because one entry has one parse format: `jupyter` reads notebook
checkpoints (ipynb) and `jupyter-config` reads the config JSON files (json). The glob parts
`*.json` and `*.ipynb` match one file name in the named directory; the project walk enters
hidden directories such as `.ipynb_checkpoints`, `.jupyter` and `.vscode` (only `.git`,
`node_modules`, `.venv`, `vendor` and `target` are skipped). A checkpoint is the copy of a
notebook that Jupyter keeps next to it, often in a directory git ignores.

On Windows the home entries of the table use `%USERPROFILE%`; bash and zsh history are also
listed there for Git Bash. `tokenhound providers --surfaces` prints the exact patterns per OS.
