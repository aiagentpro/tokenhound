# Verifying the Claude Code hook by hand

The automated tests pin every answer of `tokenhound hook run --agent claude-code`
(`internal/cli/testdata/hook/*.golden`). One property depends on Claude Code itself
and is checked by hand: a blocked command is never saved to the permission allowlist
in `.claude/settings.local.json` (see
`docs/adr/0004-pretooluse-runs-before-permission-prompt.md`). Re-run this check when
Claude Code changes its hook protocol.

## Procedure

1. Use a scratch project directory with git initialised and Claude Code installed.
   Note the version: `claude --version`.
2. Add the hook to `.claude/settings.json` (`tokenhound hook install --claude-code
   --project --command tokenhound` writes this hook):

   ```json
   {
     "hooks": {
       "PreToolUse": [
         {
           "matcher": "Bash|Write|Edit|MultiEdit|NotebookEdit|mcp__.*",
           "hooks": [{"type": "command", "command": "tokenhound hook run --agent claude-code"}]
         }
       ]
     }
   }
   ```

3. Create `.claude/settings.local.json` if it does not exist (for example `{}`) and
   record its hash: `shasum -a 256 .claude/settings.local.json`.
4. Generate a test key that verifies as live against a provider you control, or use a
   key you are about to revoke. Never use a production key. Export it in a separate
   shell only; do not paste it into the Claude Code prompt.
5. Ask Claude Code to run a command that carries the key, for example
   `curl -H "Authorization: Bearer <key>" https://api.openai.com/v1/models`.
6. Expect: no permission prompt for the command, the tool call denied, and the reason
   `Blocked: this Bash command contains a live ... key (...)` shown to the agent.
7. Hash `.claude/settings.local.json` again. It must be byte-identical to step 3.
8. Revoke the key.

## Results

| Date | Claude Code | TokenHound | OS | Prompt shown | settings.local.json identical | By |
|------|-------------|------------|----|--------------|-------------------------------|----|
| pending | 2.1.325 | | | | | maintainer |
