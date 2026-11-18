package publish

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aiagentpro/agent-leak-benchmark/internal/corpus"
	"github.com/aiagentpro/agent-leak-benchmark/internal/fairness"
	"github.com/aiagentpro/agent-leak-benchmark/internal/lock"
	"github.com/aiagentpro/agent-leak-benchmark/internal/score"
	"github.com/aiagentpro/agent-leak-benchmark/internal/truth"
	"github.com/aiagentpro/agent-leak-benchmark/internal/tuned"
)

func f(v float64) *float64 { return &v }

func cc(tp, fp, fn int) score.Counts {
	c := score.Counts{TP: tp, FP: fp, FN: fn}
	if tp+fp > 0 {
		c.Precision = f(float64(int(float64(tp)/float64(tp+fp)*10000+0.5)) / 10000)
	}
	if tp+fn > 0 {
		c.Recall = f(float64(int(float64(tp)/float64(tp+fn)*10000+0.5)) / 10000)
	}
	return c
}

func ts(overall score.Counts, agent score.Counts) *score.ToolScore {
	cats := map[string]score.Counts{}
	for _, c := range truth.Categories {
		cats[c] = cc(0, 0, 0)
	}
	cats[truth.CatAgentSurface] = agent
	return &score.ToolScore{Overall: overall, Categories: cats}
}

// sample is a hand-made full-run summary: TokenHound has the best recall but a
// lower precision than TruffleHog.
func sample() *score.Summary {
	cfg := &tuned.Config{Files: []string{"configs/x-tuned.args"}, Args: []string{"--x=1"}, SHA256: strings.Repeat("3", 64)}
	return &score.Summary{
		SchemaVersion: score.SchemaVersion, Seed: PublishedSeed, Scale: corpus.ScaleFull, CorpusSHA256: strings.Repeat("1", 64),
		Counts: corpus.Counts{Keys: 1047, Decoys: 1175, Providers: 26, Surfaces: 20, Categories: map[string]int{}},
		Tools: map[string]score.ToolInfo{
			lock.TokenHound: {Pinned: "abc", Reported: "0.0.0 abc", Image: "img@sha256:" + strings.Repeat("a", 64), Variants: []string{lock.Default}},
			lock.Gitleaks:   {Pinned: "v8.30.1", Reported: "v8.30.1", Image: "g", Variants: []string{lock.Default, lock.Tuned}, Tuned: cfg},
			lock.TruffleHog: {Pinned: "3.99.9", Reported: "trufflehog 3.99.9", Image: "t", Variants: []string{lock.Default, lock.Tuned}, Tuned: cfg},
		},
		Results: map[string]map[string]*score.ToolScore{
			lock.TokenHound: {lock.Default: ts(cc(100, 10, 0), cc(40, 5, 0))},
			lock.Gitleaks:   {lock.Default: ts(cc(80, 20, 20), cc(30, 6, 10)), lock.Tuned: ts(cc(81, 20, 19), cc(30, 6, 10))},
			lock.TruffleHog: {lock.Default: ts(cc(40, 1, 60), cc(20, 0, 20)), lock.Tuned: ts(cc(40, 1, 60), cc(20, 0, 20))},
		},
		PrecisionVerified: score.PrecisionVerified{Verified: 50, Correct: 50, Value: f(1)},
		UnionRecall: score.UnionRecall{Tools: []string{lock.Gitleaks, lock.TruffleHog}, TP: 90, Value: f(0.9),
			Variants: map[string]string{lock.Gitleaks: lock.Tuned, lock.TruffleHog: lock.Default}},
		NotRun: append([]score.NotRun(nil), score.NotRunTools...),
		Fairness: &fairness.Result{Pass: true, Tools: map[string]*fairness.ToolResult{
			lock.Gitleaks: {Version: "v8.30.1", RuleProviders: []string{"openai"}, NoRuleProviders: []string{"groq"},
				FormatGaps: []fairness.GapResult{{Detector: "huggingface.user-token", Rules: []string{"hf"}, Reason: "letters only.", Keys: 4, Detected: 1}}},
		}},
		NFR1: score.NFR1{PrecisionVerified: f(1), PrecisionMin: 0.95, FairnessPass: true, TokenHoundRecall: f(1), UnionRecall: f(0.9), Pass: true},
	}
}

// build writes a build directory with the summary and a ground truth whose one
// planted credential is key.
func build(t *testing.T, s *score.Summary, key string) string {
	t.Helper()
	dir := t.TempDir()
	b, err := score.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, score.SummaryFile), b, 0o644); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(key))
	var gt bytes.Buffer
	_ = truth.WriteJSONL(&gt, []truth.Case{{CaseID: "k1", Category: truth.CatAgentSurface, Target: truth.TargetTree, Path: "a", Line: 1,
		Provider: "openai", CredentialSHA256: hex.EncodeToString(sum[:]), ExpectedStatus: truth.StatusLive}})
	if err := os.WriteFile(filepath.Join(dir, corpus.GroundTruthFile), gt.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

// neutral is a key stand-in, built at test time.
var neutral = "zq" + strings.Repeat("W8", 14)

func TestPublishWritesSummaryAndResults(t *testing.T) {
	bd := build(t, sample(), neutral)
	out := t.TempDir()
	res, md := filepath.Join(out, "results"), filepath.Join(out, "RESULTS.md")
	path, err := Publish(Options{BuildDir: bd, ResultsDir: res, ResultsMD: md, Date: "2026-11-18"})
	if err != nil {
		t.Fatal(err)
	}
	if path != filepath.Join(res, "2026-11-18", "summary.json") {
		t.Fatalf("path %s", path)
	}
	s, err := ReadSummary(path)
	if err != nil || s.RunDate != "2026-11-18" {
		t.Fatalf("published summary: %v %+v", err, s)
	}
	page, _ := os.ReadFile(md)
	for _, want := range []string{
		"Run date 2026-11-18. Seed 20261113, full corpus",
		"**nfr1.pass: true.**",
		"| GitHub secret scanning | - | not run yet (Story 5.19) |",
		"| gitleaks | tuned |",
		"| TruffleHog | default |",
		"METHOD.md#bias-by-construction",
		"`huggingface.user-token` (hf): letters only. Detected 1 of 4 planted keys.",
		"| TokenHound | default | 40 | 40 |", // AI keys in agent files found
	} {
		if !bytes.Contains(page, []byte(want)) {
			t.Errorf("RESULTS.md lacks %q", want)
		}
	}
	// The run date only lives in the published summary: a fresh summary compares equal.
	pub, _ := os.ReadFile(path)
	fresh, _ := os.ReadFile(filepath.Join(bd, score.SummaryFile))
	if err := Compare(pub, fresh); err != nil {
		t.Fatal(err)
	}
}

func TestPublishRefusesLeaksAndWrongRuns(t *testing.T) {
	s := sample()
	s.Tools[lock.Gitleaks] = score.ToolInfo{Pinned: "v8.30.1", Reported: "found " + neutral, Image: "g"}
	bd := build(t, s, neutral)
	out := t.TempDir()
	res, md := filepath.Join(out, "results"), filepath.Join(out, "RESULTS.md")
	_, err := Publish(Options{BuildDir: bd, ResultsDir: res, ResultsMD: md, Date: "2026-11-18"})
	if err == nil || !strings.Contains(err.Error(), "planted key") {
		t.Fatalf("leak not refused: %v", err)
	}
	for _, p := range []string{res, md} {
		if _, err := os.Stat(p); err == nil {
			t.Errorf("%s written despite a leak", p)
		}
	}
	for name, mut := range map[string]func(*score.Summary){
		"small scale": func(s *score.Summary) { s.Scale = corpus.ScaleSmall },
		"other seed":  func(s *score.Summary) { s.Seed = 7 },
	} {
		s := sample()
		mut(s)
		_, err := Publish(Options{BuildDir: build(t, s, neutral), ResultsDir: res, ResultsMD: md, Date: "2026-11-18"})
		if !errors.Is(err, ErrInput) || !strings.Contains(err.Error(), "full run at seed 20261113") {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := Publish(Options{BuildDir: bd, ResultsDir: res, ResultsMD: md, Date: "18/11/2026"}); !errors.Is(err, ErrInput) {
		t.Errorf("bad date: %v", err)
	}
}

func TestNewest(t *testing.T) {
	dir := t.TempDir()
	if _, err := Newest(dir); !errors.Is(err, ErrInput) {
		t.Fatalf("empty: %v", err)
	}
	for _, d := range []string{"2026-11-18", "2026-12-01", "2027-01-05", "latest"} {
		_ = os.MkdirAll(filepath.Join(dir, d), 0o755)
	}
	for _, d := range []string{"2026-11-18", "2026-12-01", "latest"} {
		_ = os.WriteFile(filepath.Join(dir, d, score.SummaryFile), []byte("{}"), 0o644)
	}
	got, err := Newest(dir)
	if err != nil || got != filepath.Join(dir, "2026-12-01", score.SummaryFile) {
		t.Fatalf("newest %s %v", got, err)
	}
}

func TestCompareNamesFirstDifferingField(t *testing.T) {
	a, _ := score.Marshal(sample())
	s := sample()
	s.Results[lock.Gitleaks][lock.Tuned].Overall.TP = 82
	s.Results[lock.TruffleHog][lock.Default].Overall.FP = 2
	b, _ := score.Marshal(s)
	var d *DiffError
	err := Compare(a, b)
	if !errors.As(err, &d) || d.Field != "results.gitleaks.tuned.overall.tp" || d.Published != "81" || d.Got != "82" {
		t.Fatalf("err = %v", err)
	}
	s = sample()
	s.CorpusSHA256 = strings.Repeat("2", 64)
	b, _ = score.Marshal(s)
	if err := Compare(a, b); !errors.As(err, &d) || d.Field != "corpus_sha256" {
		t.Fatalf("corpus hash: %v", err)
	}
	s = sample()
	s.NotRun = nil
	b, _ = score.Marshal(s)
	if err := Compare(a, b); !errors.As(err, &d) || d.Field != "not_run" {
		t.Fatalf("absent list: %v", err)
	}
	if err := Compare(a, []byte("{")); !errors.Is(err, ErrInput) {
		t.Fatalf("bad json: %v", err)
	}
}

func TestBelowListIsUnfiltered(t *testing.T) {
	s := sample()
	got := BelowList(s)
	// TokenHound precision 90.91% overall is below gitleaks? No: gitleaks is 80%.
	// It is below TruffleHog default and tuned (97.56%), overall and in
	// agent-surface (88.89% against 100%).
	var names []string
	for _, b := range got {
		names = append(names, b.Category+"/"+b.Metric+"/"+b.OtherRun.Dir())
	}
	want := []string{
		"overall/precision/trufflehog", "overall/precision/trufflehog-tuned",
		"agent-surface/precision/trufflehog", "agent-surface/precision/trufflehog-tuned",
	}
	if strings.Join(names, ",") != strings.Join(want, ",") {
		t.Fatalf("below %v", names)
	}
	page := string(Render(s, "results/x/summary.json"))
	if !strings.Contains(page, "| TokenHound | default | 90.91%* / 100.00% | 88.89%* / 100.00% |") {
		t.Errorf("TokenHound row not marked:\n%s", page)
	}
	if !strings.Contains(page, "| agent-surface | precision | 88.89% | TruffleHog (tuned) | 100.00% |") {
		t.Errorf("below table incomplete:\n%s", page)
	}
	// A run where TokenHound leads everywhere says so.
	s.Results[lock.TruffleHog][lock.Default] = ts(cc(1, 1, 99), cc(1, 1, 39))
	s.Results[lock.TruffleHog][lock.Tuned] = ts(cc(1, 1, 99), cc(1, 1, 39))
	if len(BelowList(s)) != 0 || !strings.Contains(string(Render(s, "x")), "None in this run") {
		t.Fatal("no-lower case not rendered")
	}
}

func TestRenderIsASCII(t *testing.T) {
	for i, r := range string(Render(sample(), "results/x/summary.json")) {
		if r > 0x7e || (r < 0x20 && r != '\n') {
			t.Fatalf("non-ASCII or control character %q at %d", r, i)
		}
	}
}
