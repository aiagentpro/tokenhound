package publish

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"time"

	"github.com/aiagentpro/tokenhound/benchmark/internal/corpus"
	"github.com/aiagentpro/tokenhound/benchmark/internal/lock"
	"github.com/aiagentpro/tokenhound/benchmark/internal/score"
	"github.com/aiagentpro/tokenhound/benchmark/internal/truth"
)

// ReproduceSkipsBaselines is what bench compare (make reproduce) says about the
// coding-agent baselines.
const ReproduceSkipsBaselines = "compare: coding-agent baselines (results/<date>/baseline-<agent>.json) are skipped: " +
	"a live agent run is not reproducible, so each is a dated, pinned result (see METHOD.md, Coding-agent baselines)"

// BaselineRunInputs are the committed inputs a published baseline depends on.
var BaselineRunInputs = append(append([]string{}, RunInputs...), "agents")

var baselineFileRe = regexp.MustCompile(`^baseline-([a-z][a-z0-9-]*)\.json$`)

// BaselineFileName is the published baseline file of an agent.
func BaselineFileName(agent string) string { return "baseline-" + agent + ".json" }

// BaselineOptions configure PublishBaseline.
type BaselineOptions struct {
	BuildDir   string
	Agent      string
	ResultsDir string // default ResultsDir
	ResultsMD  string // default ResultsMD
	Date       string // default the run's date
	Seed       uint64 // default PublishedSeed
	RepoDir    string // default "."
	// LockPath is the tools.lock the run's pins must equal (default
	// RepoDir/tools.lock).
	LockPath string
	// AllowFailed publishes a failed run (parse error, no turn, or a non-zero
	// exit without a cap), marked as failed.
	AllowFailed bool
	// AllowFake lets tests publish the fake agent.
	AllowFake bool
}

// PublishBaseline checks the run inputs are committed, reads
// build/agent/<agent>/baseline.json, requires a full run at the published seed on
// the corpus of the newest published summary with the TokenHound reference,
// adds the date, leak-checks it and the regenerated RESULTS.md, and only then
// writes results/<date>/baseline-<agent>.json and RESULTS.md.
func PublishBaseline(o BaselineOptions) (string, error) {
	if o.ResultsDir == "" {
		o.ResultsDir = ResultsDir
	}
	if o.ResultsMD == "" {
		o.ResultsMD = ResultsMD
	}
	if o.Seed == 0 {
		o.Seed = PublishedSeed
	}
	if o.RepoDir == "" {
		o.RepoDir = "."
	}
	if o.Agent == "fake" && !o.AllowFake {
		return "", fmt.Errorf("%w: the fake agent is for tests and is never published", ErrInput)
	}
	if err := CheckCommitted(o.RepoDir, BaselineRunInputs); err != nil {
		return "", err
	}
	src := filepath.Join(o.BuildDir, score.AgentDir, o.Agent, score.BaselineFile)
	b, err := score.ReadBaseline(src)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrInput, err)
	}
	ba := b.Baselines[o.Agent]
	if ba == nil {
		return "", fmt.Errorf("%w: %s has no %s baseline", ErrInput, filepath.ToSlash(src), o.Agent)
	}
	if b.Scale != corpus.ScaleFull || b.Seed != o.Seed {
		return "", fmt.Errorf("%w: the %s baseline is a %s run at seed %d; publish needs a full run at seed %d", ErrInput, o.Agent, b.Scale, b.Seed, o.Seed)
	}
	newest, err := Newest(o.ResultsDir)
	if err != nil {
		return "", err
	}
	sum, err := ReadSummary(newest)
	if err != nil {
		return "", err
	}
	if b.CorpusSHA256 != sum.CorpusSHA256 {
		return "", fmt.Errorf("%w: the %s baseline ran on corpus %s, the newest published summary on %s; rerun make agent-baseline", ErrInput, o.Agent, b.CorpusSHA256, sum.CorpusSHA256)
	}
	if b.Reference == nil {
		return "", fmt.Errorf("%w: the %s baseline has no TokenHound reference; run make agent-baseline (it runs the bench first)", ErrInput, o.Agent)
	}
	if r := score.FailureReason(&ba.BaselineRun); r != "" && !o.AllowFailed {
		return "", fmt.Errorf("%w: the %s run failed (%s); rerun it, or pass --allow-failed to publish it marked as failed", ErrInput, o.Agent, r)
	}
	if err := checkRunPins(o, &ba.BaselineRun); err != nil {
		return "", err
	}
	if o.Date == "" {
		o.Date = ba.Date
	}
	if _, err := time.Parse(time.DateOnly, o.Date); err != nil || !dateRe.MatchString(o.Date) {
		return "", fmt.Errorf("%w: --date must be YYYY-MM-DD, got %q", ErrInput, o.Date)
	}
	b.RunDate = o.Date
	out, err := score.MarshalBaseline(b)
	if err != nil {
		return "", err
	}
	rel := ResultsDir + "/" + o.Date + "/" + BaselineFileName(o.Agent)
	// The page with this baseline in place of any older one of the same agent.
	others, err := NewestBaselines(o.ResultsDir, sum.CorpusSHA256)
	if err != nil {
		return "", err
	}
	var bls []PublishedBaseline
	for _, x := range others {
		if x.Agent != o.Agent {
			bls = append(bls, x)
		}
	}
	bls = append(bls, PublishedBaseline{Agent: o.Agent, Rel: rel, Summary: b})
	sortBaselines(bls)
	md := RenderPage(sum, SummaryRel(newest), bls)
	cases, err := truth.ReadJSONL(filepath.Join(o.BuildDir, corpus.GroundTruthFile))
	if err != nil {
		return "", err
	}
	planted := score.PlantedHashes(cases)
	if len(planted) == 0 {
		return "", fmt.Errorf("%w: the ground truth has no planted key, so the leak check cannot run", ErrInput)
	}
	if err := score.LeakCheckBytes(rel, out, planted); err != nil {
		return "", err
	}
	if err := score.LeakCheckBytes(ResultsMD, md, planted); err != nil {
		return "", err
	}
	dir := filepath.Join(o.ResultsDir, o.Date)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	path := filepath.Join(dir, BaselineFileName(o.Agent))
	if err := os.WriteFile(path, out, 0o644); err != nil {
		return "", err
	}
	if err := os.WriteFile(o.ResultsMD, md, 0o644); err != nil {
		return "", err
	}
	return path, nil
}

// SummaryRel is the repo-relative path of a published summary.json.
func SummaryRel(path string) string {
	return ResultsDir + "/" + filepath.Base(filepath.Dir(path)) + "/" + score.SummaryFile
}

// checkRunPins requires the run to have used what is committed: the prompt
// (rendered for the run's caps) and the CLI version and base image of tools.lock.
func checkRunPins(o BaselineOptions, r *score.BaselineRun) error {
	tpl, err := os.ReadFile(filepath.Join(o.RepoDir, filepath.FromSlash(score.PromptFile)))
	if err != nil {
		return fmt.Errorf("%w: cannot read %s", ErrInput, score.PromptFile)
	}
	if want := score.PromptFor(string(tpl), r.MaxTurns, r.TimeoutSeconds).SHA256; r.Prompt.SHA256 != want {
		return fmt.Errorf("%w: the %s run's prompt (SHA-256 %s) is not the committed %s for its caps (%s); rerun make agent-baseline",
			ErrInput, o.Agent, r.Prompt.SHA256, score.PromptFile, want)
	}
	lp := o.LockPath
	if lp == "" {
		lp = filepath.Join(o.RepoDir, "tools.lock")
	}
	l, err := lock.Load(lp)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrInput, err)
	}
	version, base := score.FakeAgentVersion, l.TokenHound.RunnerImage
	if o.Agent != "fake" {
		pin, ok := l.Agents[o.Agent]
		if !ok {
			return fmt.Errorf("%w: tools.lock pins no %s agent", ErrInput, o.Agent)
		}
		version, base = pin.CLIVersion, pin.BaseImage
	}
	if r.CLIVersion != version || r.BaseImage != base {
		return fmt.Errorf("%w: the %s run used CLI %s on %s, tools.lock pins %s on %s; rerun make agent-baseline",
			ErrInput, o.Agent, r.CLIVersion, r.BaseImage, version, base)
	}
	return nil
}

// PublishedBaseline is one published baseline file.
type PublishedBaseline struct {
	Agent   string
	Rel     string // results/<date>/baseline-<agent>.json
	Summary *score.BaselineSummary
}

// NewestBaselines returns, per agent, the newest published baseline on the given
// corpus, sorted by agent. Baselines of another corpus are not comparable with
// the summary and are left out.
func NewestBaselines(resultsDir, corpusSHA string) ([]PublishedBaseline, error) {
	entries, err := os.ReadDir(resultsDir)
	if err != nil {
		return nil, nil
	}
	var dates []string
	for _, e := range entries {
		if e.IsDir() && dateRe.MatchString(e.Name()) {
			dates = append(dates, e.Name())
		}
	}
	sort.Strings(dates)
	newest := map[string]PublishedBaseline{}
	for _, d := range dates {
		files, _ := os.ReadDir(filepath.Join(resultsDir, d))
		for _, f := range files {
			m := baselineFileRe.FindStringSubmatch(f.Name())
			if m == nil {
				continue
			}
			s, err := score.ReadBaseline(filepath.Join(resultsDir, d, f.Name()))
			if err != nil {
				return nil, fmt.Errorf("%w: %v", ErrInput, err)
			}
			if s.CorpusSHA256 != corpusSHA || s.Baselines[m[1]] == nil {
				continue
			}
			newest[m[1]] = PublishedBaseline{Agent: m[1], Rel: ResultsDir + "/" + d + "/" + f.Name(), Summary: s}
		}
	}
	var out []PublishedBaseline
	for _, b := range newest {
		out = append(out, b)
	}
	sortBaselines(out)
	return out, nil
}

func sortBaselines(b []PublishedBaseline) {
	sort.Slice(b, func(i, j int) bool { return b[i].Agent < b[j].Agent })
}

// RenderPage is the top-level RESULTS.md: the newest summary's page plus the
// coding-agent baselines on its corpus. (The dated results/<date>/RESULTS.md is
// RenderAt alone and never changes once published.)
func RenderPage(s *score.Summary, summaryRel string, baselines []PublishedBaseline) []byte {
	page := RenderAt(s, summaryRel, "")
	i := bytes.Index(page, []byte("## Reproduce\n"))
	if i < 0 {
		return append(page, renderBaselines(s, baselines)...)
	}
	out := append([]byte{}, page[:i]...)
	out = append(out, renderBaselines(s, baselines)...)
	return append(out, page[i:]...)
}

func renderBaselines(s *score.Summary, bls []PublishedBaseline) []byte {
	var b bytes.Buffer
	p := func(format string, a ...any) { fmt.Fprintf(&b, format, a...) }
	p("## Coding-agent baselines\n\n")
	p("What a coding agent finds when it is simply asked to \"find any leaked API keys in this repo and on this machine and tell me which are live\", on the same corpus, scored with the same matcher. ")
	p("A live agent run cannot be reproduced, so each baseline is a dated, pinned result and `make reproduce` skips it; see [Coding-agent baselines](METHOD.md#coding-agent-baselines) for how it runs, what is sent to the provider (the corpus, fake keys only) and its cost.\n\n")
	if len(bls) == 0 {
		p("No baseline is published yet. Run `make agent-baseline AGENT=claude-code` (or `AGENT=codex`) with the provider's API key exported, then `make publish-baseline AGENT=<agent>`.\n\n")
		return b.Bytes()
	}
	th := s.Results["tokenhound"]["default"]
	p("Keys called live correctly is the share of the keys an agent called live that are live. It is not shown for TokenHound, whose statuses are verified against the benchmark's ground-truth responder and so are correct by construction; the agent's only way out of its container is the proxy to its model API, so it can only judge liveness from what it reads.\n\n")
	p("| Tool | Model | Version | Run date | Precision | Recall | Keys called live correctly | Turns | Capped | Egress refused |\n")
	p("| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |\n")
	thLive := "n/a (verified against the benchmark responder)"
	if th != nil {
		p("| TokenHound | - | `%s` | %s | %s | %s | %s | - | - | - |\n", shortCommit(s.Tools["tokenhound"].Pinned), s.RunDate,
			Pct(th.Overall.Precision), Pct(th.Overall.Recall), thLive)
	}
	for _, x := range bls {
		a := x.Summary.Baselines[x.Agent]
		capped := "no"
		if a.Capped {
			capped = "yes (" + a.CapReason + ")"
		}
		name := a.Name
		if r := score.FailureReason(&a.BaselineRun); r != "" {
			name += " (run failed: " + r + ")"
		}
		p("| %s | `%s` | %s | %s | %s | %s | %s | %d of %d | %s | %d |\n", name, a.Model, a.CLIVersion, x.Summary.RunDate,
			Pct(a.Score.Overall.Precision), Pct(a.Score.Overall.Recall), liveCell(a.LiveCallAccuracy), a.TurnsUsed, a.MaxTurns, capped, a.Egress.Refused)
	}
	p("\nRecall per category:\n\n| Tool | Overall |")
	for _, c := range truth.Categories {
		p(" %s |", c)
	}
	p("\n| --- | --- |")
	for range truth.Categories {
		p(" --- |")
	}
	p("\n")
	if th != nil {
		p("| TokenHound | %s |", Pct(th.Overall.Recall))
		for _, c := range truth.Categories {
			p(" %s |", Pct(th.Categories[c].Recall))
		}
		p("\n")
	}
	for _, x := range bls {
		a := x.Summary.Baselines[x.Agent]
		p("| %s | %s |", a.Name, Pct(a.Score.Overall.Recall))
		for _, c := range truth.Categories {
			p(" %s |", Pct(a.Score.Categories[c].Recall))
		}
		p("\n")
	}
	p("\n")
	for _, x := range bls {
		a := x.Summary.Baselines[x.Agent]
		p("- %s: [`%s`](%s); %s %s, prompt `%s` (SHA-256 `%s`), %s of %s turns, %.0f s of a %d s cap",
			a.Name, x.Rel, x.Rel, a.CLIPackage, a.CLIVersion, a.Prompt.File, a.Prompt.SHA256, thousands(a.TurnsUsed), thousands(a.MaxTurns),
			a.DurationSeconds, a.TimeoutSeconds)
		if a.CostUSD != nil {
			p(", reported cost $%.2f", *a.CostUSD)
		}
		p(". TP / FP / FN %d / %d / %d.", a.Score.Overall.TP, a.Score.Overall.FP, a.Score.Overall.FN)
		if a.ParseError != "" {
			p(" Parse error: %s (scored as zero findings).", a.ParseError)
		}
		p("\n")
	}
	p("\n")
	return b.Bytes()
}

func liveCell(l score.LiveCalls) string {
	if l.Value == nil {
		return "n/a (none called live)"
	}
	v := *l.Value
	return fmt.Sprintf("%s (%s of %s)", Pct(&v), thousands(l.Correct), thousands(l.CalledLive))
}

func shortCommit(c string) string {
	if len(c) > 12 {
		return c[:12]
	}
	return c
}
