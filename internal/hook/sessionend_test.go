package hook

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	tokenhound "github.com/aiagentpro/tokenhound/pkg/tokenhound"
)

func boolPtr(b bool) *bool { return &b }

// newFinding is an unsuppressed finding new vs the baseline at path:line.
func newFinding(id string, st tokenhound.Status, path string, line int) tokenhound.Finding {
	return tokenhound.Finding{ID: id, Provider: "openai", Detector: "openai.project-key", Status: st,
		Redacted: "sk-pro...a1b2 (51)", NewVsBaseline: boolPtr(true),
		Locations: []tokenhound.Location{{Path: path, Line: line}}}
}

func TestParseSessionEnd(t *testing.T) {
	ok := `{"session_id":"s","transcript_path":"/t.jsonl","cwd":"/w","hook_event_name":"SessionEnd","reason":"clear"}`
	p, err := ParseSessionEnd(strings.NewReader(ok))
	if err != nil || p != (SessionPayload{SessionID: "s", TranscriptPath: "/t.jsonl", Cwd: "/w", Reason: "clear"}) {
		t.Errorf("%+v %v", p, err)
	}
	for _, bad := range []string{"", "not json", `{"session_id":"s"}`, `{"hook_event_name":"PreToolUse"}`, `{"hook_event_name":"SessionEnd","cwd":1}`} {
		if _, err := ParseSessionEnd(strings.NewReader(bad)); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	big := `{"hook_event_name":"SessionEnd","x":"` + strings.Repeat("a", MaxPayloadBytes) + `"}`
	if _, err := ParseSessionEnd(strings.NewReader(big)); err == nil {
		t.Error("accepted an oversized payload")
	}
}

func TestPlanSessionFiles(t *testing.T) {
	home, cwd := t.TempDir(), t.TempDir()
	homeFiles := []string{filepath.Join(home, ".claude", "settings.json"), filepath.Join(home, ".claude.json")}
	projects := filepath.Join(home, ".claude", "projects", "p")
	if err := os.MkdirAll(projects, 0o700); err != nil {
		t.Fatal(err)
	}
	tr := filepath.Join(projects, "s.jsonl")
	if err := os.WriteFile(tr, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	realTr, _ := filepath.EvalSymlinks(tr)

	plan := PlanSessionFiles(filepath.Join(home, ".claude"), homeFiles, SessionPayload{Cwd: cwd, TranscriptPath: tr})
	want := append(append([]string{}, homeFiles...), filepath.Join(cwd, ".claude", "settings.local.json"), filepath.Join(cwd, ".claude", "settings.json"))
	if strings.Join(plan.Settings, "|") != strings.Join(want, "|") || plan.Transcript != realTr || len(plan.Warnings) != 0 {
		t.Errorf("plan %+v", plan)
	}
	// cwd = home: ~/.claude/settings.json is listed once.
	plan = PlanSessionFiles(filepath.Join(home, ".claude"), homeFiles, SessionPayload{Cwd: home})
	if len(plan.Settings) != 3 || plan.Transcript != "" {
		t.Errorf("cwd home %+v", plan)
	}
	// Relative, missing or file cwd: no project files.
	f := filepath.Join(cwd, "file")
	_ = os.WriteFile(f, nil, 0o600)
	for _, c := range []string{"rel/dir", filepath.Join(cwd, "missing"), f, ""} {
		if plan := PlanSessionFiles(filepath.Join(home, ".claude"), homeFiles, SessionPayload{Cwd: c}); len(plan.Settings) != 2 {
			t.Errorf("cwd %q: %+v", c, plan)
		}
	}
	// A missing transcript is skipped silently.
	if plan := PlanSessionFiles(filepath.Join(home, ".claude"), nil, SessionPayload{TranscriptPath: filepath.Join(projects, "gone.jsonl")}); plan.Transcript != "" || len(plan.Warnings) != 0 {
		t.Errorf("missing transcript %+v", plan)
	}
	outsideFile := filepath.Join(cwd, "x.jsonl")
	_ = os.WriteFile(outsideFile, nil, 0o600)
	outside := []string{"relative.jsonl", filepath.Join(projects, "s.txt"), outsideFile, filepath.Join(home, ".claude", "x.jsonl")}
	if runtime.GOOS != "windows" {
		link := filepath.Join(projects, "link.jsonl")
		if err := os.Symlink(outsideFile, link); err == nil {
			outside = append(outside, link)
		}
		outside = append(outside, "/etc/x.jsonl")
	}
	for _, p := range outside {
		_ = os.WriteFile(filepath.Join(home, ".claude", "x.jsonl"), nil, 0o600)
		plan := PlanSessionFiles(filepath.Join(home, ".claude"), nil, SessionPayload{TranscriptPath: p})
		if plan.Transcript != "" || len(plan.Warnings) != 1 || plan.Warnings[0] != CodeTranscriptOutside {
			t.Errorf("transcript %q: %+v", p, plan)
		}
	}
	if plan := PlanSessionFiles("", nil, SessionPayload{TranscriptPath: tr}); plan.Transcript != "" || len(plan.Warnings) != 1 {
		t.Errorf("no home %+v", plan)
	}
}

// TestPlanSessionFilesConfigDir: with CLAUDE_CONFIG_DIR the transcript must lie under
// $CLAUDE_CONFIG_DIR/projects/, and one under ~/.claude/projects/ is outside.
func TestPlanSessionFilesConfigDir(t *testing.T) {
	home, moved := t.TempDir(), t.TempDir()
	in := filepath.Join(moved, "projects", "p", "s.jsonl")
	old := filepath.Join(home, ".claude", "projects", "p", "s.jsonl")
	for _, f := range []string{in, old} {
		if err := os.MkdirAll(filepath.Dir(f), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(f, []byte("{}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	realIn, _ := filepath.EvalSymlinks(in)
	if plan := PlanSessionFiles(moved, nil, SessionPayload{TranscriptPath: in}); plan.Transcript != realIn || len(plan.Warnings) != 0 {
		t.Errorf("moved transcript %+v", plan)
	}
	if plan := PlanSessionFiles(moved, nil, SessionPayload{TranscriptPath: old}); plan.Transcript != "" || len(plan.Warnings) != 1 {
		t.Errorf("old-home transcript %+v", plan)
	}
}

func TestDisplayLocation(t *testing.T) {
	home := t.TempDir()
	cwd := filepath.Join(home, "work")
	abs := func(p ...string) string { return filepath.ToSlash(filepath.Join(p...)) }
	other := t.TempDir()
	for _, tc := range []struct {
		loc  tokenhound.Location
		want string
	}{
		{tokenhound.Location{Path: abs(cwd, ".claude", "settings.local.json"), Line: 14}, ".claude/settings.local.json:14"},
		{tokenhound.Location{Path: abs(home, ".claude.json"), Line: 3}, "~/.claude.json:3"},
		{tokenhound.Location{Path: abs(other, "x.json")}, abs(other, "x.json")},
	} {
		if got := DisplayLocation(tc.loc, cwd, home); got != tc.want {
			t.Errorf("DisplayLocation(%q) = %q, want %q", tc.loc.Path, got, tc.want)
		}
	}
	if got := DisplayLocation(tokenhound.Location{Path: abs(home, "a")}, "", "relative"); got != abs(home, "a") {
		t.Errorf("no bases: %q", got)
	}
	if runtime.GOOS != "windows" {
		link := filepath.Join(t.TempDir(), "home")
		if err := os.Symlink(home, link); err == nil {
			real, _ := filepath.EvalSymlinks(home)
			if got := DisplayLocation(tokenhound.Location{Path: abs(real, ".claude.json")}, "", link); got != "~/.claude.json" {
				t.Errorf("resolved home: %q", got)
			}
		}
	}
}

func TestSessionNotice(t *testing.T) {
	rep := report()
	loc := func(f tokenhound.Finding) string { return f.Locations[0].Path }
	if SessionNotice(nil, rep, loc) != nil {
		t.Error("notice without findings")
	}
	live := newFinding("th_3f9a1c2e7b6d4a10", tokenhound.StatusLive, ".claude/settings.local.json:14", 0)
	got := SessionNotice([]tokenhound.Finding{live}, rep, loc)
	want := "TokenHound: 1 new live OpenAI key in .claude/settings.local.json:14 (sk-pro...a1b2 (51)). Run: tokenhound fix th_3f9a1c2e7b6d4a10"
	if len(got) != 1 || got[0] != want {
		t.Errorf("one: %q", got)
	}
	dead := newFinding("th_0000000000000001", tokenhound.StatusDead, "x", 0)
	if got := SessionNotice([]tokenhound.Finding{dead}, rep, loc); !strings.Contains(got[0], "1 new dead OpenAI key") {
		t.Errorf("dead: %q", got)
	}
	unv := newFinding("th_0000000000000002", tokenhound.StatusUnknown, "y", 0)
	unv.Provider = "acme"
	got = SessionNotice([]tokenhound.Finding{unv, live}, nil, loc)
	if len(got) != 2 || got[0] != "TokenHound: 2 new keys in Claude Code files after this session, first an unverified acme key in y (sk-pro...a1b2 (51))." ||
		got[1] != "Run: tokenhound fix th_0000000000000002, or tokenhound agents to see all." {
		t.Errorf("many: %q", got)
	}
	got = SessionNotice([]tokenhound.Finding{live, dead}, rep, loc)
	if !strings.Contains(got[0], "first a live OpenAI key") {
		t.Errorf("many live: %q", got)
	}
}

// sessionFixture is a home with settings and a state directory.
type sessionFixture struct {
	home, stateDir, settings string
	stderr                   bytes.Buffer
}

func newSessionFixture(t *testing.T) *sessionFixture {
	t.Helper()
	f := &sessionFixture{home: t.TempDir()}
	f.stateDir = StateDir(t.TempDir())
	f.settings = filepath.Join(f.home, ".claude", "settings.json")
	if err := os.MkdirAll(filepath.Dir(f.settings), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f.settings, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *sessionFixture) config(scan ScanFunc) SessionConfig {
	return SessionConfig{Scan: scan, Home: f.home, HomeFiles: []string{f.settings}, StateDir: f.stateDir,
		Now: func() time.Time { return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC) }}
}

func (f *sessionFixture) run(t *testing.T, cfg SessionConfig, payload string) LastSession {
	t.Helper()
	f.stderr.Reset()
	RunSessionEnd(context.Background(), &f.stderr, strings.NewReader(payload), cfg)
	ls, _, _ := ReadLastSession(f.stateDir)
	return ls
}

const endPayload = `{"session_id":"s1","hook_event_name":"SessionEnd","transcript_path":"","cwd":""}`

func TestRunSessionEnd(t *testing.T) {
	f := newSessionFixture(t)
	a := newFinding("th_00000000000000aa", tokenhound.StatusNotVerified, filepath.ToSlash(filepath.Join(f.home, ".claude", "settings.json")), 2)
	var opts tokenhound.Options
	scan := func(_ context.Context, o tokenhound.Options) (*tokenhound.Report, error) {
		opts = o
		r := report(a)
		if o.Baseline != nil {
			for _, b := range o.Baseline.Findings {
				if b.ID == a.ID {
					r.Findings[0].NewVsBaseline = boolPtr(false)
				}
			}
		}
		return r, nil
	}
	ls := f.run(t, f.config(scan), endPayload)
	if !strings.HasPrefix(f.stderr.String(), "TokenHound: 1 new unverified OpenAI key in ~/.claude/settings.json:2 ") ||
		len(ls.Findings) != 1 || ls.SessionID != "s1" || ls.ScannedAt != "2026-01-02T03:04:05Z" {
		t.Fatalf("first run: %q %+v", f.stderr.String(), ls)
	}
	if opts.Timeout != SessionScanTimeout || opts.Limits.MaxFileBytes != SessionMaxFileBytes || opts.Baseline == nil {
		t.Errorf("options %+v", opts)
	}
	ls = f.run(t, f.config(scan), endPayload)
	if f.stderr.String() != "" || len(ls.Findings) != 1 {
		t.Errorf("second run: %q %+v", f.stderr.String(), ls)
	}
	b, err := ReadStateBaseline(f.stateDir)
	if err != nil || b == nil || len(b.Findings) != 1 || b.Findings[0].ID != a.ID {
		t.Errorf("baseline %+v %v", b, err)
	}
}

func TestRunSessionEndFailures(t *testing.T) {
	ok := func(context.Context, tokenhound.Options) (*tokenhound.Report, error) { return report(), nil }
	for _, tc := range []struct {
		name    string
		cfg     func(f *sessionFixture) SessionConfig
		payload string
		stderr  string
		warns   []string
	}{
		{name: "config invalid", cfg: func(f *sessionFixture) SessionConfig { c := f.config(ok); c.ConfigInvalid = true; return c },
			payload: endPayload, stderr: "TokenHound session scan warning: config_invalid.\n", warns: []string{CodeConfigInvalid}},
		{name: "payload", cfg: func(f *sessionFixture) SessionConfig { return f.config(ok) },
			payload: "{", stderr: "TokenHound session scan warning: payload_invalid.\n", warns: []string{CodePayloadInvalid}},
		{name: "no scan", cfg: func(f *sessionFixture) SessionConfig { return f.config(nil) },
			payload: endPayload, stderr: "TokenHound session scan warning: scan_failed.\n", warns: []string{CodeScanFailed}},
		{name: "scan error", cfg: func(f *sessionFixture) SessionConfig {
			return f.config(func(context.Context, tokenhound.Options) (*tokenhound.Report, error) { return nil, errors.New("x") })
		}, payload: endPayload, stderr: "TokenHound session scan warning: scan_failed.\n", warns: []string{CodeScanFailed}},
		{name: "scan panic", cfg: func(f *sessionFixture) SessionConfig {
			return f.config(func(context.Context, tokenhound.Options) (*tokenhound.Report, error) { panic("x") })
		}, payload: endPayload, stderr: "TokenHound session scan warning: internal_panic.\n", warns: []string{CodeInternalPanic}},
		{name: "backstop", cfg: func(f *sessionFixture) SessionConfig {
			c := f.config(func(ctx context.Context, _ tokenhound.Options) (*tokenhound.Report, error) {
				<-ctx.Done()
				time.Sleep(50 * time.Millisecond)
				return report(), nil
			})
			c.Backstop = 20 * time.Millisecond
			return c
		}, payload: endPayload, warns: []string{CodeTimeout}},
		{name: "partial", cfg: func(f *sessionFixture) SessionConfig {
			return f.config(func(context.Context, tokenhound.Options) (*tokenhound.Report, error) {
				r := report()
				r.Warnings = []tokenhound.Warning{{Code: CodeTimeout}, {Code: CodeFileTooLarge}, {Code: CodeFileUnreadable}, {Code: tokenhound.CodeReadFailed}}
				return r, nil
			})
		}, payload: endPayload, warns: []string{CodeTimeout, CodeFileTooLarge, CodeFileUnreadable}},
		{name: "outer panic", cfg: func(f *sessionFixture) SessionConfig {
			c := f.config(ok)
			c.Now = func() time.Time { panic("clock") }
			return c
		}, payload: endPayload, stderr: "TokenHound session scan warning: internal_panic.\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newSessionFixture(t)
			ls := f.run(t, tc.cfg(f), tc.payload)
			if f.stderr.String() != tc.stderr {
				t.Errorf("stderr %q, want %q", f.stderr.String(), tc.stderr)
			}
			if tc.warns != nil && strings.Join(ls.Warnings, ",") != strings.Join(tc.warns, ",") {
				t.Errorf("warnings %v, want %v", ls.Warnings, tc.warns)
			}
		})
	}
	// Disabled: nothing read, printed or written.
	f := newSessionFixture(t)
	c := f.config(ok)
	c.Disabled = true
	f.run(t, c, "garbage")
	if f.stderr.String() != "" {
		t.Errorf("disabled printed %q", f.stderr.String())
	}
	if _, err := os.Stat(f.stateDir); !os.IsNotExist(err) {
		t.Error("disabled wrote state")
	}
	// No files at all: nothing scanned, the state still records the run.
	f = newSessionFixture(t)
	c = f.config(nil)
	c.HomeFiles = nil
	if ls := f.run(t, c, endPayload); f.stderr.String() != "" || len(ls.Warnings) != 0 || ls.SessionID != "s1" {
		t.Errorf("no files: %q %+v", f.stderr.String(), ls)
	}
	// An unreadable last-session file is replaced, with state_invalid.
	f = newSessionFixture(t)
	if err := os.MkdirAll(f.stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(f.stateDir, LastSessionFile), []byte(`{"schema_version":1,"findings":[{"id":"bad"}]}`), 0o600)
	if ls := f.run(t, f.config(ok), endPayload); f.stderr.String() != "TokenHound session scan warning: state_invalid.\n" ||
		strings.Join(ls.Warnings, ",") != CodeStateInvalid {
		t.Errorf("bad last session: %q %+v", f.stderr.String(), ls)
	}
	// A state directory that cannot be written prints state_invalid once.
	if runtime.GOOS != "windows" {
		f = newSessionFixture(t)
		blocker := filepath.Join(t.TempDir(), "file")
		_ = os.WriteFile(blocker, nil, 0o600)
		c = f.config(ok)
		c.StateDir = filepath.Join(blocker, "state")
		f.run(t, c, endPayload)
		if f.stderr.String() != "TokenHound session scan warning: state_invalid.\n" {
			t.Errorf("unwritable: %q", f.stderr.String())
		}
	}
}

func TestStateFiles(t *testing.T) {
	dir := StateDir(t.TempDir())
	if ls, ok, err := ReadLastSession(dir); ok || err != nil || ls.SchemaVersion != 0 {
		t.Errorf("missing: %+v %v %v", ls, ok, err)
	}
	if b, err := ReadStateBaseline(dir); b != nil || err != nil {
		t.Errorf("missing baseline: %v %v", b, err)
	}
	if PendingFindings(dir) != nil || KeepPending(dir, func(SessionFinding) bool { return false }) != 0 {
		t.Error("pending without a file")
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Error("a read created the state directory")
	}
	ls := LastSession{SessionID: "s", Findings: []SessionFinding{{ID: "th_0000000000000001", Location: "caf\u00e9"}, {ID: "th_0000000000000002"}}}
	if err := WriteLastSession(dir, ls); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(filepath.Join(dir, LastSessionFile))
	if !bytes.Contains(data, []byte(`caf\u00e9`)) || !bytes.Contains(data, []byte(`"warnings": []`)) {
		t.Errorf("encoding %s", data)
	}
	if got := PendingFindings(dir); len(got) != 2 {
		t.Errorf("pending %+v", got)
	}
	before, _ := os.Stat(filepath.Join(dir, LastSessionFile))
	if n := KeepPending(dir, func(SessionFinding) bool { return true }); n != 2 {
		t.Errorf("keep all %d", n)
	}
	if after, _ := os.Stat(filepath.Join(dir, LastSessionFile)); !after.ModTime().Equal(before.ModTime()) {
		t.Error("an unchanged file was rewritten")
	}
	if n := KeepPending(dir, func(f SessionFinding) bool { return f.ID == "th_0000000000000002" }); n != 1 || len(PendingFindings(dir)) != 1 {
		t.Errorf("keep one %d", n)
	}
	for _, bad := range []string{"{", `{"schema_version":2}`, `{"schema_version":1,"findings":[{"id":"x"}]}`} {
		_ = os.WriteFile(filepath.Join(dir, LastSessionFile), []byte(bad), 0o600)
		if _, _, err := ReadLastSession(dir); !errors.Is(err, ErrState) {
			t.Errorf("%q: %v", bad, err)
		}
	}
	_ = os.WriteFile(filepath.Join(dir, BaselineStateFile), []byte(`{"schema_version":1}`), 0o600)
	if _, err := ReadStateBaseline(dir); !errors.Is(err, ErrState) {
		t.Errorf("bad baseline: %v", err)
	}
	_ = os.Remove(filepath.Join(dir, BaselineStateFile))
	if err := os.Mkdir(filepath.Join(dir, BaselineStateFile), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadStateBaseline(dir); !errors.Is(err, ErrState) {
		t.Errorf("directory baseline: %v", err)
	}
	if err := writeState("", "x", 1); !errors.Is(err, ErrState) {
		t.Errorf("empty dir: %v", err)
	}
	if err := writeState(dir, "x", func() {}); !errors.Is(err, ErrState) {
		t.Errorf("unencodable: %v", err)
	}
	if b, _ := encodeState("\U0001F600"); string(b) != "\"\\ud83d\\ude00\"\n" {
		t.Errorf("astral %s", b)
	}
}

func TestMergeBaseline(t *testing.T) {
	prev := &tokenhound.Baseline{SchemaVersion: 1, ToolVersion: "0.9", Findings: []tokenhound.BaselineFinding{{ID: "th_0000000000000002"}, {ID: "th_0000000000000002"}}}
	rep := report(
		tokenhound.Finding{ID: "th_0000000000000001", Provider: "openai"},
		tokenhound.Finding{ID: "th_0000000000000002"},
		tokenhound.Finding{ID: "th_0000000000000003", Suppressed: true},
	)
	rep.Meta.ToolVersion = "1.0"
	b := MergeBaseline(prev, rep)
	if len(b.Findings) != 2 || b.Findings[0].ID != "th_0000000000000001" || b.ToolVersion != "1.0" {
		t.Errorf("merged %+v", b)
	}
	if b := MergeBaseline(prev, nil); len(b.Findings) != 1 || b.ToolVersion != "0.9" {
		t.Errorf("prev only %+v", b)
	}
	if b := MergeBaseline(nil, nil); b.Findings == nil || len(b.Findings) != 0 {
		t.Errorf("empty %+v", b)
	}
}
