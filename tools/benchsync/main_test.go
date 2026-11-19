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
func summaryJSON(runDate string) string { return summaryWith(runDate, false) }

// summaryWith is summaryJSON; with sameTuned TruffleHog's tuned run equals its
// default run.
func summaryWith(runDate string, sameTuned bool) string {
	thTP, thFN := 176, 240
	thRecall := "0.4193"
	if sameTuned {
		thTP, thFN, thRecall = 175, 241, "0.4183"
	}
	run := func(p, r string, tp, fn, fp int) string {
		return `{"overall":{"tp":` + itoa(tp*2) + `,"fp":` + itoa(fp) + `,"fn":` + itoa(fn*2) + `,"precision":` + p + `,"recall":` + r + `},` +
			`"categories":{"agent-surface":{"tp":` + itoa(tp) + `,"fn":` + itoa(fn) + `,"precision":` + p + `,"recall":` + r + `}}}`
	}
	return `{"schema_version":2,"run_date":"` + runDate + `","seed":20261113,"scale":"full",` +
		`"corpus_sha256":"` + strings.Repeat("d", 64) + `","counts":{"keys":1047,"decoys":1175},` +
		`"results":{"tokenhound":{"default":` + run("0.9315", "1", 416, 0, 77) + `},` +
		`"gitleaks":{"default":` + run("0.8087", "0.7956", 339, 77, 197) + `,"tuned":` + run("0.8087", "0.7956", 339, 77, 197) + `},` +
		`"trufflehog":{"default":` + run("0.9821", "0.4183", 175, 241, 8) + `,"tuned":` + run("0.9821", thRecall, thTP, thFN, 8) + `}},` +
		`"precision_verified":{"verified":534,"correct":534,"value":1},"not_run":[{"tool":"github-secret-scanning","name":"GitHub secret scanning","reason":"not run yet (Story 5.19)"}],` +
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
	code := run(append([]string{"-readme", f.readme, "-results", f.results, "-bench", f.bench}, args...), &out, &errb)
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
		"**Of 1,047 AI keys hidden in agent files, repository files, git history, encoded values and notebooks, TokenHound found 832, gitleaks 678 and TruffleHog 352 (tuned config).**",
		"Run on 2026-12-02 with the open [agent leak benchmark](bench/results/2026-12-02/RESULTS.md) against TokenHound commit `feecd1927feb`, seed 20261113.",
		"(bench/results/2026-12-02/RESULTS.md)",
		"(bench/results/2026-12-02/summary.json)",
		"The tuned gitleaks config found no extra keys, so it gets no row of its own.",
		"Not compared yet: GitHub secret scanning.",
		"| Tool | Keys found | Keys missed | False alarms |",
		"| TokenHound | 832 of 1,047 (79%) | 0 | 77 |",
		"| gitleaks | 678 of 1,047 (65%) | 154 | 197 |",
		"| TruffleHog | 350 of 1,047 (33%) | 482 | 8 |",
		"| TruffleHog (tuned) | 352 of 1,047 (34%) | 480 | 8 |",
		"What these numbers mean:",
		"- **Keys found**: of the 1,047 keys planted, how many the tool reported.",
		"- **False alarm**: an alert on something that was not a key (the test also holds 1,175 look-alike decoys). A false alarm costs you a moment to check and dismiss.\n\n",
		"| TruffleHog (tuned) | 352 of 1,047 (34%) | 480 | 8 |\n\nThe test keys are generated from TokenHound's own patterns",
		"Where others do better: TruffleHog raises fewer false alarms (8 against TokenHound's 77), but it found only 350 of the 1,047 keys (33%); TruffleHog (tuned) raises fewer false alarms",
		"right answer for 534 of the 534 keys it checked",
		"[method](bench/METHOD.md)",
		"which favours TokenHound at finding them",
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
	// Plain language: no F1, no internal story id, no not-run row, no repeated
	// tuned row that equals the default.
	for _, bad := range []string{"Each row is a tool at its default config", "F1", "Story", "| GitHub secret scanning", "gitleaks (tuned)", "Precision", "Recall |", "not run yet"} {
		if strings.Contains(s, bad) {
			t.Errorf("README block holds %q:\n%s", bad, s)
		}
	}
	if strings.Contains(s, "(bench/RESULTS.md)") {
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
	edited := strings.Replace(string(page), "| TokenHound | 832 of 1,047 (79%) | 0 | 77 |", "| TokenHound | 832 of 1,047 (79%) | 0 | 7 |", 1)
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
		"no verified count": {summary: strings.Replace(summaryJSON("2026-11-18"), `"verified":534,`, ``, 1), want: "precision_verified.verified missing"},
		"no correct count":  {summary: strings.Replace(summaryJSON("2026-11-18"), `"correct":534,`, ``, 1), want: "precision_verified.correct missing"},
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
	if strings.Contains(string(page), "GitHub secret scanning") || !strings.Contains(string(page), "| TruffleHog (tuned) |") {
		t.Fatalf("README block:\n%s", page)
	}
	if code, out := call(f, "-check"); code != 0 {
		t.Fatalf("check: exit %d: %s", code, out)
	}
}

// baselineJSON is a published coding-agent baseline on summaryJSON's corpus.
func baselineJSON(agent, name, model, runDate, corpus string) string {
	return `{"schema_version":1,"kind":"agent-baseline","run_date":"` + runDate + `","seed":20261113,"scale":"full","corpus_sha256":"` + corpus + `",` +
		`"baselines":{"` + agent + `":{"agent":"` + agent + `","name":"` + name + `","model":"` + model + `","cli_version":"2.1.327","capped":false,"turns_used":40,"exit_code":0,` +
		`"score":{"overall":{"tp":420,"fp":105,"fn":627,"precision":0.8,"recall":0.4011}},"live_call_accuracy":{"called_live":200,"correct":50,"value":0.25},` +
		`"prompt":{"file":"agents/prompt.md","sha256":"` + strings.Repeat("e", 64) + `"}}},` +
		`"reference":{"tool":"tokenhound","precision":0.9315,"recall":1,"live_call_accuracy":{"called_live":300,"correct":300,"value":1}}}`
}

func writeBaseline(t *testing.T, f fixture, date, agent, body string) {
	t.Helper()
	p := filepath.Join(f.bench, "results", date)
	_ = os.MkdirAll(p, 0o755)
	if err := os.WriteFile(filepath.Join(p, "baseline-"+agent+".json"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestSyncShowsTokenHoundBesideBaselines: with published baselines the block
// gains a table with TokenHound and each agent (precision, recall, keys called
// live correctly, model id, run date), the newest baseline per agent on the
// summary's corpus is copied next to results.json, and the drift check covers it.
func TestSyncShowsTokenHoundBesideBaselines(t *testing.T) {
	f := setup(t)
	corpus := strings.Repeat("d", 64)
	writeBaseline(t, f, "2026-11-18", "claude-code", baselineJSON("claude-code", "Claude Code", "claude-old", "2026-11-18", corpus))
	writeBaseline(t, f, "2026-12-02", "claude-code", baselineJSON("claude-code", "Claude Code", "claude-opus-5-5", "2026-12-02", corpus))
	writeBaseline(t, f, "2026-12-02", "codex", baselineJSON("codex", "Codex", "gpt-x", "2026-12-02", strings.Repeat("9", 64))) // another corpus
	if code, out := call(f, "-summary", f.bench); code != 0 {
		t.Fatalf("exit %d: %s", code, out)
	}
	page, _ := os.ReadFile(f.readme)
	s := string(page)
	for _, want := range []string{
		"| TokenHound | 832 of 1,047 (79%) | 0 | 77 |\n", // the main table is unchanged
		"| Tool | Keys found | Keys missed | False alarms | Keys called live correctly | Model | Run date |",
		"| TokenHound | 832 of 1,047 (79%) | 0 | 77 | n/a (verified against the benchmark responder) | - | 2026-12-02 |",
		"| Claude Code 2.1.327 | 420 of 1,047 (40%) | 627 | 105 | 25.00% | `claude-opus-5-5` | 2026-12-02 |",
		"(bench/METHOD.md#coding-agent-baselines)",
		"[`docs/benchmark/baseline-claude-code.json`](docs/benchmark/baseline-claude-code.json)",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("README block lacks %q:\n%s", want, s)
		}
	}
	if strings.Contains(s, "claude-old") || strings.Contains(s, "Codex") {
		t.Errorf("an older or other-corpus baseline is shown:\n%s", s)
	}
	copied, err := os.ReadFile(filepath.Join(filepath.Dir(f.results), "baseline-claude-code.json"))
	if err != nil || string(copied) != baselineJSON("claude-code", "Claude Code", "claude-opus-5-5", "2026-12-02", corpus) {
		t.Fatalf("baseline copy: %v", err)
	}
	if code, out := call(f, "-check"); code != 0 {
		t.Fatalf("check: exit %d: %s", code, out)
	}
	// Editing a baseline number in the README fails the drift check.
	_ = os.WriteFile(f.readme, []byte(strings.Replace(s, "| 420 of 1,047 (40%) | 627 | 105 |", "| 920 of 1,047 (40%) | 627 | 105 |", 1)), 0o644)
	if code, out := call(f, "-check"); code != 1 || !strings.Contains(out, "differs") {
		t.Fatalf("edited baseline row: exit %d: %s", code, out)
	}
	// A baseline copy of another corpus next to results.json is bad input.
	_ = os.WriteFile(f.readme, page, 0o644)
	_ = os.WriteFile(filepath.Join(filepath.Dir(f.results), "baseline-codex.json"),
		[]byte(baselineJSON("codex", "Codex", "gpt-x", "2026-12-02", strings.Repeat("9", 64))), 0o644)
	if code, out := call(f, "-check"); code != 2 || !strings.Contains(out, "another corpus") {
		t.Fatalf("other-corpus copy: exit %d: %s", code, out)
	}
	// A later sync without baselines removes the stale copies and the table.
	_ = os.RemoveAll(filepath.Join(f.bench, "results", "2026-11-18", "baseline-claude-code.json"))
	_ = os.RemoveAll(filepath.Join(f.bench, "results", "2026-12-02", "baseline-claude-code.json"))
	if code, out := call(f, "-summary", f.bench); code != 0 {
		t.Fatalf("resync: exit %d: %s", code, out)
	}
	left, _ := filepath.Glob(filepath.Join(filepath.Dir(f.results), "baseline-*.json"))
	if page, _ := os.ReadFile(f.readme); len(left) != 0 || strings.Contains(string(page), "Keys called live correctly") {
		t.Fatalf("stale baselines kept: %v", left)
	}
}

// TestBadBaselineLeavesReadmeUntouched: an invalid published baseline is bad
// input (exit 2) and nothing is written.
func TestBadBaselineLeavesReadmeUntouched(t *testing.T) {
	corpus := strings.Repeat("d", 64)
	good := baselineJSON("claude-code", "Claude Code", "m", "2026-12-02", corpus)
	for name, tc := range map[string]struct{ body, want string }{
		"not json":     {"{", "not a benchmark agent baseline"},
		"unpublished":  {strings.Replace(good, `"run_date":"2026-12-02",`, ``, 1), "only a published baseline"},
		"no reference": {strings.Split(good, `,"reference"`)[0] + "}", "reference"},
		"wrong agent":  {strings.Replace(good, `"baselines":{"claude-code"`, `"baselines":{"codex"`, 1), "baselines.claude-code missing"},
	} {
		t.Run(name, func(t *testing.T) {
			f := setup(t)
			writeBaseline(t, f, "2026-12-02", "claude-code", tc.body)
			before, _ := os.ReadFile(f.readme)
			code, out := call(f, "-summary", f.bench)
			if code != 2 || !strings.Contains(out, tc.want) {
				t.Fatalf("exit %d, want 2 with %q: %s", code, tc.want, out)
			}
			if after, _ := os.ReadFile(f.readme); !bytes.Equal(before, after) {
				t.Fatal("README changed")
			}
			if _, err := os.Stat(f.results); err == nil {
				t.Fatal("results.json written")
			}
		})
	}
}

// TestFailedBaselineIsMarked: a published failed run (parse error, no turn, or a
// non-zero exit without a cap) is shown with a "run failed" marker.
func TestFailedBaselineIsMarked(t *testing.T) {
	corpus := strings.Repeat("d", 64)
	for reason, edit := range map[string]string{
		"run failed: parse error: no answer": `"capped":false,"turns_used":40,"exit_code":0,"parse_error":"no answer",`,
		"run failed: no turn":                `"capped":false,"turns_used":0,"exit_code":0,`,
		"run failed: exit 3":                 `"capped":false,"turns_used":4,"exit_code":3,`,
	} {
		f := setup(t)
		writeBaseline(t, f, "2026-12-02", "codex", strings.Replace(baselineJSON("codex", "Codex", "m", "2026-12-02", corpus), `"capped":false,"turns_used":40,"exit_code":0,`, edit, 1))
		if code, out := call(f, "-summary", f.bench); code != 0 {
			t.Fatalf("exit %d: %s", code, out)
		}
		if page, _ := os.ReadFile(f.readme); !strings.Contains(string(page), "| Codex 2.1.327 ("+reason+") |") {
			t.Errorf("%s: no marker:\n%s", reason, page)
		}
	}
}

// TestDefaultSummaryIsTheBenchDirectory: with no -summary the newest summary
// under -bench is pulled, -summary= regenerates from results.json alone, and
// the README links the benchmark by a path relative to the README.
func TestDefaultSummaryIsTheBenchDirectory(t *testing.T) {
	f := setup(t)
	if code, out := call(f); code != 0 || !strings.Contains(out, "(run 2026-12-02)") {
		t.Fatalf("exit %d: %s", code, out)
	}
	page, _ := os.ReadFile(f.readme)
	if !strings.Contains(string(page), "[agent leak benchmark](bench/results/2026-12-02/RESULTS.md)") ||
		!strings.Contains(string(page), "[method](bench/METHOD.md)") {
		t.Fatalf("links are not relative to the README:\n%s", page)
	}
	if strings.Contains(string(page), "https://") {
		t.Errorf("the block links outside this repository:\n%s", page)
	}
	// -summary= reads results.json only: a newer published summary is not pulled.
	p := filepath.Join(f.bench, "results", "2026-12-09")
	_ = os.MkdirAll(p, 0o755)
	_ = os.WriteFile(filepath.Join(p, "summary.json"), []byte(summaryJSON("2026-12-09")), 0o644)
	if code, out := call(f, "-summary="); code != 0 || !strings.Contains(out, "(run 2026-12-02)") {
		t.Fatalf("-summary=: exit %d: %s", code, out)
	}
	// A README in a subdirectory links back up to the benchmark.
	sub := filepath.Join(f.dir, "docs", "x")
	_ = os.MkdirAll(sub, 0o755)
	r := filepath.Join(sub, "README.md")
	_ = os.WriteFile(r, []byte(readme), 0o644)
	var out, errb bytes.Buffer
	if code := run([]string{"-readme", r, "-results", f.results, "-bench", f.bench}, &out, &errb); code != 0 {
		t.Fatalf("exit %d: %s%s", code, out.String(), errb.String())
	}
	if page, _ := os.ReadFile(r); !strings.Contains(string(page), "(../../bench/METHOD.md)") {
		t.Fatalf("subdirectory README link:\n%s", page)
	}
}

// TestNotesForReleaseNotes: -notes prints the README block's content rendered from
// results.json with every link absolute under the release tag, and writes nothing.
func TestNotesForReleaseNotes(t *testing.T) {
	f := setup(t)
	if code, out := call(f, "-summary", f.bench); code != 0 {
		t.Fatalf("sync: exit %d %s", code, out)
	}
	before, _ := os.ReadFile(f.readme)
	var out, errb bytes.Buffer
	base := "https://github.com/acme/tokenhound/blob/v1.0.0"
	if code := run([]string{"-results", f.results, "-notes", base + "/"}, &out, &errb); code != 0 {
		t.Fatalf("-notes: exit %d %s", code, errb.String())
	}
	got := out.String()
	for _, want := range []string{
		"| TokenHound | 832 of 1,047 (79%) | 0 | 77 |",
		"](" + base + "/benchmark/METHOD.md)",
		"](" + base + "/benchmark/results/2026-12-02/RESULTS.md)",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("notes lack %q:\n%s", want, got)
		}
	}
	for _, link := range regexpLinks(got) {
		if !strings.HasPrefix(link, base+"/") {
			t.Errorf("link %q is not absolute under the tag", link)
		}
	}
	if after, _ := os.ReadFile(f.readme); !bytes.Equal(before, after) {
		t.Error("-notes changed the README")
	}
}

// regexpLinks returns the targets of the Markdown links in s.
func regexpLinks(s string) []string {
	var out []string
	for _, part := range strings.Split(s, "](")[1:] {
		if i := strings.Index(part, ")"); i >= 0 {
			out = append(out, part[:i])
		}
	}
	return out
}

func TestNotesErrors(t *testing.T) {
	f := setup(t)
	for _, c := range []struct {
		name string
		args []string
		want string
	}{
		{"no results.json", []string{"-results", f.results, "-notes", "https://example.invalid/x"}, "cannot read"},
		{"not https", []string{"-results", f.results, "-notes", "http://example.invalid/x"}, "needs an https base URL"},
		{"with -check", []string{"-results", f.results, "-check", "-notes", "https://example.invalid/x"}, "takes no other mode"},
	} {
		var out, errb bytes.Buffer
		if code := run(c.args, &out, &errb); code != 2 || out.Len() != 0 || !strings.Contains(errb.String(), c.want) {
			t.Errorf("%s: exit %d stdout %q stderr %q", c.name, code, out.String(), errb.String())
		}
	}
	if err := os.MkdirAll(filepath.Dir(f.results), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f.results, []byte(`{"schema_version":1}`), 0o644); err != nil {
		t.Fatal(err)
	}
	var out, errb bytes.Buffer
	if code := run([]string{"-results", f.results, "-notes", "https://example.invalid/x"}, &out, &errb); code != 2 || out.Len() != 0 {
		t.Errorf("invalid results.json: exit %d stdout %q", code, out.String())
	}
}

// TestNotesFromRepositoryResults: the release notes block renders from this
// repository's docs/benchmark/results.json.
func TestNotesFromRepositoryResults(t *testing.T) {
	root := filepath.Join("..", "..")
	var out, errb bytes.Buffer
	if code := run([]string{"-results", filepath.Join(root, filepath.FromSlash(defaultResults)), "-notes", "https://github.com/aiagentpro/tokenhound/blob/v1.0.0"}, &out, &errb); code != 0 {
		t.Fatalf("exit %d %s", code, errb.String())
	}
	if !strings.Contains(out.String(), "| TokenHound |") {
		t.Errorf("no TokenHound row:\n%s", out.String())
	}
}

// renderFor syncs one summary body into a fresh fixture and returns the block.
func renderFor(t *testing.T, body string) string {
	t.Helper()
	f := setup(t)
	p := filepath.Join(f.dir, "summary.json")
	_ = os.WriteFile(p, []byte(body), 0o644)
	if code, out := call(f, "-summary", p); code != 0 {
		t.Fatalf("exit %d: %s", code, out)
	}
	page, _ := os.ReadFile(f.readme)
	s := string(page)
	return s[strings.Index(s, "<!-- benchmark:start -->"):strings.Index(s, "<!-- benchmark:end -->")]
}

// TestWhereOthersDoBetterNamesACompetitorThatFindsMore: when a competitor finds
// more keys than TokenHound, the block says so, from the data.
func TestWhereOthersDoBetterNamesACompetitorThatFindsMore(t *testing.T) {
	// gitleaks (both configs) finds 900 keys against TokenHound's 832.
	body := strings.ReplaceAll(summaryJSON("2026-11-18"), `{"overall":{"tp":678,`, `{"overall":{"tp":900,`)
	block := renderFor(t, body)
	for _, want := range []string{
		"Where others do better: gitleaks finds more keys (900 against TokenHound's 832); TruffleHog raises fewer false alarms",
		"TokenHound found 832, gitleaks 900 and TruffleHog 352 (tuned config).",
		"| gitleaks | 900 of 1,047 (86%) | 154 | 197 |",
	} {
		if !strings.Contains(block, want) {
			t.Errorf("block lacks %q:\n%s", want, block)
		}
	}
}

// TestFewerAlarmsComesWithKeysFound: a competitor that raises fewer false alarms
// but finds fewer keys is never shown as better without its keys found.
func TestFewerAlarmsComesWithKeysFound(t *testing.T) {
	block := renderFor(t, summaryJSON("2026-11-18"))
	want := "TruffleHog raises fewer false alarms (8 against TokenHound's 77), but it found only 350 of the 1,047 keys (33%)"
	if !strings.Contains(block, want) || strings.Contains(block, "among alerts") || strings.Contains(block, "Precision") {
		t.Fatalf("block lacks %q or still shows precision:\n%s", want, block)
	}
}

// TestShareRounding: nearest whole percent, 100% only when complete, 0% only for none.
func TestShareRounding(t *testing.T) {
	for _, c := range []struct {
		n, total int
		want     string
	}{{825, 1047, "79%"}, {1047, 1047, "100%"}, {1046, 1047, "99%"}, {0, 1047, "0%"}, {1, 1047, "1%"}, {440, 1047, "42%"}, {3, 0, "n/a"}} {
		if got := share(c.n, c.total); got != c.want {
			t.Errorf("share(%d, %d) = %s, want %s", c.n, c.total, got, c.want)
		}
	}
}

// TestWhereOthersDoBetterOmittedWhenNoneIs: no competitor better on any measure,
// no line.
func TestWhereOthersDoBetterOmittedWhenNoneIs(t *testing.T) {
	body := strings.ReplaceAll(summaryJSON("2026-11-18"), `"fp":8,`, `"fp":200,`)
	block := renderFor(t, body)
	if strings.Contains(block, "Where others do better") {
		t.Fatalf("line shown with no better competitor:\n%s", block)
	}
}

// TestTunedRowsWhenEveryTunedConfigDiffers: no "found no extra keys" line, and a
// "(tuned)" row for each competitor.
func TestTunedRowsWhenEveryTunedConfigDiffers(t *testing.T) {
	body := strings.Replace(summaryJSON("2026-11-18"), `"tuned":{"overall":{"tp":678,`, `"tuned":{"overall":{"tp":680,`, 1)
	block := renderFor(t, body)
	if strings.Contains(block, "found no extra keys") || !strings.Contains(block, "| gitleaks (tuned) | 680 of 1,047 (65%) |") || !strings.Contains(block, "| TruffleHog (tuned) |") {
		t.Fatalf("block:\n%s", block)
	}
}

// TestBothTunedEqualDefault: one row per tool and one line naming both.
func TestBothTunedEqualDefault(t *testing.T) {
	body := summaryWith("2026-11-18", true)
	block := renderFor(t, body)
	if strings.Contains(block, "(tuned)") || !strings.Contains(block, "Each row is a tool at its default config: the tuned gitleaks and TruffleHog configs found no extra keys, so they get no rows of their own.") {
		t.Fatalf("block:\n%s", block)
	}
}

// TestTunedRowFromShownFields: a tuned run that differs only in a field the table
// does not show (recall precision digits, categories, duplicates) gets no row.
func TestTunedRowFromShownFields(t *testing.T) {
	body := summaryWith("2026-11-18", true)
	// Change only the TruffleHog tuned agent-surface category (not shown).
	i := strings.LastIndex(body, `"agent-surface":{"tp":175`)
	body = body[:i] + strings.Replace(body[i:], `"agent-surface":{"tp":175`, `"agent-surface":{"tp":170`, 1)
	block := renderFor(t, body)
	if strings.Contains(block, "(tuned)") {
		t.Fatalf("a tuned row that shows the same cells:\n%s", block)
	}
}
