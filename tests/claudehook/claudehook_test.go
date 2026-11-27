// Package claudehook_test is the end-to-end suite of the Claude Code hook installer:
// the built tokenhound binary installs its PreToolUse hook into a temporary HOME, the
// installed command answers a Claude Code payload, and uninstall gives the settings
// file back byte for byte. No provider is called (TOKENHOUND_VERIFY=false).
package claudehook_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/aiagentpro/tokenhound/internal/gitx/gitxtest"
	"github.com/aiagentpro/tokenhound/internal/registry"
	"github.com/aiagentpro/tokenhound/tools/testkeys/keygen"
	"github.com/aiagentpro/tokenhound/tools/testkeys/leakcheck"
)

// hookArgs are the arguments TokenHound's PreToolUse hook command ends with.
const hookArgs = " hook run --agent claude-code"

// settings is the user's settings file before install, in Claude Code's own layout.
const settings = `{
  "env": {
    "DISABLE_TELEMETRY": "1"
  },
  "hooks": {
    "PreToolUse": [
      {
        "matcher": "Bash",
        "hooks": [
          {
            "type": "command",
            "command": "true"
          }
        ]
      }
    ]
  },
  "model": "opus"
}
`

func build(t *testing.T) string {
	t.Helper()
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("go is not on PATH to build the binary")
	}
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	name := "tokenhound"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	bin := filepath.Join(t.TempDir(), "bin", name)
	if r := gitxtest.Exec(t, root, nil, "", goBin, "build", "-o", bin, "./cmd/tokenhound"); r.Code != 0 {
		t.Fatalf("go build: %s", r.Stderr)
	}
	return bin
}

// homeEnv is the process environment with every home and config variable pointed
// at home, and verification off.
func homeEnv(home string) []string {
	var env []string
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		switch strings.ToUpper(name) {
		case "HOME", "USERPROFILE", "XDG_CONFIG_HOME", "APPDATA", "LOCALAPPDATA", "TOKENHOUND_VERIFY", "CLAUDE_CONFIG_DIR":
			continue
		}
		env = append(env, kv)
	}
	return append(env, "HOME="+home, "USERPROFILE="+home,
		"XDG_CONFIG_HOME="+filepath.Join(home, ".config"),
		"APPDATA="+filepath.Join(home, "AppData", "Roaming"),
		"LOCALAPPDATA="+filepath.Join(home, "AppData", "Local"),
		"TOKENHOUND_VERIFY=false")
}

// installedCommand reads the command of TokenHound's PreToolUse hook.
func installedCommand(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var s struct {
		Hooks map[string][]struct {
			Matcher string `json:"matcher"`
			Hooks   []struct {
				Type    string `json:"type"`
				Command string `json:"command"`
			} `json:"hooks"`
		} `json:"hooks"`
	}
	if err := json.Unmarshal(data, &s); err != nil {
		t.Fatalf("settings.json is not valid JSON: %v", err)
	}
	for _, g := range s.Hooks["PreToolUse"] {
		for _, h := range g.Hooks {
			if strings.HasSuffix(h.Command, hookArgs) {
				if g.Matcher != "Bash|Write|Edit|MultiEdit|NotebookEdit|mcp__.*" || h.Type != "command" {
					t.Errorf("group matcher %q type %q", g.Matcher, h.Type)
				}
				return h.Command
			}
		}
	}
	t.Fatalf("no TokenHound hook in\n%s", data)
	return ""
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

// runHook runs the installed command the way Claude Code does (through sh on POSIX,
// directly on Windows) with the hidden --include-test-keys, so the generated key is
// not suppressed as a test key.
func runHook(t *testing.T, command string, env []string, payload string) gitxtest.Result {
	t.Helper()
	if runtime.GOOS == "windows" {
		prog, rest := splitProgram(command)
		return gitxtest.Exec(t, t.TempDir(), env, payload, prog, append(strings.Fields(rest), "--include-test-keys")...)
	}
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("sh is not installed")
	}
	return gitxtest.Exec(t, t.TempDir(), env, payload, sh, "-c", command+" --include-test-keys")
}

func TestClaudeHookEndToEnd(t *testing.T) {
	bin := build(t)
	reg, _, err := registry.Default()
	if err != nil {
		t.Fatal(err)
	}
	key, err := keygen.Key(reg, "openai", 61)
	if err != nil {
		t.Fatal(err)
	}
	oauth, err := keygen.Key(reg, "anthropic.oauth-token", 62)
	if err != nil {
		t.Fatal(err)
	}
	session, err := keygen.Key(reg, "anthropic.session-key", 63)
	if err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	env := homeEnv(home)
	path := filepath.Join(home, ".claude", "settings.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(settings), 0o600); err != nil {
		t.Fatal(err)
	}
	outputs := map[string]string{}
	record := func(label string, r gitxtest.Result) {
		outputs[label+" stdout"] = r.Stdout
		outputs[label+" stderr"] = r.Stderr
	}
	tokenhound := func(label string, args ...string) gitxtest.Result {
		r := gitxtest.Exec(t, home, env, "", bin, args...)
		record(label, r)
		return r
	}

	r := tokenhound("install", "hook", "install", "--claude-code")
	want := "Updated ~/.claude/settings.json: added the PreToolUse hook that checks Bash, Write, Edit, MultiEdit, NotebookEdit and MCP calls for AI keys; " +
		"added the SessionEnd hook that scans Claude Code settings and this session's transcript for new AI keys when a session ends.\n" +
		"Undo: tokenhound hook uninstall --claude-code\n"
	if r.Code != 0 || r.Stdout != want || r.Stderr != "" {
		t.Fatalf("install: code %d stdout %q stderr %q", r.Code, r.Stdout, r.Stderr)
	}
	command := installedCommand(t, path)
	prog, _ := splitProgram(command)
	wantProg, err := filepath.EvalSymlinks(bin)
	if err != nil {
		t.Fatal(err)
	}
	if gotProg, err := filepath.EvalSymlinks(prog); err != nil || gotProg != wantProg {
		t.Errorf("hook program %q, want the built binary %q", prog, wantProg)
	}
	installed, _ := os.ReadFile(path)
	r = tokenhound("reinstall", "hook", "install", "--claude-code")
	if again, _ := os.ReadFile(path); r.Code != 0 || !strings.HasPrefix(r.Stdout, "Already installed: ") || string(again) != string(installed) {
		t.Errorf("reinstall: code %d stdout %q", r.Code, r.Stdout)
	}

	payload := func(cmd string) string {
		b, err := json.Marshal(map[string]any{
			"session_id": "e2e", "hook_event_name": "PreToolUse", "tool_name": "Bash",
			"tool_input": map[string]any{"command": cmd, "description": "call the API"},
		})
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	r = runHook(t, command, env, payload(`curl -H "Authorization: Bearer `+key+`" https://api.openai.com/v1/models`))
	record("hook block", r)
	if r.Code != 0 || !strings.Contains(r.Stdout, `"permissionDecision":"deny"`) || !strings.Contains(r.Stdout, leakcheck.Redacted(key)) {
		t.Errorf("hook block: code %d stdout %q stderr %q", r.Code, r.Stdout, r.Stderr)
	}
	// Story 4.25: a Claude Code OAuth token is a high-confidence Anthropic finding, so
	// the hook denies it with verification off (detect only, never verified).
	r = runHook(t, command, env, payload(`CLAUDE_CODE_OAUTH_TOKEN=`+oauth+` claude -p "summarise the diff"`))
	record("hook block oauth", r)
	if r.Code != 0 || !strings.Contains(r.Stdout, `"permissionDecision":"deny"`) || !strings.Contains(r.Stdout, leakcheck.Redacted(oauth)) ||
		!strings.Contains(r.Stdout, "contains an unverified Anthropic key") ||
		!strings.Contains(r.Stdout, "Use $CLAUDE_CODE_OAUTH_TOKEN instead") || strings.Contains(r.Stdout, "ANTHROPIC_API_KEY") {
		t.Errorf("hook block oauth: code %d stdout %q stderr %q", r.Code, r.Stdout, r.Stderr)
	}
	// A Claude session key is denied too, and the message suggests no variable: a
	// browser session key belongs in none.
	r = runHook(t, command, env, payload(`curl -H "Cookie: sessionKey=`+session+`" https://claude.ai/`))
	record("hook block session", r)
	if r.Code != 0 || !strings.Contains(r.Stdout, `"permissionDecision":"deny"`) || !strings.Contains(r.Stdout, leakcheck.Redacted(session)) ||
		!strings.Contains(r.Stdout, "Remove it and keep the key out of commands, files and chats.") ||
		strings.Contains(r.Stdout, "Use $") || strings.Contains(r.Stdout, "environment variable") {
		t.Errorf("hook block session: code %d stdout %q stderr %q", r.Code, r.Stdout, r.Stderr)
	}
	r = runHook(t, command, env, payload("ls -la"))
	record("hook clean", r)
	if r.Code != 0 || r.Stdout != "" {
		t.Errorf("hook clean: code %d stdout %q stderr %q", r.Code, r.Stdout, r.Stderr)
	}

	r = tokenhound("uninstall", "hook", "uninstall", "--claude-code")
	if r.Code != 0 || r.Stdout != "Removed the TokenHound PreToolUse hook from ~/.claude/settings.json.\n"+
		"Removed the TokenHound SessionEnd hook from ~/.claude/settings.json.\n" {
		t.Errorf("uninstall: code %d stdout %q", r.Code, r.Stdout)
	}
	if got, _ := os.ReadFile(path); string(got) != settings {
		t.Errorf("uninstall did not restore the file\n%s", got)
	}
	r = tokenhound("uninstall twice", "hook", "uninstall", "--claude-code")
	if r.Code != 0 || r.Stdout != "Not installed: no TokenHound hook in ~/.claude/settings.json.\n" {
		t.Errorf("uninstall twice: code %d stdout %q", r.Code, r.Stdout)
	}

	// No Claude Code in an empty home: exit 2, nothing written.
	empty := t.TempDir()
	r = gitxtest.Exec(t, empty, homeEnv(empty), "", bin, "hook", "install", "--claude-code")
	record("not found", r)
	if r.Code != 2 || r.Stderr != "Claude Code not found: no hook installed.\n" {
		t.Errorf("not found: code %d stderr %q", r.Code, r.Stderr)
	}
	if _, err := os.Stat(filepath.Join(empty, ".claude")); !os.IsNotExist(err) {
		t.Error("not found created ~/.claude")
	}

	keys := leakcheck.Keys(key, oauth, session)
	for label, out := range outputs {
		for _, h := range leakcheck.CheckOutput("claudehook", label, []byte(out), keys) {
			t.Errorf("%s", h)
		}
	}
}
