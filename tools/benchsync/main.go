// Command benchsync pulls the published agent-leak-benchmark summary into
// docs/benchmark/results.json and regenerates the README block between
// <!-- benchmark:start --> and <!-- benchmark:end --> from it, so every benchmark
// number in the README comes from that one data file. With -check it only
// compares the README block with what results.json generates (the CI drift check).
//
// Usage:
//
//	go run ./tools/benchsync -summary <summary.json | benchmark repo | results dir>
//	go run ./tools/benchsync            regenerate the README block from results.json
//	go run ./tools/benchsync -check     fail if the README block drifted
//
// -summary accepts a published summary.json, the benchmark repository (its newest
// results/<YYYY-MM-DD>/summary.json is used) or its results directory. Only a
// published summary (schema_version 2 with a run_date) is accepted. Nothing is
// written unless the summary and the README markers are valid.
//
// Exit codes: 0 done (or no drift), 1 the README block differs from results.json
// (-check), 2 bad input: an unreadable or invalid summary, missing or repeated
// markers, bad flags. On exit 2 the README is untouched.
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

const (
	defaultReadme  = "README.md"
	defaultResults = "docs/benchmark/results.json"
	// defaultRepoURL is where the benchmark's RESULTS.md and METHOD.md are published.
	defaultRepoURL = "https://github.com/aiagentpro/agent-leak-benchmark/blob/main"
	startMarker    = "<!-- benchmark:start -->"
	endMarker      = "<!-- benchmark:end -->"
	schemaVersion  = 2
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("benchsync", flag.ContinueOnError)
	fs.SetOutput(stderr)
	summary := fs.String("summary", "", "published summary.json, benchmark repo or results directory to pull")
	readme := fs.String("readme", defaultReadme, "README to regenerate")
	results := fs.String("results", defaultResults, "results data file")
	repoURL := fs.String("repo-url", defaultRepoURL, "base URL of the benchmark's published RESULTS.md and METHOD.md")
	check := fs.Bool("check", false, "only check that the README block matches results.json")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() > 0 {
		_, _ = fmt.Fprintf(stderr, "benchsync: unexpected argument %q\n", fs.Arg(0))
		return 2
	}
	if *check && *summary != "" {
		_, _ = fmt.Fprintln(stderr, "benchsync: -check reads results.json; do not pass -summary")
		return 2
	}
	code, msg := sync(*summary, *readme, *results, *repoURL, *check, stdout)
	if msg != "" {
		_, _ = fmt.Fprintln(stderr, "benchsync: "+msg)
	}
	return code
}

// sync returns the exit code and, on failure, a message (never error text: AD-3).
func sync(summary, readme, results, repoURL string, check bool, stdout io.Writer) (int, string) {
	src := results
	if summary != "" {
		var msg string
		if src, msg = locate(summary); msg != "" {
			return 2, msg
		}
	}
	data, err := os.ReadFile(src)
	if err != nil {
		return 2, "cannot read " + filepath.ToSlash(src)
	}
	s, msg := parse(data)
	if msg != "" {
		return 2, filepath.ToSlash(src) + ": " + msg
	}
	page, err := os.ReadFile(readme)
	if err != nil {
		return 2, "cannot read " + filepath.ToSlash(readme)
	}
	// The data link is relative to the README, however the paths were given.
	link, err := filepath.Rel(filepath.Dir(readme), results)
	if err != nil {
		link = results
	}
	block := Render(s, repoURL, filepath.ToSlash(link))
	updated, msg := replaceBlock(page, block)
	if msg != "" {
		return 2, filepath.ToSlash(readme) + ": " + msg
	}
	if check {
		if !bytes.Equal(updated, page) {
			return 1, fmt.Sprintf("%s: the benchmark block differs from what %s generates; run make bench-sync",
				filepath.ToSlash(readme), filepath.ToSlash(results))
		}
		_, _ = fmt.Fprintf(stdout, "benchsync: %s benchmark block matches %s\n", filepath.ToSlash(readme), filepath.ToSlash(results))
		return 0, ""
	}
	if summary != "" {
		if os.MkdirAll(filepath.Dir(results), 0o755) != nil || os.WriteFile(results, data, 0o644) != nil {
			return 2, "cannot write " + filepath.ToSlash(results)
		}
	}
	if !bytes.Equal(updated, page) {
		if os.WriteFile(readme, updated, 0o644) != nil {
			return 2, "cannot write " + filepath.ToSlash(readme)
		}
	}
	_, _ = fmt.Fprintf(stdout, "benchsync: %s from %s (run %s), %s benchmark block regenerated\n",
		filepath.ToSlash(results), filepath.ToSlash(src), s.RunDate, filepath.ToSlash(readme))
	return 0, ""
}

var dateDir = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}$`)

// locate resolves -summary: a file, a directory holding summary.json, a results
// directory of <YYYY-MM-DD>/summary.json, or a benchmark repo with results/.
func locate(p string) (string, string) {
	fi, err := os.Stat(p)
	if err != nil {
		return "", filepath.ToSlash(p) + " does not exist"
	}
	if !fi.IsDir() {
		return p, ""
	}
	if _, err := os.Stat(filepath.Join(p, "summary.json")); err == nil {
		return filepath.Join(p, "summary.json"), ""
	}
	dir := p
	if fi, err := os.Stat(filepath.Join(p, "results")); err == nil && fi.IsDir() {
		dir = filepath.Join(p, "results")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", "cannot read " + filepath.ToSlash(dir)
	}
	var dates []string
	for _, e := range entries {
		if e.IsDir() && dateDir.MatchString(e.Name()) {
			if _, err := os.Stat(filepath.Join(dir, e.Name(), "summary.json")); err == nil {
				dates = append(dates, e.Name())
			}
		}
	}
	if len(dates) == 0 {
		return "", "no <YYYY-MM-DD>/summary.json under " + filepath.ToSlash(dir)
	}
	sort.Strings(dates)
	return filepath.Join(dir, dates[len(dates)-1], "summary.json"), ""
}

// Summary is the part of the benchmark's published summary.json the README uses.
type Summary struct {
	SchemaVersion int    `json:"schema_version"`
	RunDate       string `json:"run_date"`
	Seed          uint64 `json:"seed"`
	Scale         string `json:"scale"`
	CorpusSHA256  string `json:"corpus_sha256"`
	Counts        struct {
		Keys   int `json:"keys"`
		Decoys int `json:"decoys"`
	} `json:"counts"`
	Results           map[string]map[string]*ToolScore `json:"results"`
	PrecisionVerified struct {
		Value *float64 `json:"value"`
	} `json:"precision_verified"`
	NotRun []struct {
		Name   string `json:"name"`
		Reason string `json:"reason"`
	} `json:"not_run"`
	NFR1 struct {
		Pass *bool `json:"pass"`
	} `json:"nfr1"`
	Tools map[string]struct {
		Pinned string `json:"pinned"`
	} `json:"tools"`
	// tunedSame names the competitors whose tuned result equals their default
	// result field for field.
	tunedSame map[string]bool
}

// ToolScore is one tool run's scores.
type ToolScore struct {
	Overall    Counts            `json:"overall"`
	Categories map[string]Counts `json:"categories"`
}

// Counts are confusion counts with ratios (null when undefined).
type Counts struct {
	TP        int      `json:"tp"`
	FN        int      `json:"fn"`
	Precision *float64 `json:"precision"`
	Recall    *float64 `json:"recall"`
}

// runs is the row order: TokenHound, then each competitor default and tuned.
var runs = []struct{ tool, variant, name string }{
	{"tokenhound", "default", "TokenHound"},
	{"gitleaks", "default", "gitleaks (default config)"},
	{"gitleaks", "tuned", "gitleaks (tuned config)"},
	{"trufflehog", "default", "TruffleHog (default config)"},
	{"trufflehog", "tuned", "TruffleHog (tuned config)"},
}

const agentCategory = "agent-surface"

var hexRe = regexp.MustCompile(`^[0-9a-f]{64}$`)

func parse(data []byte) (*Summary, string) {
	var s Summary
	if json.Unmarshal(data, &s) != nil {
		return nil, "not a benchmark summary.json"
	}
	switch {
	case s.SchemaVersion != schemaVersion:
		return nil, fmt.Sprintf("schema_version %d, want %d", s.SchemaVersion, schemaVersion)
	case !dateDir.MatchString(s.RunDate):
		return nil, "no run_date; only a published results/<date>/summary.json can be synced"
	case s.Seed == 0 || s.Scale == "" || !hexRe.MatchString(s.CorpusSHA256):
		return nil, "seed, scale or corpus_sha256 missing"
	case s.NFR1.Pass == nil:
		return nil, "nfr1.pass missing"
	case len(s.Tools["tokenhound"].Pinned) < 12:
		return nil, "tools.tokenhound.pinned missing"
	}
	var raw struct {
		Results map[string]map[string]json.RawMessage `json:"results"`
	}
	_ = json.Unmarshal(data, &raw)
	s.tunedSame = map[string]bool{}
	for _, tool := range []string{"gitleaks", "trufflehog"} {
		var d, t bytes.Buffer
		if json.Compact(&d, raw.Results[tool]["default"]) == nil && json.Compact(&t, raw.Results[tool]["tuned"]) == nil {
			s.tunedSame[tool] = bytes.Equal(d.Bytes(), t.Bytes())
		}
	}
	for _, r := range runs {
		ts := s.Results[r.tool][r.variant]
		if ts == nil {
			return nil, fmt.Sprintf("results.%s.%s missing", r.tool, r.variant)
		}
		if _, ok := ts.Categories[agentCategory]; !ok {
			return nil, fmt.Sprintf("results.%s.%s has no %s category", r.tool, r.variant, agentCategory)
		}
	}
	return &s, ""
}

// Render generates the README block content (without the markers).
func Render(s *Summary, repoURL, resultsPath string) string {
	var b strings.Builder
	method := repoURL + "/METHOD.md"
	// Link the dated run, not the moving top-level RESULTS.md.
	runDir := repoURL + "/results/" + s.RunDate
	results, summary := runDir+"/RESULTS.md", runDir+"/summary.json"
	commit := s.Tools["tokenhound"].Pinned
	if len(commit) > 12 {
		commit = commit[:12]
	}
	fmt.Fprintf(&b, "Results of the open [agent leak benchmark](%s), run on %s against TokenHound commit `%s` at seed %d: %s planted AI keys and %s decoys in agent files, repository files, git history, encoded values and notebooks. ",
		results, s.RunDate, commit, s.Seed, thousands(s.Counts.Keys), thousands(s.Counts.Decoys))
	fmt.Fprintf(&b, "The corpus is generated from TokenHound's own registry patterns, which favours TokenHound's recall; read the [method](%s) before comparing.\n\n", method)
	b.WriteString("| Tool | Precision | Recall | AI keys in agent files found |\n| --- | --- | --- | --- |\n")
	for _, r := range runs {
		ts := s.Results[r.tool][r.variant]
		a := ts.Categories[agentCategory]
		fmt.Fprintf(&b, "| %s | %s | %s | %s of %s |\n", r.name, pct(ts.Overall.Precision), pct(ts.Overall.Recall), thousands(a.TP), thousands(a.TP+a.FN))
	}
	for _, nr := range s.NotRun {
		fmt.Fprintf(&b, "| %s | %s | - | - |\n", nr.Name, nr.Reason)
	}
	b.WriteString("\n")
	for _, r := range [][2]string{{"gitleaks", "gitleaks"}, {"trufflehog", "TruffleHog"}} {
		if s.tunedSame[r[0]] {
			fmt.Fprintf(&b, "%s: tuned config found no additional key at this seed. ", r[1])
		}
	}
	pass := "no"
	if *s.NFR1.Pass {
		pass = "yes"
	}
	fmt.Fprintf(&b, "Verified precision %s (against the benchmark's ground-truth responder, not real providers). ", pct(s.PrecisionVerified.Value))
	fmt.Fprintf(&b, "Accuracy gate (verified precision of 95%% or more, recall at or above gitleaks and TruffleHog combined, and the fairness check passed) met: %s. ", pass)
	fmt.Fprintf(&b, "Per-category results, including every category where TokenHound scores lower: [RESULTS.md](%s); method: [METHOD.md](%s); summary: [summary.json](%s). Data: [`%s`](%s).\n", results, method, summary, resultsPath, resultsPath)
	return b.String()
}

// replaceBlock swaps the content between the markers; each marker must appear
// exactly once, start before end, each on its own line.
func replaceBlock(page []byte, block string) ([]byte, string) {
	s := string(page)
	if strings.Count(s, startMarker) != 1 || strings.Count(s, endMarker) != 1 {
		return nil, fmt.Sprintf("needs exactly one %s and one %s", startMarker, endMarker)
	}
	i := strings.Index(s, startMarker) + len(startMarker)
	j := strings.Index(s, endMarker)
	if j < i {
		return nil, fmt.Sprintf("%s comes before %s", endMarker, startMarker)
	}
	if !strings.HasPrefix(s[i:], "\n") || (j > 0 && s[j-1] != '\n') {
		return nil, "the benchmark markers must each be on their own line"
	}
	return []byte(s[:i] + "\n" + block + s[j:]), ""
}

// pct renders a 4-decimal ratio as a percentage with two decimals, or n/a.
func pct(p *float64) string {
	if p == nil {
		return "n/a"
	}
	return strconv.FormatFloat(*p*100, 'f', 2, 64) + "%"
}

func thousands(n int) string {
	s := strconv.Itoa(n)
	if n < 0 {
		return "-" + thousands(-n)
	}
	var b strings.Builder
	for i, r := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(r)
	}
	return b.String()
}
