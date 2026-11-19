package cli

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/aiagentpro/tokenhound/internal/netx"
	"github.com/aiagentpro/tokenhound/internal/netx/netxtest"
	"github.com/aiagentpro/tokenhound/pkg/tokenhound"
	"github.com/aiagentpro/tokenhound/tools/testkeys/keygen"
)

// fixSeed is the keygen seed of the fix fixtures; the fix goldens depend on it.
const fixSeed = 11

// fixRevokeURL is the revoke page of the openai provider in the embedded registry.
const fixRevokeURL = "https://platform.openai.com/api-keys"

// fixFixture is a directory named fixture-repo holding one generated OpenAI key in
// .env (never committed: built at test time from keygen, AD-16).
type fixFixture struct {
	dir string
	key string
}

func newFixFixture(t *testing.T) fixFixture {
	t.Helper()
	key, err := keygen.Key(embeddedRegistry(t), "openai", fixSeed)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "fixture-repo")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte("OPENAI_API_KEY="+key+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return fixFixture{dir: dir, key: key}
}

// recordingEnv serves the verify host and every revoke, rotate and usage host of the
// embedded openai provider from one TLS server behind the recording netxtest proxy.
type recordingEnv struct {
	proxy  *netxtest.Proxy
	calls  atomic.Int32
	status int
}

func newRecordingEnv(t *testing.T, hosts ...string) (*recordingEnv, deps) {
	t.Helper()
	needsRealTransport(t)
	env := &recordingEnv{status: http.StatusOK}
	ca := netxtest.NewCA(t)
	srv := netxtest.NewTLSServer(t, ca, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		env.calls.Add(1)
		w.Header().Set("openai-organization", "org-live")
		w.WriteHeader(env.status)
	}), hosts...)
	addrs := map[string]string{}
	for _, h := range hosts {
		addrs[h+":443"] = srv.Listener.Addr().String()
	}
	env.proxy = netxtest.NewProxy(t, addrs, "")
	d := scanDeps(t)
	d.scan = func(ctx context.Context, opts tokenhound.Options) (*tokenhound.Report, error) {
		opts.Network.HTTPSProxy = env.proxy.URL("", "")
		opts.Network.CABundle = ca.PEM()
		opts.Network.FromEnv = false
		return scanReport(ctx, opts)
	}
	return env, d
}

// openaiLinkHosts are the hosts of the openai provider links a fix plan can carry.
var openaiLinkHosts = []string{"platform.openai.com", "help.openai.com"}

// liveReport scans the fixture with live verification against the fake server and
// returns the JSON Report and the id of the openai finding.
func liveReport(t *testing.T, fx fixFixture) (string, string) {
	t.Helper()
	_, d := newRecordingEnv(t, append([]string{"api.openai.com"}, openaiLinkHosts...)...)
	r := runWith(t, d, "scan", fx.dir, "--include-test-keys", "--deterministic", "--format", "json")
	if r.code != ExitFindings {
		t.Fatalf("live scan code=%d stderr=%q", r.code, r.stderr)
	}
	return r.stdout, openaiID(t, r.stdout, tokenhound.StatusLive)
}

// offlineReport scans the fixture with --no-verify and returns the JSON Report and
// the id of the openai finding.
func offlineReport(t *testing.T, fx fixFixture) (string, string) {
	t.Helper()
	r := runWith(t, scanDeps(t), "scan", fx.dir, "--no-verify", "--include-test-keys", "--deterministic", "--format", "json")
	if r.code != ExitOK {
		t.Fatalf("offline scan code=%d stderr=%q", r.code, r.stderr)
	}
	return r.stdout, openaiID(t, r.stdout, tokenhound.StatusNotVerified)
}

func openaiID(t *testing.T, js string, want tokenhound.Status) string {
	t.Helper()
	rep := decodeReport(t, js)
	for _, f := range rep.Findings {
		if f.Provider == "openai" {
			if f.Status != want {
				t.Fatalf("openai finding is %s, want %s", f.Status, want)
			}
			return f.ID
		}
	}
	t.Fatalf("no openai finding in:\n%s", js)
	return ""
}

// writeReportFile writes js to a report file and returns its path.
func writeReportFile(t *testing.T, js string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "r.json")
	if err := os.WriteFile(p, []byte(js), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// fromDeps are scanDeps whose scan and opener fail the test when called, plus the
// opener calls they record when open is set.
func fromDeps(t *testing.T) deps {
	t.Helper()
	d := scanDeps(t)
	d.scan = func(context.Context, tokenhound.Options) (*tokenhound.Report, error) {
		t.Error("fix --from ran a scan")
		return nil, errors.New("no scan")
	}
	d.scanProgress = nil
	return d
}

// fakeOpener records the URLs it is asked to open and returns err.
type fakeOpener struct {
	urls []string
	err  error
}

func (o *fakeOpener) open(u string) error {
	o.urls = append(o.urls, u)
	return o.err
}

// editReport decodes js, applies edit to the finding with id and re-encodes it.
func editReport(t *testing.T, js, id string, edit func(f map[string]any)) string {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal([]byte(js), &doc); err != nil {
		t.Fatal(err)
	}
	for _, f := range doc["findings"].([]any) {
		if m := f.(map[string]any); m["id"] == id {
			edit(m)
		}
	}
	b, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// revokeStep returns the revoke step of a finding map.
func revokeStep(t *testing.T, f map[string]any) map[string]any {
	t.Helper()
	for _, s := range f["fix_plan"].(map[string]any)["steps"].([]any) {
		if m := s.(map[string]any); m["kind"] == "revoke" {
			return m
		}
	}
	t.Fatal("no revoke step")
	return nil
}

func assertNoLeak(t *testing.T, r result, keys ...string) {
	t.Helper()
	assertNoLeaks(t, "output", map[string]string{"stdout": r.stdout, "stderr": r.stderr}, keys)
}

func TestFixFromFileGoldens(t *testing.T) {
	fx := newFixFixture(t)
	live, liveID := liveReport(t, fx)
	offline, offID := offlineReport(t, fx)
	livePath, offPath := writeReportFile(t, live), writeReportFile(t, offline)
	tests := []struct {
		golden string
		args   []string
	}{
		{"fix/live.txt.golden", []string{"fix", liveID, "--from", livePath}},
		{"fix/live.json.golden", []string{"fix", liveID, "--from", livePath, "--format", "json"}},
		{"fix/unverified.txt.golden", []string{"fix", offID, "--from", offPath}},
		{"fix/unverified.json.golden", []string{"fix", offID, "--from", offPath, "--format", "json"}},
	}
	for _, tc := range tests {
		t.Run(tc.golden, func(t *testing.T) {
			before := netx.Dials()
			r := runWith(t, fromDeps(t), tc.args...)
			if r.code != ExitOK || r.stderr != "" {
				t.Fatalf("code=%d stderr=%q", r.code, r.stderr)
			}
			if got := netx.Dials(); got != before {
				t.Errorf("fix --from dialled %d times", got-before)
			}
			golden(t, tc.golden, r.stdout)
			assertNoLeak(t, r, fx.key)
		})
	}
}

func TestFixTerminalShape(t *testing.T) {
	fx := newFixFixture(t)
	live, id := liveReport(t, fx)
	r := runWith(t, fromDeps(t), "fix", id, "--from", writeReportFile(t, live))
	lines := strings.Split(r.stdout, "\n")
	if !strings.HasPrefix(lines[0], "LIVE  OpenAI  sk-") || !strings.HasSuffix(lines[0], "/day") {
		t.Errorf("header = %q", lines[0])
	}
	if !strings.HasPrefix(lines[1], "How: ") || !strings.Contains(lines[1], " tokens/min x $") || !strings.Contains(lines[1], " x 1,440 = $") {
		t.Errorf("How line = %q", lines[1])
	}
	if lines[2] != "" || lines[3] != "1. Revoke the key" {
		t.Errorf("first step = %q %q", lines[2], lines[3])
	}
	if !strings.Contains(r.stdout, "\n   "+fixRevokeURL+"\n") || !strings.Contains(r.stdout, "\n   - .env:1\n") {
		t.Errorf("revoke URL or location missing:\n%s", r.stdout)
	}
	if !strings.HasSuffix(r.stdout, "\n") || strings.HasSuffix(r.stdout, "\n\n") {
		t.Errorf("output must end with exactly one newline:\n%q", r.stdout)
	}
}

func TestFixFromStdin(t *testing.T) {
	fx := newFixFixture(t)
	live, id := liveReport(t, fx)
	want := runWith(t, fromDeps(t), "fix", id, "--from", writeReportFile(t, live))
	d := fromDeps(t)
	d.stdin = strings.NewReader(live)
	before := netx.Dials()
	r := runWith(t, d, "fix", id, "--from", "-")
	if r.code != ExitOK || r.stdout != want.stdout || r.stderr != "" {
		t.Fatalf("code=%d stdout differs from file: %v stderr=%q", r.code, r.stdout != want.stdout, r.stderr)
	}
	if netx.Dials() != before {
		t.Error("fix --from - dialled")
	}
}

// TestFixRescanFlags checks that the scan flags reach the public scan once.
func TestFixRescanFlags(t *testing.T) {
	fx := newFixFixture(t)
	offline, id := offlineReport(t, fx)
	rep := decodeReport(t, offline)
	d := scanDeps(t)
	var calls int
	var got tokenhound.Options
	d.scan = func(_ context.Context, opts tokenhound.Options) (*tokenhound.Report, error) {
		calls++
		got = opts
		return &rep, nil
	}
	r := runWith(t, d, "fix", id, fx.dir, "--no-verify", "--history", "--include-test-keys", "--include-ignored", "--deterministic", "--timeout", "90s")
	if r.code != ExitOK {
		t.Fatalf("code=%d stderr=%q", r.code, r.stderr)
	}
	if calls != 1 {
		t.Fatalf("scan called %d times", calls)
	}
	wantSources := []tokenhound.Source{tokenhound.Path(fx.dir), tokenhound.History(fx.dir, tokenhound.HistoryOptions{})}
	if !slices.Equal(got.Sources, wantSources) {
		t.Errorf("sources = %v, want %v", got.Sources, wantSources)
	}
	if !got.Verify.Disabled || !got.IncludeTestKeys || !got.IncludeIgnored || !got.Deterministic || got.Timeout.String() != "1m30s" {
		t.Errorf("options not passed: %+v", got)
	}
	if !strings.Contains(r.stdout, "1. Revoke the key") {
		t.Errorf("no plan:\n%s", r.stdout)
	}

	// --staged and --since reach the sources too; --staged replaces the working tree.
	calls = 0
	r = runWith(t, d, "fix", id, fx.dir, "--since", "v1", "--staged")
	wantSources = []tokenhound.Source{tokenhound.History(fx.dir, tokenhound.HistoryOptions{Since: "v1"}), tokenhound.Staged(fx.dir)}
	if r.code != ExitOK || calls != 1 || !slices.Equal(got.Sources, wantSources) {
		t.Errorf("code=%d calls=%d sources=%v", r.code, calls, got.Sources)
	}
}

// TestFixRescanWritesNothing runs the real public scan and checks the plan matches
// the one read from the saved Report and no file appears in the scanned dir or cwd.
func TestFixRescanWritesNothing(t *testing.T) {
	fx := newFixFixture(t)
	offline, id := offlineReport(t, fx)
	want := runWith(t, fromDeps(t), "fix", id, "--from", writeReportFile(t, offline))

	cwd := t.TempDir()
	t.Chdir(cwd)
	before := dirNames(t, fx.dir)
	r := runWith(t, scanDeps(t), "fix", id, fx.dir, "--no-verify", "--include-test-keys", "--deterministic")
	if r.code != ExitOK || r.stdout != want.stdout {
		t.Fatalf("code=%d stderr=%q\n got: %s\nwant: %s", r.code, r.stderr, r.stdout, want.stdout)
	}
	if after := dirNames(t, fx.dir); !slices.Equal(before, after) {
		t.Errorf("scanned dir changed: %v -> %v", before, after)
	}
	if names := dirNames(t, cwd); len(names) != 0 {
		t.Errorf("fix wrote %v to the working directory", names)
	}
	assertNoLeak(t, r, fx.key)

	// Standard input as the path: the same key read from stdin has the same id.
	d := scanDeps(t)
	d.stdin = strings.NewReader("OPENAI_API_KEY=" + fx.key + "\n")
	r = runWith(t, d, "fix", id, "-", "--no-verify", "--include-test-keys")
	if r.code != ExitOK || !strings.Contains(r.stdout, "\n   - stdin:1\n") {
		t.Errorf("stdin rescan code=%d stdout=%q stderr=%q", r.code, r.stdout, r.stderr)
	}
	assertNoLeak(t, r, fx.key)
}

func dirNames(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}

func TestFixUsageErrors(t *testing.T) {
	fx := newFixFixture(t)
	offline, id := offlineReport(t, fx)
	good := writeReportFile(t, offline)
	dir := t.TempDir()
	notJSON := filepath.Join(dir, "bad.json")
	if err := os.WriteFile(notJSON, []byte("not json {"), 0o600); err != nil {
		t.Fatal(err)
	}
	notReport := filepath.Join(dir, "other.json")
	if err := os.WriteFile(notReport, []byte(`{"meta":{"schema_version":1},"hello":"world"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	newer := writeReportFile(t, strings.Replace(offline, `"schema_version": 1`, `"schema_version": 2`, 1))
	fractional := writeReportFile(t, strings.Replace(offline, `"schema_version": 1`, `"schema_version": 1.5`, 1))
	missing := filepath.Join(dir, "nope.json")
	const absent = "th_0000000000000000"
	const form = "Usage: tokenhound fix <id> [path|-] [--from <report.json>] [flags]\n"
	// A path is shown with forward slashes on every OS (C:/Users/..., not C:\\Users\\...).
	q := func(p string) string { return `"` + filepath.ToSlash(p) + `"` }

	tests := []struct {
		name string
		args []string
		msg  string
	}{
		{"short id", []string{"fix", "th_123", "--from", good}, `invalid finding id "th_123": ids are th_ followed by 16 lowercase hex digits`},
		{"upper prefix", []string{"fix", "TH_" + id[3:], "--from", good}, `invalid finding id "TH_` + id[3:] + `": ids are th_ followed by 16 lowercase hex digits`},
		{"upper hex", []string{"fix", "th_3F9A3F9A3F9A3F9A"}, `invalid finding id "th_3F9A3F9A3F9A3F9A": ids are th_ followed by 16 lowercase hex digits`},
		{"no id", []string{"fix"}, "fix needs a finding id"},
		{"too many", []string{"fix", id, "a", "b"}, "fix takes an id and at most one path or -, got 3 arguments"},
		{"absent from file", []string{"fix", absent, "--from", good}, "No finding " + absent + " in this report. Run tokenhound scan to list findings."},
		{"missing file", []string{"fix", id, "--from", missing}, "cannot read report file " + q(missing)},
		{"directory", []string{"fix", id, "--from", dir}, "cannot read report file " + q(dir)},
		{"not json", []string{"fix", id, "--from", notJSON}, q(notJSON) + ` is not a valid TokenHound report (docs/schema/report.v1.json)`},
		{"not a report", []string{"fix", id, "--from", notReport}, q(notReport) + ` is not a valid TokenHound report (docs/schema/report.v1.json)`},
		{"fractional version", []string{"fix", id, "--from", fractional}, q(fractional) + ` is not a valid TokenHound report (docs/schema/report.v1.json)`},
		{"newer", []string{"fix", id, "--from", newer}, q(newer) + ` is report schema_version 2; this tokenhound reads version 1. Upgrade tokenhound.`},
		{"path with from", []string{"fix", id, fx.dir, "--from", good}, "--from reads a saved report; drop the path argument"},
		{"stdin path with stdin from", []string{"fix", id, "-", "--from", "-"}, "--from reads a saved report; drop the path argument"},
		{"empty from", []string{"fix", id, "--from", ""}, "--from needs a report file or -"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			d := fromDeps(t)
			d.stdin = failReader{t}
			r := runWith(t, d, tc.args...)
			if r.code != ExitUsage || r.stdout != "" {
				t.Fatalf("code=%d stdout=%q stderr=%q", r.code, r.stdout, r.stderr)
			}
			want := "Error: " + tc.msg + "\n" + form
			if r.stderr != want {
				t.Errorf("stderr\n got: %q\nwant: %q", r.stderr, want)
			}
		})
	}

	// An id that is not in a re-scanned Report.
	r := runWith(t, scanDeps(t), "fix", absent, fx.dir, "--no-verify", "--include-test-keys")
	if r.code != ExitUsage || r.stderr != "Error: No finding "+absent+" in this report. Run tokenhound scan to list findings.\n"+form {
		t.Errorf("rescan absent: code=%d stderr=%q", r.code, r.stderr)
	}
	// fix registers neither -o nor --all nor --fail-on-*.
	for _, flag := range []string{"-o", "--all", "--fail-on-status"} {
		r := runWith(t, fromDeps(t), "fix", id, "--from", good, flag, "x")
		if r.code != ExitUsage {
			t.Errorf("%s accepted by fix: code=%d", flag, r.code)
		}
	}
}

// failReader fails the test when read: fix must not read standard input.
type failReader struct{ t *testing.T }

func (f failReader) Read([]byte) (int, error) {
	f.t.Error("standard input was read")
	return 0, errors.New("unexpected read")
}

func TestFixOpen(t *testing.T) {
	fx := newFixFixture(t)
	live, id := liveReport(t, fx)
	path := writeReportFile(t, live)
	plain := runWith(t, fromDeps(t), "fix", id, "--from", path).stdout

	t.Run("terminal", func(t *testing.T) {
		o := &fakeOpener{}
		d := fromDeps(t)
		d.openURL = o.open
		r := runWith(t, d, "fix", id, "--from", path, "--open")
		if r.code != ExitOK || r.stderr != "" {
			t.Fatalf("code=%d stderr=%q", r.code, r.stderr)
		}
		if !slices.Equal(o.urls, []string{fixRevokeURL}) {
			t.Errorf("opener calls = %q", o.urls)
		}
		if want := plain + "\nOpened " + fixRevokeURL + " in your browser\n"; r.stdout != want {
			t.Errorf("stdout\n got: %q\nwant: %q", r.stdout, want)
		}
	})
	t.Run("json", func(t *testing.T) {
		o := &fakeOpener{}
		d := fromDeps(t)
		d.openURL = o.open
		r := runWith(t, d, "fix", id, "--from", path, "--open", "--format", "json")
		if r.code != ExitOK || r.stderr != "Opened "+fixRevokeURL+" in your browser\n" {
			t.Fatalf("code=%d stderr=%q", r.code, r.stderr)
		}
		dec := json.NewDecoder(strings.NewReader(r.stdout))
		dec.DisallowUnknownFields()
		var env struct {
			SchemaVersion int                      `json:"schema_version"`
			ID            string                   `json:"id"`
			Provider      string                   `json:"provider"`
			Status        tokenhound.Status        `json:"status"`
			Redacted      string                   `json:"redacted"`
			FixPlan       tokenhound.FixPlanResult `json:"fix_plan"`
		}
		if err := dec.Decode(&env); err != nil {
			t.Fatalf("stdout is not only the envelope: %v\n%s", err, r.stdout)
		}
		if dec.More() || env.ID != id || env.SchemaVersion != 1 || env.Provider != "openai" || env.Status != tokenhound.StatusLive || len(env.FixPlan.Steps) == 0 {
			t.Errorf("envelope = %+v", env)
		}
		if len(o.urls) != 1 {
			t.Errorf("opener calls = %q", o.urls)
		}
	})
	t.Run("opener fails", func(t *testing.T) {
		o := &fakeOpener{err: errors.New("no browser")}
		d := fromDeps(t)
		d.openURL = o.open
		r := runWith(t, d, "fix", id, "--from", path, "--open")
		if r.code != ExitOK || r.stdout != plain {
			t.Fatalf("code=%d stdout=%q", r.code, r.stdout)
		}
		if want := "Warning: could not open a browser; open " + fixRevokeURL + " yourself\n"; r.stderr != want {
			t.Errorf("stderr = %q, want %q", r.stderr, want)
		}
	})
	noURL := map[string]func(step map[string]any){
		"no url":    func(s map[string]any) { delete(s, "url") },
		"http url":  func(s map[string]any) { s["url"] = "http://platform.openai.com/api-keys" },
		"file url":  func(s map[string]any) { s["url"] = "file:///etc/passwd" },
		"space":     func(s map[string]any) { s["url"] = "https://platform.openai.com/a b" },
		"quote":     func(s map[string]any) { s["url"] = `https://platform.openai.com/"x` },
		"no host":   func(s map[string]any) { s["url"] = "https:///api-keys" },
		"userinfo":  func(s map[string]any) { s["url"] = "https://platform.openai.com@evil.example/" },
		"non-ascii": func(s map[string]any) { s["url"] = "https://platform.openai.com/é" },
	}
	for name, edit := range noURL {
		t.Run(name, func(t *testing.T) {
			edited := editReport(t, live, id, func(f map[string]any) { edit(revokeStep(t, f)) })
			o := &fakeOpener{}
			d := fromDeps(t)
			d.openURL = o.open
			r := runWith(t, d, "fix", id, "--from", writeReportFile(t, edited), "--open")
			if r.code != ExitOK || !strings.Contains(r.stdout, "1. Revoke the key") {
				t.Fatalf("code=%d stdout=%q stderr=%q", r.code, r.stdout, r.stderr)
			}
			if r.stderr != "Warning: no revoke page to open for this finding\n" {
				t.Errorf("stderr = %q", r.stderr)
			}
			if len(o.urls) != 0 {
				t.Errorf("opener called with %q", o.urls)
			}
		})
	}
}

// TestFixPlanMissing reads a Report without fix_plan: the plan is built from the
// embedded snapshot, identical to the stored one, with no network call.
func TestFixPlanMissing(t *testing.T) {
	fx := newFixFixture(t)
	live, id := liveReport(t, fx)
	want := runWith(t, fromDeps(t), "fix", id, "--from", writeReportFile(t, live))
	stripped := editReport(t, live, id, func(f map[string]any) { delete(f, "fix_plan") })
	if strings.Contains(stripped, `"fix_plan"`) {
		t.Fatal("fix_plan not removed")
	}
	before := netx.Dials()
	r := runWith(t, fromDeps(t), "fix", id, "--from", writeReportFile(t, stripped))
	if r.code != ExitOK || r.stdout != want.stdout {
		t.Fatalf("code=%d stderr=%q\n got: %s\nwant: %s", r.code, r.stderr, r.stdout, want.stdout)
	}
	if netx.Dials() != before {
		t.Error("plan rebuild dialled")
	}
}

// TestFixSanitizesUntrustedReport feeds a schema-valid Report whose strings carry
// escape sequences and non-ASCII text: every output byte stays printable ASCII
// (runWith asserts it) and no escape reaches the terminal.
func TestFixSanitizesUntrustedReport(t *testing.T) {
	fx := newFixFixture(t)
	live, id := liveReport(t, fx)
	var doc map[string]any
	if err := json.Unmarshal([]byte(live), &doc); err != nil {
		t.Fatal(err)
	}
	doc["providers"].(map[string]any)["openai"].(map[string]any)["name"] = "Open\x1b[31mAI é"
	b, _ := json.Marshal(doc)
	edited := editReport(t, string(b), id, func(f map[string]any) {
		s := revokeStep(t, f)
		s["title"] = "Revoke\x1b]0;pwned\x07 \u2014 now"
		s["detail"] = "line one\r\nline\ttwo"
	})
	for _, format := range []string{"terminal", "json"} {
		r := runWith(t, fromDeps(t), "fix", id, "--from", writeReportFile(t, edited), "--format", format)
		if r.code != ExitOK {
			t.Fatalf("%s: code=%d stderr=%q", format, r.code, r.stderr)
		}
		if strings.ContainsAny(r.stdout, "\x1b\x07\r\t") {
			t.Errorf("%s: control byte in output: %q", format, r.stdout)
		}
	}
}

// TestFixNeverContactsRevokeHosts runs fix through the recording proxy, with and
// without --open, from a re-scan and from a saved Report: only the verify host is
// ever contacted, never a revoke_url or rotate_doc host.
func TestFixNeverContactsRevokeHosts(t *testing.T) {
	fx := newFixFixture(t)
	reg := embeddedRegistry(t)
	p, ok := reg.Provider("openai")
	if !ok {
		t.Fatal("no openai provider")
	}
	var linkHosts []string
	for _, raw := range []string{p.RevokeURL, p.RotateDoc, p.UsageURL} {
		if raw == "" {
			continue
		}
		u, err := url.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Contains(linkHosts, u.Hostname()) {
			linkHosts = append(linkHosts, u.Hostname())
		}
	}
	if len(linkHosts) < 2 {
		t.Fatalf("openai links: %v", linkHosts)
	}
	for _, open := range []bool{false, true} {
		env, d := newRecordingEnv(t, append([]string{"api.openai.com"}, linkHosts...)...)
		o := &fakeOpener{}
		d.openURL = o.open
		scan := runWith(t, d, "scan", fx.dir, "--include-test-keys", "--deterministic", "--format", "json")
		id := openaiID(t, scan.stdout, tokenhound.StatusLive)
		args := []string{"fix", id, fx.dir, "--include-test-keys"}
		if open {
			args = append(args, "--open")
		}
		r := runWith(t, d, args...)
		if r.code != ExitOK {
			t.Fatalf("open=%v code=%d stderr=%q", open, r.code, r.stderr)
		}
		fromArgs := []string{"fix", id, "--from", writeReportFile(t, scan.stdout)}
		if open {
			fromArgs = append(fromArgs, "--open")
		}
		if r := runWith(t, d, fromArgs...); r.code != ExitOK {
			t.Fatalf("open=%v from: code=%d stderr=%q", open, r.code, r.stderr)
		}
		for _, c := range env.proxy.Connects() {
			if c != "api.openai.com:443" {
				t.Errorf("open=%v: proxy saw CONNECT %s", open, c)
			}
		}
		if len(env.proxy.Connects()) == 0 {
			t.Errorf("open=%v: the recording proxy saw no traffic, so the check proves nothing", open)
		}
		if open && len(o.urls) != 2 {
			t.Errorf("opener calls = %q", o.urls)
		}
		if !open && len(o.urls) != 0 {
			t.Errorf("opener called without --open: %q", o.urls)
		}
		assertNoLeak(t, r, fx.key)
	}
}

// TestQuotePath: a path in a message has forward slashes on every OS, so a Windows
// path is not shown with doubled backslashes (first GitHub CI run), and a control
// character stays escaped.
func TestQuotePath(t *testing.T) {
	if got, want := quotePath(filepath.Join("dir", "r.json")), `"dir/r.json"`; got != want {
		t.Errorf("quotePath = %s, want %s", got, want)
	}
	if got, want := quotePath("a\x1bb.json"), `"a\x1bb.json"`; got != want {
		t.Errorf("control character: %s, want %s", got, want)
	}
	if runtime.GOOS == "windows" {
		if got, want := quotePath(`C:\Users\RUNNER~1\r.json`), `"C:/Users/RUNNER~1/r.json"`; got != want {
			t.Errorf("windows path: %s, want %s", got, want)
		}
	}
}
