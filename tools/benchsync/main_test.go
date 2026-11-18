package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// summaryJSON is a published summary in the benchmark's schema version 2.
func summaryJSON(runDate string) string {
	run := func(p, r string, tp, fn int) string {
		return `{"overall":{"tp":` + itoa(tp*2) + `,"fn":` + itoa(fn*2) + `,"precision":` + p + `,"recall":` + r + `},` +
			`"categories":{"agent-surface":{"tp":` + itoa(tp) + `,"fn":` + itoa(fn) + `,"precision":` + p + `,"recall":` + r + `}}}`
	}
	return `{"schema_version":2,"run_date":"` + runDate + `","seed":20261113,"scale":"full",` +
		`"corpus_sha256":"` + strings.Repeat("d", 64) + `","counts":{"keys":1047,"decoys":1175},` +
		`"results":{"tokenhound":{"default":` + run("0.9315", "1", 416, 0) + `},` +
		`"gitleaks":{"default":` + run("0.8087", "0.7956", 339, 77) + `,"tuned":` + run("0.8087", "0.7956", 339, 77) + `},` +
		`"trufflehog":{"default":` + run("0.9821", "0.4183", 175, 241) + `,"tuned":` + run("0.9821", "0.4193", 176, 240) + `}},` +
		`"precision_verified":{"value":1},"not_run":[{"tool":"github-secret-scanning","name":"GitHub secret scanning","reason":"not run yet (Story 5.19)"}],` +
		`"nfr1":{"pass":true},"tools":{"tokenhound":{"pinned":"feecd1927feb6a7346d19b01622792bee3c7beeb"}},"extra_field":{"kept":true}}`
}

func itoa(n int) string { return strconv.Itoa(n) }

const readme = "# TokenHound\n\nIntro.\n\n## Benchmark\n\n<!-- benchmark:start -->\nOld text 99.99%.\n<!-- benchmark:end -->\n\n## After\n\n<!-- surfaces:start -->\nkept\n<!-- surfaces:end -->\n"

type fixture struct {
	dir, readme, results, bench string
}

func setup(t *testing.T) fixture {
	t.Helper()
	dir := t.TempDir()
	f := fixture{dir: dir, readme: filepath.Join(dir, "README.md"), results: filepath.Join(dir, "docs", "benchmark", "results.json"),
		bench: filepath.Join(dir, "bench")}
	if err := os.WriteFile(f.readme, []byte(readme), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{"2026-11-18", "2026-12-02"} {
		p := filepath.Join(f.bench, "results", d)
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(p, "summary.json"), []byte(summaryJSON(d)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return f
}

func call(f fixture, args ...string) (int, string) {
	var out, errb bytes.Buffer
	code := run(append([]string{"-readme", f.readme, "-results", f.results}, args...), &out, &errb)
	return code, out.String() + errb.String()
}

func TestSyncFromRepoUsesNewestSummary(t *testing.T) {
	f := setup(t)
	if code, out := call(f, "-summary", f.bench); code != 0 {
		t.Fatalf("exit %d: %s", code, out)
	}
	data, _ := os.ReadFile(f.results)
	if string(data) != summaryJSON("2026-12-02") {
		t.Fatal("results.json is not the newest published summary byte for byte")
	}
	page, _ := os.ReadFile(f.readme)
	s := string(page)
	for _, want := range []string{
		"run on 2026-12-02 against TokenHound commit `feecd1927feb` at seed 20261113: 1,047 planted AI keys and 1,175 decoys",
		"(https://github.com/aiagentpro/agent-leak-benchmark/blob/main/results/2026-12-02/RESULTS.md)",
		"(https://github.com/aiagentpro/agent-leak-benchmark/blob/main/results/2026-12-02/summary.json)",
		"gitleaks: tuned config found no additional key at this seed.",
		"Verified precision 100.00% (against the benchmark's ground-truth responder, not real providers).",
		"and the fairness check passed) met: yes",
		"| Tool | Precision | Recall | AI keys in agent files found |",
		"| TokenHound | 93.15% | 100.00% | 416 of 416 |",
		"| gitleaks (tuned config) | 80.87% | 79.56% | 339 of 416 |",
		"| TruffleHog (default config) | 98.21% | 41.83% | 175 of 416 |",
		"| GitHub secret scanning | not run yet (Story 5.19) | - | - |",
		"[method](https://github.com/aiagentpro/agent-leak-benchmark/blob/main/METHOD.md)",
		"which favours TokenHound's recall",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("README block lacks %q:\n%s", want, s)
		}
	}
	// Nothing outside the markers changed.
	start, end := strings.Index(s, "<!-- benchmark:start -->"), strings.Index(s, "<!-- benchmark:end -->")
	if s[:start] != readme[:strings.Index(readme, "<!-- benchmark:start -->")] || s[end:] != readme[strings.Index(readme, "<!-- benchmark:end -->"):] {
		t.Fatalf("content outside the markers changed:\n%s", s)
	}
	if strings.Contains(s, "TruffleHog: tuned config found no additional key") {
		t.Error("TruffleHog tuned differs from default but got the note")
	}
	if strings.Contains(s, "blob/main/RESULTS.md") {
		t.Error("links the moving top-level RESULTS.md")
	}
	if strings.Contains(s, "99.99%") {
		t.Error("old block kept")
	}
	// The drift check passes on the synced README, and is idempotent.
	if code, out := call(f, "-check"); code != 0 {
		t.Fatalf("check after sync: exit %d: %s", code, out)
	}
	if code, out := call(f); code != 0 {
		t.Fatalf("regenerate: exit %d: %s", code, out)
	}
	again, _ := os.ReadFile(f.readme)
	if !bytes.Equal(again, page) {
		t.Fatal("regenerating from results.json changed the README")
	}
}

func TestCheckFailsOnEditedNumber(t *testing.T) {
	f := setup(t)
	if code, out := call(f, "-summary", filepath.Join(f.bench, "results", "2026-11-18", "summary.json")); code != 0 {
		t.Fatalf("exit %d: %s", code, out)
	}
	page, _ := os.ReadFile(f.readme)
	edited := strings.Replace(string(page), "| TokenHound | 93.15% |", "| TokenHound | 99.15% |", 1)
	if edited == string(page) {
		t.Fatal("fixture number not found")
	}
	_ = os.WriteFile(f.readme, []byte(edited), 0o644)
	code, out := call(f, "-check")
	if code != 1 || !strings.Contains(out, "README.md: the benchmark block differs") {
		t.Fatalf("exit %d: %s", code, out)
	}
	if after, _ := os.ReadFile(f.readme); string(after) != edited {
		t.Fatal("-check wrote the README")
	}
}

func TestBadInputLeavesReadmeUntouched(t *testing.T) {
	cases := map[string]struct {
		summary string // file content; "" means use the path argument as is
		path    string
		readme  string
		want    string
	}{
		"missing path":      {path: "nope", want: "does not exist"},
		"not json":          {summary: "{", want: "not a benchmark summary.json"},
		"old schema":        {summary: strings.Replace(summaryJSON("2026-11-18"), `"schema_version":2`, `"schema_version":1`, 1), want: "schema_version 1"},
		"unpublished":       {summary: strings.Replace(summaryJSON("2026-11-18"), `"run_date":"2026-11-18",`, ``, 1), want: "only a published"},
		"missing tuned run": {summary: strings.Replace(summaryJSON("2026-11-18"), `"tuned":`, `"other":`, 1), want: "results.gitleaks.tuned missing"},
		"no markers":        {summary: summaryJSON("2026-11-18"), readme: "# x\n", want: "needs exactly one"},
		"two markers":       {summary: summaryJSON("2026-11-18"), readme: readme + "<!-- benchmark:start -->\n", want: "needs exactly one"},
		"inline markers":    {summary: summaryJSON("2026-11-18"), readme: "a <!-- benchmark:start -->x<!-- benchmark:end -->\n", want: "own line"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			f := setup(t)
			if tc.readme != "" {
				_ = os.WriteFile(f.readme, []byte(tc.readme), 0o644)
			}
			before, _ := os.ReadFile(f.readme)
			path := filepath.Join(f.dir, tc.path)
			if tc.summary != "" {
				path = filepath.Join(f.dir, "summary.json")
				_ = os.WriteFile(path, []byte(tc.summary), 0o644)
			}
			code, out := call(f, "-summary", path)
			if code != 2 || !strings.Contains(out, tc.want) {
				t.Fatalf("exit %d, want 2 with %q: %s", code, tc.want, out)
			}
			after, _ := os.ReadFile(f.readme)
			if !bytes.Equal(before, after) {
				t.Fatal("README changed on bad input")
			}
			if _, err := os.Stat(f.results); err == nil {
				t.Fatal("results.json written on bad input")
			}
		})
	}
}

func TestUsageErrors(t *testing.T) {
	f := setup(t)
	if code, _ := call(f, "-check", "-summary", f.bench); code != 2 {
		t.Errorf("-check with -summary: exit %d", code)
	}
	if code, _ := call(f, "extra"); code != 2 {
		t.Errorf("stray argument: exit %d", code)
	}
	if code, out := call(f, "-check"); code != 2 || !strings.Contains(out, "cannot read") {
		t.Errorf("-check without results.json: exit %d %s", code, out)
	}
}

// TestRepositoryReadmeMatchesResults is the CI drift check on the real files.
func TestRepositoryReadmeMatchesResults(t *testing.T) {
	root := filepath.Join("..", "..")
	var out, errb bytes.Buffer
	code := run([]string{"-check", "-readme", filepath.Join(root, defaultReadme), "-results", filepath.Join(root, filepath.FromSlash(defaultResults))}, &out, &errb)
	if code != 0 {
		t.Fatalf("exit %d: %s%s", code, out.String(), errb.String())
	}
}

// TestSummaryLocations: -summary takes the benchmark repo, its results
// directory or one dated run directory; the dated one wins over newer runs.
func TestSummaryLocations(t *testing.T) {
	for name, tc := range map[string]struct{ rel, date string }{
		"results dir": {"results", "2026-12-02"},
		"dated dir":   {filepath.Join("results", "2026-11-18"), "2026-11-18"},
		"repo":        {"", "2026-12-02"},
	} {
		t.Run(name, func(t *testing.T) {
			f := setup(t)
			if code, out := call(f, "-summary", filepath.Join(f.bench, tc.rel)); code != 0 || !strings.Contains(out, "(run "+tc.date+")") {
				t.Fatalf("exit %d: %s", code, out)
			}
			data, _ := os.ReadFile(f.results)
			if string(data) != summaryJSON(tc.date) {
				t.Fatalf("results.json is not the %s summary", tc.date)
			}
		})
	}
}

// TestEmptyNotRun: a summary with no tool left to run renders no such row.
func TestEmptyNotRun(t *testing.T) {
	f := setup(t)
	body := strings.Replace(summaryJSON("2026-11-18"), `[{"tool":"github-secret-scanning","name":"GitHub secret scanning","reason":"not run yet (Story 5.19)"}]`, `[]`, 1)
	p := filepath.Join(f.dir, "summary.json")
	_ = os.WriteFile(p, []byte(body), 0o644)
	if code, out := call(f, "-summary", p); code != 0 {
		t.Fatalf("exit %d: %s", code, out)
	}
	page, _ := os.ReadFile(f.readme)
	if strings.Contains(string(page), "GitHub secret scanning") || !strings.Contains(string(page), "| TruffleHog (tuned config) |") {
		t.Fatalf("README block:\n%s", page)
	}
	if code, out := call(f, "-check"); code != 0 {
		t.Fatalf("check: exit %d: %s", code, out)
	}
}
