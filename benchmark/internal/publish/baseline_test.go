package publish

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aiagentpro/tokenhound/benchmark/internal/corpus"
	"github.com/aiagentpro/tokenhound/benchmark/internal/egress"
	"github.com/aiagentpro/tokenhound/benchmark/internal/lock"
	"github.com/aiagentpro/tokenhound/benchmark/internal/score"
)

// pins reads the committed tools.lock and prompt.
func pins(t *testing.T) (*lock.Lock, string) {
	t.Helper()
	l, err := lock.Load(filepath.Join("..", "..", "tools.lock"))
	if err != nil {
		t.Fatal(err)
	}
	tpl, err := os.ReadFile(filepath.Join("..", "..", "agents", "prompt.md"))
	if err != nil {
		t.Fatal(err)
	}
	return l, string(tpl)
}

// baselineRepo is repo() plus the committed tools.lock and agents/prompt.md.
func baselineRepo(t *testing.T) string {
	t.Helper()
	rp := repo(t)
	for _, f := range []string{"tools.lock", "agents/prompt.md"} {
		data, err := os.ReadFile(filepath.Join("..", "..", filepath.FromSlash(f)))
		if err != nil {
			t.Fatal(err)
		}
		_ = os.MkdirAll(filepath.Join(rp, filepath.Dir(f)), 0o755)
		_ = os.WriteFile(filepath.Join(rp, filepath.FromSlash(f)), data, 0o644)
	}
	for _, args := range [][]string{{"add", "-A"}, {"-c", "user.name=t", "-c", "user.email=t@example.invalid", "-c", "commit.gpgsign=false", "commit", "-q", "-m", "pins"}} {
		if out, err := exec.Command("git", append([]string{"-C", rp}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s", args, out)
		}
	}
	return rp
}

// sampleBaseline is a scored claude-code baseline on sample()'s corpus.
func sampleBaseline(t *testing.T, name string) *score.BaselineSummary {
	s := sample()
	l, tpl := pins(t)
	pin := l.Agents["claude-code"]
	cost := 12.5
	return &score.BaselineSummary{
		SchemaVersion: score.BaselineSchemaVersion, Kind: score.BaselineKind, Seed: s.Seed, Scale: s.Scale, CorpusSHA256: s.CorpusSHA256, Counts: s.Counts,
		Baselines: map[string]*score.Baseline{name: {
			BaselineRun: score.BaselineRun{Agent: name, Name: "Claude Code", CLIPackage: pin.CLIPackage, CLIVersion: pin.CLIVersion, BaseImage: pin.BaseImage,
				Model: "claude-opus-5-5", Prompt: score.PromptFor(tpl, 60, 1800),
				Date: "2026-11-20", Seed: s.Seed, Scale: s.Scale, CorpusSHA256: s.CorpusSHA256, MaxTurns: 60, TimeoutSeconds: 1800, TurnsUsed: 61,
				DurationSeconds: 900, Capped: true, CapReason: "turns", CostUSD: &cost, Egress: egress.Summary{AllowedHosts: []string{"api.anthropic.com:443"}, Refused: 2, RefusedHosts: []egress.HostCount{}}},
			Score:            ts(cc(40, 10, 60), cc(30, 5, 10)),
			LiveCallAccuracy: score.LiveCalls{CalledLive: 20, Correct: 5, Value: f(0.25)},
		}},
		Reference: &score.Reference{Tool: "tokenhound", Pinned: "abc", Precision: f(0.9091), Recall: f(1), LiveCallAccuracy: score.LiveCalls{CalledLive: 30, Correct: 30, Value: f(1)}},
	}
}

func baselineBuild(t *testing.T, b *score.BaselineSummary, agent string) string {
	t.Helper()
	bd := build(t, sample(), neutral)
	dir := filepath.Join(bd, score.AgentDir, agent)
	_ = os.MkdirAll(dir, 0o755)
	out, err := score.MarshalBaseline(b)
	if err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(dir, score.BaselineFile), out, 0o644)
	return bd
}

// published lays out results/2026-11-18/summary.json (sample()).
func published(t *testing.T) (string, string) {
	t.Helper()
	out := t.TempDir()
	res := filepath.Join(out, "results")
	_ = os.MkdirAll(filepath.Join(res, "2026-11-18"), 0o755)
	s := sample()
	s.RunDate = "2026-11-18"
	b, _ := score.Marshal(s)
	_ = os.WriteFile(filepath.Join(res, "2026-11-18", score.SummaryFile), b, 0o644)
	return res, filepath.Join(out, "RESULTS.md")
}

func TestPublishBaseline(t *testing.T) {
	rp := baselineRepo(t)
	res, md := published(t)
	bd := baselineBuild(t, sampleBaseline(t, "claude-code"), "claude-code")
	path, err := PublishBaseline(BaselineOptions{BuildDir: bd, Agent: "claude-code", ResultsDir: res, ResultsMD: md, RepoDir: rp})
	if err != nil {
		t.Fatal(err)
	}
	if path != filepath.Join(res, "2026-11-20", "baseline-claude-code.json") { // the run's date by default
		t.Fatalf("path %s", path)
	}
	pub, err := score.ReadBaseline(path)
	if err != nil || pub.RunDate != "2026-11-20" {
		t.Fatalf("%v %+v", err, pub)
	}
	page, _ := os.ReadFile(md)
	for _, want := range []string{
		"## Coding-agent baselines",
		"| TokenHound | - | `abc` | 2026-11-18 | 90.91% | 100.00% | n/a (verified against the benchmark responder) | - | - | - |",
		"| Claude Code | `claude-opus-5-5` | 2.1.327 | 2026-11-20 | 80.00% | 40.00% | 25.00% (5 of 20) | 61 of 60 | yes (turns) | 2 |",
		"| Claude Code | 40.00% | 75.00% |",
		"[`results/2026-11-20/baseline-claude-code.json`](results/2026-11-20/baseline-claude-code.json)",
		"reported cost $12.50",
		"`make reproduce` skips it",
	} {
		if !bytes.Contains(page, []byte(want)) {
			t.Errorf("RESULTS.md lacks %q:\n%s", want, page)
		}
	}
	// The section sits before Reproduce, and the main summary's page is the rest.
	if i, j := bytes.Index(page, []byte("## Coding-agent baselines")), bytes.Index(page, []byte("## Reproduce")); i < 0 || j < i {
		t.Error("baseline section is not before Reproduce")
	}
	// A later main publish keeps the baseline on the top-level page (same corpus).
	bls, err := NewestBaselines(res, sample().CorpusSHA256)
	if err != nil || len(bls) != 1 || bls[0].Rel != "results/2026-11-20/baseline-claude-code.json" {
		t.Fatalf("newest baselines %v %+v", err, bls)
	}
	if bls, _ := NewestBaselines(res, strings.Repeat("9", 64)); len(bls) != 0 {
		t.Error("a baseline of another corpus is listed")
	}
}

// TestRenderNoBaseline: with none published the page says so and how to run one.
func TestRenderNoBaseline(t *testing.T) {
	page := RenderPage(sample(), "results/2026-11-18/summary.json", nil)
	if !bytes.Contains(page, []byte("No baseline is published yet. Run `make agent-baseline AGENT=claude-code`")) {
		t.Errorf("page:\n%s", page)
	}
	if !bytes.Equal(RenderAt(sample(), "x", ""), Render(sample(), "x")) || bytes.Contains(RenderAt(sample(), "x", "../../"), []byte("Coding-agent baselines")) {
		t.Error("the dated page changed")
	}
}

func TestPublishBaselineRefuses(t *testing.T) {
	rp := baselineRepo(t)
	res, md := published(t)
	opts := func(bd, agent string) BaselineOptions {
		return BaselineOptions{BuildDir: bd, Agent: agent, ResultsDir: res, ResultsMD: md, RepoDir: rp}
	}
	small := sampleBaseline(t, "claude-code")
	small.Scale = corpus.ScaleSmall
	other := sampleBaseline(t, "claude-code")
	other.CorpusSHA256 = strings.Repeat("9", 64)
	noRef := sampleBaseline(t, "claude-code")
	noRef.Reference = nil
	edited := sampleBaseline(t, "claude-code")
	edited.Baselines["claude-code"].Prompt = score.PromptFor("another prompt", 60, 1800)
	otherCaps := sampleBaseline(t, "claude-code")
	otherCaps.Baselines["claude-code"].MaxTurns = 10 // its prompt was rendered for 60
	oldCLI := sampleBaseline(t, "claude-code")
	oldCLI.Baselines["claude-code"].CLIVersion = "2.0.0"
	badJSON := sampleBaseline(t, "claude-code")
	badJSON.Baselines["claude-code"].ParseError = "no answer"
	noTurn := sampleBaseline(t, "claude-code")
	noTurn.Baselines["claude-code"].TurnsUsed = 0
	crashed := sampleBaseline(t, "claude-code")
	crashed.Baselines["claude-code"].Capped, crashed.Baselines["claude-code"].ExitCode = false, 1
	for name, tc := range map[string]struct {
		b     *score.BaselineSummary
		agent string
		want  string
	}{
		"fake":      {sampleBaseline(t, "fake"), "fake", "never published"},
		"small run": {small, "claude-code", "publish needs a full run"},
		"corpus":    {other, "claude-code", "rerun make agent-baseline"},
		"reference": {noRef, "claude-code", "no TokenHound reference"},
		"prompt":    {edited, "claude-code", "is not the committed agents/prompt.md"},
		"caps":      {otherCaps, "claude-code", "is not the committed agents/prompt.md"},
		"cli":       {oldCLI, "claude-code", "tools.lock pins 2.1.327"},
		"parse":     {badJSON, "claude-code", "run failed (parse error: no answer)"},
		"no turn":   {noTurn, "claude-code", "run failed (no turn)"},
		"exit":      {crashed, "claude-code", "run failed (exit 1)"},
		"no such":   {sampleBaseline(t, "codex"), "claude-code", "has no claude-code baseline"},
	} {
		bd := baselineBuild(t, tc.b, tc.agent)
		_, err := PublishBaseline(opts(bd, tc.agent))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := os.Stat(md); err == nil {
		t.Error("RESULTS.md written on a refused publish")
	}
}

// TestPublishFailedRunWhenAllowed: --allow-failed publishes a failed run with a
// "run failed" marker on its row.
func TestPublishFailedRunWhenAllowed(t *testing.T) {
	rp := baselineRepo(t)
	res, md := published(t)
	b := sampleBaseline(t, "claude-code")
	b.Baselines["claude-code"].ParseError = "no answer"
	bd := baselineBuild(t, b, "claude-code")
	if _, err := PublishBaseline(BaselineOptions{BuildDir: bd, Agent: "claude-code", ResultsDir: res, ResultsMD: md, RepoDir: rp, AllowFailed: true}); err != nil {
		t.Fatal(err)
	}
	page, _ := os.ReadFile(md)
	if !bytes.Contains(page, []byte("| Claude Code (run failed: parse error: no answer) | `claude-opus-5-5` |")) {
		t.Errorf("no failed marker:\n%s", page)
	}
}
