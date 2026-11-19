// Package score matches normalized findings to the ground truth and writes
// build/summary.json: per tool, config variant and category TP, FP, FN,
// precision and recall on AI keys, TokenHound's precision_verified, the union
// recall of gitleaks and TruffleHog (each competitor counted with the better of
// its default and tuned runs), and nfr1.pass.
//
// Matching is by target, path, line and commit (git mode). A finding on the line
// of a planted key, or of another part of its credential, matches that case; at
// most one finding per case counts as a TP and further findings on the same case
// are counted as duplicates, not FPs. A finding anywhere else (a decoy or an
// unplanted line) is an FP.
package score

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/aiagentpro/tokenhound/benchmark/internal/corpus"
	"github.com/aiagentpro/tokenhound/benchmark/internal/fairness"
	"github.com/aiagentpro/tokenhound/benchmark/internal/lock"
	"github.com/aiagentpro/tokenhound/benchmark/internal/normalize"
	"github.com/aiagentpro/tokenhound/benchmark/internal/run"
	"github.com/aiagentpro/tokenhound/benchmark/internal/truth"
	"github.com/aiagentpro/tokenhound/benchmark/internal/tuned"
)

// SummaryFile is the summary under the build directory.
const SummaryFile = "summary.json"

// PrecisionVerifiedMin is the NFR1 verified precision threshold.
const PrecisionVerifiedMin = 0.95

// SchemaVersion is the summary.json schema version. Version 2 (Story 4.11)
// scores each tool per config variant: results.<tool>.<variant>.
const SchemaVersion = 2

// Summary is build/summary.json.
type Summary struct {
	SchemaVersion int `json:"schema_version"`
	// RunDate (YYYY-MM-DD, UTC) is set only in a published summary
	// (results/<date>/summary.json); bench score leaves it out.
	RunDate      string              `json:"run_date,omitempty"`
	Seed         uint64              `json:"seed"`
	Scale        string              `json:"scale"`
	CorpusSHA256 string              `json:"corpus_sha256"`
	Counts       corpus.Counts       `json:"counts"`
	Tools        map[string]ToolInfo `json:"tools"`
	// Results maps tool, then config variant (default, tuned) to its scores.
	Results           map[string]map[string]*ToolScore `json:"results"`
	PrecisionVerified PrecisionVerified                `json:"precision_verified"`
	UnionRecall       UnionRecall                      `json:"union_recall"`
	// NotRun lists tools the method names but this run did not score.
	NotRun   []NotRun         `json:"not_run"`
	Fairness *fairness.Result `json:"fairness"`
	NFR1     NFR1             `json:"nfr1"`
}

// NotRun is a tool that is part of the method but has no results yet.
type NotRun struct {
	Tool   string `json:"tool"`
	Name   string `json:"name"`
	Reason string `json:"reason"`
}

// NotRunTools are the tools without results in this version of the benchmark.
var NotRunTools = []NotRun{
	{Tool: "github-secret-scanning", Name: "GitHub secret scanning", Reason: "not run yet (Story 5.19)"},
}

// ToolInfo records what ran.
type ToolInfo struct {
	Pinned   string `json:"pinned"`
	Reported string `json:"reported,omitempty"`
	Image    string `json:"image"`
	// Variants are the config variants the tool ran with, default first.
	Variants []string `json:"variants"`
	// Tuned is the committed tuned config (competitors only).
	Tuned *tuned.Config `json:"tuned,omitempty"`
}

// Counts are confusion counts with derived ratios (null when undefined).
type Counts struct {
	TP         int      `json:"tp"`
	FP         int      `json:"fp"`
	FN         int      `json:"fn"`
	Duplicates int      `json:"duplicates"`
	Precision  *float64 `json:"precision"`
	Recall     *float64 `json:"recall"`
}

// ToolScore is one tool's result overall and per category.
type ToolScore struct {
	Overall    Counts            `json:"overall"`
	Categories map[string]Counts `json:"categories"`
	FPOnDecoys int               `json:"fp_on_decoys"`
	// Unmapped counts notebook locations that could not be mapped to a raw line
	// (not matched, not counted as TP or FP).
	Unmapped int `json:"unmapped_locations"`
}

// PrecisionVerified is the share of TokenHound verified findings that match a
// planted key with the expected status.
type PrecisionVerified struct {
	Verified int      `json:"verified"`
	Correct  int      `json:"correct"`
	Value    *float64 `json:"value"`
}

// UnionRecall is the recall of gitleaks and TruffleHog together, each counted
// with the better (more TPs; default on a tie) of its default and tuned runs.
type UnionRecall struct {
	Tools []string `json:"tools"`
	// Variants names the run counted for each competitor.
	Variants map[string]string `json:"variants"`
	TP       int               `json:"tp"`
	Value    *float64          `json:"value"`
}

// NFR1 is the accuracy gate: verified precision of at least 0.95 and TokenHound
// recall at or above the union recall, on a run whose fairness check passed.
type NFR1 struct {
	PrecisionVerified *float64 `json:"precision_verified"`
	PrecisionMin      float64  `json:"precision_verified_min"`
	FairnessPass      bool     `json:"fairness_pass"`
	TokenHoundRecall  *float64 `json:"tokenhound_recall"`
	UnionRecall       *float64 `json:"union_recall"`
	Pass              bool     `json:"pass"`
}

// Input is everything the scorer reads.
type Input struct {
	Meta     corpus.Meta
	Lock     *lock.Lock
	Versions run.Versions
	// TunedConfigs are the competitors' tuned configs the run used.
	TunedConfigs map[string]*tuned.Config
	Cases        []truth.Case
	// Records per run directory (lock.RunID.Dir: "gitleaks", "gitleaks-tuned"),
	// both targets.
	Records  map[string][]normalize.Record
	Fairness *fairness.Result
}

// FromBuild reads build/ and writes build/summary.json.
func FromBuild(buildDir string, l *lock.Lock) (*Summary, error) {
	meta, err := corpus.ReadMeta(buildDir)
	if err != nil {
		return nil, err
	}
	cases, err := truth.ReadJSONL(filepath.Join(buildDir, corpus.GroundTruthFile))
	if err != nil {
		return nil, err
	}
	in := Input{Meta: *meta, Lock: l, Cases: cases, Records: map[string][]normalize.Record{}}
	b, err := os.ReadFile(filepath.Join(buildDir, "results", run.VersionsFile))
	if err != nil {
		return nil, fmt.Errorf("no results/%s; run bench run first", run.VersionsFile)
	}
	var rec run.RunRecord
	if err := json.Unmarshal(b, &rec); err != nil || len(rec.Tools) == 0 {
		return nil, fmt.Errorf("results/%s does not parse", run.VersionsFile)
	}
	if err := sameCorpus("results/"+run.VersionsFile, rec.Seed, rec.CorpusSHA256, meta); err != nil {
		return nil, err
	}
	in.Versions = rec.Tools
	in.TunedConfigs = rec.TunedConfigs
	for _, tool := range lock.Competitors {
		if rec.TunedConfigs[tool] == nil {
			return nil, fmt.Errorf("results/%s has no tuned config for %s; rerun bench run", run.VersionsFile, tool)
		}
	}
	for _, id := range lock.Runs {
		for _, target := range []string{truth.TargetTree, truth.TargetRepo} {
			recs, err := normalize.Read(filepath.Join(buildDir, "results", id.Dir(), normalize.NormalizedFile(target)))
			if err != nil {
				return nil, err
			}
			in.Records[id.Dir()] = append(in.Records[id.Dir()], recs...)
		}
	}
	fb, err := os.ReadFile(filepath.Join(buildDir, fairness.ResultFile))
	if err != nil {
		return nil, fmt.Errorf("no %s; run bench fairness first", fairness.ResultFile)
	}
	var fr fairness.Result
	if err := json.Unmarshal(fb, &fr); err != nil {
		return nil, fmt.Errorf("%s does not parse", fairness.ResultFile)
	}
	if err := sameCorpus(fairness.ResultFile, fr.Seed, fr.CorpusSHA256, meta); err != nil {
		return nil, err
	}
	in.Fairness = &fr
	s := Compute(in)
	out, err := Marshal(s)
	if err != nil {
		return nil, err
	}
	// Leak check everything the bench may share before the summary is written.
	planted := PlantedHashes(cases)
	files, _ := filepath.Glob(filepath.Join(buildDir, "results", "*", "normalized*"))
	files = append(files, filepath.Join(buildDir, fairness.ResultFile))
	if err := LeakCheck(files, planted); err != nil {
		return nil, err
	}
	if err := LeakCheckBytes(SummaryFile, out, planted); err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(buildDir, SummaryFile), out, 0o644); err != nil {
		return nil, err
	}
	return s, nil
}

// sameCorpus refuses an input made from another corpus than build/corpus.json.
func sameCorpus(name string, seed uint64, sum string, meta *corpus.Meta) error {
	if seed != meta.Seed || sum != meta.TreeSHA256 {
		return fmt.Errorf("%s is for seed %d corpus %s, but build/corpus.json is seed %d corpus %s; rerun the bench",
			name, seed, sum, meta.Seed, meta.TreeSHA256)
	}
	return nil
}

// PlantedHashes returns the credential hashes of the planted (non-decoy) cases.
func PlantedHashes(cases []truth.Case) map[string]bool {
	out := map[string]bool{}
	for _, c := range cases {
		if !c.Decoy {
			out[c.CredentialSHA256] = true
		}
	}
	return out
}

// LeakCheck fails when any file holds a planted key: a token (split on JSON,
// shell and URL punctuation and whitespace) whose SHA-256 is a planted
// credential hash, or the TOKENHOUNDTEST marker, plain or hex, of a key that was
// never neutralized. Only primary credential parts are hashed in the ground
// truth, so a lone secondary part is not caught here.
func LeakCheck(files []string, planted map[string]bool) error {
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			return fmt.Errorf("leak check: cannot read %s", filepath.ToSlash(f))
		}
		if err := LeakCheckBytes(filepath.ToSlash(f), data, planted); err != nil {
			return err
		}
	}
	return nil
}

// LeakCheckBytes is LeakCheck for content not yet written.
func LeakCheckBytes(name string, data []byte, planted map[string]bool) error {
	h := hex.EncodeToString([]byte(corpus.Marker))
	for _, n := range [][]byte{[]byte(corpus.Marker), []byte(h), []byte(strings.ToUpper(h))} {
		if bytes.Contains(data, n) {
			return fmt.Errorf("leak check: %s holds a planted key", name)
		}
	}
	split := func(r rune) bool {
		return r <= ' ' || strings.ContainsRune("\"',:={}[]()<>;&?|`", r)
	}
	for _, tok := range strings.FieldsFunc(string(data), split) {
		sum := sha256.Sum256([]byte(tok))
		if planted[hex.EncodeToString(sum[:])] {
			return fmt.Errorf("leak check: %s holds a planted key", name)
		}
	}
	return nil
}

// Marshal renders a summary deterministically.
func Marshal(s *Summary) ([]byte, error) {
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

type locKey struct {
	target, path string
	line         int
	commit       string
}

// Compute scores normalized records against the ground truth.
func Compute(in Input) *Summary {
	s := &Summary{
		SchemaVersion: SchemaVersion, Seed: in.Meta.Seed, Scale: in.Meta.Scale, CorpusSHA256: in.Meta.TreeSHA256, Counts: in.Meta.Counts,
		Tools: map[string]ToolInfo{}, Results: map[string]map[string]*ToolScore{}, Fairness: in.Fairness,
		NotRun: append([]NotRun(nil), NotRunTools...),
	}
	for _, tool := range lock.Tools {
		info := ToolInfo{Pinned: in.Lock.Version(tool), Image: in.Lock.Image(tool), Variants: lock.Variants(tool)}
		if v, ok := in.Versions[tool]; ok {
			info.Reported = v.Reported
		}
		info.Tuned = in.TunedConfigs[tool]
		s.Tools[tool] = info
	}

	m := newMatcher(in.Cases)
	planted, nPlanted, fullCommit := m.planted, m.nPlanted, m.fullCommit

	detected := map[string]map[int]bool{} // per run directory
	for _, id := range lock.Runs {
		rd := id.Dir()
		ts, det := m.score(in.Records[rd])
		detected[rd] = det
		if s.Results[id.Tool] == nil {
			s.Results[id.Tool] = map[string]*ToolScore{}
		}
		s.Results[id.Tool][id.Variant] = ts
	}

	// precision_verified: TokenHound verified finding locations.
	seen := map[locKey]bool{}
	for _, r := range in.Records[lock.TokenHound] {
		if !r.Verified || r.Unmapped {
			continue
		}
		k := locKey{r.Target, r.Path, r.Line, fullCommit(r.Commit)}
		if seen[k] {
			continue
		}
		seen[k] = true
		s.PrecisionVerified.Verified++
		for _, ci := range planted[k] {
			c := in.Cases[ci]
			if c.Verifiable && c.ExpectedStatus == r.Status {
				s.PrecisionVerified.Correct++
				break
			}
		}
	}
	s.PrecisionVerified.Value = ratio(s.PrecisionVerified.Correct, s.PrecisionVerified.Verified)

	total := 0
	for _, n := range nPlanted {
		total += n
	}
	s.UnionRecall.Tools = append([]string(nil), lock.Competitors...)
	s.UnionRecall.Variants = map[string]string{}
	best := map[string]string{} // competitor -> run directory counted
	for _, tool := range lock.Competitors {
		bv, btp := lock.Default, -1
		for _, v := range lock.Variants(tool) {
			if tp := s.Results[tool][v].Overall.TP; tp > btp {
				bv, btp = v, tp
			}
		}
		s.UnionRecall.Variants[tool] = bv
		best[tool] = lock.RunID{Tool: tool, Variant: bv}.Dir()
	}
	for ci, c := range in.Cases {
		if c.Decoy {
			continue
		}
		for _, tool := range lock.Competitors {
			if detected[best[tool]][ci] {
				s.UnionRecall.TP++
				break
			}
		}
	}
	s.UnionRecall.Value = ratio(s.UnionRecall.TP, total)

	s.NFR1 = NFR1{
		PrecisionVerified: s.PrecisionVerified.Value,
		PrecisionMin:      PrecisionVerifiedMin,
		FairnessPass:      in.Fairness != nil && in.Fairness.Pass,
		TokenHoundRecall:  s.Results[lock.TokenHound][lock.Default].Overall.Recall,
		UnionRecall:       s.UnionRecall.Value,
	}
	// A failed fairness check means a competitor was handicapped: no pass.
	s.NFR1.Pass = s.NFR1.FairnessPass && s.NFR1.PrecisionVerified != nil && *s.NFR1.PrecisionVerified >= PrecisionVerifiedMin &&
		s.NFR1.TokenHoundRecall != nil && s.NFR1.UnionRecall != nil &&
		s.Results[lock.TokenHound][lock.Default].Overall.TP >= s.UnionRecall.TP // same denominator: exact
	return s
}

// matcher indexes the ground truth by location. One matcher scores every run,
// the coding-agent baselines included, so all are matched the same way.
type matcher struct {
	cases    []truth.Case
	planted  map[locKey][]int // location -> planted case indexes (key and part lines)
	decoys   map[locKey]int   // location -> decoy case index
	commits  map[string]bool
	sorted   []string // commits, sorted
	nPlanted map[string]int
}

func newMatcher(cases []truth.Case) *matcher {
	m := &matcher{cases: cases, planted: map[locKey][]int{}, decoys: map[locKey]int{}, commits: map[string]bool{}, nPlanted: map[string]int{}}
	for i, c := range cases {
		if c.Commit != "" {
			m.commits[c.Commit] = true
		}
		k := locKey{c.Target, c.Path, c.Line, c.Commit}
		if c.Decoy {
			m.decoys[k] = i
			continue
		}
		m.nPlanted[c.Category]++
		m.planted[k] = append(m.planted[k], i)
		for _, pl := range c.PartLines {
			pk := locKey{c.Target, c.Path, pl, c.Commit}
			m.planted[pk] = append(m.planted[pk], i)
		}
	}
	m.sorted = sortedKeys(m.commits)
	return m
}

// fullCommit expands a commit prefix of at least 7 characters to the planted
// commit it starts (sorted: the same answer every run).
func (m *matcher) fullCommit(c string) string {
	if c == "" || m.commits[c] {
		return c
	}
	if len(c) < 7 {
		return c
	}
	for _, k := range m.sorted {
		if strings.HasPrefix(k, c) {
			return k
		}
	}
	return c
}

// score matches one run's records and returns its scores and the planted case
// indexes it found.
func (m *matcher) score(recs []normalize.Record) (*ToolScore, map[int]bool) {
	detected := map[int]bool{}
	ts := &ToolScore{Categories: map[string]Counts{}}
	cat := map[string]*Counts{}
	for _, c := range truth.Categories {
		cat[c] = &Counts{}
	}
	get := func(c string) *Counts {
		if cat[c] == nil {
			cat[c] = &Counts{}
		}
		return cat[c]
	}
	// Group records by location; one location is one reported finding.
	type locRecs struct {
		end int
	}
	locs := map[locKey]*locRecs{}
	var order []locKey
	for _, r := range recs {
		if r.Unmapped {
			ts.Unmapped++
			continue
		}
		k := locKey{r.Target, r.Path, r.Line, m.fullCommit(r.Commit)}
		lr, ok := locs[k]
		if !ok {
			lr = &locRecs{}
			locs[k] = lr
			order = append(order, k)
		}
		lr.end = max(lr.end, r.EndLine)
	}
	sort.Slice(order, func(i, j int) bool { return keyLess(order[i], order[j]) })
	for _, k := range order {
		lr := locs[k]
		// Planted cases on the location's line, or on any line of its span.
		var idx []int
		for line := k.line; line <= max(k.line, lr.end); line++ {
			idx = append(idx, m.planted[locKey{k.target, k.path, line, k.commit}]...)
		}
		if len(idx) > 0 {
			// One finding is at most one TP: the first case not yet found.
			hit := false
			for _, ci := range idx {
				if !detected[ci] {
					detected[ci] = true
					get(m.cases[ci].Category).TP++
					hit = true
					break
				}
			}
			if !hit {
				get(m.cases[idx[0]].Category).Duplicates++
			}
			continue
		}
		if di, ok := m.decoys[k]; ok {
			get(m.cases[di].Category).FP++
			ts.FPOnDecoys++
			continue
		}
		get(categoryOf(k)).FP++
	}
	for _, c := range sortedKeys(cat) {
		cc := cat[c]
		cc.FN = m.nPlanted[c] - cc.TP
		finish(cc)
		ts.Categories[c] = *cc
		ts.Overall.TP += cc.TP
		ts.Overall.FP += cc.FP
		ts.Overall.FN += cc.FN
		ts.Overall.Duplicates += cc.Duplicates
	}
	finish(&ts.Overall)
	return ts, detected
}

// LiveCalls is the share of the keys a tool called live that are live: of its
// distinct finding locations marked live, those on a planted key whose ground
// truth status is live. A location on a decoy, on no key or on a dead or
// rate-limited key is a wrong live call.
type LiveCalls struct {
	CalledLive int      `json:"called_live"`
	Correct    int      `json:"correct"`
	Value      *float64 `json:"value"`
}

func (m *matcher) liveCalls(recs []normalize.Record, isLive func(normalize.Record) bool) LiveCalls {
	var lc LiveCalls
	seen := map[locKey]bool{}
	for _, r := range recs {
		if r.Unmapped || !isLive(r) {
			continue
		}
		k := locKey{r.Target, r.Path, r.Line, m.fullCommit(r.Commit)}
		if seen[k] {
			continue
		}
		seen[k] = true
		lc.CalledLive++
		for _, ci := range m.planted[k] {
			if m.cases[ci].ExpectedStatus == truth.StatusLive {
				lc.Correct++
				break
			}
		}
	}
	lc.Value = ratio(lc.Correct, lc.CalledLive)
	return lc
}

// categoryOf names the category of an unplanted location: git history for the
// repo, else the first path element of the tree.
func categoryOf(k locKey) string {
	if k.target == truth.TargetRepo {
		return truth.CatGitHistory
	}
	first, _, _ := strings.Cut(k.path, "/")
	for _, c := range truth.Categories {
		if c == first {
			return c
		}
	}
	return "other"
}

func finish(c *Counts) {
	c.Precision = ratio(c.TP, c.TP+c.FP)
	c.Recall = ratio(c.TP, c.TP+c.FN)
}

// ratio is n/d rounded to 4 decimals, nil when d is 0.
func ratio(n, d int) *float64 {
	if d == 0 {
		return nil
	}
	v := math.Round(float64(n)/float64(d)*10000) / 10000
	return &v
}

func keyLess(a, b locKey) bool {
	if a.target != b.target {
		return a.target < b.target
	}
	if a.path != b.path {
		return a.path < b.path
	}
	if a.line != b.line {
		return a.line < b.line
	}
	return a.commit < b.commit
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
