package cli

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	tokenhound "github.com/aiagentpro/tokenhound/pkg/tokenhound"
)

// manyReport is a Report with n live findings, verification on and history scanned.
func manyReport(n int) *tokenhound.Report {
	repo := tokenhound.Target{Kind: tokenhound.TargetRepo, ID: "r", Visibility: tokenhound.VisibilityPrivate}
	rep := &tokenhound.Report{
		Meta: tokenhound.Meta{
			SchemaVersion: 1, ToolVersion: "1.2.3", RegistrySnapshot: "2026.11.13", FilesScanned: 7,
			Verification: tokenhound.VerificationOn, HistoryScanned: true, CommitsScanned: 4,
		},
		Targets:      []tokenhound.Target{repo},
		Providers:    map[string]tokenhound.ProviderInfo{"openai": {Name: "OpenAI"}},
		Grade:        tokenhound.GradeD,
		GradeReasons: []string{"live_key: In repo r: live keys."},
	}
	for i := range n {
		d := tokenhound.USD(10)
		rep.Findings = append(rep.Findings, tokenhound.Finding{
			ID: "th_" + strings.Repeat("0", 15) + strconv.Itoa(i%10), Provider: "openai", Confidence: tokenhound.ConfidenceHigh,
			Redacted: "sk-pro...a1b2 (164)", Status: tokenhound.StatusLive, DollarsAtRiskPerDay: &d,
			Locations: []tokenhound.Location{{Target: repo, Kind: tokenhound.LocationFile, Path: "f" + strconv.Itoa(i), Line: 1}},
		})
	}
	return rep
}

// ttyRun runs args with fake scan results; stdout and stderr are TTYs when asked.
func ttyRun(t *testing.T, rep *tokenhound.Report, env map[string]string, outTTY, errTTY bool, args ...string) (stdout, stderr string, d deps) {
	t.Helper()
	var out, errOut bytes.Buffer
	d = scanDeps(t)
	d.scan = func(context.Context, tokenhound.Options) (*tokenhound.Report, error) { return rep, nil }
	d.scanProgress = func(_ context.Context, _ tokenhound.Options, progress func(int, int)) (*tokenhound.Report, error) {
		progress(1, 0)
		progress(2301, 412)
		return rep, nil
	}
	d.lookupEnv = func(k string) (string, bool) { v, ok := env[k]; return v, ok }
	d.isTTY = func(w io.Writer) bool {
		return (outTTY && w == io.Writer(&out)) || (errTTY && w == io.Writer(&errOut))
	}
	if code := run(append([]string{"scan", "."}, args...), &out, &errOut, d); code != ExitOK && code != ExitFindings {
		t.Fatalf("code=%d stderr=%q", code, errOut.String())
	}
	return out.String(), errOut.String(), d
}

func TestTerminalRowsAndAll(t *testing.T) {
	out, _, _ := ttyRun(t, manyReport(25), map[string]string{"NO_COLOR": "1"}, true, false)
	if strings.Count(out, "LIVE ") != 20 || !strings.Contains(out, "+5 more findings (see --format json)\n") {
		t.Errorf("default rows:\n%s", out)
	}
	out, _, _ = ttyRun(t, manyReport(25), map[string]string{"NO_COLOR": "1"}, true, false, "--all")
	if strings.Count(out, "LIVE ") != 25 || strings.Contains(out, "more findings") {
		t.Errorf("--all rows:\n%s", out)
	}
	if strings.Count(out, "Next: ") != 1 || !strings.Contains(out, "25 live keys, $250 a day at risk, grade D\n") {
		t.Errorf("summary:\n%s", out)
	}
}

func TestTerminalColourDecision(t *testing.T) {
	const esc = "\x1b["
	cases := []struct {
		name   string
		env    map[string]string
		tty    bool
		args   []string
		colour bool
	}{
		{"tty", nil, true, nil, true},
		{"not a tty", nil, false, nil, false},
		{"NO_COLOR", map[string]string{"NO_COLOR": "1"}, true, nil, false},
		{"empty NO_COLOR is unset", map[string]string{"NO_COLOR": ""}, true, nil, true},
		{"--no-color", nil, true, []string{"--no-color"}, false},
		{"TERM dumb", map[string]string{"TERM": "dumb"}, true, nil, false},
		{"--plain", nil, true, []string{"--plain"}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out, _, _ := ttyRun(t, manyReport(2), tc.env, tc.tty, false, tc.args...)
			if got := strings.Contains(out, esc); got != tc.colour {
				t.Errorf("colour = %v, want %v:\n%q", got, tc.colour, out)
			}
			if !strings.Contains(stripANSI(out), "LIVE") && !strings.Contains(stripANSI(out), "status: LIVE") {
				t.Errorf("status word missing:\n%q", out)
			}
		})
	}
}

func stripANSI(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == 0x1b {
			for i < len(s) && s[i] != 'm' {
				i++
			}
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func TestTerminalWidthPlainQuiet(t *testing.T) {
	out, _, _ := ttyRun(t, manyReport(1), map[string]string{"COLUMNS": "60"}, true, false)
	if !strings.Contains(stripANSI(out), "status: LIVE\nprovider: OpenAI\n") {
		t.Errorf("60 columns not stacked:\n%s", out)
	}
	out, _, _ = ttyRun(t, manyReport(1), map[string]string{"COLUMNS": "120"}, true, false)
	if strings.Contains(out, "status: LIVE") {
		t.Errorf("120 columns stacked:\n%s", out)
	}
	out, _, _ = ttyRun(t, manyReport(1), map[string]string{"COLUMNS": "junk"}, true, false)
	if strings.Contains(out, "status: LIVE") {
		t.Errorf("bad COLUMNS stacked:\n%s", out)
	}
	out, _, _ = ttyRun(t, manyReport(1), nil, false, false, "--plain")
	if !strings.Contains(out, "status: LIVE\n") {
		t.Errorf("--plain not stacked:\n%s", out)
	}
	out, _, _ = ttyRun(t, manyReport(2), nil, true, false, "--quiet")
	if stripANSI(out) != "2 live keys, $20 a day at risk, grade D\n" {
		t.Errorf("--quiet = %q", out)
	}
}

func TestProgressLine(t *testing.T) {
	rep := manyReport(1)
	_, errOut, _ := ttyRun(t, rep, nil, true, true, "--format", "json")
	progress, _, _ := strings.Cut(errOut, "TokenHound") // the summary follows the progress line
	if !strings.Contains(errOut, "\rscanning... 1 file, 0 commits") || !strings.Contains(errOut, "\rscanning... 2,301 files, 412 commits") || !strings.HasSuffix(progress, "\r") {
		t.Errorf("progress stderr = %q", errOut)
	}
	if strings.Contains(progress, "\n") {
		t.Errorf("progress line is not a single line: %q", progress)
	}
	// Never on stdout, in CI, with --quiet or when stderr is not a TTY.
	for name, c := range map[string]struct {
		env  map[string]string
		tty  bool
		args []string
	}{
		"CI":         {map[string]string{"CI": "true"}, true, nil},
		"quiet":      {nil, true, []string{"--quiet"}},
		"not a tty":  {nil, false, nil},
		"CI=1":       {map[string]string{"CI": "1"}, true, nil},
		"CI=True":    {map[string]string{"CI": "True"}, true, nil},
		"CI not set": {map[string]string{"CI": "false"}, true, nil},
		"CI=0":       {map[string]string{"CI": "0"}, true, nil},
	} {
		stdout, stderr, _ := ttyRun(t, rep, c.env, true, c.tty, append([]string{"--format", "json"}, c.args...)...)
		wantLine := name == "CI not set" || name == "CI=0"
		if got := strings.Contains(stderr, "scanning..."); got != wantLine {
			t.Errorf("%s: progress on stderr = %v, want %v: %q", name, got, wantLine, stderr)
		}
		if strings.Contains(stdout, "scanning...") {
			t.Errorf("%s: progress on stdout", name)
		}
	}
	// The terminal summary on stdout is not mixed with the progress line.
	stdout, _, _ := ttyRun(t, rep, nil, true, true)
	if strings.Contains(stdout, "scanning...") || strings.Contains(stdout, "\r") {
		t.Errorf("stdout = %q", stdout)
	}
}

func TestThousands(t *testing.T) {
	for in, want := range map[int]string{0: "0", 999: "999", 1000: "1,000", 2301: "2,301", 1234567: "1,234,567", -5: "0"} {
		if got := thousands(in); got != want {
			t.Errorf("thousands(%d) = %q, want %q", in, got, want)
		}
	}
}

func TestProgressClearWithoutLine(t *testing.T) {
	var b bytes.Buffer
	p := &progressLine{w: &b}
	p.clear()
	if b.Len() != 0 {
		t.Errorf("clear wrote %q before any update", b.String())
	}
	p.update(1, 0)
	p.update(10, 0)
	p.clear()
	if !strings.HasSuffix(b.String(), "\r") || strings.Contains(b.String(), "\n") {
		t.Errorf("progress = %q", b.String())
	}
}

func TestScanReportProgressReal(t *testing.T) {
	dir := fixtureRepo(t)
	opts := tokenhound.Options{Sources: []tokenhound.Source{tokenhound.Path(dir)}}
	opts.Verify.Disabled = true
	rep, err := scanReportProgress(context.Background(), opts, func(int, int) {})
	if err != nil || rep == nil || rep.Meta.FilesScanned != 5 || rep.Meta.Verification != tokenhound.VerificationOff {
		t.Fatalf("rep=%v err=%v", rep, err)
	}
	if _, err := scanReportProgress(context.Background(), tokenhound.Options{}, func(int, int) {}); err == nil {
		t.Error("no sources: want an error")
	}
}

func TestIsTerminal(t *testing.T) {
	if isTerminal(&bytes.Buffer{}) {
		t.Error("a buffer is not a terminal")
	}
}

func TestIsCI(t *testing.T) {
	for v, want := range map[string]bool{"": false, "false": false, "FALSE": false, "0": false, "true": true, "True": true, "1": true, "yes": true} {
		if got := isCI(v); got != want {
			t.Errorf("isCI(%q) = %v, want %v", v, got, want)
		}
	}
}

func TestIsTerminalRejectsDevNull(t *testing.T) {
	f, err := os.Open(os.DevNull)
	if err != nil {
		t.Skip("no null device")
	}
	defer func() { _ = f.Close() }()
	if isTerminal(f) {
		t.Error("the null device is not a terminal")
	}
}

func TestRerunCommand(t *testing.T) {
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"scan", "--no-verify", "./my dir"}, "tokenhound scan './my dir'"},
		{[]string{"scan", ".", "--no-verify=true", "--history"}, "tokenhound scan . --history"},
		{nil, "tokenhound"},
		{[]string{"--no-verify"}, "tokenhound"},
		{[]string{"scan", "it's", "a;b", "$HOME", "x|y", ""}, `tokenhound scan 'it'\''s' 'a;b' '$HOME' 'x|y' ''`},
		{[]string{"scan", "caf\u00e9", "-o", "out/r.json"}, "tokenhound scan 'caf?' -o out/r.json"},
		{[]string{"scan", "a\x1bb"}, "tokenhound scan 'a?b'"},
	} {
		if got := rerunCommand(c.args); got != c.want {
			t.Errorf("rerunCommand(%q) = %q, want %q", c.args, got, c.want)
		}
	}
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"scan", "--no-verify", "./my dir"}, "tokenhound scan './my dir' --verify"},
		{nil, "tokenhound --verify"},
		{[]string{"--include-test-keys"}, "tokenhound --include-test-keys --verify"},
		{[]string{"scan", "--verify=false", "--no-verify=true", "."}, "tokenhound scan . --verify"},
		{[]string{"scan", "--", "--no-verify"}, "tokenhound scan --verify -- --no-verify"},
	} {
		if got := rerunVerifyCommand(c.args); got != c.want {
			t.Errorf("rerunVerifyCommand(%q) = %q, want %q", c.args, got, c.want)
		}
	}
	// --verify is kept when the scan reruns as it was.
	if got := rerunCommand([]string{"scan", "--verify", "."}); got != "tokenhound scan --verify ." {
		t.Errorf("rerunCommand keeps --verify: %q", got)
	}
}

// TestVerifyFlag: --verify turns verification on over verify: false in the user
// config and TOKENHOUND_VERIFY=false; with --no-verify it is a usage error.
func TestVerifyFlag(t *testing.T) {
	inTempDir(t)
	home := t.TempDir() // the bare command also reads the machine's agent files
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	userDir := t.TempDir()
	writeAt(t, filepath.Join(userDir, "tokenhound", "config.yaml"), "version: 1\nverify: false\n")
	for _, c := range []struct {
		name string
		env  map[string]string
		args []string
		want bool
	}{
		{"config off", nil, []string{"scan"}, false},
		{"config off, --verify", nil, []string{"scan", "--verify"}, true},
		{"env off, --verify", map[string]string{"TOKENHOUND_VERIFY": "false"}, []string{"scan", "--verify"}, true},
		{"env off", map[string]string{"TOKENHOUND_VERIFY": "false"}, []string{"scan"}, false},
		{"--verify=false is a no-op", nil, []string{"scan", "--verify=false"}, false},
		{"bare command", nil, []string{"--verify"}, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			d := scanDeps(t)
			d.userConfigDir = func() (string, error) { return userDir, nil }
			d.lookupEnv = func(k string) (string, bool) { v, ok := c.env[k]; return v, ok }
			var got *bool
			d.scan = func(ctx context.Context, opts tokenhound.Options) (*tokenhound.Report, error) {
				on := !opts.Verify.Disabled
				got = &on
				return offlineScan(ctx, opts)
			}
			r := runWith(t, d, c.args...)
			if got == nil {
				t.Fatalf("no scan ran: %+v", r)
			}
			if *got != c.want {
				t.Errorf("verification on = %v, want %v", *got, c.want)
			}
		})
	}
	r := runWith(t, scanDeps(t), "scan", "--verify", "--no-verify")
	if r.code != ExitUsage || !strings.Contains(r.stderr, "--verify and --no-verify contradict each other") {
		t.Errorf("both flags: %+v", r)
	}
}

// unverifiedReport is a Report with one not-verified finding, verification off.
func unverifiedReport() *tokenhound.Report {
	rep := manyReport(1)
	rep.Meta.Verification = tokenhound.VerificationOff
	rep.Findings[0].Status, rep.Findings[0].DollarsAtRiskPerDay = tokenhound.StatusNotVerified, nil
	rep.Grade = tokenhound.GradeC
	return rep
}

// TestNextReruns: the Next line of an unverified scan reruns the invocation's own
// arguments without --no-verify; a live finding names its fix command.
func TestNextReruns(t *testing.T) {
	var out, errOut bytes.Buffer
	d := scanDeps(t)
	d.scan = func(context.Context, tokenhound.Options) (*tokenhound.Report, error) { return unverifiedReport(), nil }
	dir := filepath.Join(t.TempDir(), "my dir")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(filepath.Dir(dir))
	if code := run([]string{"scan", "--no-verify", "./my dir"}, &out, &errOut, d); code != ExitOK && code != ExitFindings {
		t.Fatalf("code=%d stderr=%q", code, errOut.String())
	}
	want := "\n  Next:  verification was off; to check which keys are live run: tokenhound scan './my dir' --verify\n"
	if !strings.HasSuffix(out.String(), want) || !strings.Contains(out.String(), "  UNVER  ") {
		t.Errorf("stdout:\n%s", out.String())
	}
	// Verification on but a key unknown: rerun the same command, no reason.
	d.scan = func(context.Context, tokenhound.Options) (*tokenhound.Report, error) {
		rep := unverifiedReport()
		rep.Meta.Verification = tokenhound.VerificationOn
		rep.Findings[0].Status = tokenhound.StatusUnknown
		return rep, nil
	}
	out.Reset()
	if code := run([]string{"scan", "--verify", "./my dir"}, &out, &errOut, d); code != ExitOK && code != ExitFindings {
		t.Fatalf("code=%d stderr=%q", code, errOut.String())
	}
	if !strings.HasSuffix(out.String(), "\n  Next:  tokenhound scan --verify './my dir'\n") {
		t.Errorf("verification on stdout:\n%s", out.String())
	}
	live, _, _ := ttyRun(t, manyReport(2), nil, false, false, "--no-verify")
	if !strings.HasSuffix(live, "\n  Next:  tokenhound fix th_0000000000000000\n") {
		t.Errorf("live Next:\n%s", live)
	}
}

func TestTerminalWidthSource(t *testing.T) {
	stackedOut := func(out string) bool { return strings.Contains(stripANSI(out), "\nstatus: LIVE\n") }
	for _, c := range []struct {
		name    string
		env     map[string]string
		tty     bool
		width   int
		ok      bool
		stacked bool
		asked   bool
	}{
		{"COLUMNS first", map[string]string{"COLUMNS": "60"}, true, 120, true, true, false},
		{"COLUMNS wide beats a narrow terminal", map[string]string{"COLUMNS": "100"}, true, 60, true, false, false},
		{"terminal size", nil, true, 60, true, true, true},
		{"terminal size wide", nil, true, 120, true, false, true},
		{"bad COLUMNS falls back to the terminal", map[string]string{"COLUMNS": "junk"}, true, 60, true, true, true},
		{"no size: 80", nil, true, 0, false, false, true},
		{"off a TTY: 80, terminal not asked", map[string]string{"COLUMNS": "40"}, false, 40, true, false, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			var out, errOut bytes.Buffer
			asked := false
			d := scanDeps(t)
			d.scan = func(context.Context, tokenhound.Options) (*tokenhound.Report, error) { return manyReport(1), nil }
			env := map[string]string{"NO_COLOR": "1"}
			for k, v := range c.env {
				env[k] = v
			}
			d.lookupEnv = func(k string) (string, bool) { v, ok := env[k]; return v, ok }
			d.isTTY = func(w io.Writer) bool { return c.tty && w == io.Writer(&out) }
			d.termWidth = func(w io.Writer) (int, bool) {
				asked = true
				if w != io.Writer(&out) {
					t.Errorf("termWidth asked about another writer")
				}
				return c.width, c.ok
			}
			if code := run([]string{"scan", "."}, &out, &errOut, d); code != ExitOK && code != ExitFindings {
				t.Fatalf("code=%d stderr=%q", code, errOut.String())
			}
			if got := stackedOut(out.String()); got != c.stacked {
				t.Errorf("stacked = %v, want %v:\n%s", got, c.stacked, out.String())
			}
			if asked != c.asked {
				t.Errorf("termWidth asked = %v, want %v", asked, c.asked)
			}
		})
	}
	if n, ok := terminalWidth(&bytes.Buffer{}); ok || n != 0 {
		t.Errorf("terminalWidth(buffer) = %d, %v", n, ok)
	}
	if f, err := os.Open(os.DevNull); err == nil {
		defer func() { _ = f.Close() }()
		if _, ok := terminalWidth(f); ok {
			t.Error("the null device has no terminal size")
		}
	}
}

// TestTerminalModesKeepExitCode: --quiet, --plain and GITHUB_ACTIONS=true change the
// summary only; the exit code is the same.
func TestTerminalModesKeepExitCode(t *testing.T) {
	codes := map[int]bool{}
	for _, c := range []struct {
		env  map[string]string
		args []string
	}{{nil, nil}, {nil, []string{"--quiet"}}, {nil, []string{"--plain"}}, {map[string]string{"GITHUB_ACTIONS": "true"}, nil}} {
		var out, errOut bytes.Buffer
		d := scanDeps(t)
		d.scan = func(context.Context, tokenhound.Options) (*tokenhound.Report, error) { return manyReport(1), nil }
		d.lookupEnv = func(k string) (string, bool) { v, ok := c.env[k]; return v, ok }
		code := run(append([]string{"scan", "."}, c.args...), &out, &errOut, d)
		codes[code] = true
		if len(c.args) == 1 && c.args[0] == "--quiet" && out.String() != "1 live key, $10 a day at risk, grade D\n" {
			t.Errorf("--quiet = %q", out.String())
		}
		if c.env != nil && !strings.Contains(out.String(), "\nstatus: LIVE\n") {
			t.Errorf("GITHUB_ACTIONS=true not stacked:\n%s", out.String())
		}
	}
	if len(codes) != 1 {
		t.Errorf("exit codes differ across modes: %v", codes)
	}
}

// TestUsageErrorShape: a usage error is one Error line plus the correct form, exit 2.
func TestUsageErrorShape(t *testing.T) {
	r := runWith(t, scanDeps(t), "scan", "a", "b")
	if r.code != ExitUsage || r.stdout != "" ||
		r.stderr != "Error: scan takes one path or -, got 2 arguments\nUsage: tokenhound scan [path|-] [flags]\n" {
		t.Errorf("code=%d stdout=%q stderr=%q", r.code, r.stdout, r.stderr)
	}
}
