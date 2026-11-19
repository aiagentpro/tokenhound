//go:build e2e

package adoption_test

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const blockerEgress = "Our data cannot leave"

// TestDataCannotLeave: with every request routed through the egress recorder, a full
// day of use contacts nothing but the verify host of the provider that issued a found
// key: no telemetry or ping (none without opt-in), nothing for a clean scan, and
// nothing at all from offline commands, --no-verify, the MCP server with --no-verify or
// the Claude Code hook with verification off.
func TestDataCannotLeave(t *testing.T) {
	e := row(t, blockerEgress, "the egress recorder sees only verification hosts, no other network")
	rec := newRecorder(t, liveOpenAIOnly)
	net := rec.vars()

	// 1. Nothing to verify: no connection at all.
	clean := e.repo()
	for _, args := range [][]string{
		{"version"},
		{"providers", "--format", "json"},
		{"scan", "."},
		{"agents"},
		{"--quiet"},
	} {
		if res := e.release(strings.Join(args, " ")+" (clean)", clean.Dir, net, args...); res.Code != 0 {
			t.Fatalf("%v on a clean repository: exit %d\n%s", args, res.Code, res.Stderr)
		}
		if n := rec.connects(); n != 0 {
			t.Fatalf("%v with nothing to verify opened %d connections (%v): no telemetry, no ping", args, n, rec.hosts())
		}
	}

	// 2. A found key: only its provider's verify host.
	key := e.key("openai", 281)
	r := e.repo()
	r.Write("app.env", "OPENAI_API_KEY="+key+"\n")
	r.Commit("add key", "Test Author", day0)
	jsonReport := filepath.Join(t.TempDir(), "r.json")
	res := e.release("scan with verification", r.Dir, net, "scan", ".", "--history", "--include-test-keys", "--format", "json", "-o", jsonReport)
	if res.Code != 1 {
		t.Fatalf("scan: exit %d, want 1 (live)\n%s", res.Code, res.Stderr)
	}
	if rec.connects() == 0 {
		t.Fatal("the verified scan opened no connection through the recorder: the binary no longer uses the proxy it was given, so the recorder proves nothing")
	}
	if got := rec.hosts(); !slices.Equal(got, []string{"api.openai.com"}) {
		t.Fatalf("hosts contacted %v, want only api.openai.com, the issuing provider's verify host", got)
	}
	rep := e.report("scan with verification", e.recordFile("json report", jsonReport))
	id := rep.Findings[e.finding(rep, key)].ID
	after := rec.connects()

	// 3. Offline commands and modes: no connection.
	for _, c := range []struct {
		extra []string
		args  []string
	}{
		{nil, []string{"scan", ".", "--history", "--no-verify", "--include-test-keys"}},
		{[]string{"TOKENHOUND_VERIFY=false"}, []string{"scan", ".", "--include-test-keys"}},
		{nil, []string{"report", "--from", jsonReport, "--format", "sarif"}},
		{nil, []string{"fix", id, "--from", jsonReport}},
		{nil, []string{"baseline", ".", "--include-test-keys"}},
	} {
		label := strings.Join(c.args[:2], " ") + " offline"
		if res := e.release(label, r.Dir, append(slices.Clone(net), c.extra...), c.args...); res.Code == 2 {
			t.Fatalf("%v: exit 2\n%s", c.args, res.Stderr)
		}
		if n := rec.connects() - after; n != 0 {
			t.Fatalf("%v opened %d connections (%v), want 0", c.args, n, rec.hosts())
		}
	}

	// The MCP server started with --no-verify.
	s, _ := mcpSession(e, r.Dir, e.with(net...), "--no-verify")
	if res := e.callTool(s, "scan", map[string]any{"history": true, "verify": true}); res.IsError {
		t.Fatalf("mcp scan: %s", text(res))
	}
	_ = s.Close()
	if n := rec.connects() - after; n != 0 {
		t.Fatalf("tokenhound mcp --no-verify opened %d connections, want 0", n)
	}

	// The Claude Code hook with verification off still blocks, offline.
	preTool, _ := installClaude(e, releaseBin, net)
	off := e.with(append(slices.Clone(net), "TOKENHOUND_VERIFY=false")...)
	hook := e.runHook("hook verification off", preTool, off, toolCall("Bash", map[string]any{"command": "export OPENAI_API_KEY=" + key}))
	var out struct {
		HookSpecificOutput struct {
			Decision string `json:"permissionDecision"`
		} `json:"hookSpecificOutput"`
	}
	if hook.Code != 0 || json.Unmarshal([]byte(hook.Stdout), &out) != nil || out.HookSpecificOutput.Decision != "deny" {
		t.Errorf("hook with verification off: exit %d stdout %q, want deny", hook.Code, hook.Stdout)
	}
	if n := rec.connects() - after; n != 0 {
		t.Fatalf("the Claude Code hook with verification off opened %d connections, want 0", n)
	}

	// Negative control: a host that is not a verify host is logged and refused.
	rec.probeDecoy(t)
}
