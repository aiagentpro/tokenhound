# Agent surfaces

Coding agents copy keys into their own files: Claude Code settings, the "don't ask again"
allowlist, MCP config and session transcripts. TokenHound describes those files in a surface
registry (`registry/surfaces/<id>.yaml`, validated by `registry/schema/surface.json`, embedded in
the binary) and reads them with the `surface` source adapter.

This page covers the registry format, the parse formats and how entries become findings. The
`tokenhound agents` command and the bare `tokenhound` scan that use surfaces arrive in a later
release; the adapter is wired into the engine (`engine.SourceSurface`) today.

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
- A pattern starting with `**/` is project tier, matched below the scan root.
- `**` matches any number of directories and only expands below the literal prefix of its
  pattern, never up or outside it. Symlinks are never followed and only regular files are read.
- Machine locations are reported `~/`-prefixed with forward slashes on every OS, relative to the
  home directory (a resolved file outside home is skipped). Project locations are relative to
  the scan root.
- Project-tier files are listed and opened through `os.OpenRoot(scanRoot)`, so a symlink or `..`
  cannot leave the root; the walk skips `.git` and symlinks. Machine-tier files are opened by
  absolute path after an `Lstat` regular-file check.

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
- Every Location is `{target, kind: surface, surface_id, path, line, field}`. `line` is the real
  line of the value in the file (for jsonl, the line of the record). Line breaks inside a value
  are read as spaces. `column` is not the file column.
- Machine surfaces use the target `{kind: machine, id: local, visibility: unknown}`. Project
  surfaces use the repo target the working tree source computes for the same root.

## Limits and warnings

- A file larger than `limits.max_file_bytes` is skipped with a `file_too_large` warning. jsonl is
  streamed one record at a time and never held whole; an overlong line is skipped and one
  `file_too_large` warning covers the file.
- A corrupt file (or, for jsonl, any malformed line) gives one `surface_parse_failed` warning
  with detail `parse_error`, located at the display path. A surface whose format has no parser
  in this binary yet (`shell-history`, `ipynb`) gives `surface_parse_failed` with detail
  `unsupported_format`, located at the surface id.
- Warnings never carry file content or parser error text. A missing agent gives no output and no
  warning. The scan always continues.
- Parsers cap nesting at 64 levels and a file at about a million values, and every parser has a
  fuzz target (`make fuzz`).

## Claude Code

| File | Format | Fields |
|------|--------|--------|
| `~/.claude/settings.json`, `~/.claude/settings.local.json` | json | `permissions.allow[]`, `env.*`, `apiKeyHelper`, `mcpServers.*.env.*` |
| `**/.claude/settings.local.json` (project tier) | json | same |
| `~/.claude.json` | json | `mcpServers.*.env.*`, `.headers.*`, `.args[]`, and the same under `projects.*` |
| `~/.claude/projects/**/*.jsonl` | jsonl | `message.content.**` |
