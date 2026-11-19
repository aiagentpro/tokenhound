// Package agenthook installs and uninstalls TokenHound's coding agent hooks in the
// agent's own settings file (Claude Code's settings.json today).
//
// The hooks TokenHound manages are data: a list of Entry values, one per agent event.
// Install, uninstall and the idempotency check loop over that list, so a new managed
// hook (Story 3.10's session-end entry) is one more Entry and no new code.
//
// Settings are edited through an order-preserving JSON tree: object keys keep their
// order, scalars keep their literal bytes and a subtree TokenHound did not touch is
// written back exactly as it was read. Only the containers on the path of a change are
// re-rendered, in the file's own indent and newline style, so uninstall gives back the
// file's pre-install bytes. Writes are atomic (a temporary file plus a rename) and a
// run that changes nothing writes nothing.
package agenthook
