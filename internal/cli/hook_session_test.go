package cli

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/aiagentpro/tokenhound/internal/hook"
	"github.com/aiagentpro/tokenhound/internal/netx/netxtest"
	"github.com/aiagentpro/tokenhound/pkg/model"
	"github.com/aiagentpro/tokenhound/pkg/tokenhound"
)

// sessionNow is the clock of every session-end golden.
var sessionNow = time.Date(2026, 11, 18, 9, 30, 0, 0, time.UTC)

// sessionEnv is one session-end test machine: a temp home (HOME and USERPROFILE point
// at it), a temp user config directory, the session's working directory (also the
// process working directory) and the path of the session's transcript.
type sessionEnv struct {
	home, userDir, cwd, transcript string
	d                              deps
}

func newSessionEnv(t *testing.T, d deps) *sessionEnv {
	t.Helper()
	e := &sessionEnv{home: t.TempDir(), userDir: t.TempDir(), cwd: t.TempDir()}
	t.Setenv("HOME", e.home)
	t.Setenv("USERPROFILE", e.home)
	t.Chdir(e.cwd)
	e.transcript = filepath.Join(e.home, ".claude", "projects", "-work-app", "s1.jsonl")
	d.goos = runtime.GOOS
	d.userHomeDir = func() (string, error) { return e.home, nil }
	d.userConfigDir = func() (string, error) { return e.userDir, nil }
	d.getwd = func() (string, error) { return e.cwd, nil }
	d.now = func() time.Time { return sessionNow }
	e.d = d
	return e
}

// payload is a SessionEnd payload naming transcript and the session cwd.
func (e *sessionEnv) payload(t *testing.T, transcript string) string {
	t.Helper()
	b, err := json.Marshal(map[string]any{
		"session_id":      "sess-1",
		"transcript_path": transcript,
		"cwd":             e.cwd,
		"hook_event_name": "SessionEnd",
		"reason":          "prompt_input_exit",
	})
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// run runs the installed SessionEnd command with payload on stdin.
func (e *sessionEnv) run(t *testing.T, payload string, extra ...string) result {
	t.Helper()
	d := e.d
	d.stdin = strings.NewReader(payload)
	args := append([]string{"hook", "run", "--agent", "claude-code", "--event", "session-end", "--include-test-keys"}, extra...)
	return runWith(t, d, args...)
}

// state returns the content of a state file ("" when missing).
func (e *sessionEnv) state(name string) string {
	data, err := os.ReadFile(filepath.Join(hook.StateDir(e.userDir), name))
	if err != nil {
		return ""
	}
	return string(data)
}

// transcriptOf is exit code, stdout, stderr and both state files of one run.
func (e *sessionEnv) transcriptOf(t *testing.T, r result) string {
	t.Helper()
	s := transcript(t, r)
	for _, name := range []string{hook.LastSessionFile, hook.BaselineStateFile} {
		content := e.state(name)
		if content == "" {
			s += "--- file state/" + name + " (missing)\n"
			continue
		}
		s += "--- file state/" + name + "\n" + content
	}
	return s
}

// settingsWithKey is a Claude Code settings file whose env holds key.
func settingsWithKey(key string) string {
	return "{\n  \"env\": {\n    \"OPENAI_API_KEY\": \"" + key + "\"\n  }\n}\n"
}

// claudeJSONWithKey is a ~/.claude.json whose MCP server env holds key.
func claudeJSONWithKey(key string) string {
	return "{\n  \"mcpServers\": {\n    \"api\": {\n      \"env\": {\n        \"OPENAI_API_KEY\": \"" + key + "\"\n      }\n    }\n  }\n}\n"
}

// transcriptWithKey is a two-line transcript whose second record carries key.
func transcriptWithKey(key string) string {
	return `{"type":"user","message":{"role":"user","content":"hello"}}` + "\n" +
		`{"type":"user","message":{"role":"user","content":"my key is ` + key + `"}}` + "\n"
}

// sessionCase is one session-end golden: setup prepares the machine (and may run
// earlier sessions) and returns the payload of the run under test.
type sessionCase struct {
	name  string
	d     func(t *testing.T) deps
	setup func(t *testing.T, e *sessionEnv) string
	args  []string
	keys  []string
}

func sessionCases(t *testing.T) []sessionCase {
	t.Helper()
	a, b, c := cliKey(t, "openai", 71), cliKey(t, "openai", 72), cliKey(t, "anthropic", 73)
	offline := func(t *testing.T) deps { return hookScanDeps(t, true) }
	inHome := func(t *testing.T, e *sessionEnv) {
		writeAt(t, filepath.Join(e.home, ".claude.json"), claudeJSONWithKey(a))
	}
	return []sessionCase{
		{name: "clean", d: offline, setup: func(t *testing.T, e *sessionEnv) string {
			writeAt(t, filepath.Join(e.home, ".claude", "settings.json"), "{\"model\": \"opus\"}\n")
			return e.payload(t, e.transcript)
		}},
		{name: "payload-invalid", d: offline, setup: func(*testing.T, *sessionEnv) string { return "not json" }},
		{name: "payload-wrong-event", d: offline, setup: func(t *testing.T, e *sessionEnv) string {
			return hookPayload(t, "Bash", map[string]any{"command": "ls"})
		}},
		{name: "first-run", d: offline, keys: []string{a}, setup: func(t *testing.T, e *sessionEnv) string {
			inHome(t, e)
			return e.payload(t, e.transcript)
		}},
		{name: "new-key-settings-local", d: offline, keys: []string{a, b}, setup: func(t *testing.T, e *sessionEnv) string {
			inHome(t, e)
			if r := e.run(t, e.payload(t, e.transcript)); r.stderr == "" {
				t.Fatalf("seeding run printed nothing: %+v", r)
			}
			writeAt(t, filepath.Join(e.cwd, ".claude", "settings.local.json"), settingsWithKey(b))
			return e.payload(t, e.transcript)
		}},
		{name: "quiet-after-report", d: offline, keys: []string{a}, setup: func(t *testing.T, e *sessionEnv) string {
			inHome(t, e)
			if r := e.run(t, e.payload(t, e.transcript)); r.stderr == "" {
				t.Fatalf("seeding run printed nothing: %+v", r)
			}
			return e.payload(t, e.transcript)
		}},
		{name: "transcript-key", d: offline, keys: []string{b}, setup: func(t *testing.T, e *sessionEnv) string {
			writeAt(t, e.transcript, transcriptWithKey(b))
			return e.payload(t, e.transcript)
		}},
		{name: "transcript-outside-surface", d: offline, keys: []string{a, b}, setup: func(t *testing.T, e *sessionEnv) string {
			inHome(t, e)
			outside := filepath.Join(e.cwd, "elsewhere", "x.jsonl")
			writeAt(t, outside, transcriptWithKey(b))
			return e.payload(t, outside)
		}},
		{name: "transcript-not-jsonl", d: offline, keys: []string{b}, setup: func(t *testing.T, e *sessionEnv) string {
			p := filepath.Join(e.home, ".claude", "projects", "-work-app", "notes.txt")
			writeAt(t, p, transcriptWithKey(b))
			return e.payload(t, p)
		}},
		{name: "several-keys", d: offline, keys: []string{a, b, c}, setup: func(t *testing.T, e *sessionEnv) string {
			inHome(t, e)
			writeAt(t, filepath.Join(e.cwd, ".claude", "settings.json"), settingsWithKey(b))
			writeAt(t, e.transcript, transcriptWithKey(c))
			return e.payload(t, e.transcript)
		}},
		{name: "live-key", d: func(t *testing.T) deps { return hookLiveDeps(t, 200) }, keys: []string{a}, setup: func(t *testing.T, e *sessionEnv) string {
			writeAt(t, filepath.Join(e.cwd, ".claude", "settings.local.json"), settingsWithKey(a))
			return e.payload(t, e.transcript)
		}},
		{name: "disabled-by-user-config", d: offline, keys: []string{a}, setup: func(t *testing.T, e *sessionEnv) string {
			inHome(t, e)
			writeAt(t, filepath.Join(e.userDir, "tokenhound", "config.yaml"), "version: 1\nhook:\n  session_scan: false\n")
			return e.payload(t, e.transcript)
		}},
		{name: "project-config-ignored", d: func(t *testing.T) deps { return hookLiveDeps(t, 200) }, keys: []string{a},
			setup: func(t *testing.T, e *sessionEnv) string {
				inHome(t, e)
				project := "version: 1\nhook:\n  session_scan: false\nverify:\n  enabled: false\n"
				writeAt(t, filepath.Join(e.cwd, "tokenhound.yaml"), project)
				writeAt(t, filepath.Join(e.cwd, ".tokenhound-ignore"), "detector:openai.project-key\n")
				return e.payload(t, e.transcript)
			}},
		{name: "config-invalid", d: offline, keys: []string{a}, setup: func(t *testing.T, e *sessionEnv) string {
			inHome(t, e)
			writeAt(t, filepath.Join(e.userDir, "tokenhound", "config.yaml"), "version: 1\nhook:\n  session_scan: maybe\n")
			return e.payload(t, e.transcript)
		}},
		{name: "scan-failed", d: func(t *testing.T) deps {
			d := hookScanDeps(t, true)
			d.scan = func(context.Context, tokenhound.Options) (*tokenhound.Report, error) {
				return nil, tokenhound.ErrRegistry
			}
			return d
		}, keys: []string{a}, setup: func(t *testing.T, e *sessionEnv) string {
			inHome(t, e)
			return e.payload(t, e.transcript)
		}},
		{name: "internal-panic", d: func(t *testing.T) deps {
			d := hookScanDeps(t, true)
			d.scan = func(context.Context, tokenhound.Options) (*tokenhound.Report, error) { panic("boom") }
			return d
		}, keys: []string{a}, setup: func(t *testing.T, e *sessionEnv) string {
			inHome(t, e)
			return e.payload(t, e.transcript)
		}},
		{name: "state-invalid", d: offline, keys: []string{a}, setup: func(t *testing.T, e *sessionEnv) string {
			inHome(t, e)
			writeAt(t, filepath.Join(hook.StateDir(e.userDir), hook.BaselineStateFile), "{not json")
			return e.payload(t, e.transcript)
		}},
		{name: "state-dir-unknown", d: offline, keys: []string{a}, setup: func(t *testing.T, e *sessionEnv) string {
			inHome(t, e)
			e.d.userConfigDir = func() (string, error) { return "", errNoUserDir }
			return e.payload(t, e.transcript)
		}},
		{name: "settings-symlink", d: offline, keys: []string{a}, setup: func(t *testing.T, e *sessionEnv) string {
			target := filepath.Join(e.cwd, "real-settings.json")
			writeAt(t, target, settingsWithKey(a))
			if err := os.MkdirAll(filepath.Join(e.home, ".claude"), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, filepath.Join(e.home, ".claude", "settings.json")); err != nil {
				t.Skip("symlinks unavailable:", err)
			}
			return e.payload(t, e.transcript)
		}},
		{name: "usage-unknown-event", d: offline, args: []string{"--event", "stop"}, setup: func(t *testing.T, e *sessionEnv) string {
			return e.payload(t, e.transcript)
		}},
	}
}

func runSessionCase(t *testing.T, tc sessionCase) (*sessionEnv, result) {
	t.Helper()
	e := newSessionEnv(t, tc.d(t))
	payload := tc.setup(t, e)
	return e, e.run(t, payload, tc.args...)
}

// TestSessionEndGoldens pins exit code, stdout, stderr and both state files of every
// session-end case.
func TestSessionEndGoldens(t *testing.T) {
	goldenDir, err := filepath.Abs(filepath.Join("testdata", "hook_session"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(goldenDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, tc := range sessionCases(t) {
		t.Run(tc.name, func(t *testing.T) {
			e, r := runSessionCase(t, tc)
			goldenAt(t, filepath.Join(goldenDir, tc.name+".golden"), e.transcriptOf(t, r))
			usage := strings.HasPrefix(tc.name, "usage-")
			if (r.code != ExitOK) != usage {
				t.Errorf("exit %d", r.code)
			}
			if r.stdout != "" && !usage {
				t.Errorf("stdout written: %q", r.stdout)
			}
			if n := strings.Count(r.stderr, "TokenHound: "); n > 1 || (n == 1 && strings.Count(r.stderr, "\n") > 3) {
				t.Errorf("notice longer than two lines: %q", r.stderr)
			}
			if runtime.GOOS != "windows" && e.state(hook.LastSessionFile) != "" {
				dir := hook.StateDir(e.userDir)
				di, _ := os.Stat(dir)
				fi, _ := os.Stat(filepath.Join(dir, hook.LastSessionFile))
				if di.Mode().Perm() != 0o700 || fi.Mode().Perm() != 0o600 {
					t.Errorf("modes %v %v", di.Mode(), fi.Mode())
				}
			}
		})
	}
}

// TestLeakSessionEnd runs every session-end case through the AD-3 leak check (make
// leak-test): stdout, stderr and both state files hold no more of a key than its
// redacted form.
func TestLeakSessionEnd(t *testing.T) {
	cases := sessionCases(t)
	var all []string
	for _, tc := range cases {
		all = append(all, tc.keys...)
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e, r := runSessionCase(t, tc)
			assertNoLeaks(t, "session-end "+tc.name, map[string]string{
				"stdout": r.stdout, "stderr": r.stderr,
				hook.LastSessionFile:   e.state(hook.LastSessionFile),
				hook.BaselineStateFile: e.state(hook.BaselineStateFile),
			}, all)
		})
	}
}

// TestSessionEndOptions: the scan reads only the session's Claude Code files, with
// the session-end limits, the state baseline and no project config.
func TestSessionEndOptions(t *testing.T) {
	var got tokenhound.Options
	d := capture(hookScanDeps(t, true), &tokenhound.Report{}, &got)
	e := newSessionEnv(t, d)
	writeAt(t, e.transcript, transcriptWithKey("x"))
	writeAt(t, filepath.Join(e.cwd, "tokenhound.yaml"), "version: 1\ntimeout: 1s\n")
	r := e.run(t, e.payload(t, e.transcript))
	if r.code != ExitOK || r.stdout != "" {
		t.Fatalf("%+v", r)
	}
	if got.Timeout != hook.SessionScanTimeout || got.Verify.Deadline != hook.VerifyDeadline || got.Limits.MaxFileBytes != hook.SessionMaxFileBytes ||
		got.NoInlineAllow || got.Baseline == nil || len(got.Baseline.Findings) != 0 || got.Verify.Disabled {
		t.Errorf("options %+v", got)
	}
	names := []string{}
	for _, s := range got.Sources {
		names = append(names, s.String())
	}
	if strings.Join(names, ",") != "claude-code,claude-code-transcripts" {
		t.Errorf("sources %v", names)
	}
	// A cwd that is the home directory does not read its settings twice; a relative
	// cwd reads no project files.
	for _, cwd := range []string{e.home, "relative/dir"} {
		p := map[string]any{"session_id": "s", "transcript_path": "", "cwd": cwd, "hook_event_name": "SessionEnd"}
		b, _ := json.Marshal(p)
		if r := e.run(t, string(b)); r.code != ExitOK || len(got.Sources) != 1 {
			t.Errorf("cwd %q: %+v %v", cwd, r, got.Sources)
		}
	}
}

// TestSessionEndDeadline: a verify endpoint that never answers and a 50 MB
// transcript still return within 5 seconds, exit 0.
func TestSessionEndDeadline(t *testing.T) {
	if testing.Short() {
		t.Skip("writes a 50 MB transcript")
	}
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	ca := netxtest.NewCA(t)
	srv := netxtest.NewTLSServer(t, ca, http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}), "api.openai.com")
	proxy := netxtest.NewProxy(t, map[string]string{"api.openai.com:443": srv.Listener.Addr().String()}, "")
	key := cliKey(t, "openai", 74)
	var rep *tokenhound.Report
	d := scanDeps(t)
	d.scan = func(ctx context.Context, opts tokenhound.Options) (*tokenhound.Report, error) {
		opts.Network.HTTPSProxy = proxy.URL("", "")
		opts.Network.CABundle = ca.PEM()
		opts.Network.FromEnv = false
		var err error
		rep, err = scanReport(ctx, opts)
		return rep, err
	}
	e := newSessionEnv(t, d)
	if err := os.MkdirAll(filepath.Dir(e.transcript), 0o700); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(e.transcript)
	if err != nil {
		t.Fatal(err)
	}
	line := `{"type":"assistant","message":{"role":"assistant","content":"` + strings.Repeat("lorem ipsum dolor sit amet ", 37) + `"}}` + "\n"
	if _, err := f.WriteString(transcriptWithKey(key)); err != nil {
		t.Fatal(err)
	}
	block := strings.Repeat(line, 1000)
	for written := 0; written < 50<<20; written += len(block) {
		if _, err := f.WriteString(block); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	r := e.run(t, e.payload(t, e.transcript))
	elapsed := time.Since(start)
	if elapsed >= 5*time.Second {
		t.Errorf("session-end took %v, want < 5s", elapsed)
	}
	if r.code != ExitOK || r.stdout != "" {
		t.Errorf("code %d stdout %q stderr %q", r.code, r.stdout, r.stderr)
	}
	last := e.state(hook.LastSessionFile)
	if rep != nil && !strings.Contains(last, `"timeout"`) && !strings.Contains(r.stderr, "TokenHound: 1 new") {
		t.Errorf("neither a notice nor a timeout: stderr %q state %s", r.stderr, last)
	}
	assertNoLeaks(t, "session-end deadline", map[string]string{"stdout": r.stdout, "stderr": r.stderr, "state": last}, []string{key})
}

// TestSessionReminder: the keys of the last session show on the meta line of
// tokenhound agents and the bare command until fixed or gone.
func TestSessionReminder(t *testing.T) {
	a, b := cliKey(t, "openai", 75), cliKey(t, "openai", 76)
	e := newSessionEnv(t, hookScanDeps(t, true))
	claudeJSON := filepath.Join(e.home, ".claude.json")
	writeAt(t, claudeJSON, "{\"mcpServers\": {\"a\": {\"env\": {\"K\": \""+a+"\"}}, \"b\": {\"env\": {\"K\": \""+b+"\"}}}}\n")
	if r := e.run(t, e.payload(t, e.transcript)); !strings.HasPrefix(r.stderr, "TokenHound: 2 new keys") {
		t.Fatalf("session run: %+v", r)
	}
	agents := func() result {
		t.Helper()
		return runWith(t, e.d, "agents", "--include-test-keys", "--no-verify")
	}
	const two, one = "2 new keys found after your last Claude Code session", "1 new key found after your last Claude Code session"
	r := agents()
	if !strings.Contains(r.stdout, two) {
		t.Fatalf("agents: %q", r.stdout)
	}
	if r := runWith(t, e.d, "--include-test-keys", "--no-verify"); !strings.Contains(r.stdout, two) {
		t.Errorf("bare: %q %q", r.stdout, r.stderr)
	}
	if r := runWith(t, e.d, "agents", "--include-test-keys", "--no-verify", "--format", "json"); strings.Contains(r.stdout, "Claude Code session") {
		t.Errorf("json output carries the reminder: %q", r.stdout)
	}
	// fix <id> prints the plan, then forgets the id.
	report := filepath.Join(e.cwd, "report.json")
	if r := runWith(t, e.d, "agents", "--include-test-keys", "--no-verify", "--format", "json", "-o", report); r.code != ExitOK && r.code != ExitFindings {
		t.Fatalf("agents json: %+v", r)
	}
	var ls hook.LastSession
	if err := json.Unmarshal([]byte(e.state(hook.LastSessionFile)), &ls); err != nil || len(ls.Findings) != 2 {
		t.Fatalf("state %v %+v", err, ls)
	}
	if r := runWith(t, e.d, "fix", ls.Findings[0].ID, "--from", report); r.code != ExitOK || !strings.Contains(r.stdout, "Revoke the key") {
		t.Fatalf("fix: %+v", r)
	}
	if r := agents(); !strings.Contains(r.stdout, one) {
		t.Errorf("after fix: %q", r.stdout)
	}
	// The key is gone from the files: a complete scan drops it, and the line goes.
	writeAt(t, claudeJSON, "{}\n")
	if r := agents(); strings.Contains(r.stdout, "Claude Code session") {
		t.Errorf("after removal: %q", r.stdout)
	}
	if err := json.Unmarshal([]byte(e.state(hook.LastSessionFile)), &ls); err != nil || len(ls.Findings) != 0 {
		t.Errorf("state after removal %v %+v", err, ls)
	}
	// No state file: nothing shown and nothing created; an unreadable one is silent.
	f := filepath.Join(hook.StateDir(e.userDir), hook.LastSessionFile)
	if err := os.Remove(f); err != nil {
		t.Fatal(err)
	}
	if r := agents(); strings.Contains(r.stdout, "Claude Code session") || e.state(hook.LastSessionFile) != "" {
		t.Errorf("missing file: %q", r.stdout)
	}
	writeAt(t, f, "{bad")
	if r := agents(); strings.Contains(r.stdout, "Claude Code session") || r.stderr != "" || e.state(hook.LastSessionFile) != "{bad" {
		t.Errorf("bad file: %q %q", r.stdout, r.stderr)
	}
}

// TestSessionReminderPrune: a complete agents scan drops a pending id stored with a
// home location that it no longer finds, but keeps one stored with a project location
// (agents never scans the session's project); an incomplete scan drops nothing.
func TestSessionReminderPrune(t *testing.T) {
	e := newSessionEnv(t, hookScanDeps(t, true))
	ls := hook.LastSession{SessionID: "s", Findings: []hook.SessionFinding{
		{ID: "th_00000000000000a1", Provider: "openai", Location: "~/.claude.json:5"},
		{ID: "th_00000000000000a2", Provider: "openai", Location: ".claude/settings.local.json:3"},
	}}
	dir := hook.StateDir(e.userDir)
	if err := hook.WriteLastSession(dir, ls); err != nil {
		t.Fatal(err)
	}
	r := runWith(t, e.d, "agents", "--include-test-keys", "--no-verify")
	if !strings.Contains(r.stdout, "1 new key found after your last Claude Code session") {
		t.Errorf("agents: %q", r.stdout)
	}
	got := hook.PendingFindings(dir)
	if len(got) != 1 || got[0].ID != "th_00000000000000a2" {
		t.Errorf("pending %+v", got)
	}
}

// TestCompleteScan: unread, unparseable, oversized, failed or cut-short files make a
// scan incomplete, so the reminder prunes nothing after it.
func TestCompleteScan(t *testing.T) {
	if !completeScan(&tokenhound.Report{Warnings: []tokenhound.Warning{{Code: tokenhound.CodeUntrustedConfigKey}}}) {
		t.Error("an unrelated warning made the scan incomplete")
	}
	for _, code := range []string{tokenhound.CodeTimeout, tokenhound.CodeFileTooLarge, tokenhound.CodeReadFailed,
		tokenhound.CodeFileUnreadable, model.CodeSurfaceParseFailed} {
		if completeScan(&tokenhound.Report{Warnings: []tokenhound.Warning{{Code: code}}}) {
			t.Errorf("%s counts as complete", code)
		}
	}
}

// TestSessionEndConfigDir: with CLAUDE_CONFIG_DIR the session-end scan reads the
// settings, .claude.json and transcript there, and not the files under ~/.claude.
func TestSessionEndConfigDir(t *testing.T) {
	a, b, c := cliKey(t, "openai", 81), cliKey(t, "anthropic", 82), cliKey(t, "openai", 83)
	e := newSessionEnv(t, hookScanDeps(t, true))
	moved := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	withConfigDir(&e.d, moved)
	writeAt(t, filepath.Join(moved, ".claude.json"), claudeJSONWithKey(a))
	tr := filepath.Join(moved, "projects", "-work-app", "s1.jsonl")
	writeAt(t, tr, transcriptWithKey(b))
	writeAt(t, filepath.Join(e.home, ".claude", "settings.json"), settingsWithKey(c))
	r := e.run(t, e.payload(t, tr))
	if r.code != ExitOK || r.stdout != "" || !strings.HasPrefix(r.stderr, "TokenHound: 2 new keys in Claude Code files after this session") {
		t.Fatalf("run: %+v", r)
	}
	state := e.state(hook.LastSessionFile)
	for _, want := range []string{"/.claude.json:5", "/projects/-work-app/s1.jsonl:2"} {
		if !strings.Contains(state, want) {
			t.Errorf("state lacks %q:\n%s", want, state)
		}
	}
	if strings.Contains(state, "~/.claude/settings.json") {
		t.Errorf("the old ~/.claude/settings.json was read:\n%s", state)
	}
	assertNoLeaks(t, "session end config dir", map[string]string{"stderr": r.stderr, "state": state}, []string{a, b, c})
}

// TestSessionReminderPruneConfigDir: with CLAUDE_CONFIG_DIR outside home, a complete
// agents scan drops a pending id stored under that directory once the key is gone,
// and keeps ids of project files and of other absolute paths.
func TestSessionReminderPruneConfigDir(t *testing.T) {
	e := newSessionEnv(t, hookScanDeps(t, true))
	moved := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", moved) // the surface scan reads the process environment
	withConfigDir(&e.d, moved)
	writeAt(t, filepath.Join(moved, "settings.json"), "{}\n")
	ls := hook.LastSession{SessionID: "s", Findings: []hook.SessionFinding{
		{ID: "th_00000000000000b1", Provider: "openai", Location: filepath.ToSlash(filepath.Join(moved, "settings.json")) + ":3"},
		{ID: "th_00000000000000b2", Provider: "openai", Location: ".claude/settings.local.json:3"},
		{ID: "th_00000000000000b3", Provider: "openai", Location: "/elsewhere/settings.json:3"},
	}}
	dir := hook.StateDir(e.userDir)
	if err := hook.WriteLastSession(dir, ls); err != nil {
		t.Fatal(err)
	}
	r := runWith(t, e.d, "agents", "--include-test-keys", "--no-verify")
	if !strings.Contains(r.stdout, "2 new keys found after your last Claude Code session") {
		t.Errorf("agents: %q %q", r.stdout, r.stderr)
	}
	var ids []string
	for _, f := range hook.PendingFindings(dir) {
		ids = append(ids, f.ID)
	}
	if strings.Join(ids, ",") != "th_00000000000000b2,th_00000000000000b3" {
		t.Errorf("pending %v", ids)
	}
}

// TestConfigDirRelativeWarns: a relative CLAUDE_CONFIG_DIR is not guessed at; the
// session-end scan reads ~/.claude and prints and records config_dir_relative, and
// agents reports a surface_parse_failed warning with detail config_dir_relative.
func TestConfigDirRelativeWarns(t *testing.T) {
	e := newSessionEnv(t, hookScanDeps(t, true))
	t.Setenv("CLAUDE_CONFIG_DIR", "relative/claude")
	withConfigDir(&e.d, "relative/claude")
	r := e.run(t, e.payload(t, e.transcript))
	if r.code != ExitOK || r.stderr != "TokenHound session scan warning: config_dir_relative.\n" {
		t.Errorf("session end: %+v", r)
	}
	if !strings.Contains(e.state(hook.LastSessionFile), `"config_dir_relative"`) {
		t.Errorf("state: %s", e.state(hook.LastSessionFile))
	}
	r = runWith(t, e.d, "agents", "--no-verify", "--format", "json")
	if !strings.Contains(r.stdout, `"location": "CLAUDE_CONFIG_DIR"`) || !strings.Contains(r.stdout, `"detail_code": "config_dir_relative"`) {
		t.Errorf("agents json lacks the warning: %s", r.stdout)
	}
}
