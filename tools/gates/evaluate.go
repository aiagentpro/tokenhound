package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/aiagentpro/tokenhound/internal/registry"
)

// Thresholds of the v1.0 gates (NFR1, NFR8, NFR11). The Scorecard score is recorded
// only; its 8.0 threshold is Story 5.16.
const (
	PrecisionMin = 0.95
	CoverageMin  = 85.0
)

// Gate statuses. A pending or failing gate fails the workflow; recorded never does.
const (
	StatusPass     = "pass"
	StatusFail     = "fail"
	StatusPending  = "pending"
	StatusRecorded = "recorded"
)

const modulePrefix = "github.com/aiagentpro/tokenhound/"

// rootPackage is the public library package; scripts/cover-library.sh measures it.
const rootPackage = "pkg/tokenhound"

// CoveragePackages are the core packages of the coverage gate (Story 4.18): the root
// package, report, config and the internal stage and support packages. tools/covercore
// may measure more; every package it measures is gated, and each of these must be
// present.
var CoveragePackages = []string{
	rootPackage, "pkg/report", "pkg/config",
	"internal/engine", "internal/decode", "internal/detect", "internal/suppress",
	"internal/verify", "internal/enrich", "internal/grade", "internal/fixplan",
	"internal/secret", "internal/netx", "internal/registry", "internal/gitx",
	"internal/candidate", "internal/warnx",
}

// E2EOSes are the runners the end-to-end suite must pass on for the release commit.
var E2EOSes = []string{"ubuntu", "macos", "windows"}

// exitGates pass when their recorded command exited 0.
var exitGates = []struct{ gate, threshold string }{
	{"leak-test", "exit 0: no output holds more of a key than its redacted form (AD-3)"},
	{"dash-lint", "exit 0: no em dash, en dash or ellipsis character"},
	{"no-benchmark-tag", "exit 0: no release binary is a benchmark build"},
	{"reproducible-build", "exit 0: two independent builds give identical binaries"},
}

// Result is one line of gates-summary.json.
type Result struct {
	Gate      string `json:"gate"`
	Status    string `json:"status"`
	Value     string `json:"value"`
	Threshold string `json:"threshold"`
}

// Summary is gates-summary.json.
type Summary struct {
	SchemaVersion int      `json:"schema_version"`
	Commit        string   `json:"commit,omitempty"`
	Pass          bool     `json:"pass"`
	Gates         []Result `json:"gates"`
}

// Record is what `gates run` writes: the exit code of one gate command.
type Record struct {
	Gate     string `json:"gate"`
	Commit   string `json:"commit,omitempty"`
	ExitCode int    `json:"exit_code"`
	Command  string `json:"command"`
}

var gateName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)

func cmdRun(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("gates run", flag.ContinueOnError)
	fs.SetOutput(stderr)
	gate := fs.String("gate", "", "gate name (file <dir>/<gate>.json)")
	dir := fs.String("o", "", "metrics directory")
	commit := fs.String("commit", "", "commit the command runs on")
	if fs.Parse(args) != nil {
		return 2
	}
	argv := fs.Args()
	if !gateName.MatchString(*gate) || *dir == "" || len(argv) == 0 {
		_, _ = fmt.Fprintln(stderr, "usage: gates run -gate <name> -o <dir> [-commit <sha>] -- <command> [args...]")
		return 2
	}
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = nil, stdout, stderr
	code := 0
	if err := cmd.Run(); err != nil {
		var exit *exec.ExitError
		switch {
		case errors.As(err, &exit) && exit.ExitCode() > 0:
			code = exit.ExitCode()
		case errors.As(err, &exit):
			code = 1 // killed by a signal
		default:
			code = 127 // could not start
			_, _ = fmt.Fprintf(stderr, "gates run: cannot start %s\n", argv[0])
		}
	}
	rec := Record{Gate: *gate, Commit: *commit, ExitCode: code, Command: strings.Join(argv, " ")}
	if err := writeJSON(filepath.Join(*dir, *gate+".json"), rec); err != nil {
		_, _ = fmt.Fprintf(stderr, "gates run: cannot write the record of %s\n", *gate)
		return 2
	}
	return code
}

func cmdEvaluate(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("gates evaluate", flag.ContinueOnError)
	fs.SetOutput(stderr)
	metrics := fs.String("metrics", "metrics", "directory of gate records and metric files")
	root := fs.String("root", ".", "repository root")
	commit := fs.String("commit", "", "release commit every record must have run on (required)")
	out := fs.String("o", "gates-summary.json", "summary file")
	md := fs.String("summary", "", "append a Markdown table to this file (GITHUB_STEP_SUMMARY)")
	if fs.Parse(args) != nil || fs.NArg() != 0 || *commit == "" {
		_, _ = fmt.Fprintln(stderr, "usage: gates evaluate -commit <release commit> [-metrics metrics] [-root .] [-o gates-summary.json] [-summary <file>]")
		return 2
	}
	reg, _, err := registry.Default()
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "gates evaluate: cannot load the embedded registry")
		return 2
	}
	var detectors, surfaces []string
	for _, d := range reg.Detectors() {
		detectors = append(detectors, d.ID)
	}
	for _, s := range reg.Surfaces() {
		surfaces = append(surfaces, s.ID)
	}
	sum := Evaluate(Inputs{Metrics: *metrics, Root: *root, Commit: *commit, Detectors: detectors, Surfaces: surfaces})
	if err := writeJSON(*out, sum); err != nil {
		_, _ = fmt.Fprintf(stderr, "gates evaluate: cannot write %s\n", *out)
		return 2
	}
	printTable(stdout, sum)
	if *md != "" {
		if err := appendFile(*md, markdownTable(sum)); err != nil {
			_, _ = fmt.Fprintf(stderr, "gates evaluate: cannot write %s\n", *md)
			return 2
		}
	}
	for _, r := range sum.Gates {
		if r.Status == StatusFail || r.Status == StatusPending {
			_, _ = fmt.Fprintf(stderr, "release gate %s %s: measured %s, threshold %s\n", r.Gate, failVerb(r.Status), r.Value, r.Threshold)
		}
	}
	if !sum.Pass {
		return 1
	}
	_, _ = fmt.Fprintf(stdout, "gates: all %d gates pass\n", len(sum.Gates))
	return 0
}

func failVerb(status string) string {
	if status == StatusPending {
		return "is pending"
	}
	return "failed"
}

// Inputs are what Evaluate reads: the metrics directory, the repository and the
// registry ids the golden inventory needs.
type Inputs struct {
	Metrics   string
	Root      string
	Commit    string
	Detectors []string
	Surfaces  []string
}

// Evaluate runs every gate in a fixed order.
func Evaluate(in Inputs) Summary {
	var res []Result
	res = append(res, benchmarkGates(in)...)
	res = append(res, coverageGates(in)...)
	res = append(res, scorecardGate(in))
	for _, g := range exitGates {
		res = append(res, recordGate(in, g.gate, g.gate, g.threshold))
	}
	res = append(res, GoldenInventory(in.Root, in.Detectors, in.Surfaces))
	for _, name := range E2EOSes {
		res = append(res, recordGate(in, "e2e-"+name, "golden-inventory:e2e-"+name,
			"exit 0: go test ./... passed on "+name+" for the release commit"))
	}
	pass := true
	for _, r := range res {
		if r.Status == StatusFail || r.Status == StatusPending {
			pass = false
		}
	}
	return Summary{SchemaVersion: 1, Commit: in.Commit, Pass: pass, Gates: res}
}

// loadRecord reads <metrics>/<gate>.json; ok is false when it is missing or invalid.
func loadRecord(dir, gate string) (Record, string) {
	data, err := os.ReadFile(filepath.Join(dir, gate+".json"))
	if err != nil {
		return Record{}, "not measured (no record: the job did not run or did not finish)"
	}
	var r Record
	if json.Unmarshal(data, &r) != nil || r.Gate != gate {
		return Record{}, "not measured (the record is not valid)"
	}
	return r, ""
}

// recordGate is a gate that passes when the command recorded under gate exited 0 on
// the release commit.
func recordGate(in Inputs, gate, name, threshold string) Result {
	r := Result{Gate: name, Threshold: threshold}
	rec, problem := loadRecord(in.Metrics, gate)
	switch {
	case problem != "":
		r.Status, r.Value = StatusFail, problem
	case rec.Commit != in.Commit:
		r.Status, r.Value = StatusFail, "measured on commit "+short(rec.Commit)+", not the release commit "+short(in.Commit)
	case rec.ExitCode != 0:
		r.Status, r.Value = StatusFail, "exit "+strconv.Itoa(rec.ExitCode)
	default:
		r.Status, r.Value = StatusPass, "exit 0"
	}
	return r
}

func short(sha string) string {
	if sha == "" {
		return "(none)"
	}
	if len(sha) > 12 {
		return sha[:12]
	}
	return sha
}

func ff(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }

// benchmarkSummary is the part of benchmark/build/summary.json the gate reads.
type benchmarkSummary struct {
	PrecisionVerified *struct {
		Value *float64 `json:"value"`
	} `json:"precision_verified"`
	UnionRecall *struct {
		Tools []string `json:"tools"`
		Value *float64 `json:"value"`
	} `json:"union_recall"`
	Results map[string]map[string]struct {
		Overall struct {
			Recall *float64 `json:"recall"`
		} `json:"overall"`
	} `json:"results"`
}

// benchmarkGates: the benchmark must reproduce the published summary from a clean
// checkout (`make -C benchmark reproduce`, recorded as gate benchmark), with
// precision_verified at least PrecisionMin and TokenHound recall at least the recall of
// the gitleaks and TruffleHog union. Before Story 4.22 brings benchmark/ into the
// repository the gate is pending, which fails the workflow.
func benchmarkGates(in Inputs) []Result {
	const precisionGate, recallGate = "benchmark:precision_verified", "benchmark:recall"
	precisionThreshold := ">= " + ff(PrecisionMin)
	if st, err := os.Stat(filepath.Join(in.Root, "benchmark")); err != nil || !st.IsDir() {
		return []Result{{Gate: "benchmark", Status: StatusPending, Value: "pending: benchmark not in repo yet",
			Threshold: "precision_verified " + precisionThreshold + " and recall >= the gitleaks and TruffleHog union, reproduced from a clean checkout"}}
	}
	if r := recordGate(in, "benchmark", "benchmark:reproduce", "exit 0: make -C benchmark reproduce matches the published summary"); r.Status != StatusPass {
		return []Result{r}
	}
	data, err := os.ReadFile(filepath.Join(in.Metrics, "benchmark-summary.json"))
	var s benchmarkSummary
	if err != nil || json.Unmarshal(data, &s) != nil {
		return []Result{{Gate: "benchmark", Status: StatusFail, Value: "benchmark-summary.json is missing or not valid JSON", Threshold: "the summary of make -C benchmark reproduce"}}
	}
	prec := Result{Gate: precisionGate, Threshold: precisionThreshold}
	if s.PrecisionVerified == nil || s.PrecisionVerified.Value == nil {
		prec.Status, prec.Value = StatusFail, "missing (precision_verified.value)"
	} else {
		prec.Value = ff(*s.PrecisionVerified.Value)
		prec.Status = pick(*s.PrecisionVerified.Value >= PrecisionMin)
	}
	rec := Result{Gate: recallGate, Threshold: ">= the gitleaks and TruffleHog union"}
	var th *float64
	if v, ok := s.Results["tokenhound"]["default"]; ok {
		th = v.Overall.Recall
	}
	switch {
	case s.UnionRecall == nil || s.UnionRecall.Value == nil:
		rec.Status, rec.Value = StatusFail, "missing (union_recall.value)"
	case th == nil:
		rec.Status, rec.Value = StatusFail, "missing (results.tokenhound.default.overall.recall)"
	default:
		rec.Value = ff(*th)
		rec.Threshold = ">= " + ff(*s.UnionRecall.Value) + " (the gitleaks and TruffleHog union)"
		rec.Status = pick(*th >= *s.UnionRecall.Value)
	}
	return []Result{prec, rec}
}

// oneDecimal rounds a coverage percentage to the one decimal go test reports, so the
// threshold compares the number a reader sees (85.0 passes, 84.9 fails).
func oneDecimal(v float64) float64 { return math.Round(v*10) / 10 }

func pick(ok bool) string {
	if ok {
		return StatusPass
	}
	return StatusFail
}

// coverageGates: every package tools/covercore measured (coverage-packages.json) and
// the root package (coverage-root.txt from scripts/cover-library.sh) must have at
// least CoverageMin percent, and every package of CoveragePackages must be measured.
func coverageGates(in Inputs) []Result {
	threshold := ">= " + ff(CoverageMin) + "%"
	measured := map[string]float64{}
	var out []Result
	if rec, problem := loadRecord(in.Metrics, "coverage"); problem != "" || rec.ExitCode > 1 || rec.Commit != in.Commit {
		v := problem
		switch {
		case v != "":
		case rec.Commit != in.Commit:
			v = "measured on commit " + short(rec.Commit) + ", not the release commit " + short(in.Commit)
		default:
			v = "tests failed (covercore exit " + strconv.Itoa(rec.ExitCode) + ")"
		}
		out = append(out, Result{Gate: "coverage", Status: StatusFail, Value: v, Threshold: threshold + " per core package"})
	} else if data, err := os.ReadFile(filepath.Join(in.Metrics, "coverage-packages.json")); err == nil {
		var doc struct {
			Packages []struct {
				Package string   `json:"package"`
				Percent *float64 `json:"percent"`
			} `json:"packages"`
		}
		if json.Unmarshal(data, &doc) == nil {
			for _, p := range doc.Packages {
				if p.Percent != nil {
					measured[strings.TrimPrefix(p.Package, modulePrefix)] = oneDecimal(*p.Percent)
				}
			}
		}
	}
	// The root package's record must also come from the release commit; otherwise the
	// package is reported as not measured.
	if rec, problem := loadRecord(in.Metrics, "coverage-root"); problem == "" && rec.ExitCode <= 1 && rec.Commit == in.Commit {
		if data, err := os.ReadFile(filepath.Join(in.Metrics, "coverage-root.txt")); err == nil {
			if v, err := strconv.ParseFloat(strings.TrimSpace(string(data)), 64); err == nil {
				measured[rootPackage] = oneDecimal(v)
			}
		}
	}
	names := make([]string, 0, len(measured))
	for n := range measured {
		names = append(names, n)
	}
	for _, n := range CoveragePackages {
		if _, ok := measured[n]; !ok {
			names = append(names, n)
		}
	}
	sort.Strings(names)
	for _, n := range names {
		r := Result{Gate: "coverage:" + n, Threshold: threshold}
		if v, ok := measured[n]; ok {
			r.Value = strconv.FormatFloat(v, 'f', 1, 64) + "%"
			r.Status = pick(v >= CoverageMin)
		} else {
			r.Status, r.Value = StatusFail, "not measured"
		}
		out = append(out, r)
	}
	return out
}

// scorecardGate records the OpenSSF Scorecard score from the Scorecard API answer in
// scorecard-api.json. It never fails: the threshold is Story 5.16.
func scorecardGate(in Inputs) Result {
	r := Result{Gate: "scorecard", Status: StatusRecorded, Value: "unavailable (no Scorecard API answer)",
		Threshold: "recorded only; the 8.0 threshold is Story 5.16"}
	data, err := os.ReadFile(filepath.Join(in.Metrics, "scorecard-api.json"))
	if err != nil {
		return r
	}
	var doc struct {
		Score *float64 `json:"score"`
	}
	if json.Unmarshal(data, &doc) == nil && doc.Score != nil {
		r.Value = ff(*doc.Score)
	}
	return r
}

func printTable(w io.Writer, s Summary) {
	width := len("GATE")
	for _, r := range s.Gates {
		width = max(width, len(r.Gate))
	}
	_, _ = fmt.Fprintf(w, "%-8s  %-*s  %s  (%s)\n", "STATUS", width, "GATE", "VALUE", "THRESHOLD")
	for _, r := range s.Gates {
		_, _ = fmt.Fprintf(w, "%-8s  %-*s  %s  (%s)\n", r.Status, width, r.Gate, r.Value, r.Threshold)
	}
}

func markdownTable(s Summary) string {
	var b strings.Builder
	verdict := "pass"
	if !s.Pass {
		verdict = "fail"
	}
	fmt.Fprintf(&b, "## Release gates: %s\n\n", verdict)
	if s.Commit != "" {
		fmt.Fprintf(&b, "Commit `%s`.\n\n", s.Commit)
	}
	b.WriteString("| Gate | Status | Value | Threshold |\n| --- | --- | --- | --- |\n")
	for _, r := range s.Gates {
		fmt.Fprintf(&b, "| %s | %s | %s | %s |\n", cell(r.Gate), r.Status, cell(r.Value), cell(r.Threshold))
	}
	return b.String()
}

// cell keeps a value inside one Markdown table cell.
func cell(s string) string {
	return strings.NewReplacer("|", "/", "\n", " ", "\r", "").Replace(s)
}

func writeJSON(path string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	if dir := filepath.Dir(path); dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	return os.WriteFile(path, append(data, '\n'), 0o644)
}

func appendFile(path, text string) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	_, werr := io.WriteString(f, text)
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	return werr
}
