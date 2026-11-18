package cli

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aiagentpro/tokenhound/internal/netx/netxtest"
	"github.com/aiagentpro/tokenhound/pkg/tokenhound"
)

// hookPayload is a Claude Code PreToolUse payload for tool with input.
func hookPayload(t *testing.T, tool string, input any) string {
	t.Helper()
	b, err := json.Marshal(map[string]any{
		"session_id":      "s1",
		"transcript_path": "/nonexistent/transcript.jsonl",
		"cwd":             "/nonexistent",
		"hook_event_name": "PreToolUse",
		"tool_name":       tool,
		"tool_input":      input,
	})
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// hookScanDeps are scanDeps whose scan runs offline; include keeps generated test
// keys unsuppressed (the hook itself never sets it).
func hookScanDeps(t *testing.T, include bool) deps {
	t.Helper()
	d := scanDeps(t)
	d.scan = func(ctx context.Context, opts tokenhound.Options) (*tokenhound.Report, error) {
		opts.IncludeTestKeys = include
		return offlineScan(ctx, opts)
	}
	return d
}

// hookLiveDeps are newLiveEnv deps (every verify call answers status) that keep test
// keys unsuppressed.
func hookLiveDeps(t *testing.T, status int) deps {
	t.Helper()
	env, d := newLiveEnv(t, "api.openai.com", "api.anthropic.com")
	env.status = status
	inner := d.scan
	d.scan = func(ctx context.Context, opts tokenhound.Options) (*tokenhound.Report, error) {
		opts.IncludeTestKeys = true
		return inner(ctx, opts)
	}
	return d
}

// withUserDir points the user config directory at a new directory holding files
// (slash paths below it).
func withUserDir(t *testing.T, d deps, files map[string]string) deps {
	t.Helper()
	dir := t.TempDir()
	for name, content := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	d.userConfigDir = func() (string, error) { return dir, nil }
	return d
}

// hookCase is one `hook run` golden.
type hookCase struct {
	name    string
	d       deps
	payload string
	args    []string
	// project are files written into the working directory (the project root).
	project map[string]string
	// keys are the full keys in the payload, for the leak check.
	keys []string
}

// hookCases builds every hook golden case.
func hookCases(t *testing.T) []hookCase {
	t.Helper()
	oai, ant := cliKey(t, "openai", 31), cliKey(t, "anthropic", 32)
	oai2 := cliKey(t, "openai", 33)
	mistral := cliKey(t, "mistral", 34)
	// A Google AI Studio key without keyword context is medium confidence.
	gemini := cliKey(t, "google-gemini", 36)
	offline := hookScanDeps(t, true)
	bash := func(cmd string) string {
		return hookPayload(t, "Bash", map[string]any{"command": cmd, "description": "run"})
	}
	curl := bash(`curl -H "Authorization: Bearer ` + oai + `" https://api.openai.com/v1/models`)
	write := hookPayload(t, "Write", map[string]any{"file_path": "/repo/.env", "content": "OPENAI_API_KEY=" + oai + "\n"})
	return []hookCase{
		{name: "clean", d: offline, payload: bash("ls -la")},
		{name: "allow-read", d: offline, payload: hookPayload(t, "Read", map[string]any{"file_path": "/repo/" + oai})},
		{name: "allow-glob", d: offline, payload: hookPayload(t, "Glob", map[string]any{"pattern": "**/*.env"})},
		{name: "block-live-curl", d: hookLiveDeps(t, 200), payload: curl, keys: []string{oai}},
		{name: "block-unverified-write", d: offline, payload: write, keys: []string{oai}},
		{name: "block-edit", d: offline, keys: []string{oai},
			payload: hookPayload(t, "Edit", map[string]any{"file_path": "/repo/a.py", "old_string": "K = None", "new_string": "K = \"" + oai + "\""})},
		{name: "block-multiedit", d: offline, keys: []string{oai, ant},
			payload: hookPayload(t, "MultiEdit", map[string]any{"file_path": "/repo/a.py", "edits": []any{
				map[string]any{"old_string": "a", "new_string": "A = \"" + oai + "\""},
				map[string]any{"old_string": "b", "new_string": "B = \"" + ant + "\""},
			}})},
		{name: "block-notebookedit", d: offline, keys: []string{oai},
			payload: hookPayload(t, "NotebookEdit", map[string]any{"notebook_path": "/repo/n.ipynb", "new_source": "key = '" + oai + "'"})},
		{name: "block-mcp", d: offline, keys: []string{ant},
			payload: hookPayload(t, "mcp__github__create_issue", map[string]any{"owner": "o", "body": map[string]any{"text": "token " + ant, "n": 1}})},
		{name: "block-multiple", d: hookLiveDeps(t, 200), keys: []string{oai, oai2, mistral},
			payload: bash("export A=" + oai + " B=" + oai2 + " MISTRAL_API_KEY=" + mistral)},
		{name: "block-inline-allow", d: offline, payload: bash("export OPENAI_API_KEY=" + oai + " # tokenhound:allow"), keys: []string{oai}},
		{name: "no-verify-flag", d: hookLiveDeps(t, 200), payload: curl, args: []string{"--no-verify"}, keys: []string{oai}},
		{name: "warn-dead", d: hookLiveDeps(t, 401), payload: curl, keys: []string{oai}},
		{name: "warn-medium", d: offline, payload: bash("export K=" + gemini), keys: []string{gemini}},
		{name: "warn-mode-flag", d: hookLiveDeps(t, 200), payload: curl, args: []string{"--mode", "warn"}, keys: []string{oai}},
		{name: "warn-mode-user-config", d: withUserDir(t, hookLiveDeps(t, 200), map[string]string{"tokenhound/config.yaml": "version: 1\nhook:\n  mode: warn\n"}),
			payload: curl, keys: []string{oai}},
		{name: "project-hook-keys-ignored", d: hookLiveDeps(t, 200), payload: curl, keys: []string{oai},
			project: map[string]string{"tokenhound.yaml": "version: 1\nhook:\n  mode: warn\n  on_error: block\n"}},
		{name: "suppressed-test-marker", d: hookScanDeps(t, false), payload: curl, keys: []string{oai}},
		{name: "suppressed-user-ignore", d: withUserDir(t, offline, map[string]string{"tokenhound/ignore": "detector:openai.project-key\n"}),
			payload: write, keys: []string{oai}},
		{name: "suppressed-project-ignore", d: offline, payload: write, keys: []string{oai},
			project: map[string]string{".tokenhound-ignore": "detector:openai.project-key\n"}},
		{name: "error-payload-warn-allow", d: offline, payload: "not json"},
		{name: "error-payload-block", d: offline, payload: "not json", args: []string{"--on-error", "block"}},
		{name: "error-config-warn-allow", d: withUserDir(t, offline, map[string]string{"tokenhound/config.yaml": "version: 1\nhook:\n  mode: maybe\n"}),
			payload: curl, keys: []string{oai}},
		{name: "error-config-block-env", d: withEnv(withUserDir(t, offline, map[string]string{"tokenhound/config.yaml": "version: [\n"}),
			map[string]string{"TOKENHOUND_HOOK_ON_ERROR": "block"}), payload: curl, keys: []string{oai}},
		{name: "error-bad-mode-flag", d: offline, payload: curl, args: []string{"--mode", "loud", "--on-error", "block"}, keys: []string{oai}},
		{name: "error-scan-failed", d: func() deps {
			d := offline
			d.scan = func(context.Context, tokenhound.Options) (*tokenhound.Report, error) {
				return nil, tokenhound.ErrRegistry
			}
			return d
		}(), payload: curl, keys: []string{oai}},
		{name: "usage-unknown-agent", d: offline, payload: bash("ls"), args: []string{"--agent", "codex"}},
		{name: "usage-no-agent", d: offline, payload: bash("ls"), args: []string{"--agent", ""}},
	}
}

func runHookCase(t *testing.T, tc hookCase) result {
	t.Helper()
	dir := inTempDir(t)
	for name, content := range tc.project {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	d := tc.d
	d.stdin = strings.NewReader(tc.payload)
	args := []string{"hook", "run", "--agent", "claude-code"}
	return runWith(t, d, append(args, tc.args...)...)
}

// TestHookGoldens pins exit code, stdout and stderr of every hook run case.
func TestHookGoldens(t *testing.T) {
	goldenDir, err := filepath.Abs(filepath.Join("testdata", "hook"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(goldenDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, tc := range hookCases(t) {
		t.Run(tc.name, func(t *testing.T) {
			r := runHookCase(t, tc)
			goldenAt(t, filepath.Join(goldenDir, tc.name+".golden"), transcript(t, r))
			usage := strings.HasPrefix(tc.name, "usage-")
			if (r.code != ExitOK) != usage {
				t.Errorf("exit %d", r.code)
			}
			if strings.Contains(r.stdout, `"allow"`) {
				t.Errorf("an allow decision was written: %s", r.stdout)
			}
			if r.stdout != "" && !usage {
				var v map[string]any
				if err := json.Unmarshal([]byte(r.stdout), &v); err != nil || strings.Count(r.stdout, "\n") != 1 {
					t.Errorf("stdout is not one JSON line: %q", r.stdout)
				}
			}
			assertNoLeaks(t, "hook "+tc.name, map[string]string{"stdout": r.stdout, "stderr": r.stderr}, tc.keys)
		})
	}
}

// TestHookDeadline: a verify endpoint that never answers still gives a deny (the key
// is unknown / deadline) within 3.5 seconds.
func TestHookDeadline(t *testing.T) {
	needsRealTransport(t)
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
	oai := cliKey(t, "openai", 35)
	var rep *tokenhound.Report
	d := scanDeps(t)
	d.scan = func(ctx context.Context, opts tokenhound.Options) (*tokenhound.Report, error) {
		opts.IncludeTestKeys = true
		opts.Network.HTTPSProxy = proxy.URL("", "")
		opts.Network.CABundle = ca.PEM()
		opts.Network.FromEnv = false
		var err error
		rep, err = scanReport(ctx, opts)
		return rep, err
	}
	tc := hookCase{d: d, payload: hookPayload(t, "Bash", map[string]any{"command": "curl -H 'Authorization: Bearer " + oai + "' https://api.openai.com/v1/models"})}
	start := time.Now()
	r := runHookCase(t, tc)
	elapsed := time.Since(start)
	if elapsed >= 3500*time.Millisecond {
		t.Errorf("hook took %v, want < 3.5s", elapsed)
	}
	if elapsed < 2900*time.Millisecond {
		t.Errorf("hook took %v: the verify deadline was not waited for", elapsed)
	}
	if r.code != ExitOK || !strings.Contains(r.stdout, `"permissionDecision":"deny"`) || !strings.Contains(r.stdout, "an unverified OpenAI key") {
		t.Errorf("code %d stdout %q stderr %q", r.code, r.stdout, r.stderr)
	}
	if rep == nil || len(rep.Findings) != 1 || rep.Findings[0].Status != tokenhound.StatusUnknown || rep.Findings[0].StatusReason != "deadline" {
		t.Fatalf("report findings %+v", rep)
	}
	assertNoLeaks(t, "hook deadline", map[string]string{"stdout": r.stdout, "stderr": r.stderr}, []string{oai})
}

// TestLeakHookCases runs every hook golden case through the AD-3 leak check (make
// leak-test), so no hook answer, warning or notice prints more of a key than its
// redacted form.
func TestLeakHookCases(t *testing.T) {
	cases := hookCases(t)
	var all []string
	for _, tc := range cases {
		all = append(all, tc.keys...)
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := runHookCase(t, tc)
			assertNoLeaks(t, "hook "+tc.name, map[string]string{"stdout": r.stdout, "stderr": r.stderr}, all)
		})
	}
}

// TestHookBaselineSilent: a key the project baseline accepts passes silently, while a
// new key in the same proposal still blocks.
func TestHookBaselineSilent(t *testing.T) {
	oai, oai2 := cliKey(t, "openai", 37), cliKey(t, "openai", 38)
	var rep *tokenhound.Report
	d := hookScanDeps(t, true)
	inner := d.scan
	d.scan = func(ctx context.Context, opts tokenhound.Options) (*tokenhound.Report, error) {
		var err error
		rep, err = inner(ctx, opts)
		return rep, err
	}
	one := hookPayload(t, "Bash", map[string]any{"command": "export K=" + oai})
	r := runHookCase(t, hookCase{d: d, payload: one})
	if !strings.Contains(r.stdout, `"deny"`) || rep == nil || len(rep.Findings) != 1 {
		t.Fatalf("first run: %q", r.stdout)
	}
	f := rep.Findings[0]
	b, err := json.Marshal(tokenhound.Baseline{SchemaVersion: 1, ToolVersion: "1.2.3", RegistrySnapshot: rep.Meta.RegistrySnapshot,
		Findings: []tokenhound.BaselineFinding{{ID: f.ID, Provider: f.Provider, Detector: f.Detector, Redacted: f.Redacted}}})
	if err != nil {
		t.Fatal(err)
	}
	project := map[string]string{".tokenhound-baseline.json": string(b)}
	r = runHookCase(t, hookCase{d: d, payload: one, project: project})
	if r.code != ExitOK || r.stdout != "" || r.stderr != "" {
		t.Errorf("baselined key: code %d stdout %q stderr %q", r.code, r.stdout, r.stderr)
	}
	two := hookPayload(t, "Bash", map[string]any{"command": "export K=" + oai + " J=" + oai2})
	r = runHookCase(t, hookCase{d: d, payload: two, project: project})
	if !strings.Contains(r.stdout, `"deny"`) || strings.Contains(r.stdout, "more)") {
		t.Errorf("new key next to a baselined one: %q", r.stdout)
	}
	assertNoLeaks(t, "hook baseline", map[string]string{"stdout": r.stdout, "stderr": r.stderr}, []string{oai, oai2})
}
