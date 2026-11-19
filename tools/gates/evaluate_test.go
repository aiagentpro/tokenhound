package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const testCommit = "0123456789abcdef0123456789abcdef01234567"

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func record(t *testing.T, dir, gate string, code int) {
	t.Helper()
	data, _ := json.Marshal(Record{Gate: gate, Commit: testCommit, ExitCode: code, Command: "x"})
	write(t, filepath.Join(dir, gate+".json"), string(data))
}

func benchSummary(precision, thRecall, union string) string {
	return `{"precision_verified":{"verified":535,"correct":535,"value":` + precision + `},` +
		`"union_recall":{"tools":["gitleaks","trufflehog"],"value":` + union + `},` +
		`"results":{"tokenhound":{"default":{"overall":{"recall":` + thRecall + `}}}}}`
}

func coverageJSON(percent string) string {
	var rows []string
	for _, p := range CoveragePackages {
		if p == rootPackage {
			continue
		}
		rows = append(rows, `{"package":"`+modulePrefix+p+`","percent":`+percent+`}`)
	}
	return `{"min":85,"packages":[` + strings.Join(rows, ",") + `]}`
}

// passingInputs builds a repository root and a metrics directory where every gate
// passes; tests then change one file to move one metric across its threshold.
func passingInputs(t *testing.T) Inputs {
	t.Helper()
	root, metrics := t.TempDir(), t.TempDir()
	write(t, filepath.Join(root, "benchmark", "Makefile"), "reproduce:\n")
	write(t, filepath.Join(root, detectGolden), "# generated\nopenai.project-key len=164 matches=openai.project-key\nanthropic.api-key len=108 matches=anthropic.api-key\n")
	write(t, filepath.Join(root, "internal/engine/testdata/surfaces-machine.golden"), "openai x | path=~/.claude.json line=1 surface=claude-code field=env\n")
	write(t, filepath.Join(root, "internal/engine/testdata/surfaces-project.golden"), "openai x | path=.env line=1 surface=dotenv field=\n")
	for _, g := range []string{"benchmark", "coverage", "coverage-root", "leak-test", "dash-lint", "no-benchmark-tag", "reproducible-build", "e2e-ubuntu", "e2e-macos", "e2e-windows"} {
		record(t, metrics, g, 0)
	}
	write(t, filepath.Join(metrics, "benchmark-summary.json"), benchSummary("1", "1", "0.8806"))
	write(t, filepath.Join(metrics, "coverage-packages.json"), coverageJSON("90"))
	write(t, filepath.Join(metrics, "coverage-root.txt"), "88.4\n")
	write(t, filepath.Join(metrics, "scorecard-api.json"), `{"date":"2026-11-19","score":6.3}`)
	return Inputs{Metrics: metrics, Root: root, Commit: testCommit,
		Detectors: []string{"anthropic.api-key", "openai.project-key"}, Surfaces: []string{"claude-code", "dotenv"}}
}

func gate(s Summary, name string) (Result, bool) {
	for _, r := range s.Gates {
		if r.Gate == name {
			return r, true
		}
	}
	return Result{}, false
}

func TestEvaluateAllPass(t *testing.T) {
	s := Evaluate(passingInputs(t))
	if !s.Pass {
		t.Fatalf("summary does not pass: %+v", s.Gates)
	}
	for _, r := range s.Gates {
		if r.Status != StatusPass && r.Status != StatusRecorded {
			t.Errorf("gate %s = %s", r.Gate, r.Status)
		}
	}
	if r, _ := gate(s, "scorecard"); r.Status != StatusRecorded || r.Value != "6.3" {
		t.Errorf("scorecard = %+v", r)
	}
	if r, _ := gate(s, "coverage:pkg/tokenhound"); r.Value != "88.4%" {
		t.Errorf("root coverage = %+v", r)
	}
}

// TestThresholdEdges feeds metric files just above (or at) and just below each
// threshold: the first must pass, the second fail, naming the value and threshold.
func TestThresholdEdges(t *testing.T) {
	cases := []struct {
		name, gate string
		edit       func(t *testing.T, in Inputs)
		want       string // status
		value      string
	}{
		{"precision at 0.95", "benchmark:precision_verified", func(t *testing.T, in Inputs) {
			write(t, filepath.Join(in.Metrics, "benchmark-summary.json"), benchSummary("0.95", "1", "0.8806"))
		}, StatusPass, "0.95"},
		{"precision at 0.9501", "benchmark:precision_verified", func(t *testing.T, in Inputs) {
			write(t, filepath.Join(in.Metrics, "benchmark-summary.json"), benchSummary("0.9501", "1", "0.8806"))
		}, StatusPass, "0.9501"},
		{"precision at 0.9499", "benchmark:precision_verified", func(t *testing.T, in Inputs) {
			write(t, filepath.Join(in.Metrics, "benchmark-summary.json"), benchSummary("0.9499", "1", "0.8806"))
		}, StatusFail, "0.9499"},
		{"recall equal to the union", "benchmark:recall", func(t *testing.T, in Inputs) {
			write(t, filepath.Join(in.Metrics, "benchmark-summary.json"), benchSummary("1", "0.8806", "0.8806"))
		}, StatusPass, "0.8806"},
		{"recall just above the union", "benchmark:recall", func(t *testing.T, in Inputs) {
			write(t, filepath.Join(in.Metrics, "benchmark-summary.json"), benchSummary("1", "0.8807", "0.8806"))
		}, StatusPass, "0.8807"},
		{"recall just below the union", "benchmark:recall", func(t *testing.T, in Inputs) {
			write(t, filepath.Join(in.Metrics, "benchmark-summary.json"), benchSummary("1", "0.8805", "0.8806"))
		}, StatusFail, "0.8805"},
		{"coverage at 85.0", "coverage:internal/engine", func(t *testing.T, in Inputs) {
			write(t, filepath.Join(in.Metrics, "coverage-packages.json"), coverageJSON("85.0"))
		}, StatusPass, "85.0%"},
		{"coverage at 85.1", "coverage:internal/engine", func(t *testing.T, in Inputs) {
			write(t, filepath.Join(in.Metrics, "coverage-packages.json"), coverageJSON("85.1"))
		}, StatusPass, "85.1%"},
		{"coverage at 84.9", "coverage:internal/engine", func(t *testing.T, in Inputs) {
			write(t, filepath.Join(in.Metrics, "coverage-packages.json"), coverageJSON("84.9"))
		}, StatusFail, "84.9%"},
		{"root coverage at 85.0", "coverage:pkg/tokenhound", func(t *testing.T, in Inputs) {
			write(t, filepath.Join(in.Metrics, "coverage-root.txt"), "85.0\n")
		}, StatusPass, "85.0%"},
		{"root coverage at 84.9", "coverage:pkg/tokenhound", func(t *testing.T, in Inputs) {
			write(t, filepath.Join(in.Metrics, "coverage-root.txt"), "84.9\n")
		}, StatusFail, "84.9%"},
		{"coverage 84.94 compared as go test reports it", "coverage:internal/engine", func(t *testing.T, in Inputs) {
			write(t, filepath.Join(in.Metrics, "coverage-packages.json"), coverageJSON("84.94"))
		}, StatusFail, "84.9%"},
		{"coverage from another commit", "coverage", func(t *testing.T, in Inputs) {
			write(t, filepath.Join(in.Metrics, "coverage.json"), `{"gate":"coverage","commit":"ffffffffffffffffffffffffffffffffffffffff","exit_code":0}`)
		}, StatusFail, "measured on commit ffffffffffff, not the release commit 0123456789ab"},
		{"root coverage from another commit", "coverage:pkg/tokenhound", func(t *testing.T, in Inputs) {
			write(t, filepath.Join(in.Metrics, "coverage-root.json"), `{"gate":"coverage-root","commit":"ffffffffffffffffffffffffffffffffffffffff","exit_code":0}`)
		}, StatusFail, "not measured"},
		{"record without a commit", "dash-lint", func(t *testing.T, in Inputs) {
			write(t, filepath.Join(in.Metrics, "dash-lint.json"), `{"gate":"dash-lint","exit_code":0}`)
		}, StatusFail, "measured on commit (none), not the release commit 0123456789ab"},
		{"leak test exit 1", "leak-test", func(t *testing.T, in Inputs) { record(t, in.Metrics, "leak-test", 1) }, StatusFail, "exit 1"},
		{"dash lint exit 1", "dash-lint", func(t *testing.T, in Inputs) { record(t, in.Metrics, "dash-lint", 1) }, StatusFail, "exit 1"},
		{"no-benchmark-tag exit 1", "no-benchmark-tag", func(t *testing.T, in Inputs) { record(t, in.Metrics, "no-benchmark-tag", 1) }, StatusFail, "exit 1"},
		{"reproducible build exit 1", "reproducible-build", func(t *testing.T, in Inputs) { record(t, in.Metrics, "reproducible-build", 1) }, StatusFail, "exit 1"},
		{"reproducible build missing", "reproducible-build", func(t *testing.T, in Inputs) {
			_ = os.Remove(filepath.Join(in.Metrics, "reproducible-build.json"))
		}, StatusFail, "not measured (no record: the job did not run or did not finish)"},
		{"e2e failed on windows", "golden-inventory:e2e-windows", func(t *testing.T, in Inputs) { record(t, in.Metrics, "e2e-windows", 1) }, StatusFail, "exit 1"},
		{"e2e missing on macos", "golden-inventory:e2e-macos", func(t *testing.T, in Inputs) {
			_ = os.Remove(filepath.Join(in.Metrics, "e2e-macos.json"))
		}, StatusFail, "not measured (no record: the job did not run or did not finish)"},
		{"e2e on another commit", "golden-inventory:e2e-ubuntu", func(t *testing.T, in Inputs) {
			write(t, filepath.Join(in.Metrics, "e2e-ubuntu.json"), `{"gate":"e2e-ubuntu","commit":"ffffffffffffffffffffffffffffffffffffffff","exit_code":0}`)
		}, StatusFail, "measured on commit ffffffffffff, not the release commit 0123456789ab"},
		{"benchmark reproduce failed", "benchmark:reproduce", func(t *testing.T, in Inputs) { record(t, in.Metrics, "benchmark", 1) }, StatusFail, "exit 1"},
		{"benchmark not in repo yet", "benchmark", func(t *testing.T, in Inputs) {
			_ = os.RemoveAll(filepath.Join(in.Root, "benchmark"))
		}, StatusPending, "pending: benchmark not in repo yet"},
		{"benchmark summary missing", "benchmark", func(t *testing.T, in Inputs) {
			_ = os.Remove(filepath.Join(in.Metrics, "benchmark-summary.json"))
		}, StatusFail, "benchmark-summary.json is missing or not valid JSON"},
		{"coverage tests failed", "coverage", func(t *testing.T, in Inputs) { record(t, in.Metrics, "coverage", 2) }, StatusFail, "tests failed (covercore exit 2)"},
		{"core package not measured", "coverage:internal/warnx", func(t *testing.T, in Inputs) {
			write(t, filepath.Join(in.Metrics, "coverage-packages.json"), `{"packages":[]}`)
		}, StatusFail, "not measured"},
		{"scorecard unavailable", "scorecard", func(t *testing.T, in Inputs) {
			_ = os.Remove(filepath.Join(in.Metrics, "scorecard-api.json"))
		}, StatusRecorded, "unavailable (no Scorecard API answer)"},
		{"scorecard low score is only recorded", "scorecard", func(t *testing.T, in Inputs) {
			write(t, filepath.Join(in.Metrics, "scorecard-api.json"), `{"score":2.1}`)
		}, StatusRecorded, "2.1"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := passingInputs(t)
			tc.edit(t, in)
			s := Evaluate(in)
			r, ok := gate(s, tc.gate)
			if !ok {
				t.Fatalf("no gate %s in %+v", tc.gate, s.Gates)
			}
			if r.Status != tc.want || r.Value != tc.value {
				t.Errorf("%s = %s %q, want %s %q", tc.gate, r.Status, r.Value, tc.want, tc.value)
			}
			if r.Threshold == "" {
				t.Errorf("%s has no threshold", tc.gate)
			}
			wantPass := tc.want == StatusPass || tc.want == StatusRecorded
			if s.Pass != wantPass {
				t.Errorf("summary pass = %v, want %v", s.Pass, wantPass)
			}
		})
	}
}

func TestEvaluateRecallThresholdNamesTheUnion(t *testing.T) {
	s := Evaluate(passingInputs(t))
	if r, _ := gate(s, "benchmark:recall"); r.Threshold != ">= 0.8806 (the gitleaks and TruffleHog union)" {
		t.Errorf("recall threshold = %q", r.Threshold)
	}
}

func TestGoldenInventoryMissing(t *testing.T) {
	in := passingInputs(t)
	r := GoldenInventory(in.Root, append(in.Detectors, "groq.api-key"), append(in.Surfaces, "windsurf"))
	if r.Status != StatusFail || r.Value != "no golden for provider pattern groq.api-key, surface windsurf" {
		t.Errorf("inventory = %+v", r)
	}
	r = GoldenInventory(t.TempDir(), in.Detectors, in.Surfaces)
	if r.Status != StatusFail || !strings.Contains(r.Value, detectGolden+" (file)") || !strings.Contains(r.Value, "surface dotenv") {
		t.Errorf("empty root = %+v", r)
	}
}

// TestGoldenInventoryRepo: this repository's registry has a golden for every provider
// pattern and surface.
func TestGoldenInventoryRepo(t *testing.T) {
	var out, errOut bytes.Buffer
	sumFile := filepath.Join(t.TempDir(), "gates-summary.json")
	md := filepath.Join(t.TempDir(), "summary.md")
	code := run([]string{"evaluate", "-root", "../..", "-commit", testCommit, "-metrics", t.TempDir(), "-o", sumFile, "-summary", md}, &out, &errOut)
	if code != 1 {
		t.Fatalf("evaluate with no metrics: code = %d", code)
	}
	data, err := os.ReadFile(sumFile)
	if err != nil {
		t.Fatal(err)
	}
	var s Summary
	if err := json.Unmarshal(data, &s); err != nil {
		t.Fatal(err)
	}
	if r, _ := gate(s, "golden-inventory"); r.Status != StatusPass {
		t.Errorf("repository golden inventory = %+v", r)
	}
	if s.Pass || s.SchemaVersion != 1 {
		t.Errorf("summary = %+v", s)
	}
	if !strings.Contains(errOut.String(), "release gate leak-test failed: measured not measured") {
		t.Errorf("stderr does not name the failing gate:\n%s", errOut.String())
	}
	mdText, _ := os.ReadFile(md)
	if !strings.Contains(string(mdText), "| golden-inventory | pass |") {
		t.Errorf("markdown summary:\n%s", mdText)
	}
}

func TestEvaluateCommandPass(t *testing.T) {
	in := passingInputs(t)
	// The command reads the real registry, so copy the repository's goldens in.
	for _, f := range []string{detectGolden, "internal/engine/testdata/surfaces-machine.golden", "internal/engine/testdata/surfaces-agents.golden",
		"internal/engine/testdata/surfaces-desktop.golden", "internal/engine/testdata/surfaces-notebook.golden", "internal/engine/testdata/surfaces-project.golden"} {
		data, err := os.ReadFile(filepath.Join("../..", f))
		if err != nil {
			t.Fatal(err)
		}
		write(t, filepath.Join(in.Root, f), string(data))
	}
	var out, errOut bytes.Buffer
	code := run([]string{"evaluate", "-root", in.Root, "-metrics", in.Metrics, "-commit", testCommit, "-o", filepath.Join(t.TempDir(), "s.json")}, &out, &errOut)
	if code != 0 || !strings.Contains(out.String(), "gates: all") {
		t.Errorf("code = %d\nstdout:\n%s\nstderr:\n%s", code, out.String(), errOut.String())
	}
	if code := run([]string{"evaluate", "-commit", testCommit, "extra"}, &out, &errOut); code != 2 {
		t.Errorf("extra argument: code = %d", code)
	}
	errOut.Reset()
	if code := run([]string{"evaluate", "-root", in.Root, "-metrics", in.Metrics}, &out, &errOut); code != 2 || !strings.Contains(errOut.String(), "-commit <release commit>") {
		t.Errorf("no -commit: code = %d stderr = %q", code, errOut.String())
	}
}

func TestRunRecordsExitCode(t *testing.T) {
	dir := t.TempDir()
	var out, errOut bytes.Buffer
	if code := run([]string{"run", "-gate", "ok", "-o", dir, "-commit", testCommit, "--", "git", "--version"}, &out, &errOut); code != 0 {
		t.Fatalf("code = %d stderr = %s", code, errOut.String())
	}
	rec, problem := loadRecord(dir, "ok")
	if problem != "" || rec.ExitCode != 0 || rec.Commit != testCommit || rec.Command != "git --version" {
		t.Errorf("record = %+v %q", rec, problem)
	}
	if code := run([]string{"run", "-gate", "bad", "-o", dir, "--", "git", "no-such-subcommand-th"}, &out, &errOut); code == 0 {
		t.Error("a failing command returned 0")
	}
	if rec, _ := loadRecord(dir, "bad"); rec.ExitCode == 0 {
		t.Errorf("failing record = %+v", rec)
	}
	if code := run([]string{"run", "-gate", "missing", "-o", dir, "--", "no-such-command-tokenhound-gates"}, &out, &errOut); code != 127 {
		t.Errorf("missing command: code = %d", code)
	}
	for _, args := range [][]string{{"run", "-gate", "Bad Name", "-o", dir, "--", "git"}, {"run", "-gate", "x", "--", "git"}, {"run", "-gate", "x", "-o", dir}} {
		if code := run(args, &out, &errOut); code != 2 {
			t.Errorf("%v: code = %d", args, code)
		}
	}
	write(t, filepath.Join(dir, "other.json"), `{"gate":"not-other"}`)
	if _, problem := loadRecord(dir, "other"); problem == "" {
		t.Error("a record for another gate was accepted")
	}
}

func TestUsage(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := run(nil, &out, &errOut); code != 2 {
		t.Errorf("no args: %d", code)
	}
	if code := run([]string{"bogus"}, &out, &errOut); code != 2 {
		t.Errorf("unknown command: %d", code)
	}
}
