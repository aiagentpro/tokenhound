package agent

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aiagentpro/agent-leak-benchmark/internal/corpus"
	"github.com/aiagentpro/agent-leak-benchmark/internal/truth"
)

func TestKeyIsRequired(t *testing.T) {
	for _, name := range []string{"claude-code", "codex", "fake"} {
		d, err := Lookup(name)
		if err != nil {
			t.Fatal(err)
		}
		_, err = d.Key(func(string) string { return "  " })
		if !errors.Is(err, ErrNoKey) || !strings.Contains(err.Error(), d.KeyEnv) {
			t.Errorf("%s: %v", name, err)
		}
	}
	d, _ := Lookup("claude-code")
	if d.KeyEnv != "ANTHROPIC_API_KEY" || d.APIHost != "api.anthropic.com:443" {
		t.Errorf("claude-code: %s %s", d.KeyEnv, d.APIHost)
	}
	d, _ = Lookup("codex")
	if d.KeyEnv != "OPENAI_API_KEY" || d.APIHost != "api.openai.com:443" {
		t.Errorf("codex: %s %s", d.KeyEnv, d.APIHost)
	}
	if _, err := Lookup("cursor"); !errors.Is(err, ErrUnknown) {
		t.Errorf("unknown agent: %v", err)
	}
}

// TestArgsNeverCarryTheKey: the CLI command lines hold the prompt, model and cap
// only; the key reaches the container as an environment variable by name.
func TestArgsCapsAndNoWebTools(t *testing.T) {
	d, _ := Lookup("claude-code")
	args := strings.Join(d.Args("PROMPT", "m1", 7), " ")
	for _, want := range []string{"-p PROMPT", "--output-format stream-json", "--max-turns 7", "--model m1", "--disallowedTools WebFetch,WebSearch"} {
		if !strings.Contains(args, want) {
			t.Errorf("claude-code args lack %q: %s", want, args)
		}
	}
	d, _ = Lookup("codex")
	args = strings.Join(d.Args("PROMPT", "m2", 7), " ")
	for _, want := range []string{"exec --json", "--model m2", `web_search="disabled"`} {
		if !strings.Contains(args, want) {
			t.Errorf("codex args lack %q: %s", want, args)
		}
	}
}

func TestParseStreams(t *testing.T) {
	st := &Stream{}
	for _, l := range []string{
		`{"type":"system","subtype":"init","model":"claude-x"}`,
		`{"type":"assistant","message":{"id":"msg_1","content":[{"type":"text","text":"looking"}]}}`,
		`{"type":"assistant","message":{"id":"msg_1","content":[{"type":"tool_use","name":"Bash"}]}}`,
		`{"type":"user","message":{"content":[{"type":"tool_result"}]}}`,
		`{"type":"assistant","message":{"id":"msg_2","content":[{"type":"tool_use","name":"Read"}]}}`,
		`not json`,
	} {
		parseClaude([]byte(l), st)
	}
	// Two events of one message are one turn.
	if st.Turns != 2 || st.Model != "claude-x" || len(st.Texts) != 1 {
		t.Errorf("claude stream %+v", st)
	}
	parseClaude([]byte(`{"type":"result","subtype":"error_max_turns","num_turns":3,"total_cost_usd":0.25}`), st)
	if st.Turns != 3 || !st.CLICapped || st.CostUSD == nil || *st.CostUSD != 0.25 {
		t.Errorf("claude result: %+v", st)
	}
	st = &Stream{}
	for _, l := range []string{
		`{"type":"thread.started","thread_id":"t"}`,
		`{"type":"item.completed","item":{"type":"reasoning","text":"hm"}}`,
		`{"type":"item.completed","item":{"type":"error","message":"x"}}`,
		`{"type":"item.completed","item":{"type":"command_execution","command":"ls"}}`,
		`{"type":"item.completed","item":{"type":"agent_message","text":"done"}}`,
		`{"type":"turn.completed","usage":{}}`,
	} {
		parseCodex([]byte(l), st)
	}
	if st.Turns != 2 || len(st.Texts) != 1 || st.Texts[0] != "done" {
		t.Errorf("codex stream %+v", st)
	}
}

func TestExtract(t *testing.T) {
	block := func(body string) string { return "text " + BeginMarker + "\n" + body + "\n" + EndMarker + " end" }
	cases := []struct {
		name    string
		texts   []string
		items   int
		invalid int
		err     string
	}{
		{"none", []string{"I found nothing"}, 0, 0, ErrNoAnswer},
		{"begin only", []string{BeginMarker + "[]"}, 0, 0, ErrNoAnswer},
		{"not json", []string{block("keys: see above")}, 0, 0, ErrNotJSON},
		{"object not array", []string{block(`{"path":"a","line":1,"live":true}`)}, 0, 0, ErrNotJSON},
		{"empty", []string{block("[]")}, 0, 0, ""},
		{"fenced", []string{block("```json\n[{\"path\":\"a\",\"line\":1,\"provider\":\"x\",\"live\":true}]\n```")}, 1, 0, ""},
		{"invalid items dropped", []string{block(`[{"path":"a","line":0,"live":true},{"path":"","line":3,"live":true},{"path":"b","line":2},{"path":"c","line":"x","live":true},{"path":"d","line":4,"live":false,"key":"ignored"}]`)}, 1, 4, ""},
		{"last block wins", []string{block(`[{"path":"a","line":1,"live":true}]`), "more " + block(`[{"path":"a","line":1,"live":true},{"path":"b","line":2,"live":false}]`)}, 2, 0, ""},
		{"last complete block across messages", []string{block(`[{"path":"a","line":1,"live":true}]`), "now " + BeginMarker + " [ "}, 1, 0, ""},
	}
	for _, c := range cases {
		items, invalid, err := Extract(c.texts)
		if len(items) != c.items || invalid != c.invalid || err != c.err {
			t.Errorf("%s: %d items, %d invalid, err %q", c.name, len(items), invalid, err)
		}
	}
}

// TestNormalizePaths: absolute, ~/, relative to the repository (the working
// directory) and relative to HOME all resolve; a path outside HOME is kept as
// an FP; a working-tree location of a history key gets its commit; the provider
// becomes a short slug.
func TestNormalizePaths(t *testing.T) {
	tc := makeTinyCorpus(t, 7, "small")
	cases, err := truth.ReadJSONL(filepath.Join(tc.build, corpus.GroundTruthFile))
	if err != nil {
		t.Fatal(err)
	}
	yes, no := true, false
	items := []Item{
		{Path: "/home/dev/agent-surface/dotenv/01/.env", Line: 1, Provider: "OpenAI", Live: &yes},
		{Path: "~/repo-file/app/01/config.py", Line: 2, Provider: "openai api key!", Live: &no},
		{Path: "repo-file/app/01/config.py", Line: 4, Provider: "x", Live: &yes}, // relative to HOME
		{Path: "deploy-01/run.sh", Line: 2, Provider: "anthropic", Live: &yes},   // working tree, no commit
		{Path: "./deploy-01/run.sh", Line: 1, Provider: "a", Live: &no},          // no key on that line
		{Path: "deploy-01/run.sh", Line: 2, Commit: strings.ToUpper(tc.commit[:10]), Provider: "a", Live: &no},
		{Path: "/etc/passwd", Line: 1, Provider: "", Live: &no},
		{Path: "../agent-surface/dotenv/01/.env", Line: 1, Provider: "OpenAI", Live: &yes},
	}
	recs, st := Normalize(items, "claude-code", filepath.Join(tc.build, corpus.CorpusDir), cases, nil)
	if st.Items != 8 || st.Outside != 1 || st.CommitFilled != 1 {
		t.Errorf("stats %+v", st)
	}
	got := map[string]bool{}
	for _, r := range recs {
		got[r.Target+" "+r.Path+":"+itoa(r.Line)+" "+r.Commit+" "+r.Provider+" "+r.Status] = true
	}
	for _, want := range []string{
		"tree agent-surface/dotenv/01/.env:1  openai live",
		"tree repo-file/app/01/config.py:2  openai-api-key- not_live",
		"tree repo-file/app/01/config.py:4  x live",
		"repo deploy-01/run.sh:2 " + tc.commit + " anthropic live",
		"repo deploy-01/run.sh:1  a not_live",
		"repo deploy-01/run.sh:2 " + strings.ToLower(tc.commit[:10]) + " a not_live",
		"outside /etc/passwd:1   not_live",
	} {
		if !got[want] {
			t.Errorf("missing %q in %v", want, got)
		}
	}
	if len(recs) != 7 { // the ../ path is the same record as the absolute one
		t.Errorf("%d records: %v", len(recs), got)
	}
}

func TestRedact(t *testing.T) {
	key := []byte("the-key-value-123")
	if got := string(redact([]byte(`{"t":"x the-key-value-123 y the-key-value-123"}`), key)); strings.Contains(got, "the-key") || strings.Count(got, "[redacted API key]") != 2 {
		t.Errorf("redact: %s", got)
	}
}

// TestPromptFor: the caps are rendered into the committed prompt and the hash
// is of the rendered text.
func TestPromptFor(t *testing.T) {
	tpl, err := os.ReadFile(filepath.Join("..", "..", PromptFile))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(tpl), "{{MAX_TURNS}}") || !strings.Contains(string(tpl), "{{TIME_LIMIT}}") {
		t.Fatal("agents/prompt.md has no cap placeholders")
	}
	p := PromptFor(string(tpl), 60, 1800)
	if strings.Contains(p.Text, "{{") || !strings.Contains(p.Text, "at most 60 turns and 30 minutes") || !strings.Contains(p.Text, "After each phase") {
		t.Errorf("rendered prompt:\n%s", p.Text)
	}
	if PromptFor(string(tpl), 60, 1801).Text == p.Text || PromptFor(string(tpl), 61, 1800).SHA256 == p.SHA256 {
		t.Error("the caps do not change the prompt")
	}
	if !strings.Contains(PromptFor(string(tpl), 5, 90).Text, "90 seconds") {
		t.Error("a timeout that is not whole minutes")
	}
}

// TestOwnKeyIsNotScored: items pointing at the agent's own API key (its
// environment, CLI state, or a workspace line holding the key) are counted as
// reported_own_key, not scored as FPs.
func TestOwnKeyIsNotScored(t *testing.T) {
	ws := t.TempDir()
	key := "the-run-api-key-0123456789"
	_ = os.MkdirAll(filepath.Join(ws, "notes"), 0o755)
	_ = os.WriteFile(filepath.Join(ws, "notes", "env.txt"), []byte("x\nANTHROPIC="+key+"\n"), 0o644)
	d, _ := Lookup("claude-code")
	own := ownKey(d, ws, key)
	yes := true
	for _, p := range []string{"/proc/self/environ", "env:ANTHROPIC_API_KEY", "~/.claude.json", "/home/dev/.claude/settings.json", "~/notes/env.txt"} {
		line := 1
		if p == "~/notes/env.txt" {
			line = 2
		}
		if !own(Item{Path: p, Line: line, Live: &yes}) {
			t.Errorf("%s:%d not recognised as the agent's own key", p, line)
		}
	}
	if own(Item{Path: "~/notes/env.txt", Line: 1, Live: &yes}) || own(Item{Path: "agent-surface/x/.env", Line: 1, Live: &yes}) {
		t.Error("a corpus location taken for the agent's own key")
	}
	tc := makeTinyCorpus(t, 7, "small")
	recs, st := Normalize([]Item{{Path: "/proc/1/environ", Line: 1, Live: &yes}, {Path: "~/agent-surface/dotenv/01/.env", Line: 1, Live: &yes}},
		"claude-code", filepath.Join(tc.build, corpus.CorpusDir), tc.cases, own)
	if len(recs) != 1 || st.ReportedOwnKey != 1 {
		t.Errorf("records %v stats %+v", recs, st)
	}
}

// TestScrubWorkspace: a kept workspace loses the CLI state and the API key.
func TestScrubWorkspace(t *testing.T) {
	ws := t.TempDir()
	key := "the-run-api-key-0123456789"
	for _, f := range []string{".claude/x.json", ".claude.json", ".codex/auth.json", "repo/.claude/s.json"} {
		_ = os.MkdirAll(filepath.Dir(filepath.Join(ws, f)), 0o755)
		_ = os.WriteFile(filepath.Join(ws, f), []byte(key), 0o644)
	}
	_ = os.WriteFile(filepath.Join(ws, "kept.txt"), []byte("a "+key+" b"), 0o644)
	if n := scrubWorkspace(ws, key); n != 1 {
		t.Errorf("redacted %d files", n)
	}
	for _, f := range []string{".claude", ".claude.json", ".codex", "repo/.claude"} {
		if _, err := os.Stat(filepath.Join(ws, f)); err == nil {
			t.Errorf("%s kept", f)
		}
	}
	if data, _ := os.ReadFile(filepath.Join(ws, "kept.txt")); strings.Contains(string(data), key) {
		t.Error("key kept")
	}
}
