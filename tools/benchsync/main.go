// Command benchsync pulls the published summary of the agent leak benchmark
// (benchmark/ in this repository) into docs/benchmark/results.json and
// regenerates the README block between <!-- benchmark:start --> and
// <!-- benchmark:end --> from it, so every benchmark number in the README comes
// from that one data file. With -check it only compares the README block with
// what results.json generates (the CI drift check).
//
// Usage:
//
//	go run ./tools/benchsync            pull the newest summary under benchmark/results/
//	go run ./tools/benchsync -summary <summary.json | benchmark dir | results dir>
//	go run ./tools/benchsync -summary=  regenerate the README block from results.json only
//	go run ./tools/benchsync -check     fail if the README block drifted
//	go run ./tools/benchsync -notes https://github.com/<owner>/<repo>/blob/vX.Y.Z
//	                                    print the block for the release notes
//
// -notes prints the same content as the README block, rendered from results.json and
// the baselines next to it, with absolute links under the given base URL (the release
// tag's tree), for the GitHub Release notes (Story 4.19). It writes nothing and fails
// with exit 2, printing nothing, when results.json is missing or invalid.
//
// -summary (default the -bench directory, benchmark/) accepts a published
// summary.json, the benchmark directory (its newest
// results/<YYYY-MM-DD>/summary.json is used) or its results directory. Only a
// published summary (schema_version 2 with a run_date) is accepted. Nothing is
// written unless the summary and the README markers are valid. The README links
// to the benchmark's RESULTS.md and METHOD.md by paths relative to the README,
// under -bench.
//
// Coding-agent baselines (Story 4.20): with -summary, the newest published
// results/<date>/baseline-<agent>.json of each agent on the summary's corpus is
// copied byte for byte to docs/benchmark/baseline-<agent>.json (stale copies are
// removed), and the README block shows TokenHound beside each one. Without any
// baseline file the block is exactly the summary's.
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
	// defaultBench is the benchmark directory: the default summary source, and
	// where the README links the benchmark's RESULTS.md and METHOD.md.
	defaultBench  = "benchmark"
	startMarker   = "<!-- benchmark:start -->"
	endMarker     = "<!-- benchmark:end -->"
	schemaVersion = 2
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("benchsync", flag.ContinueOnError)
	fs.SetOutput(stderr)
	summary := fs.String("summary", "", "published summary.json, benchmark directory or results directory to pull (default the -bench directory; empty: regenerate from results.json only)")
	readme := fs.String("readme", defaultReadme, "README to regenerate")
	results := fs.String("results", defaultResults, "results data file")
	bench := fs.String("bench", defaultBench, "benchmark directory, linked from the README (RESULTS.md, METHOD.md)")
	check := fs.Bool("check", false, "only check that the README block matches results.json")
	notesBase := fs.String("notes", "", "print the benchmark block for release notes, with links under this https base URL (the release tag's tree)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *notesBase != "" {
		if *check || fs.NArg() > 0 {
			_, _ = fmt.Fprintln(stderr, "benchsync: -notes takes no other mode or argument")
			return 2
		}
		code, msg := releaseNotes(*results, *notesBase, stdout)
		if msg != "" {
			_, _ = fmt.Fprintln(stderr, "benchsync: "+msg)
		}
		return code
	}
	summarySet := false
	fs.Visit(func(f *flag.Flag) { summarySet = summarySet || f.Name == "summary" })
	if fs.NArg() > 0 {
		_, _ = fmt.Fprintf(stderr, "benchsync: unexpected argument %q\n", fs.Arg(0))
		return 2
	}
	if *check && summarySet {
		_, _ = fmt.Fprintln(stderr, "benchsync: -check reads results.json; do not pass -summary")
		return 2
	}
	if !*check && !summarySet {
		*summary = *bench
	}
	// The README links the benchmark by a path relative to the README.
	base, err := filepath.Rel(filepath.Dir(*readme), *bench)
	if err != nil {
		base = *bench
	}
	code, msg := sync(*summary, *readme, *results, filepath.ToSlash(base), *check, stdout)
	if msg != "" {
		_, _ = fmt.Fprintln(stderr, "benchsync: "+msg)
	}
	return code
}

// sync returns the exit code and, on failure, a message (never error text: AD-3).
// benchLink is the benchmark directory relative to the README, slash-separated.
func sync(summary, readme, results, benchLink string, check bool, stdout io.Writer) (int, string) {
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
	// Baselines: from the benchmark's results directory with -summary, else the
	// copies next to results.json.
	var bls []*Baseline
	if summary != "" {
		if bls, msg = findBaselines(filepath.Dir(filepath.Dir(src)), s.CorpusSHA256); msg != "" {
			return 2, msg
		}
	} else if bls, msg = readBaselines(filepath.Dir(results), s.CorpusSHA256); msg != "" {
		return 2, msg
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
	block := Render(s, benchLink, filepath.ToSlash(link))
	if len(bls) > 0 {
		dataDir, err := filepath.Rel(filepath.Dir(readme), filepath.Dir(results))
		if err != nil {
			dataDir = filepath.Dir(results)
		}
		block += RenderBaselines(s, bls, benchLink, filepath.ToSlash(dataDir))
	}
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
		if msg := writeBaselines(filepath.Dir(results), bls); msg != "" {
			return 2, msg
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

// releaseNotes prints the benchmark block rendered from results (and the baselines
// beside it) with every link absolute under base.
func releaseNotes(results, base string, stdout io.Writer) (int, string) {
	if !strings.HasPrefix(base, "https://") || strings.ContainsAny(base, " ()") {
		return 2, "-notes needs an https base URL such as https://github.com/<owner>/<repo>/blob/vX.Y.Z"
	}
	base = strings.TrimSuffix(base, "/")
	data, err := os.ReadFile(results)
	if err != nil {
		return 2, "cannot read " + filepath.ToSlash(results)
	}
	s, msg := parse(data)
	if msg != "" {
		return 2, filepath.ToSlash(results) + ": " + msg
	}
	bls, msg := readBaselines(filepath.Dir(results), s.CorpusSHA256)
	if msg != "" {
		return 2, msg
	}
	dataDir := base + "/" + filepath.ToSlash(filepath.Dir(results))
	block := Render(s, base+"/"+defaultBench, base+"/"+filepath.ToSlash(results))
	if len(bls) > 0 {
		block += RenderBaselines(s, bls, base+"/"+defaultBench, dataDir)
	}
	_, _ = fmt.Fprint(stdout, block)
	return 0, ""
}

var dateDir = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}$`)

// locate resolves -summary: a file, a directory holding summary.json, a results
// directory of <YYYY-MM-DD>/summary.json, or a benchmark directory with results/.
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
		Verified *int     `json:"verified"`
		Correct  *int     `json:"correct"`
		Value    *float64 `json:"value"`
	} `json:"precision_verified"`
	NotRun []struct {
		Name   string `json:"name"`
		Reason string `json:"reason"`
	} `json:"not_run"`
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
	FP        int      `json:"fp"`
	FN        int      `json:"fn"`
	Precision *float64 `json:"precision"`
	Recall    *float64 `json:"recall"`
}

// competitors are the tools TokenHound is compared with, in row order.
var competitors = []struct{ tool, name string }{
	{"gitleaks", "gitleaks"},
	{"trufflehog", "TruffleHog"},
}

// row is one table row: a tool run at one config.
type row struct {
	tool, variant, name string
}

// rows returns the table rows: TokenHound, then each competitor at its default
// config, followed by its tuned config only when the tuned result differs.
func rows(s *Summary) []row {
	out := []row{{"tokenhound", "default", "TokenHound"}}
	for _, c := range competitors {
		out = append(out, row{c.tool, "default", c.name})
		if !s.tunedSame[c.tool] {
			out = append(out, row{c.tool, "tuned", c.name + " (tuned)"})
		}
	}
	return out
}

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
	case s.PrecisionVerified.Verified == nil:
		return nil, "precision_verified.verified missing"
	case s.PrecisionVerified.Correct == nil:
		return nil, "precision_verified.correct missing"
	case len(s.Tools["tokenhound"].Pinned) < 12:
		return nil, "tools.tokenhound.pinned missing"
	}
	if s.Results["tokenhound"]["default"] == nil {
		return nil, "results.tokenhound.default missing"
	}
	for _, c := range competitors {
		for _, v := range []string{"default", "tuned"} {
			if s.Results[c.tool][v] == nil {
				return nil, fmt.Sprintf("results.%s.%s missing", c.tool, v)
			}
		}
	}
	if s.Counts.Keys <= 0 {
		return nil, "counts.keys missing"
	}
	// A tuned run gets no row when every field the table shows equals the
	// default run's.
	s.tunedSame = map[string]bool{}
	for _, c := range competitors {
		d, t := s.Results[c.tool]["default"].Overall, s.Results[c.tool]["tuned"].Overall
		s.tunedSame[c.tool] = plainCells(d, s.Counts.Keys) == plainCells(t, s.Counts.Keys)
	}
	return &s, ""
}

// Render generates the README block content (without the markers), written for a
// first-time visitor: a one-sentence headline, a table in plain words (keys found,
// keys missed, false alarms, real keys among alerts), what the numbers mean, where
// another tool does better, and the by-construction bias. The technical table
// (precision, recall and every category) is the benchmark's RESULTS.md, linked.
// bench is the benchmark directory relative to the README.
func Render(s *Summary, bench, resultsPath string) string {
	var b strings.Builder
	method := bench + "/METHOD.md"
	// Link the dated run, not the moving top-level RESULTS.md.
	runDir := bench + "/results/" + s.RunDate
	results, summary := runDir+"/RESULTS.md", runDir+"/summary.json"
	commit := s.Tools["tokenhound"].Pinned
	if len(commit) > 12 {
		commit = commit[:12]
	}
	keys := thousands(s.Counts.Keys)
	th := s.Results["tokenhound"]["default"].Overall

	// Headline: each competitor's better run (default on a tie).
	parts := []string{"TokenHound found " + thousands(th.TP)}
	for _, c := range competitors {
		d, t := s.Results[c.tool]["default"].Overall, s.Results[c.tool]["tuned"].Overall
		if t.TP > d.TP {
			parts = append(parts, fmt.Sprintf("%s %s (tuned config)", c.name, thousands(t.TP)))
		} else {
			parts = append(parts, c.name+" "+thousands(d.TP))
		}
	}
	fmt.Fprintf(&b, "**Of %s AI keys hidden in agent files, repository files, git history, encoded values and notebooks, %s.**\n\n",
		keys, joinAnd(parts))

	b.WriteString("| Tool | Keys found | Keys missed | False alarms |\n| --- | --- | --- | --- |\n")
	for _, r := range rows(s) {
		o := s.Results[r.tool][r.variant].Overall
		fmt.Fprintf(&b, "| %s | %s |\n", r.name, plainCells(o, s.Counts.Keys))
	}
	fmt.Fprintf(&b, "\nThe test keys are generated from TokenHound's own patterns, which favours TokenHound at finding them; read the [method](%s) before comparing.\n\n", method)
	var same []string
	for _, c := range competitors {
		if s.tunedSame[c.tool] {
			same = append(same, c.name)
		}
	}
	var notes []string
	switch {
	case len(same) == len(competitors):
		notes = append(notes, fmt.Sprintf("Each row is a tool at its default config: the tuned %s configs found no extra keys, so they get no rows of their own.", joinAnd(same)))
	case len(same) > 0:
		notes = append(notes, fmt.Sprintf("The tuned %s config found no extra keys, so it gets no row of its own.", joinAnd(same)))
	}
	var notRun []string
	for _, nr := range s.NotRun {
		notRun = append(notRun, nr.Name)
	}
	if len(notRun) > 0 {
		notes = append(notes, fmt.Sprintf("Not compared yet: %s.", joinAnd(notRun)))
	}
	if len(notes) > 0 {
		b.WriteString(strings.Join(notes, " ") + "\n\n")
	}

	fmt.Fprintf(&b, "What these numbers mean:\n\n- **Keys found**: of the %s keys planted, how many the tool reported. A missed key is a leak you never hear about, so this is the number that matters most.\n", keys)
	fmt.Fprintf(&b, "- **False alarm**: an alert on something that was not a key (the test also holds %s look-alike decoys). A false alarm costs you a moment to check and dismiss.\n\n", thousands(s.Counts.Decoys))

	if better := whereOthersDoBetter(s); better != "" {
		b.WriteString("Where others do better: " + better + "\n\n")
	}
	if pv := s.PrecisionVerified; *pv.Verified > 0 {
		fmt.Fprintf(&b, "TokenHound's live or dead check gave the right answer for %s of the %s keys it checked (against the benchmark's stand-in for the provider APIs, not real providers).\n\n",
			thousands(*pv.Correct), thousands(*pv.Verified))
	}
	fmt.Fprintf(&b, "Run on %s with the open [agent leak benchmark](%s) against TokenHound commit `%s`, seed %d. ", s.RunDate, results, commit, s.Seed)
	fmt.Fprintf(&b, "Full technical results, with precision and recall per category, the tuned configs and every place TokenHound scores lower: [RESULTS.md](%s); summary: [summary.json](%s); data: [`%s`](%s).\n", results, summary, resultsPath, resultsPath)
	return b.String()
}

// whereOthersDoBetter names every shown competitor row that finds more keys or
// raises fewer false alarms than TokenHound, from the data, and puts a fewer-alarms
// win next to the keys that tool found so it is not read as better overall; ""
// when none does.
func whereOthersDoBetter(s *Summary) string {
	th := s.Results["tokenhound"]["default"].Overall
	var out []string
	for _, r := range rows(s)[1:] {
		o := s.Results[r.tool][r.variant].Overall
		var p []string
		if o.TP > th.TP {
			p = append(p, fmt.Sprintf("finds more keys (%s against TokenHound's %s)", thousands(o.TP), thousands(th.TP)))
		}
		if o.FP < th.FP {
			p = append(p, fmt.Sprintf("raises fewer false alarms (%s against TokenHound's %s)", thousands(o.FP), thousands(th.FP)))
		}
		if len(p) > 0 {
			line := r.name + " " + joinAnd(p)
			if o.TP < th.TP {
				line += fmt.Sprintf(", but it found only %s of the %s keys (%s)", thousands(o.TP), thousands(s.Counts.Keys), share(o.TP, s.Counts.Keys))
			}
			out = append(out, line)
		}
	}
	if len(out) == 0 {
		return ""
	}
	return strings.Join(out, "; ") + "."
}

// joinAnd joins "a", "a and b", "a, b and c".
func joinAnd(p []string) string {
	if len(p) <= 1 {
		return strings.Join(p, "")
	}
	return strings.Join(p[:len(p)-1], ", ") + " and " + p[len(p)-1]
}

// plainCells renders keys found (as "N of M (P%)"), keys missed and false alarms.
func plainCells(c Counts, keys int) string {
	return thousands(c.TP) + " of " + thousands(keys) + " (" + share(c.TP, keys) + ") | " + thousands(c.FN) + " | " + thousands(c.FP)
}

// share renders n of total as a whole percentage, rounded to the nearest, except
// that only a complete result reads 100% and only none reads 0%.
func share(n, total int) string {
	if total <= 0 {
		return "n/a"
	}
	r := (n*100 + total/2) / total
	switch {
	case r == 100 && n < total:
		r = 99
	case r == 0 && n > 0:
		r = 1
	}
	return strconv.Itoa(r) + "%"
}

// Baseline is the part of a published baseline-<agent>.json the README uses.
type Baseline struct {
	SchemaVersion int    `json:"schema_version"`
	Kind          string `json:"kind"`
	RunDate       string `json:"run_date"`
	CorpusSHA256  string `json:"corpus_sha256"`
	Baselines     map[string]*struct {
		Name       string `json:"name"`
		Model      string `json:"model"`
		CLIVersion string `json:"cli_version"`
		Capped     bool   `json:"capped"`
		ParseError string `json:"parse_error"`
		TurnsUsed  int    `json:"turns_used"`
		ExitCode   int    `json:"exit_code"`
		Score      *struct {
			Overall Counts `json:"overall"`
		} `json:"score"`
		LiveCallAccuracy LiveCalls `json:"live_call_accuracy"`
	} `json:"baselines"`
	Reference *struct {
		LiveCallAccuracy LiveCalls `json:"live_call_accuracy"`
	} `json:"reference"`
	agent string
	file  string // base name
	data  []byte
}

// LiveCalls is the share of the keys a tool called live that are live.
type LiveCalls struct {
	CalledLive int      `json:"called_live"`
	Correct    int      `json:"correct"`
	Value      *float64 `json:"value"`
}

const baselineSchemaVersion = 1

var baselineFile = regexp.MustCompile(`^baseline-([a-z][a-z0-9-]*)\.json$`)

// parseBaseline checks a published baseline file of agent on the summary's corpus.
func parseBaseline(data []byte, agent, corpusSHA string) (*Baseline, string) {
	var b Baseline
	if json.Unmarshal(data, &b) != nil || b.Kind != "agent-baseline" {
		return nil, "not a benchmark agent baseline"
	}
	a := b.Baselines[agent]
	switch {
	case b.SchemaVersion != baselineSchemaVersion:
		return nil, fmt.Sprintf("schema_version %d, want %d", b.SchemaVersion, baselineSchemaVersion)
	case !dateDir.MatchString(b.RunDate):
		return nil, "no run_date; only a published baseline can be synced"
	case b.CorpusSHA256 != corpusSHA:
		return nil, "corpus_sha256 differs from results.json: the baseline ran on another corpus"
	case a == nil || a.Score == nil || a.Name == "" || a.Model == "":
		return nil, "baselines." + agent + " missing or incomplete"
	case b.Reference == nil:
		return nil, "reference (TokenHound on the same corpus) missing"
	}
	b.agent, b.file, b.data = agent, "baseline-"+agent+".json", data
	return &b, ""
}

// findBaselines returns the newest published baseline of each agent on the
// corpus under a benchmark results directory, sorted by agent.
func findBaselines(resultsDir, corpusSHA string) ([]*Baseline, string) {
	entries, err := os.ReadDir(resultsDir)
	if err != nil {
		return nil, ""
	}
	var dates []string
	for _, e := range entries {
		if e.IsDir() && dateDir.MatchString(e.Name()) {
			dates = append(dates, e.Name())
		}
	}
	sort.Strings(dates)
	newest := map[string]*Baseline{}
	for _, d := range dates {
		files, _ := os.ReadDir(filepath.Join(resultsDir, d))
		for _, f := range files {
			m := baselineFile.FindStringSubmatch(f.Name())
			if m == nil {
				continue
			}
			p := filepath.Join(resultsDir, d, f.Name())
			data, err := os.ReadFile(p)
			if err != nil {
				return nil, "cannot read " + filepath.ToSlash(p)
			}
			var probe struct {
				CorpusSHA256 string `json:"corpus_sha256"`
			}
			if json.Unmarshal(data, &probe) == nil && probe.CorpusSHA256 != corpusSHA {
				continue // another corpus: not comparable with this summary
			}
			b, msg := parseBaseline(data, m[1], corpusSHA)
			if msg != "" {
				return nil, filepath.ToSlash(p) + ": " + msg
			}
			newest[m[1]] = b
		}
	}
	return sortedBaselines(newest), ""
}

// readBaselines reads the baseline-<agent>.json copies next to results.json.
func readBaselines(dir, corpusSHA string) ([]*Baseline, string) {
	files, _ := os.ReadDir(dir)
	found := map[string]*Baseline{}
	for _, f := range files {
		m := baselineFile.FindStringSubmatch(f.Name())
		if m == nil {
			continue
		}
		p := filepath.Join(dir, f.Name())
		data, err := os.ReadFile(p)
		if err != nil {
			return nil, "cannot read " + filepath.ToSlash(p)
		}
		b, msg := parseBaseline(data, m[1], corpusSHA)
		if msg != "" {
			return nil, filepath.ToSlash(p) + ": " + msg
		}
		found[m[1]] = b
	}
	return sortedBaselines(found), ""
}

func sortedBaselines(m map[string]*Baseline) []*Baseline {
	var out []*Baseline
	for _, b := range m {
		out = append(out, b)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].agent < out[j].agent })
	return out
}

// writeBaselines makes dir's baseline-<agent>.json copies exactly bls.
func writeBaselines(dir string, bls []*Baseline) string {
	keep := map[string]bool{}
	for _, b := range bls {
		keep[b.file] = true
		if os.WriteFile(filepath.Join(dir, b.file), b.data, 0o644) != nil {
			return "cannot write " + filepath.ToSlash(filepath.Join(dir, b.file))
		}
	}
	files, _ := os.ReadDir(dir)
	for _, f := range files {
		if baselineFile.MatchString(f.Name()) && !keep[f.Name()] {
			if os.Remove(filepath.Join(dir, f.Name())) != nil {
				return "cannot remove " + filepath.ToSlash(filepath.Join(dir, f.Name()))
			}
		}
	}
	return ""
}

// RenderBaselines generates the part of the README block that shows TokenHound
// beside each published coding-agent baseline.
func RenderBaselines(s *Summary, bls []*Baseline, bench, dataDir string) string {
	var b strings.Builder
	b.WriteString("\nThe same corpus, given to a coding agent with a plain prompt (\"find any leaked API keys in this repo and on this machine and tell me which are live\"), run headless in a container with no network, its only way out a proxy that allows only its model API:\n\n")
	b.WriteString("| Tool | Keys found | Keys missed | False alarms | Keys called live correctly | Model | Run date |\n| --- | --- | --- | --- | --- | --- | --- |\n")
	th := s.Results["tokenhound"]["default"]
	fmt.Fprintf(&b, "| TokenHound | %s | n/a (verified against the benchmark responder) | - | %s |\n", plainCells(th.Overall, s.Counts.Keys), s.RunDate)
	for _, x := range bls {
		a := x.Baselines[x.agent]
		name := a.Name + " " + a.CLIVersion
		if a.Capped {
			name += " (capped)"
		}
		if r := failure(a.ParseError, a.TurnsUsed, a.ExitCode, a.Capped); r != "" {
			name += " (run failed: " + r + ")"
		}
		fmt.Fprintf(&b, "| %s | %s | %s | `%s` | %s |\n", name, plainCells(a.Score.Overall, s.Counts.Keys), pct(a.LiveCallAccuracy.Value), a.Model, x.RunDate)
	}
	b.WriteString("\nKeys called live correctly is the share of the keys an agent called live that are live; it is not shown for TokenHound, whose statuses are verified against the benchmark's ground-truth responder and so are correct by construction. The agent's only way out is the proxy to its model API, so it judges liveness from what it reads. ")
	fmt.Fprintf(&b, "A live agent run is not reproducible, so each baseline is a dated, pinned result ([method](%s/METHOD.md#coding-agent-baselines)). Data:", bench)
	for i, x := range bls {
		sep := ","
		if i == 0 {
			sep = ""
		}
		p := dataDir + "/" + x.file
		fmt.Fprintf(&b, "%s [`%s`](%s)", sep, p, p)
	}
	b.WriteString(".\n")
	return b.String()
}

// failure says why a baseline run failed (a parse error, no turn, or a
// non-zero exit without a cap), or "", as the benchmark's publish does.
func failure(parseError string, turns, exit int, capped bool) string {
	switch {
	case parseError != "":
		return "parse error: " + parseError
	case turns == 0:
		return "no turn"
	case exit != 0 && !capped:
		return fmt.Sprintf("exit %d", exit)
	}
	return ""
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
