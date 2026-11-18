package claudehook_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/aiagentpro/tokenhound/internal/gitx/gitxtest"
	"github.com/aiagentpro/tokenhound/internal/registry"
	"github.com/aiagentpro/tokenhound/tools/testkeys/keygen"
	"github.com/aiagentpro/tokenhound/tools/testkeys/leakcheck"
)

// sessionArgs are the arguments TokenHound's SessionEnd hook command ends with.
const sessionArgs = " hook run --agent claude-code --event session-end"

// sessionCommand reads the command of TokenHound's SessionEnd hook and checks its
// group has no matcher and its hook a 10 second timeout.
func sessionCommand(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var s struct {
		Hooks map[string][]struct {
			Matcher *string `json:"matcher"`
			Hooks   []struct {
				Type    string `json:"type"`
				Command string `json:"command"`
				Timeout int    `json:"timeout"`
			} `json:"hooks"`
		} `json:"hooks"`
	}
	if err := json.Unmarshal(data, &s); err != nil {
		t.Fatalf("settings.json is not valid JSON: %v", err)
	}
	for _, g := range s.Hooks["SessionEnd"] {
		for _, h := range g.Hooks {
			if strings.HasSuffix(h.Command, sessionArgs) {
				if g.Matcher != nil || h.Type != "command" || h.Timeout != 10 {
					t.Errorf("group matcher %v type %q timeout %d", g.Matcher, h.Type, h.Timeout)
				}
				return h.Command
			}
		}
	}
	t.Fatalf("no TokenHound SessionEnd hook in\n%s", data)
	return ""
}

// userConfigDir is where the binary, run with homeEnv(home), finds its user config
// directory (os.UserConfigDir).
func userConfigDir(home string) string {
	switch runtime.GOOS {
	case "darwin":
		return filepath.Join(home, "Library", "Application Support")
	case "windows":
		return filepath.Join(home, "AppData", "Roaming")
	}
	return filepath.Join(home, ".config")
}

func TestSessionEndEndToEnd(t *testing.T) {
	bin := build(t)
	reg, _, err := registry.Default()
	if err != nil {
		t.Fatal(err)
	}
	key, err := keygen.Key(reg, "openai", 62)
	if err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	env := homeEnv(home)
	settingsPath := filepath.Join(home, ".claude", "settings.json")
	if err := os.MkdirAll(filepath.Dir(settingsPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(settingsPath, []byte(settings), 0o600); err != nil {
		t.Fatal(err)
	}
	transcriptPath := filepath.Join(home, ".claude", "projects", "-work-app", "e2e.jsonl")
	if err := os.MkdirAll(filepath.Dir(transcriptPath), 0o700); err != nil {
		t.Fatal(err)
	}
	lines := `{"type":"user","message":{"role":"user","content":"hello"}}` + "\n" +
		`{"type":"user","message":{"role":"user","content":"use ` + key + `"}}` + "\n"
	if err := os.WriteFile(transcriptPath, []byte(lines), 0o600); err != nil {
		t.Fatal(err)
	}
	outputs := map[string]string{}
	record := func(label string, r gitxtest.Result) {
		outputs[label+" stdout"] = r.Stdout
		outputs[label+" stderr"] = r.Stderr
	}
	r := gitxtest.Exec(t, home, env, "", bin, "hook", "install", "--claude-code")
	record("install", r)
	if r.Code != 0 || !strings.Contains(r.Stdout, "added the SessionEnd hook") {
		t.Fatalf("install: code %d stdout %q stderr %q", r.Code, r.Stdout, r.Stderr)
	}
	command := sessionCommand(t, settingsPath)

	work := t.TempDir()
	payload, err := json.Marshal(map[string]any{
		"session_id": "e2e", "transcript_path": transcriptPath, "cwd": work,
		"hook_event_name": "SessionEnd", "reason": "prompt_input_exit",
	})
	if err != nil {
		t.Fatal(err)
	}
	r = runHook(t, command, env, string(payload))
	record("session end", r)
	want := "TokenHound: 1 new unverified OpenAI key in ~/.claude/projects/-work-app/e2e.jsonl:2 (" + leakcheck.Redacted(key) + "). Run: tokenhound fix th_"
	if r.Code != 0 || r.Stdout != "" || !strings.HasPrefix(r.Stderr, want) || strings.Count(r.Stderr, "\n") != 1 {
		t.Errorf("session end: code %d stdout %q stderr %q", r.Code, r.Stdout, r.Stderr)
	}
	stateDir := filepath.Join(userConfigDir(home), "tokenhound", "state")
	for _, name := range []string{"claude-code-baseline.json", "last-session-findings.json"} {
		data, err := os.ReadFile(filepath.Join(stateDir, name))
		if err != nil {
			t.Fatalf("state file %s: %v", name, err)
		}
		outputs["state "+name] = string(data)
		if !strings.Contains(string(data), leakcheck.Redacted(key)) {
			t.Errorf("%s lacks the redacted key:\n%s", name, data)
		}
	}

	r = runHook(t, command, env, string(payload))
	record("session end again", r)
	if r.Code != 0 || r.Stdout != "" || r.Stderr != "" {
		t.Errorf("second run: code %d stdout %q stderr %q", r.Code, r.Stdout, r.Stderr)
	}

	r = gitxtest.Exec(t, home, env, "", bin, "agents", "--include-test-keys")
	record("agents", r)
	if !strings.Contains(r.Stdout, "1 new key found after your last Claude Code session") {
		t.Errorf("agents: code %d stdout %q", r.Code, r.Stdout)
	}

	keys := leakcheck.Keys(key)
	for label, out := range outputs {
		for _, h := range leakcheck.CheckOutput("claudehook", label, []byte(out), keys) {
			t.Errorf("%s", h)
		}
	}
}
