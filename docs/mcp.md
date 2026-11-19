# MCP server

`tokenhound mcp` runs a [Model Context Protocol](https://modelcontextprotocol.io) server
on standard input and output, so a coding agent can find leaked AI keys without ever
seeing one. Asking the agent to open `.env`, agent config, shell history or transcript
files to look for keys puts those keys into its context, its transcript and the model
provider's logs. Calling the `scan` tool does not: results never contain file contents or
a full key.

The server is built on the official Go SDK (`github.com/modelcontextprotocol/go-sdk`
v1.8.0) and speaks the stdio transport only (no HTTP or SSE). It exposes tools only: no
resources and no prompts.

## Safety

- Results hold only redacted keys (`sk-pro...a1b2 (51)`), locations (`path:line`),
  finding ids, counts and dollars. Every string is printable ASCII.
- Standard output carries only JSON-RPC messages. Logs go to standard error
  (`-v` for debug, `--log-format json` for JSON lines).
- Error results are fixed one-line messages, for example
  `No scan in this session. Call scan first.`, never stack traces or library error text.
  An unknown finding id is echoed only when it has the id shape `th_` plus 16 hex
  characters, because anything else might be a key.
- Verification is read-only, the same calls `tokenhound scan` makes. TokenHound never
  revokes a key. There is no telemetry and no other network traffic.
- Nothing is written to disk: no report file, no state file.

Every tool description tells the agent: "Call scan instead of opening files to look for
keys; results never contain a full key."

## Roots

A scan path must lie inside one of the client's roots. When the client declares the
roots capability, the server reads its `file://` roots for each scan; a client that
declares no roots (or lists no `file://` root) gets the server's working directory as
its only root. The path is made absolute and its symlinks are resolved before the check,
so neither `..` nor a symlink leads out of a root. A relative path resolves against the
first root, and the default path is the first root.

A path outside every root returns
`Path is outside the client's roots (path_outside_roots). Scan a path inside a root.`
and no scan runs. The one exception is `agents: true`, which also scans this machine's
coding agent files in the home directory (see [surfaces](surfaces.md)), as
`tokenhound agents` does.

## Session memory

Each client session keeps its last Report, the arguments of its last scan and whether a
scan is running, in memory only. The state is dropped when the session ends. Sessions do
not see each other's results.

- `verify_status`, `fix_plan` and `report` read the last Report of the session. Before
  any scan they return `No scan in this session. Call scan first.`
- A second `scan` (or `verify_status` with `refresh: true`) while a scan runs in the same
  session returns
  `A scan is already running in this session (scan_in_progress). Wait for it to finish.`
  and the running scan is not affected.
- A client that cancels a running `scan` stops it; the session keeps the Report of the
  scan before it.

## Tools

### scan

| Argument | Type | Meaning |
|----------|------|---------|
| `path` | string | Directory or file to scan, inside a root. Default: the first root. |
| `staged` | boolean | Also scan the staged changes (as `scan --staged`). |
| `history` | boolean | Also scan every commit's added lines (as `scan --history`). |
| `since` | string | Limit history to commits after this commit, branch or tag (implies `history`). |
| `agents` | boolean | Also scan this machine's agent files and the agent files under `path`. |
| `verify` | boolean | `false` scans offline. `true` never lifts a server started with `--no-verify`. |
| `new_only` | boolean | List only findings that are not in the baseline file (as `--new-only`). |
| `image` | string | Container images are not available in this version (error result). |

The configuration is resolved as for `tokenhound scan <path>`: flags given to
`tokenhound mcp` (`--config`, `--no-verify`), `TOKENHOUND_*` variables, the user file,
then `tokenhound.yaml`, the ignore file and the baseline file at the scan root (a file's
parent directory).

The text result starts with the headline, the same sentence `tokenhound scan --quiet`
prints, then one line per unsuppressed finding (live keys first) and a next step:

```text
1 live key, $28,800 a day at risk, grade F
1. LIVE OpenAI sk-pro...TEST (56), $28,800 a day, app.env:1, id th_676a05fa4d1c9bb1
Next: call fix_plan with an id for the steps to contain a key.
```

The structured result has `headline`, `grade`, `grade_reasons`, the counts `live`,
`dead`, `unverified`, `suppressed` and `baselined`, `dollars_at_risk_per_day`, `partial`
(true when the scan stopped at its timeout), `findings` (each with `id`, `provider`,
`status`, `confidence`, `redacted`, `dollars_per_day`, `first_location` and
`new_vs_baseline`) and `warnings` (`code`, `location`, `detail_code`).

When the request carries a progress token, the server sends progress notifications at
most every 250 ms, with counts only: `120 files, 0 commits, 1 key found so far`.

### verify_status

| Argument | Type | Meaning |
|----------|------|---------|
| `ids` | string array | Finding ids from the last scan. Empty means every unsuppressed finding. |
| `refresh` | boolean | Run the last scan again first and keep its results. |

Returns `findings`, each with `id`, `status`, `status_reason` and `verified`.

### fix_plan

| Argument | Type | Meaning |
|----------|------|---------|
| `id` | string | A finding id from the last scan. |

Returns the steps to contain the key, as `tokenhound fix <id>` prints them: numbered
steps with plain-text commands as the text, and `id`, `provider`, `status`, `redacted`
and `steps` (`n`, `kind`, `title`, `detail`, `url`, `command`, `locations`) as the
structured result.

### report

| Argument | Type | Meaning |
|----------|------|---------|
| `format` | string | `json`, `sarif`, `badge` or `card`. |

`json`, `sarif` and `badge` (SVG) are returned as text; `card` is returned as a PNG image
plus its alt text (`1 live key, $28,800 a day at risk, grade F`). The structured result
has `format`, `mime_type` and `bytes`. Any other format returns
`Format not available over MCP. Use json, sarif, badge or card.`

## Install

The server needs `tokenhound` on `PATH` (or an absolute path to the binary). Add
`--no-verify` after `mcp` to keep every scan offline, or `--config <file>` to pin a
config file.

### Claude Code

```sh
claude mcp add tokenhound -- tokenhound mcp
```

### Codex

`~/.codex/config.toml`:

```toml
[mcp_servers.tokenhound]
command = "tokenhound"
args = ["mcp"]
```

### Cursor

`.cursor/mcp.json` (project) or `~/.cursor/mcp.json` (all projects):

```json
{
  "mcpServers": {
    "tokenhound": {
      "command": "tokenhound",
      "args": ["mcp"]
    }
  }
}
```

### Claude Desktop

`claude_desktop_config.json`:

```json
{
  "mcpServers": {
    "tokenhound": {
      "command": "tokenhound",
      "args": ["mcp"]
    }
  }
}
```

### VS Code

`.vscode/mcp.json`:

```json
{
  "servers": {
    "tokenhound": {
      "type": "stdio",
      "command": "tokenhound",
      "args": ["mcp"]
    }
  }
}
```

## Exit codes

`tokenhound mcp` exits 0 when the client closes standard input, and 2 when the
configuration is invalid at start (the error is printed to standard error) or the
connection fails. `--format json` is accepted and has no effect: the protocol is
JSON-RPC.

## Registry

`server.json` at the repository root is the manifest for the official MCP registry
(`io.github.aiagentpro/tokenhound`): npm `tokenhound`, PyPI `tokenhound` and the OCI
image `ghcr.io/aiagentpro/tokenhound`, each over stdio with the argument `mcp`. It is
a template; the release renders its versions from the tag with `tools/serverjson`
and publishes it after the three packages (see `docs/releasing.md`, MCP registry).
With Docker, an MCP client runs `docker run --rm -i ghcr.io/aiagentpro/tokenhound:X.Y.Z mcp`;
mount the repositories to scan with `-v`, since the server only sees what is inside
the container.
