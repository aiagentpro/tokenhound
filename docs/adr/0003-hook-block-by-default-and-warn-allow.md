# ADR 0003: The agent hook blocks by default and lets internal failures through

Status: accepted

## Context

`tokenhound hook run` sits in front of every Bash command, file write, edit and MCP
call a coding agent proposes. It has to choose what to do with a key it finds, and
what to do when it cannot decide at all (a payload it cannot parse, an invalid user
config, a panic, a scan that fails or runs out of time).

A hook that only warns is easy to click past: the leak happens the moment the command
runs or the file is written. A hook that blocks on its own failures can stop every tool
call of a session because of a bug or a broken config file, and people uninstall hooks
that get in their way.

## Decision

`hook.mode` defaults to `block`. On unsuppressed findings the shared policy in
`internal/hook` (one policy for every agent adapter):

- blocks a `live` key, and an unverified key (`not-verified`, `unknown`,
  `rate-limited`) with confidence `high`;
- warns on a `dead` key and on an unverified key with confidence `medium` or `low`;
- with `hook.mode: warn`, turns every block into a warning.

A warning never grants permission: the user's own permission prompt still appears.
Suppressed findings (ignore file, baseline, test marker) pass silently. Inline
`tokenhound:allow` in proposed content is not honoured, because the agent writes that
content and could allow its own key.

`hook.on_error` defaults to `warn-allow`: an internal failure lets the call through
with a visible one-line warning that carries only a warning code
(`payload_invalid`, `config_invalid`, `internal_panic`, `scan_failed`), never foreign
error text. `hook.on_error: block` blocks instead. A failure is never a silent allow.

Both keys are honoured only from the user tier (flags, `TOKENHOUND_HOOK_*`, the user
config file). A project `tokenhound.yaml` cannot weaken the hook: its `hook.*` keys are
ignored with `untrusted_config_key`. When the configuration itself is invalid,
`on_error` comes from `--on-error`, else `TOKENHOUND_HOOK_ON_ERROR`, else `warn-allow`.

Verification stops 3 s after the scan starts; keys not verified by then are `unknown`
with `status_reason: deadline`, and the policy applies to them (a high-confidence key
is blocked). A backstop of about 3.4 s bounds the whole scan; reaching it is
`scan_failed`.

## Consequences

- High-confidence keys are blocked even offline or when the provider is slow, so a
  network problem never opens a hole.
- A broken TokenHound install degrades to visible warnings, not a blocked session.
  Users who prefer the strict trade-off set `hook.on_error: block` in their user
  config.
- Medium and low confidence matches only warn, which keeps false positives from
  blocking work.
