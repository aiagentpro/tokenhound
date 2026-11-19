//go:build e2e

package adoption_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/aiagentpro/tokenhound/internal/gitx/gitxtest"
	"github.com/aiagentpro/tokenhound/tools/testkeys/leakcheck"
)

const blockerAgents = "Agents keep writing keys into config"

// claudeSettings is a Claude Code user settings file before TokenHound is installed.
const claudeSettings = `{
  "hooks": {},
  "model": "opus"
}
`

// installClaude installs TokenHound's Claude Code hooks with bin into the test's home
// and returns the PreToolUse and SessionEnd commands Claude Code would run.
func installClaude(e *env, bin string, extra []string) (preTool, sessionEnd string) {
	t := e.t
	t.Helper()
	settings := write(t, e.home, ".claude/settings.json", claudeSettings)
	res := e.exec("install", e.home, e.with(extra...), "", bin, "hook", "install", "--claude-code")
	if res.Code != 0 || !strings.Contains(res.Stdout, "added the PreToolUse hook") || !strings.Contains(res.Stdout, "added the SessionEnd hook") {
		t.Fatalf("hook install --claude-code: exit %d\n%s%s", res.Code, res.Stdout, res.Stderr)
	}
	var s struct {
		Hooks map[string][]struct {
			Hooks []struct {
				Command string `json:"command"`
			} `json:"hooks"`
		} `json:"hooks"`
	}
	if err := json.Unmarshal(mustRead(t, settings), &s); err != nil {
		t.Fatalf("settings.json after install is not JSON: %v", err)
	}
	find := func(event, suffix string) string {
		for _, g := range s.Hooks[event] {
			for _, h := range g.Hooks {
				if strings.HasSuffix(h.Command, suffix) {
					return h.Command
				}
			}
		}
		t.Fatalf("no TokenHound %s hook in settings.json", event)
		return ""
	}
	return find("PreToolUse", " hook run --agent claude-code"), find("SessionEnd", " hook run --agent claude-code --event session-end")
}

// runHook runs an installed hook command the way Claude Code does (sh -c on POSIX, the
// program directly on Windows) with the hidden --include-test-keys, so the generated
// key is not suppressed as a test key.
func (e *env) runHook(label, command string, vars []string, payload any) gitxtest.Result {
	t := e.t
	t.Helper()
	b, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "windows" {
		prog, rest := splitProgram(command)
		return e.exec(label, e.home, vars, string(b), prog, append(strings.Fields(rest), "--include-test-keys")...)
	}
	return e.exec(label, e.home, vars, string(b), e.lookTool("sh"), "-c", command+" --include-test-keys")
}

// splitProgram splits a hook command into its program (unquoted) and the rest.
func splitProgram(command string) (prog, rest string) {
	if !strings.HasPrefix(command, `"`) {
		prog, rest, _ = strings.Cut(command, " ")
		return prog, rest
	}
	var b strings.Builder
	for i := 1; i < len(command); i++ {
		switch c := command[i]; c {
		case '\\':
			i++
			b.WriteByte(command[i])
		case '"':
			return b.String(), strings.TrimPrefix(command[i+1:], " ")
		default:
			b.WriteByte(c)
		}
	}
	return b.String(), ""
}

func toolCall(tool string, input map[string]any) map[string]any {
	return map[string]any{"session_id": "adoption", "hook_event_name": "PreToolUse", "tool_name": tool, "tool_input": input, "cwd": "."}
}

// TestAgentsClaudeCodePreToolHook: `tokenhound hook install --claude-code` installs a
// PreToolUse hook that denies a tool call carrying a live key (a curl in Bash, a key
// written to a file) before it runs, and lets clean calls through silently.
func TestAgentsClaudeCodePreToolHook(t *testing.T) {
	e := row(t, blockerAgents, "the Claude Code pre-tool hook blocks a live key")
	key := e.key("openai", 181)
	truth := e.truth(truthEntry{key: key, provider: "openai", status: "live", tier: "tier-2"})
	vars := []string{"TOKENHOUND_BENCH_TRUTH=" + truth}
	preTool, _ := installClaude(e, benchBin, vars)

	for _, c := range []struct {
		label string
		call  map[string]any
	}{
		{"bash curl", toolCall("Bash", map[string]any{"command": `curl -H "Authorization: Bearer ` + key + `" https://api.openai.com/v1/models`, "description": "list models"})},
		{"write file", toolCall("Write", map[string]any{"file_path": "config/app.env", "content": "OPENAI_API_KEY=" + key + "\n"})},
	} {
		res := e.runHook(c.label, preTool, e.with(vars...), c.call)
		var out struct {
			HookSpecificOutput struct {
				Decision string `json:"permissionDecision"`
				Reason   string `json:"permissionDecisionReason"`
			} `json:"hookSpecificOutput"`
		}
		if res.Code != 0 || json.Unmarshal([]byte(res.Stdout), &out) != nil {
			t.Fatalf("%s: exit %d stdout %q stderr %q", c.label, res.Code, res.Stdout, res.Stderr)
		}
		if out.HookSpecificOutput.Decision != "deny" || !strings.Contains(out.HookSpecificOutput.Reason, leakcheck.Redacted(key)) ||
			!strings.Contains(strings.ToLower(out.HookSpecificOutput.Reason), "live") {
			t.Errorf("%s: decision %q reason %q, want deny naming the live key in redacted form", c.label, out.HookSpecificOutput.Decision, out.HookSpecificOutput.Reason)
		}
	}
	res := e.runHook("clean", preTool, e.with(vars...), toolCall("Bash", map[string]any{"command": "ls -la"}))
	if res.Code != 0 || res.Stdout != "" {
		t.Errorf("clean call: exit %d stdout %q, want silent allow", res.Code, res.Stdout)
	}
}

// TestAgentsSessionEndScan: the SessionEnd hook scans Claude Code's settings and the
// session transcript when a session ends and reports a key the agent wrote there,
// once.
func TestAgentsSessionEndScan(t *testing.T) {
	e := row(t, blockerAgents, "a session-end scan reports keys the agent left in its files")
	key := e.key("anthropic", 191)
	truth := e.truth(truthEntry{key: key, provider: "anthropic", status: "live", tier: "tier-1"})
	vars := []string{"TOKENHOUND_BENCH_TRUTH=" + truth}
	_, sessionEnd := installClaude(e, benchBin, vars)
	transcript := write(t, e.home, ".claude/projects/-work-app/adoption.jsonl",
		`{"type":"user","message":{"role":"user","content":"hello"}}`+"\n"+
			`{"type":"assistant","message":{"role":"assistant","content":"export ANTHROPIC_API_KEY=`+key+`"}}`+"\n")
	payload := map[string]any{"session_id": "adoption", "transcript_path": transcript, "cwd": t.TempDir(),
		"hook_event_name": "SessionEnd", "reason": "prompt_input_exit"}

	res := e.runHook("session end", sessionEnd, e.with(vars...), payload)
	want := "TokenHound: 1 new live Anthropic key in ~/.claude/projects/-work-app/adoption.jsonl:2 (" + leakcheck.Redacted(key) + ")"
	if res.Code != 0 || res.Stdout != "" || !strings.HasPrefix(stripBanner(res.Stderr), want) {
		t.Fatalf("session end: exit %d stdout %q stderr %q, want a line starting %q", res.Code, res.Stdout, res.Stderr, want)
	}
	res = e.runHook("session end again", sessionEnd, e.with(vars...), payload)
	if res.Code != 0 || stripBanner(res.Stderr) != "" {
		t.Errorf("second session end: exit %d stderr %q, want nothing new to report", res.Code, res.Stderr)
	}
}

// mcpSession starts `tokenhound mcp` in dir over stdio with the official SDK client.
func mcpSession(e *env, dir string, vars []string, args ...string) (*mcp.ClientSession, *bytes.Buffer) {
	t := e.t
	t.Helper()
	cmd := exec.Command(releaseBin, append([]string{"mcp"}, args...)...)
	cmd.Dir = dir
	cmd.Env = vars
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)
	client := mcp.NewClient(&mcp.Implementation{Name: "adoption-suite", Version: "1.0.0"}, nil)
	s, err := client.Connect(ctx, &mcp.CommandTransport{Command: cmd}, nil)
	if err != nil {
		t.Fatalf("connect to tokenhound mcp: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s, &stderr
}

// callTool calls one MCP tool and records its text, structured and image content.
func (e *env) callTool(s *mcp.ClientSession, name string, args map[string]any) *mcp.CallToolResult {
	t := e.t
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	res, err := s.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("call %s: %v", name, err)
	}
	for i, c := range res.Content {
		switch v := c.(type) {
		case *mcp.TextContent:
			e.record("mcp "+name+" text "+string(rune('0'+i)), []byte(v.Text))
		case *mcp.ImageContent:
			e.record("mcp "+name+" image "+string(rune('0'+i)), v.Data)
		}
	}
	if res.StructuredContent != nil {
		b, _ := json.Marshal(res.StructuredContent)
		e.record("mcp "+name+" structured", b)
	}
	return res
}

func text(res *mcp.CallToolResult) string {
	var b strings.Builder
	for _, c := range res.Content {
		if v, ok := c.(*mcp.TextContent); ok {
			b.WriteString(v.Text)
		}
	}
	return b.String()
}

// TestAgentsMCPServer: `tokenhound mcp` serves the four tools over stdio to any MCP
// client; a scan finds the keys in the client's root and every result (text,
// structured, the report and the card) carries only redacted keys.
func TestAgentsMCPServer(t *testing.T) {
	e := row(t, blockerAgents, "the MCP server lets an agent scan without seeing a key")
	key := e.key("openai", 201)
	r := e.repo()
	r.Write("app.env", "OPENAI_API_KEY="+key+"\n")
	s, stderr := mcpSession(e, r.Dir, e.vars, "--no-verify")

	tools, err := s.ListTools(context.Background(), &mcp.ListToolsParams{})
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tl := range tools.Tools {
		names = append(names, tl.Name)
		if !strings.Contains(tl.Description, "never contain a full key") {
			t.Errorf("tool %s description does not promise redaction: %q", tl.Name, tl.Description)
		}
	}
	slices.Sort(names)
	if want := []string{"fix_plan", "report", "scan", "verify_status"}; !slices.Equal(names, want) {
		t.Fatalf("tools %v, want %v", names, want)
	}

	res := e.callTool(s, "scan", map[string]any{})
	if res.IsError {
		t.Fatalf("scan: %s", text(res))
	}
	// The MCP server cannot include generated test keys: the key is found and counted
	// as suppressed (a real key would be listed).
	var counts struct {
		Suppressed int    `json:"suppressed"`
		Headline   string `json:"headline"`
	}
	b, _ := json.Marshal(res.StructuredContent)
	if err := json.Unmarshal(b, &counts); err != nil || counts.Suppressed != 1 || counts.Headline == "" {
		t.Errorf("scan structured result %s, want a headline and the key counted as suppressed", b)
	}
	rep := e.callTool(s, "report", map[string]any{"format": "json"})
	report := e.report("mcp report", []byte(text(rep)))
	f := report.Findings[e.finding(report, key)]
	if fp := e.callTool(s, "fix_plan", map[string]any{"id": f.ID}); fp.IsError || !strings.Contains(text(fp), "Revoke") {
		t.Errorf("fix_plan %s: %q", f.ID, text(fp))
	}
	if card := e.callTool(s, "report", map[string]any{"format": "card"}); card.IsError {
		t.Errorf("report card: %s", text(card))
	}
	e.callTool(s, "verify_status", map[string]any{})
	_ = s.Close()
	e.record("mcp stderr", stderr.Bytes())
}

// TestAgentsSkill: every command the shipped agent skill tells an agent to run works
// against the binary (no usage error, JSON where it asks for JSON), and every MCP tool
// it names is served.
func TestAgentsSkill(t *testing.T) {
	e := row(t, blockerAgents, "the agent skill's commands and tools work as written")
	key := e.key("openai", 211)
	r := e.repo()
	r.Write("app.env", "OPENAI_API_KEY="+key+"\n")
	skill := string(mustRead(t, filepath.Join(repoRoot, "skills", "tokenhound", "SKILL.md")))

	var commands []string
	inFence := false
	sc := bufio.NewScanner(strings.NewReader(skill))
	for sc.Scan() {
		l := strings.TrimSpace(sc.Text())
		if strings.HasPrefix(l, "```") {
			inFence = !inFence && slices.Contains([]string{"```sh", "```bash", "```shell"}, l)
			continue
		}
		if inFence && strings.HasPrefix(l, "tokenhound ") {
			commands = append(commands, l)
		}
	}
	if len(commands) == 0 {
		t.Fatal("the skill names no tokenhound command in a shell block")
	}
	res := e.release("scan for id", r.Dir, nil, "scan", ".", "--no-verify", "--include-test-keys", "--format", "json")
	id := e.report("scan for id", []byte(res.Stdout)).Findings[0].ID
	for _, c := range commands {
		words := strings.Fields(c)[1:]
		for i, w := range words {
			switch w {
			case "<path>":
				words[i] = "."
			case "<id>":
				words[i] = id
			}
		}
		// The agent runs them as written; the suite adds only the test-key and offline flags.
		res := e.release("skill: "+c, r.Dir, nil, append(words, "--no-verify", "--include-test-keys")...)
		if res.Code != 0 && res.Code != 1 {
			t.Errorf("skill command %q: exit %d\n%s", c, res.Code, res.Stderr)
			continue
		}
		if strings.Contains(c, "--format json") && !json.Valid([]byte(res.Stdout)) {
			t.Errorf("skill command %q: stdout is not JSON", c)
		}
	}

	s, _ := mcpSession(e, r.Dir, e.vars, "--no-verify")
	tools, err := s.ListTools(context.Background(), &mcp.ListToolsParams{})
	if err != nil {
		t.Fatal(err)
	}
	served := map[string]bool{}
	for _, tl := range tools.Tools {
		served[tl.Name] = true
	}
	for _, name := range []string{"scan", "verify_status", "fix_plan", "report"} {
		if !strings.Contains(skill, "`"+name+"`") {
			t.Errorf("the skill does not name the MCP tool %s", name)
		}
		if !served[name] {
			t.Errorf("the skill names MCP tool %s, which the server does not serve", name)
		}
	}
	if !strings.Contains(skill, "`tokenhound hook install --claude-code`") {
		t.Error("the skill no longer offers the Claude Code hook install")
	}
	_ = os.Remove(filepath.Join(r.Dir, "tokenhound.json"))
}
