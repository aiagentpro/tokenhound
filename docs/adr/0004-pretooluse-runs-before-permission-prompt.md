# ADR 0004: The Claude Code hook runs on PreToolUse, before the permission prompt

Status: accepted

## Context

Claude Code asks the user before it runs a tool call, and its prompt can offer "don't
ask again", which saves the exact command (with any key in it) to the permission
allowlist in `.claude/settings.local.json`. A check that runs after the prompt, or
after the tool, is too late: the key is already on disk, in the transcript and with
the provider.

## Decision

The Claude Code adapter is a `PreToolUse` hook. Claude Code runs `PreToolUse` hooks
before it shows the permission prompt (checked against Claude Code 2.1.325). The
adapter speaks this protocol:

- The hook always exits 0 and answers in JSON on stdout.
- Block: `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"..."}}`.
  The call is denied before any prompt, so the command is never offered for "don't
  ask again" and never saved to the allowlist. The reason is shown to the agent.
- Warn: a top-level `{"systemMessage":"..."}` only, shown to the user; the normal
  permission flow continues.
- Clean call: no output.
- The hook never answers `permissionDecision: "allow"`, which would skip the user's
  prompt.

An unknown `--agent` is a usage error (exit 2), because no adapter exists to answer in
the agent's protocol.

## Consequences

- The "don't ask again" case is covered by a golden test that asserts a deny for a
  `curl -H "Authorization: Bearer <live key>"` Bash payload
  (`internal/cli/testdata/hook/block-live-curl.golden`).
- `docs/hooks/verification.md` records the manual check that
  `.claude/settings.local.json` is byte-identical before and after a blocked command.
  Re-run it when Claude Code changes its hook protocol and update the version above.
- A warned command can still be saved with "don't ask again" by the user; the
  session-end scan reports such keys afterwards (see `docs/hooks/policy.md`).
