package fairness

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/aiagentpro/agent-leak-benchmark/internal/corpus"
	"github.com/aiagentpro/agent-leak-benchmark/internal/lock"
	"github.com/aiagentpro/agent-leak-benchmark/internal/normalize"
	"github.com/aiagentpro/agent-leak-benchmark/internal/run"
	"github.com/aiagentpro/agent-leak-benchmark/internal/thmod"
	"github.com/aiagentpro/agent-leak-benchmark/internal/truth"
)

// ResultFile is the fairness result under the build directory.
const ResultFile = "fairness.json"

// Options configure Run.
type Options struct {
	BuildDir     string
	TemplatesDir string
	Lock         *lock.Lock
	LockPath     string
	RulesPath    string
	Discover     bool
	Log          io.Writer
	Timeout      time.Duration // per container run; 0 for none
	// Registry and Keys are for tests; nil uses the pinned module.
	Registry *thmod.Registry
	Keys     corpus.KeySource
	// Scan runs a competitor over a fixture directory and returns its default
	// records and the records only its default false-positive filter dropped
	// (TruffleHog); nil runs the pinned container.
	Scan func(ctx context.Context, tool, fixtureDir string) (recs, filtered []normalize.Record, err error)
}

// Result is build/fairness.json; the scorer copies it into summary.json.
type Result struct {
	Seed         uint64                 `json:"seed"`
	CorpusSHA256 string                 `json:"corpus_sha256"`
	Pass         bool                   `json:"pass"`
	Tools        map[string]*ToolResult `json:"tools"`
}

// ToolResult is the fairness outcome of one competitor.
type ToolResult struct {
	Version string `json:"version"`
	// Checked counts planted keys checked against a mapped provider rule.
	Checked int `json:"checked"`
	// Providers with at least one mapped rule.
	RuleProviders []string `json:"rule_providers"`
	// Providers where the tool ships no rule at all.
	NoRuleProviders []string `json:"no_rule_providers"`
	// Detectors where the tool has a provider rule that misses the generated
	// format (key length or alphabet), with the reason and how many of the
	// planted keys the rule still detected.
	FormatGaps []GapResult `json:"format_gaps"`
	// DefaultFilterDrops: planted keys the mapped rule matches but the tool's own
	// default false-positive filter drops (TruffleHog: a dictionary word inside
	// the random part of the key). Not a fairness failure, since the corpus is
	// not the cause; these keys stay misses in the scored results, as they would
	// be for a real key.
	DefaultFilterDrops []FilterDrop `json:"default_filter_drops"`
	Failures           []string     `json:"failures"`
}

// FilterDrop counts keys of one detector dropped by the tool's default filter.
type FilterDrop struct {
	Detector string   `json:"detector"`
	Provider string   `json:"provider"`
	Rules    []string `json:"rules"`
	Cases    []string `json:"cases"`
}

// GapResult is one checked gap.
type GapResult struct {
	Detector string   `json:"detector"`
	Provider string   `json:"provider"`
	Rules    []string `json:"rules"`
	Reason   string   `json:"reason"`
	Keys     int      `json:"keys"`
	Detected int      `json:"detected"`
}

// fixture is one one-key file.
type fixture struct {
	planted *corpus.Planted
	name    string
}

// Run checks every competitor and writes build/fairness.json. A failure names the
// provider and the tool and makes Run return an error.
func Run(ctx context.Context, o Options) error {
	rules, err := LoadRules(o.RulesPath)
	if err != nil {
		return err
	}
	if err := rules.CheckVersions(o.Lock); err != nil && !o.Discover {
		return err
	}
	meta, err := corpus.ReadMeta(o.BuildDir)
	if err != nil {
		return err
	}
	plan, _, err := corpus.Load(ctx, corpus.GenerateOptions{
		Seed: meta.Seed, Scale: meta.Scale, TemplatesDir: o.TemplatesDir, Registry: o.Registry, Keys: o.Keys,
		LockPath: o.LockPath,
	})
	if err != nil {
		return err
	}
	if err := sameAsGroundTruth(plan, o.BuildDir); err != nil {
		return err
	}
	if !o.Discover {
		if err := rules.CheckDetectors(registryDetectors(plan)); err != nil {
			return err
		}
	}
	scan := o.Scan
	if scan == nil {
		r, err := run.NewRunner(o.Lock, o.BuildDir, o.Log)
		if err != nil {
			return err
		}
		if err := r.Pull(ctx); err != nil {
			return err
		}
		r.TruffleHogFiltered = true
		r.Timeout = o.Timeout
		scan = func(ctx context.Context, tool, dir string) ([]normalize.Record, []normalize.Record, error) {
			return containerScan(ctx, r, tool, o.BuildDir, dir, rules)
		}
	}
	res := &Result{Seed: meta.Seed, CorpusSHA256: meta.TreeSHA256, Pass: true, Tools: map[string]*ToolResult{}}
	for _, tool := range lock.Competitors {
		tr := rules.Tools[tool]
		fixDir := filepath.Join(o.BuildDir, "fairness", tool)
		if err := os.RemoveAll(fixDir); err != nil {
			return err
		}
		treeDir := filepath.Join(fixDir, truth.TargetTree)
		// Every planted (neutral) key gets a one-key fixture.
		var fixtures []fixture
		for _, pl := range plan.Planted {
			fixtures = append(fixtures, fixture{planted: pl, name: pl.Case.CaseID + ".env"})
		}
		for _, f := range fixtures {
			if err := writeFixture(treeDir, f); err != nil {
				return err
			}
		}
		fmt.Fprintf(o.Log, "fairness: %s on %d one-key fixtures (network none)\n", tool, len(fixtures))
		recs, filtered, err := scan(ctx, tool, fixDir)
		if err != nil {
			return err
		}
		index := func(rs []normalize.Record) map[string]map[string]bool {
			m := map[string]map[string]bool{}
			for _, rec := range rs {
				if m[rec.Path] == nil {
					m[rec.Path] = map[string]bool{}
				}
				m[rec.Path][rec.Rule] = true
			}
			return m
		}
		byFile, byFiltered := index(recs), index(filtered)
		if o.Discover {
			discoverReport(o.Log, tool, fixtures, byFile)
			continue
		}
		res.Tools[tool] = evaluate(tool, tr, fixtures, byFile, byFiltered)
		if len(res.Tools[tool].Failures) > 0 {
			res.Pass = false
		}
	}
	if o.Discover {
		return nil
	}
	if err := fillProviders(res, rules, o.BuildDir); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(res, "", "  ")
	if err := os.WriteFile(filepath.Join(o.BuildDir, ResultFile), append(b, '\n'), 0o644); err != nil {
		return err
	}
	if !res.Pass {
		var lines []string
		for _, tool := range lock.Competitors {
			lines = append(lines, res.Tools[tool].Failures...)
		}
		return fmt.Errorf("fairness failed:\n  %s", strings.Join(lines, "\n  "))
	}
	return nil
}

// registryDetectors lists every primary detector of the providers the corpus
// covers (the corpus covers every registry provider), sorted.
func registryDetectors(plan *corpus.Plan) []string {
	set := map[string]bool{}
	for _, pl := range plan.Planted {
		for _, d := range pl.Detector.Provider.PrimaryDetectors() {
			set[d.ID] = true
		}
	}
	return sortedKeys(set)
}

// sameAsGroundTruth proves the replanned keys are the corpus keys.
func sameAsGroundTruth(plan *corpus.Plan, buildDir string) error {
	cases, err := truth.ReadJSONL(filepath.Join(buildDir, corpus.GroundTruthFile))
	if err != nil {
		return err
	}
	want := map[string]string{}
	for _, c := range cases {
		want[c.CaseID] = c.CredentialSHA256
	}
	for _, pl := range plan.Planted {
		if want[pl.Case.CaseID] != pl.Case.CredentialSHA256 {
			return fmt.Errorf("replanned case %s differs from build/ground_truth.jsonl; regenerate the corpus", pl.Case.CaseID)
		}
	}
	return nil
}

func writeFixture(dir string, f fixture) error {
	var b strings.Builder
	// The provider id gives keyword-gated rules their keyword, so the fixture
	// tests the rule's regex against the key and nothing else.
	b.WriteString("# provider: " + f.planted.Detector.Provider.ID + "\n")
	for i, key := range f.planted.Keys {
		b.WriteString(f.planted.EnvNames[i] + "=" + key + "\n")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, f.name), []byte(b.String()), 0o644)
}

func evaluate(tool string, tr *ToolRules, fixtures []fixture, byFile, byFiltered map[string]map[string]bool) *ToolResult {
	res := &ToolResult{Version: tr.Version, FormatGaps: []GapResult{}, DefaultFilterDrops: []FilterDrop{}, Failures: []string{}}
	drops := map[string]*FilterDrop{}
	hit := func(name string, rules []string) bool {
		for _, r := range rules {
			if byFile[name][r] {
				return true
			}
		}
		return false
	}
	gapKeys, gapHits := map[string]int{}, map[string]int{}
	for _, f := range fixtures {
		det := f.planted.Detector
		if g, ok := tr.Gaps[det.ID]; ok {
			gapKeys[det.ID]++
			if hit(f.name, g.Rules) {
				gapHits[det.ID]++
			}
		}
		rules, ok := tr.Rules[det.ID]
		if !ok {
			continue
		}
		res.Checked++
		if !hit(f.name, rules) && hitIn(byFiltered, f.name, rules) {
			d := drops[det.ID]
			if d == nil {
				d = &FilterDrop{Detector: det.ID, Provider: det.Provider.ID, Rules: rules}
				drops[det.ID] = d
			}
			d.Cases = append(d.Cases, f.planted.Case.CaseID)
			continue
		}
		if !hit(f.name, rules) {
			res.Failures = append(res.Failures, fmt.Sprintf("%s: provider %s (detector %s, case %s) not detected by rule %s",
				tool, det.Provider.ID, det.ID, f.planted.Case.CaseID, strings.Join(rules, " or ")))
		}
	}
	for _, det := range sortedKeys(drops) {
		res.DefaultFilterDrops = append(res.DefaultFilterDrops, *drops[det])
	}
	for _, det := range sortedKeys(tr.Gaps) {
		g := tr.Gaps[det]
		prov, _, _ := strings.Cut(det, ".")
		res.FormatGaps = append(res.FormatGaps, GapResult{Detector: det, Provider: prov, Rules: g.Rules, Reason: g.Reason,
			Keys: gapKeys[det], Detected: gapHits[det]})
	}
	return res
}

func hitIn(m map[string]map[string]bool, name string, rules []string) bool {
	for _, r := range rules {
		if m[name][r] {
			return true
		}
	}
	return false
}

// fillProviders lists, per tool, the providers with a mapped rule and those with
// no rule at all (neither a rule nor a format gap).
func fillProviders(res *Result, rules *Rules, buildDir string) error {
	cases, err := truth.ReadJSONL(filepath.Join(buildDir, corpus.GroundTruthFile))
	if err != nil {
		return err
	}
	providers := map[string]bool{}
	for _, c := range cases {
		if !c.Decoy {
			providers[c.Provider] = true
		}
	}
	for _, tool := range lock.Competitors {
		tr := rules.Tools[tool]
		ruled, gapped := map[string]bool{}, map[string]bool{}
		for det := range tr.Rules {
			p, _, _ := strings.Cut(det, ".")
			ruled[p] = true
		}
		for det := range tr.Gaps {
			p, _, _ := strings.Cut(det, ".")
			gapped[p] = true
		}
		t := res.Tools[tool]
		t.RuleProviders, t.NoRuleProviders = []string{}, []string{}
		for _, p := range sortedKeys(providers) {
			switch {
			case ruled[p]:
				t.RuleProviders = append(t.RuleProviders, p)
			case !gapped[p]:
				t.NoRuleProviders = append(t.NoRuleProviders, p)
			}
		}
	}
	return nil
}

// discoverReport prints, per detector, how many planted keys each rule detected:
// the evidence for writing fairness/rules.json.
func discoverReport(w io.Writer, tool string, fixtures []fixture, byFile map[string]map[string]bool) {
	keys := map[string]int{}
	hits := map[string]map[string]int{}
	for _, f := range fixtures {
		det := f.planted.Detector.ID
		keys[det]++
		if hits[det] == nil {
			hits[det] = map[string]int{}
		}
		for r := range byFile[f.name] {
			hits[det][r]++
		}
	}
	fmt.Fprintf(w, "discover %s: detector keys | hits per rule\n", tool)
	for _, det := range sortedKeys(keys) {
		fmt.Fprintf(w, "  %-32s %4d | %s\n", det, keys[det], fmtHits(hits[det]))
	}
}

func fmtHits(m map[string]int) string {
	if len(m) == 0 {
		return "-"
	}
	var parts []string
	for _, r := range sortedKeys(m) {
		parts = append(parts, fmt.Sprintf("%s=%d", r, m[r]))
	}
	return strings.Join(parts, " ")
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// containerScan runs the pinned competitor image over a fixture directory exactly
// as the bench runs it in directory mode, and normalizes the output. For
// TruffleHog it also returns the --results=filtered_unverified records, so a key
// its default filter drops is told apart from a key its rule does not match.
func containerScan(ctx context.Context, r *run.Runner, tool, buildDir, fixDir string, rules *Rules) ([]normalize.Record, []normalize.Record, error) {
	rel, err := filepath.Rel(buildDir, filepath.Join(fixDir, truth.TargetTree))
	if err != nil {
		return nil, nil, err
	}
	rel = filepath.ToSlash(rel)
	if err := r.Tool(ctx, tool, truth.TargetTree, rel, fixDir); err != nil {
		return nil, nil, err
	}
	root := run.ScanRoot(rel)
	raw, err := os.ReadFile(filepath.Join(fixDir, normalize.RawFile(tool, truth.TargetTree)))
	if err != nil {
		return nil, nil, err
	}
	switch tool {
	case lock.Gitleaks:
		recs, err := normalize.Gitleaks(raw, truth.TargetTree, root, rules.ProviderOf)
		return recs, nil, err
	case lock.TruffleHog:
		recs, err := normalize.TruffleHog(raw, truth.TargetTree, root, rules.ProviderOf)
		if err != nil {
			return nil, nil, err
		}
		f, err := os.ReadFile(filepath.Join(fixDir, run.FilteredFile(truth.TargetTree)))
		if err != nil {
			return nil, nil, err
		}
		filtered, err := normalize.TruffleHog(f, truth.TargetTree, root, rules.ProviderOf)
		return recs, filtered, err
	}
	return nil, nil, fmt.Errorf("fairness covers competitors only, not %s", tool)
}
