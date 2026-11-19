//go:build e2e

package adoption_test

import (
	"strings"
	"testing"
	"time"
)

const blockerWorkTree = "It only scans the working tree"

// noVerify are the scan flags of the source tests: verification is not what they
// prove, so they stay offline.
var noVerify = []string{"--no-verify", "--include-test-keys", "--format", "json"}

// TestBeyondWorkTreeStaged: `scan --staged` reads what the next commit adds, so a key
// that exists only in the index is found.
func TestBeyondWorkTreeStaged(t *testing.T) {
	e := row(t, blockerWorkTree, "staged files are scanned")
	key := e.key("openai", 71)
	r := e.repo()
	r.Write("app.env", "OPENAI_API_KEY="+key+"\n")
	r.Stage("app.env")
	r.Write("app.env", "OPENAI_API_KEY=\n") // the working tree no longer holds it

	res := e.release("staged", r.Dir, nil, append([]string{"scan", "--staged"}, noVerify...)...)
	if res.Code != 0 {
		t.Fatalf("exit %d\n%s", res.Code, res.Stderr)
	}
	rep := e.report("staged", []byte(res.Stdout))
	f := rep.Findings[e.finding(rep, key)]
	if len(f.Locations) == 0 || f.Locations[0].Kind != "staged" || f.Locations[0].Path != "app.env" {
		t.Errorf("index-only key: locations %+v, want a staged location in app.env", f.Locations)
	}
}

// TestBeyondWorkTreeHistoryAllBranches: `scan --history` reads every commit of every
// branch, so a key added and removed on a branch that was never merged is found with
// its commit, author and date.
func TestBeyondWorkTreeHistoryAllBranches(t *testing.T) {
	e := row(t, blockerWorkTree, "full git history on all branches is scanned")
	key := e.key("anthropic", 81)
	r := e.repo()
	r.Git("checkout", "-q", "-b", "experiment")
	r.Write("scratch/agent.env", "ANTHROPIC_API_KEY="+key+"\n")
	added := r.Commit("try the agent", "Ann Lee", day0.Add(24*time.Hour))
	r.Remove("scratch/agent.env")
	r.Commit("clean up", "Ann Lee", day0.Add(48*time.Hour))
	r.Git("checkout", "-q", "main")

	res := e.release("tree only", r.Dir, nil, append([]string{"scan", "."}, noVerify...)...)
	if rep := e.report("tree only", []byte(res.Stdout)); len(rep.Findings) != 0 {
		t.Fatalf("the working tree of main holds no key, but the scan found %d", len(rep.Findings))
	}
	res = e.release("history", r.Dir, nil, append([]string{"scan", ".", "--history"}, noVerify...)...)
	if res.Code != 0 {
		t.Fatalf("exit %d\n%s", res.Code, res.Stderr)
	}
	rep := e.report("history", []byte(res.Stdout))
	f := rep.Findings[e.finding(rep, key)]
	if f.FirstSeen == nil || f.FirstSeen.Commit != added || f.FirstSeen.Author != "Ann Lee" || !strings.HasPrefix(f.FirstSeen.Date, "2026-11-02") {
		t.Errorf("first_seen %+v, want commit %s by Ann Lee on 2026-11-02", f.FirstSeen, added)
	}
	if len(f.Locations) == 0 || f.Locations[0].Kind != "commit" || f.Locations[0].Path != "scratch/agent.env" {
		t.Errorf("locations %+v, want a commit location in scratch/agent.env", f.Locations)
	}
}

// TestBeyondWorkTreeSince: `scan --since <ref>` reads only the history after a tag,
// so a pull request scan sees what it adds.
func TestBeyondWorkTreeSince(t *testing.T) {
	e := row(t, blockerWorkTree, "--since <commit> limits history to what came after")
	before := e.key("openai", 91)
	after := e.key("mistral", 92)
	r := e.repo()
	r.Write("a.env", "OPENAI_API_KEY="+before+"\n")
	r.Commit("old key", "Test Author", day0)
	r.Remove("a.env")
	r.Commit("remove old key", "Test Author", day0)
	r.Git("tag", "v1.0.0")
	r.Write("b.env", "MISTRAL_API_KEY="+after+"\n")
	r.Commit("new key", "Test Author", day0.Add(time.Hour))
	r.Remove("b.env")
	r.Commit("remove new key", "Test Author", day0.Add(2*time.Hour))

	res := e.release("since", r.Dir, nil, append([]string{"scan", ".", "--since", "v1.0.0"}, noVerify...)...)
	if res.Code != 0 {
		t.Fatalf("exit %d\n%s", res.Code, res.Stderr)
	}
	rep := e.report("since", []byte(res.Stdout))
	if len(rep.Findings) != 1 {
		t.Fatalf("--since v1.0.0 found %d findings, want only the key added after the tag", len(rep.Findings))
	}
	e.finding(rep, after)
}

// TestBeyondWorkTreeNotebooks: Jupyter notebooks are parsed, so a key printed in a
// cell output is found and located by cell.
func TestBeyondWorkTreeNotebooks(t *testing.T) {
	e := row(t, blockerWorkTree, "notebooks are scanned by cell")
	key := e.key("openai", 101)
	r := e.repo()
	r.Write("analysis.ipynb", `{"cells":[`+
		`{"cell_type":"markdown","metadata":{},"source":["# Usage report"]},`+
		`{"cell_type":"code","execution_count":1,"metadata":{},"outputs":[{"name":"stdout","output_type":"stream","text":["using `+key+`\n"]}],"source":["print(client.api_key)"]}`+
		`],"metadata":{},"nbformat":4,"nbformat_minor":5}`)

	res := e.release("notebook", r.Dir, nil, append([]string{"scan", "."}, noVerify...)...)
	if res.Code != 0 {
		t.Fatalf("exit %d\n%s", res.Code, res.Stderr)
	}
	rep := e.report("notebook", []byte(res.Stdout))
	f := rep.Findings[e.finding(rep, key)]
	if len(f.Locations) == 0 || f.Locations[0].Kind != "notebook" || f.Locations[0].Path != "analysis.ipynb" || f.Locations[0].Cell != 2 {
		t.Errorf("locations %+v, want a notebook location in analysis.ipynb cell 2", f.Locations)
	}
}

// TestBeyondWorkTreeAgentSurfaces: `tokenhound agents` reads the coding agents' own
// files in the home directory (Claude Code, Codex), where keys pasted into MCP server
// configs end up.
func TestBeyondWorkTreeAgentSurfaces(t *testing.T) {
	e := row(t, blockerWorkTree, "agent surfaces in the home directory are scanned")
	claude := e.key("anthropic", 111)
	codex := e.key("openai", 112)
	write(t, e.home, ".claude.json", `{"mcpServers":{"search":{"command":"npx","env":{"ANTHROPIC_API_KEY":"`+claude+`"}}}}`)
	write(t, e.home, ".codex/config.toml", "[mcp_servers.search]\ncommand = \"npx\"\nenv = { OPENAI_API_KEY = \""+codex+"\" }\n")

	res := e.release("agents", e.home, nil, append([]string{"agents"}, noVerify...)...)
	if res.Code != 0 {
		t.Fatalf("exit %d\n%s", res.Code, res.Stderr)
	}
	rep := e.report("agents", []byte(res.Stdout))
	for _, c := range []struct{ key, path, surface string }{{claude, "~/.claude.json", "claude-code"}, {codex, "~/.codex/config.toml", "codex"}} {
		f := rep.Findings[e.finding(rep, c.key)]
		l := f.Locations[0]
		if l.Kind != "surface" || l.Path != c.path || l.Surface != c.surface || l.Target.Kind != "machine" {
			t.Errorf("%s: location %+v, want surface %s at %s on the machine target", c.surface, l, c.surface, c.path)
		}
	}
}
