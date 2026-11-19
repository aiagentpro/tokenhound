// Package publish turns a scored full run into the committed results:
// results/<YYYY-MM-DD>/summary.json and RESULTS.md, after a leak check of both.
// It also finds the newest published summary and compares a fresh summary
// against it field by field (make reproduce).
package publish

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/aiagentpro/tokenhound/benchmark/internal/corpus"
	"github.com/aiagentpro/tokenhound/benchmark/internal/score"
	"github.com/aiagentpro/tokenhound/benchmark/internal/truth"
)

// PublishedSeed is the seed every published run uses.
const PublishedSeed uint64 = 20261113

// ResultsDir is the committed results directory, relative to the repo root.
const ResultsDir = "results"

// ResultsMD is the committed results page, relative to the repo root.
const ResultsMD = "RESULTS.md"

// ErrInput marks a summary that cannot be published or compared.
var ErrInput = errors.New("publish")

var dateRe = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}$`)

// Options configure Publish.
type Options struct {
	BuildDir   string
	ResultsDir string // default ResultsDir
	ResultsMD  string // default ResultsMD
	Date       string // YYYY-MM-DD; default today (UTC)
	Seed       uint64 // the published seed the run must use; default PublishedSeed
	// RepoDir is the benchmark repository, whose run inputs must be committed;
	// default ".".
	RepoDir string
}

// RunInputs are the committed inputs a published run depends on besides the
// code: git status must show nothing for them (no change, untracked or
// ignored file), or a clean clone could not reproduce the run.
var RunInputs = []string{"templates", "configs", "tools.lock", "fairness"}

// CheckInputsCommitted fails unless
// git status --porcelain --ignored -- templates configs tools.lock fairness
// prints nothing in repoDir.
func CheckInputsCommitted(repoDir string) error { return CheckCommitted(repoDir, RunInputs) }

// CheckCommitted fails unless git status --porcelain --ignored -- <inputs>
// prints nothing in repoDir.
func CheckCommitted(repoDir string, inputs []string) error {
	cmd := exec.Command("git", append([]string{"-C", repoDir, "status", "--porcelain", "--ignored", "--"}, inputs...)...)
	out, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("%w: cannot run git status in %s; publish needs the benchmark git repository", ErrInput, filepath.ToSlash(repoDir))
	}
	if s := strings.TrimSpace(string(out)); s != "" {
		first, _, _ := strings.Cut(s, "\n")
		return fmt.Errorf("%w: run inputs are not all committed (git status --porcelain --ignored -- %s: %s); commit them and rerun make publish",
			ErrInput, strings.Join(inputs, " "), strings.TrimSpace(first))
	}
	return nil
}

// Publish checks that the run inputs are committed, reads build/summary.json,
// checks it is a full run at the published seed, adds the run date, leak-checks
// the published summary and both RESULTS.md pages against the planted
// credentials of build/ground_truth.jsonl, and only then writes
// results/<date>/summary.json, results/<date>/RESULTS.md and the top-level
// RESULTS.md. It returns the path of the published summary.
func Publish(o Options) (string, error) {
	if o.ResultsDir == "" {
		o.ResultsDir = ResultsDir
	}
	if o.ResultsMD == "" {
		o.ResultsMD = ResultsMD
	}
	if o.Date == "" {
		o.Date = time.Now().UTC().Format(time.DateOnly)
	}
	if o.Seed == 0 {
		o.Seed = PublishedSeed
	}
	if o.RepoDir == "" {
		o.RepoDir = "."
	}
	if _, err := time.Parse(time.DateOnly, o.Date); err != nil || !dateRe.MatchString(o.Date) {
		return "", fmt.Errorf("%w: --date must be YYYY-MM-DD, got %q", ErrInput, o.Date)
	}
	if err := CheckInputsCommitted(o.RepoDir); err != nil {
		return "", err
	}
	s, err := ReadSummary(filepath.Join(o.BuildDir, score.SummaryFile))
	if err != nil {
		return "", err
	}
	if s.Scale != corpus.ScaleFull || s.Seed != o.Seed {
		return "", fmt.Errorf("%w: build/summary.json is a %s run at seed %d; publish needs a full run at seed %d (make publish)",
			ErrInput, s.Scale, s.Seed, o.Seed)
	}
	s.RunDate = o.Date
	out, err := score.Marshal(s)
	if err != nil {
		return "", err
	}
	rel := ResultsDir + "/" + o.Date + "/" + score.SummaryFile
	// The top-level page carries the coding-agent baselines on this corpus; the
	// dated page does not.
	bls, err := NewestBaselines(o.ResultsDir, s.CorpusSHA256)
	if err != nil {
		return "", err
	}
	md := RenderPage(s, rel, bls)
	dated := RenderAt(s, rel, "../../")
	cases, err := truth.ReadJSONL(filepath.Join(o.BuildDir, corpus.GroundTruthFile))
	if err != nil {
		return "", err
	}
	planted := score.PlantedHashes(cases)
	if len(planted) == 0 {
		return "", fmt.Errorf("%w: the ground truth has no planted key, so the leak check cannot run", ErrInput)
	}
	// Leak check both files before either is written: nothing is written on a leak.
	if err := score.LeakCheckBytes(rel, out, planted); err != nil {
		return "", err
	}
	if err := score.LeakCheckBytes(ResultsMD, md, planted); err != nil {
		return "", err
	}
	if err := score.LeakCheckBytes(ResultsDir+"/"+o.Date+"/"+ResultsMD, dated, planted); err != nil {
		return "", err
	}
	dir := filepath.Join(o.ResultsDir, o.Date)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	path := filepath.Join(dir, score.SummaryFile)
	if err := os.WriteFile(path, out, 0o644); err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(dir, ResultsMD), dated, 0o644); err != nil {
		return "", err
	}
	if err := os.WriteFile(o.ResultsMD, md, 0o644); err != nil {
		return "", err
	}
	return path, nil
}

// ReadSummary reads a summary.json strictly.
func ReadSummary(path string) (*score.Summary, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("%w: cannot read %s; run the bench first", ErrInput, filepath.ToSlash(path))
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	var s score.Summary
	if err := dec.Decode(&s); err != nil {
		return nil, fmt.Errorf("%w: %s is not a summary.json", ErrInput, filepath.ToSlash(path))
	}
	if s.SchemaVersion != score.SchemaVersion {
		return nil, fmt.Errorf("%w: %s has schema_version %d, want %d", ErrInput, filepath.ToSlash(path), s.SchemaVersion, score.SchemaVersion)
	}
	return &s, nil
}

// Newest returns the newest published summary: results/<YYYY-MM-DD>/summary.json
// with the latest date.
func Newest(resultsDir string) (string, error) {
	entries, err := os.ReadDir(resultsDir)
	if err != nil {
		return "", fmt.Errorf("%w: no %s directory; nothing is published yet", ErrInput, filepath.ToSlash(resultsDir))
	}
	var dates []string
	for _, e := range entries {
		if !e.IsDir() || !dateRe.MatchString(e.Name()) {
			continue
		}
		if _, err := os.Stat(filepath.Join(resultsDir, e.Name(), score.SummaryFile)); err == nil {
			dates = append(dates, e.Name())
		}
	}
	if len(dates) == 0 {
		return "", fmt.Errorf("%w: no %s/<date>/%s; nothing is published yet", ErrInput, filepath.ToSlash(resultsDir), score.SummaryFile)
	}
	sort.Strings(dates)
	return filepath.Join(resultsDir, dates[len(dates)-1], score.SummaryFile), nil
}

// DiffError names the first field where a fresh summary differs from the
// published one.
type DiffError struct {
	Field     string
	Published string
	Got       string
}

func (e *DiffError) Error() string {
	return fmt.Sprintf("%s differs: published %s, this run %s", e.Field, e.Published, e.Got)
}

// Compare checks that a fresh summary (got) equals the published one exactly,
// except run_date, which only the published summary carries. Fields are walked
// in sorted key order, so the first differing field is the same on every run.
func Compare(published, got []byte) error {
	var p, g any
	for _, x := range []struct {
		data []byte
		into *any
		name string
	}{{published, &p, "published summary"}, {got, &g, "build/summary.json"}} {
		dec := json.NewDecoder(bytes.NewReader(x.data))
		dec.UseNumber()
		if err := dec.Decode(x.into); err != nil {
			return fmt.Errorf("%w: the %s does not parse", ErrInput, x.name)
		}
	}
	for _, m := range []any{p, g} {
		if mm, ok := m.(map[string]any); ok {
			delete(mm, "run_date")
		}
	}
	return diff("", p, g)
}

func diff(path string, p, g any) error {
	field := path
	if field == "" {
		field = "(root)"
	}
	switch pv := p.(type) {
	case map[string]any:
		gv, ok := g.(map[string]any)
		if !ok {
			return &DiffError{field, short(p), short(g)}
		}
		keys := map[string]bool{}
		for k := range pv {
			keys[k] = true
		}
		for k := range gv {
			keys[k] = true
		}
		sorted := make([]string, 0, len(keys))
		for k := range keys {
			sorted = append(sorted, k)
		}
		sort.Strings(sorted)
		for _, k := range sorted {
			sub := k
			if path != "" {
				sub = path + "." + k
			}
			a, aok := pv[k]
			b, bok := gv[k]
			if !aok || !bok {
				return &DiffError{sub, presence(a, aok), presence(b, bok)}
			}
			if err := diff(sub, a, b); err != nil {
				return err
			}
		}
		return nil
	case []any:
		gv, ok := g.([]any)
		if !ok {
			return &DiffError{field, short(p), short(g)}
		}
		for i := 0; i < max(len(pv), len(gv)); i++ {
			sub := fmt.Sprintf("%s[%d]", path, i)
			if i >= len(pv) || i >= len(gv) {
				return &DiffError{sub, presenceAt(pv, i), presenceAt(gv, i)}
			}
			if err := diff(sub, pv[i], gv[i]); err != nil {
				return err
			}
		}
		return nil
	default:
		if short(p) != short(g) {
			return &DiffError{field, short(p), short(g)}
		}
		return nil
	}
}

func presence(v any, ok bool) string {
	if !ok {
		return "(absent)"
	}
	return short(v)
}

func presenceAt(s []any, i int) string {
	if i >= len(s) {
		return "(absent)"
	}
	return short(s[i])
}

// short renders a JSON value for a message, at most 80 bytes.
func short(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return "?"
	}
	s := string(b)
	if len(s) > 80 {
		s = s[:77] + "..."
	}
	return strings.ReplaceAll(s, "\n", " ")
}
