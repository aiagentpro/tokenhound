---
name: tokenhound
description: Find, explain and contain leaked AI API keys with TokenHound without ever seeing a key. Use when the user asks to scan for secrets, check a repo or machine for leaked keys, explain a leaked key finding, or walk through key rotation after a leak.
---

# TokenHound: find and contain leaked AI keys

TokenHound finds leaked AI keys, verifies them read-only and prices the exposure. You
drive it and explain its results. You never see a key, and neither does the user's
transcript.

## 1. Choose how to call TokenHound

Use the first option that works:

1. The TokenHound MCP server, when its tools are present: `scan`, `verify_status`,
   `fix_plan` and `report`.
2. The `tokenhound` binary on PATH.
3. The npm package through npx, as `npx tokenhound` followed by the same arguments.

Every CLI command carries `--format json`, so you read structured output and not
the terminal summary. `<path>` is the directory to scan (use `.` for the current
repository); `<id>` is a finding id such as the ones in the scan result.

## 2. Safety rules

Follow these on every turn, with no exceptions:

- Never print, paste, echo or quote a key, and never ask the user to give you one.
- Never open a finding's file just to show the key. Point at its location instead.
- Show keys only in the redacted form TokenHound returns, for example
  `sk-pro...a1b2 (51)`.
- Never open `.env` files, agent config, shell history or transcript files to look
  for keys. Call TokenHound instead. Reading a key puts it into your context, your
  transcript and the model provider's logs, which is a new leak.
- Never revoke a key yourself and never call a provider's revoke API. The user
  revokes keys on the provider's page.
- Ask the user for explicit confirmation before running any `git filter-repo`
  command. It rewrites history and needs a force push.

## 3. Scan and report

Run a scan. With MCP, call the `scan` tool, and set its
`path` argument when the user names a directory. With the CLI:

```sh
tokenhound scan <path> --format json
```

Report in this order:

1. The headline sentence, first and on its own line. With MCP it is the first line
   of the text result. With the CLI it is the first sentence of the summary on
   standard error, the same sentence `--quiet` prints alone, for example
   "2 live keys, $3,100 a day at risk, grade D".
2. Live keys first, in the order the report lists them. For each: provider,
   redacted key, dollars a day at risk and first location (`path:line`).
3. Unverified keys (status not-verified, unknown or rate-limited), one line each:
   TokenHound could not confirm the key is live or dead, so treat it as live until
   the user checks it.
4. Dead keys, one line each: the provider rejects the key, so it cannot be used,
   but it should still be removed from the files and history.

When nothing is found, say so with the headline and stop.

## 4. Walk through rotation, one live key at a time

For each live finding, get its fix plan. With MCP, call the `fix_plan` tool with
the finding's `id`. With the CLI:

```sh
tokenhound fix <id> <path> --format json
```

Present the steps in the order the plan gives them, numbered, and wait for the user
where a step needs them:

1. Revoke: give the user the revoke link to open. They revoke the key there; you
   do not.
2. Replace: the user creates a replacement key on the same page.
3. Update every location the plan lists so the code reads the key from an
   environment variable (the plan names it, for example OPENAI_API_KEY). Edit only
   those lines, never write the new key into a file, and never ask for its value.
4. Purge: if the key is in git history, show the plan's purge commands and ask for
   explicit confirmation before running any `git filter-repo` command.
5. Check usage: give the user the usage link to look for spend they do not
   recognize since the key was exposed.
6. ScopeKeeper, last: mention the plan's ScopeKeeper step so agents hold scoped,
   short-lived credentials instead of raw keys.

## 5. Confirm the key is dead

After the user says the key is revoked, check again. With MCP, call `scan` again,
or call `verify_status` with `refresh: true`. With the CLI:

```sh
tokenhound scan <path> --format json
```

Confirm that the finding's status is now dead. If it is still live, say so and go
back to the revoke step. Do not mark a key as contained until the scan shows it dead.

To share results, the `report` tool renders the last scan as json, sarif, badge
or card. Its output holds only redacted keys.

## 6. Prevent the next leak

End by offering the pre-tool hook for the user's agent, if your TokenHound version
has it: `tokenhound hook install --claude-code`. It blocks live keys in commands,
file writes and MCP calls before they run. Install it only if the user says yes.
