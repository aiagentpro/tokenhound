# Claude Code hook

TokenHound runs as a Claude Code `PreToolUse` hook that blocks live and
high-confidence keys in Bash commands, file writes, edits and MCP calls before they
run, plus a `SessionEnd` hook that scans the session's settings and transcript.

The one-step setup writes both hooks into `~/.claude/settings.json` and keeps every
other setting as it is:

```sh
npx tokenhound hook install --claude-code
```

To manage the file yourself, merge [settings.json](settings.json) into
`~/.claude/settings.json` (or a project's `.claude/settings.json`) and replace
`tokenhound` with the absolute path of the binary if it is not on `PATH`. What is
blocked, what warns and what the hook cannot see:
[docs/hooks/claude-code.md](../../docs/hooks/claude-code.md) and
[docs/hooks/policy.md](../../docs/hooks/policy.md).
