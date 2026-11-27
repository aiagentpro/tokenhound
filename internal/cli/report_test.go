package cli

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/aiagentpro/tokenhound/pkg/report"
	"github.com/aiagentpro/tokenhound/pkg/tokenhound"
)

// reportFromDeps are scanDeps whose scan fails the test when called: `report --from`
// must not scan (and so cannot reach the network).
func reportFromDeps(t *testing.T) deps {
	t.Helper()
	d := scanDeps(t)
	d.scan = func(context.Context, tokenhound.Options) (*tokenhound.Report, error) {
		t.Error("report --from ran a scan")
		return nil, errors.New("no scan")
	}
	d.scanProgress = nil
	return d
}

// inTempDir changes to a new empty directory for the test and returns it.
func inTempDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Chdir(dir)
	return dir
}

// transcript is the exit code, stdout, stderr and the named files of one run, as one
// golden text.
func transcript(t *testing.T, r result, files ...string) string {
	t.Helper()
	var b strings.Builder
	b.WriteString("exit: " + string(rune('0'+r.code)) + "\n--- stdout\n" + r.stdout + "--- stderr\n" + r.stderr)
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatalf("%s not written: %v", f, err)
		}
		b.WriteString("--- file " + filepath.ToSlash(f) + "\n" + string(data))
	}
	return b.String()
}

// goldenAt is golden for an absolute path, for tests that change the working
// directory.
func goldenAt(t *testing.T, path, got string) {
	t.Helper()
	if *updateGolden {
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("missing %s; run go test ./internal/cli/... -update", path)
	}
	if got != string(want) {
		t.Errorf("%s mismatch\n got: %q\nwant: %q", path, got, string(want))
	}
}

// logTime matches the time attribute of a text log line.
var logTime = regexp.MustCompile(`time=\S+ `)

// TestReportMatrix covers the routing rows of `report --from`: each run's exit code,
// stdout, stderr and written files against testdata/report goldens, every written
// file with mode 0600, every JSON file valid against the schema, and no scan.
func TestReportMatrix(t *testing.T) {
	fx := newFixFixture(t)
	offline, _ := offlineReport(t, fx)
	saved := writeReportFile(t, offline)
	goldenDir, err := filepath.Abs(filepath.Join("testdata", "report"))
	if err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		golden string
		args   []string
		stdin  bool
		files  []string // written files, relative to the working directory
		json   []string // the files that hold the JSON Report
	}{
		{"stdout-json", []string{"--format", "json"}, false, nil, nil},
		{"default", nil, false, []string{"tokenhound.json"}, []string{"tokenhound.json"}},
		{"default-o", []string{"-o", "x.json"}, false, []string{"x.json"}, []string{"x.json"}},
		{"terminal-file", []string{"--format", "terminal", "-o", "s.txt"}, false, []string{"s.txt"}, nil},
		{"dir", []string{"--format", "json,terminal", "-o", "out"}, false, []string{"out/tokenhound.json"}, []string{"out/tokenhound.json"}},
		{"stdin", []string{"--format", "json"}, true, nil, nil},
		{"quiet-default", []string{"--quiet"}, false, []string{"tokenhound.json"}, []string{"tokenhound.json"}},
	}
	for _, tt := range tests {
		t.Run(tt.golden, func(t *testing.T) {
			dir := inTempDir(t)
			d := reportFromDeps(t)
			from := saved
			if tt.stdin {
				d.stdin = strings.NewReader(offline)
				from = "-"
			} else {
				d.stdin = failReader{t}
			}
			r := runWith(t, d, append([]string{"report", "--from", from}, tt.args...)...)
			if r.code != ExitOK {
				t.Fatalf("code=%d stderr=%q", r.code, r.stderr)
			}
			goldenAt(t, filepath.Join(goldenDir, tt.golden+".golden"), transcript(t, r, tt.files...))
			for _, f := range tt.files {
				checkFile(t, f, string(readFile(t, f)))
			}
			for _, f := range tt.json {
				if got := string(readFile(t, f)); got != offline {
					t.Errorf("%s is not the saved Report re-rendered", f)
				}
				decodeReport(t, string(readFile(t, f)))
			}
			if strings.Contains(strings.Join(tt.args, " "), "--format json") && !strings.Contains(strings.Join(tt.args, " "), "-o") {
				if r.stdout != offline {
					t.Errorf("stdout is not the saved Report")
				}
				decodeReport(t, r.stdout)
			}
			var names []string
			_ = filepath.WalkDir(dir, func(p string, e os.DirEntry, err error) error {
				if err == nil && !e.IsDir() {
					rel, _ := filepath.Rel(dir, p)
					names = append(names, filepath.ToSlash(rel))
				}
				return nil
			})
			if !slices.Equal(names, tt.files) {
				t.Errorf("written files = %v, want %v", names, tt.files)
			}
		})
	}
}

// TestReportFromLive: a saved Report with a live finding exits 1 under the default
// fail_on, with its output written; --fail-on-status from config/flags applies too.
func TestReportFromLive(t *testing.T) {
	fx := newFixFixture(t)
	live, _ := liveReport(t, fx)
	saved := writeReportFile(t, live)
	inTempDir(t)
	r := runWith(t, reportFromDeps(t), "report", "--from", saved)
	if r.code != ExitFindings || r.stdout != "Wrote tokenhound.json\n" {
		t.Fatalf("code=%d stdout=%q stderr=%q", r.code, r.stdout, r.stderr)
	}
	checkFile(t, "tokenhound.json", live)
	assertNoLeak(t, r, fx.key)

	offline, _ := offlineReport(t, fx)
	saved = writeReportFile(t, offline)
	if r := runWith(t, reportFromDeps(t), "report", "--from", saved, "--format", "json"); r.code != ExitOK {
		t.Errorf("offline default fail_on: code=%d", r.code)
	}
	if r := runWith(t, reportFromDeps(t), "report", "--from", saved, "--format", "json", "--fail-on-status", "not-verified"); r.code != ExitFindings {
		t.Errorf("--fail-on-status not-verified: code=%d", r.code)
	}
}

// TestReportRescan: without --from, report scans path with the same flags as scan
// (config root = path) and prints the same output.
func TestReportRescan(t *testing.T) {
	fx := newFixFixture(t)
	writeFile(t, filepath.Join(fx.dir, "tokenhound.yaml"), "fail_on: {status: [live, not-verified]}\n")
	inTempDir(t)
	for _, flags := range [][]string{
		{"--format", "json"},
		{"--format", "terminal", "--new-only"},
		{"--format", "json", "--quiet", "--new-only"},
	} {
		args := append([]string{fx.dir, "--no-verify", "--include-test-keys", "--deterministic"}, flags...)
		scan := runWith(t, scanDeps(t), append([]string{"scan"}, args...)...)
		rep := runWith(t, scanDeps(t), append([]string{"report"}, args...)...)
		scan.stderr, rep.stderr = logTime.ReplaceAllString(scan.stderr, ""), logTime.ReplaceAllString(rep.stderr, "")
		// The Next line reruns each invocation's own verb.
		if strings.Contains(rep.stdout, "Next:") && !strings.Contains(rep.stdout, "run: tokenhound report ") {
			t.Errorf("%v: report Next line does not rerun report:\n%s", flags, rep.stdout)
		}
		scan.stdout, rep.stdout = withoutNext(scan.stdout), withoutNext(rep.stdout)
		scan.stderr, rep.stderr = withoutNext(scan.stderr), withoutNext(rep.stderr)
		if scan.code != ExitFindings || rep != scan {
			t.Errorf("%v: report %+v\nscan %+v", flags, rep, scan)
		}
	}
	if names := dirNames(t, "."); len(names) != 0 {
		t.Errorf("report with --format wrote %v", names)
	}
	// Standard input as the path.
	d := scanDeps(t)
	d.stdin = strings.NewReader("OPENAI_API_KEY=" + fx.key + "\n")
	r := runWith(t, d, "report", "-", "--no-verify", "--include-test-keys", "--format", "json")
	if r.code != ExitOK || len(decodeReport(t, r.stdout).Findings) != 1 {
		t.Errorf("stdin: code=%d stderr=%q", r.code, r.stderr)
	}
	assertNoLeak(t, r, fx.key)
	// No --format: the re-scan is written to ./tokenhound.json.
	r = runWith(t, scanDeps(t), "report", fx.dir, "--no-verify", "--include-test-keys", "--deterministic", "--quiet")
	if r.code != ExitFindings || r.stdout != "Wrote tokenhound.json\n" || r.stderr != "" {
		t.Errorf("default rescan: code=%d stdout=%q stderr=%q", r.code, r.stdout, r.stderr)
	}
	decodeReport(t, string(readFile(t, "tokenhound.json")))
}

// TestReportUsageErrors: bad input, arguments and formats exit 2 with the report
// form, write nothing and never scan.
func TestReportUsageErrors(t *testing.T) {
	fx := newFixFixture(t)
	offline, _ := offlineReport(t, fx)
	good := writeReportFile(t, offline)
	src := t.TempDir()
	notJSON := filepath.Join(src, "bad.json")
	writeFile(t, notJSON, "not json {")
	notReport := filepath.Join(src, "other.json")
	writeFile(t, notReport, `{"meta":{"schema_version":1},"hello":"world"}`)
	newer := writeReportFile(t, strings.Replace(offline, `"schema_version": 1`, `"schema_version": 2`, 1))
	missing := filepath.Join(src, "nope.json")
	const form = "Usage: tokenhound report [path|-] [--from <report.json>] [flags]\n"
	invalid := func(p string) string {
		return `"` + filepath.ToSlash(p) + `" is not a valid TokenHound report (docs/schema/report.v1.json)`
	}
	tests := []struct {
		name string
		args []string
		want string
	}{
		{"not json", []string{"--from", notJSON}, "Error: " + invalid(notJSON) + "\n" + form},
		{"schema invalid", []string{"--from", notReport}, "Error: " + invalid(notReport) + "\n" + form},
		{"newer", []string{"--from", newer, "--format", "json"}, `Error: "` + filepath.ToSlash(newer) + `" is report schema_version 2; this tokenhound reads version 1. Upgrade tokenhound.` + "\n" + form},
		{"missing", []string{"--from", missing, "--format", "json,terminal", "-o", "out"}, `Error: cannot read report file "` + filepath.ToSlash(missing) + `"` + "\n" + form},
		{"stdin invalid", []string{"--from", "-"}, "Error: " + invalid("-") + "\n" + form},
		{"path and from", []string{".", "--from", good}, "Error: --from reads a saved report; drop the path argument\n" + form},
		{"empty from", []string{"--from", ""}, "Error: --from needs a report file or -\n" + form},
		{"two paths", []string{"a", "b"}, "Error: report takes one path or -, got 2 arguments\n" + form},
		{"unknown format", []string{"--from", good, "--format", "foo"}, "Error: unknown format \"foo\" (formats: " + strings.Join(formats, ", ") + ")\n" + form},
		{"unregistered", []string{"--from", good, "--format", "csv"}, "Error: format csv is not available in this version\n" + form},
		{"several no -o", []string{"--from", good, "--format", "json,terminal"}, "Error: several formats need -o <dir>\nUsage: tokenhound report [path|-] --format json,terminal -o <dir>\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := inTempDir(t)
			d := reportFromDeps(t)
			d.stdin = strings.NewReader("{}")
			r := runWith(t, d, append([]string{"report"}, tt.args...)...)
			if r.code != ExitUsage || r.stdout != "" || r.stderr != asciiText(tt.want) {
				t.Errorf("code=%d stdout=%q stderr\n got: %q\nwant: %q", r.code, r.stdout, r.stderr, tt.want)
			}
			if names := dirNames(t, dir); len(names) != 0 {
				t.Errorf("wrote %v on a usage error", names)
			}
		})
	}
	if len(formats) != 13 {
		t.Errorf("closed list has %d names", len(formats))
	}
	// The same format errors on scan.
	for args, want := range map[string]string{
		"--format foo": "Error: unknown format \"foo\" (formats: " + strings.Join(formats, ", ") + ")\n",
		"--format csv": "Error: format csv is not available in this version\n",
	} {
		r := runWith(t, reportFromDeps(t), append([]string{"scan"}, strings.Fields(args)...)...)
		if r.code != ExitUsage || !strings.HasPrefix(r.stderr, want) {
			t.Errorf("scan %s: code=%d stderr=%q", args, r.code, r.stderr)
		}
	}
}

// stubBinary makes json look like a binary PNG format for the test.
func stubBinary(t *testing.T) {
	t.Helper()
	orig := formatInfo
	formatInfo = func(name string) (report.FormatInfo, bool) {
		if name == formatJSON {
			return report.FormatInfo{Name: name, File: "tokenhound.png", Binary: true}, true
		}
		return orig(name)
	}
	t.Cleanup(func() { formatInfo = orig })
}

// TestBinaryFormatToTTY: a binary format alone without -o and a TTY stdout exits 2 on
// every Report verb; -o or a redirect writes it, under its registry file name in a
// directory.
func TestBinaryFormatToTTY(t *testing.T) {
	stubBinary(t)
	fx := newFixFixture(t)
	offline, _ := offlineReport(t, fx)
	saved := writeReportFile(t, offline)
	tty := func(t *testing.T) deps {
		d := reportFromDeps(t)
		d.isTTY = func(io.Writer) bool { return true }
		return d
	}
	const msg = "Error: PNG output needs -o <dir> or a redirect\n"
	for _, args := range [][]string{
		{"report", "--from", saved, "--format", "json"},
		{"scan", fx.dir, "--format", "json"},
		{"agents", "--format", "json"},
		{"--format", "json"},
	} {
		dir := inTempDir(t)
		r := runWith(t, tty(t), args...)
		if r.code != ExitUsage || r.stdout != "" || !strings.HasPrefix(r.stderr, msg) {
			t.Errorf("%v: code=%d stdout=%q stderr=%q", args, r.code, r.stdout, r.stderr)
		}
		if names := dirNames(t, dir); len(names) != 0 {
			t.Errorf("%v wrote %v", args, names)
		}
	}
	dir := inTempDir(t)
	if r := runWith(t, tty(t), "report", "--from", saved, "--format", "json", "-o", "r.png", "--quiet"); r.code != ExitOK {
		t.Errorf("-o file: code=%d stderr=%q", r.code, r.stderr)
	}
	r := runWith(t, tty(t), "report", "--from", saved, "--format", "json,terminal", "-o", "out", "--plain")
	if r.code != ExitOK {
		t.Errorf("-o dir: code=%d stderr=%q", r.code, r.stderr)
	}
	checkFile(t, filepath.Join(dir, "out", "tokenhound.png"), offline)
	// Not a TTY: a redirect takes the bytes.
	if r := runWith(t, reportFromDeps(t), "report", "--from", saved, "--format", "json"); r.code != ExitOK || r.stdout != offline {
		t.Errorf("redirect: code=%d", r.code)
	}
	// The default `report` output is not binary under the real registry.
	if info, _ := report.Lookup(formatJSON); info.Binary {
		t.Error("json is binary")
	}
}

// TestReportDeterministicRoundTrip: a deterministic scan saved as JSON and re-rendered
// by report --from is byte-identical.
func TestReportDeterministicRoundTrip(t *testing.T) {
	dir := fixtureRepo(t)
	inTempDir(t)
	r := runWith(t, scanDeps(t), "scan", dir, "--include-test-keys", "--deterministic", "--format", "json", "-o", "a.json", "--quiet")
	if r.code != ExitOK {
		t.Fatalf("scan code=%d stderr=%q", r.code, r.stderr)
	}
	r = runWith(t, reportFromDeps(t), "report", "--from", "a.json", "--format", "json", "-o", "b.json", "--quiet")
	if r.code != ExitOK || r.stdout != "" || r.stderr != "" {
		t.Fatalf("report code=%d stdout=%q stderr=%q", r.code, r.stdout, r.stderr)
	}
	a, b := readFile(t, "a.json"), readFile(t, "b.json")
	if string(a) != string(b) {
		t.Errorf("round trip differs:\n%s\n%s", a, b)
	}
	if len(decodeReport(t, string(b)).Findings) == 0 {
		t.Error("round trip report has no findings")
	}
	checkFile(t, "b.json", string(a))
	// The terminal summary of the saved Report equals the scan's, except the Next line:
	// rerunning report --from verifies nothing, so it names a plain scan with --verify.
	scanTerm := runWith(t, scanDeps(t), "scan", dir, "--include-test-keys", "--deterministic")
	repTerm := runWith(t, reportFromDeps(t), "report", "--from", "a.json", "--format", "terminal")
	if !strings.HasSuffix(repTerm.stdout, "\n  Next:  verification was off; to check which keys are live run: tokenhound scan --verify\n") {
		t.Errorf("report --from Next line:\n%s", repTerm.stdout)
	}
	if withoutNext(scanTerm.stdout) != withoutNext(repTerm.stdout) {
		t.Errorf("terminal differs\n got: %s\nwant: %s", repTerm.stdout, scanTerm.stdout)
	}
}
