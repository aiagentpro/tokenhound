package score

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/aiagentpro/agent-leak-benchmark/internal/lock"
	"github.com/aiagentpro/agent-leak-benchmark/internal/normalize"
	"github.com/aiagentpro/agent-leak-benchmark/internal/truth"
)

func agentRec(target, path string, line int, cmt, status string) normalize.Record {
	return normalize.Record{Tool: "claude-code", Target: target, Path: path, Line: line, Commit: cmt, Status: status}
}

// TestComputeBaseline: the agent's answer is matched like any tool's records,
// live-call accuracy counts a live call on a dead key, a decoy or no key as
// wrong, and TokenHound's default run is scored as the reference.
func TestComputeBaseline(t *testing.T) {
	in := tinyInput(t)
	recs := []normalize.Record{
		agentRec(truth.TargetTree, "agent-surface/a/01/x.json", 3, "", truth.StatusLive), // TP, live and live: correct
		agentRec(truth.TargetTree, "agent-surface/a/01/x.json", 5, "", truth.StatusLive), // TP, live but dead: wrong
		agentRec(truth.TargetTree, "agent-surface/a/01/x.json", 8, "", truth.StatusLive), // FP on a decoy, live: wrong
		agentRec(truth.TargetRepo, "svc-01/a.yaml", 2, commit[:8], "not_live"),           // TP by commit prefix
		agentRec(truth.TargetRepo, "svc-01/a.yaml", 2, "", "not_live"),                   // no commit: FP (git-history)
		agentRec("outside", "/etc/hosts", 1, "", truth.StatusLive),                       // FP (other), live: wrong
	}
	s := ComputeBaseline(BaselineInput{Meta: in.Meta, Run: BaselineRun{Agent: "claude-code", Name: "Claude Code"}, Cases: in.Cases,
		Records: recs, TokenHound: in.Records[lock.TokenHound], TokenHoundPinned: "c0ffee"})
	b := s.Baselines["claude-code"]
	o := b.Score.Overall
	if o.TP != 3 || o.FP != 3 || o.FN != 3 || b.Score.FPOnDecoys != 1 {
		t.Errorf("overall %+v decoys %d", o, b.Score.FPOnDecoys)
	}
	if c := b.Score.Categories["other"]; c.FP != 1 {
		t.Errorf("outside path: %+v", b.Score.Categories)
	}
	if lc := b.LiveCallAccuracy; lc.CalledLive != 4 || lc.Correct != 1 || *lc.Value != 0.25 {
		t.Errorf("live calls %+v", lc)
	}
	// TokenHound called k1, k2 and k5 live: k1 and k5 are live.
	if r := s.Reference; r == nil || r.Pinned != "c0ffee" || r.LiveCallAccuracy.CalledLive != 3 || r.LiveCallAccuracy.Correct != 2 ||
		*r.Recall != *ComputeRecall(t, in) {
		t.Errorf("reference %+v", s.Reference)
	}
	if s.Kind != BaselineKind || s.SchemaVersion != BaselineSchemaVersion || s.CorpusSHA256 != in.Meta.TreeSHA256 {
		t.Errorf("header %+v", s)
	}

	// A parse error scores zero findings.
	s = ComputeBaseline(BaselineInput{Meta: in.Meta, Run: BaselineRun{Agent: "codex", ParseError: "x"}, Cases: in.Cases, Records: recs})
	if b := s.Baselines["codex"]; b.Score.Overall.TP != 0 || b.Score.Overall.FP != 0 || b.LiveCallAccuracy.CalledLive != 0 || s.Reference != nil {
		t.Errorf("parse error: %+v", b)
	}
}

// ComputeRecall is TokenHound's recall from Compute, the main summary.
func ComputeRecall(t *testing.T, in Input) *float64 {
	t.Helper()
	return Compute(in).Results[lock.TokenHound][lock.Default].Overall.Recall
}

func TestCheckForbidden(t *testing.T) {
	key := "fake-api-key-" + strings.Repeat("q", 10)
	if err := CheckForbidden("f", []byte("x "+key+" y"), []string{key}); err == nil || strings.Contains(err.Error(), key) {
		t.Fatalf("err %v", err)
	}
	if err := CheckForbidden("f", []byte("clean"), []string{key, ""}); err != nil {
		t.Fatal(err)
	}
}

// TestBaselineFromBuildLeakCheck: a run record holding the API key or a planted
// key writes no baseline.json.
func TestBaselineFromBuildLeakCheck(t *testing.T) {
	in := tinyInput(t)
	build := writeBuild(t, in)
	dir := filepath.Join(build, AgentDir, "claude-code")
	_ = os.MkdirAll(dir, 0o755)
	key := "fake-api-key-" + strings.Repeat("q", 10)
	run := `{"agent":"claude-code","seed":` + strconv.FormatUint(in.Meta.Seed, 10) + `,"corpus_sha256":"` + in.Meta.TreeSHA256 + `","cli_reported":"` + key + `"}`
	_ = os.WriteFile(filepath.Join(dir, RunFile), []byte(run), 0o644)
	_ = normalize.Write(filepath.Join(dir, AnswerFile), nil)
	if _, err := BaselineFromBuild(build, "claude-code", in.Lock, []string{key}); err == nil || !strings.Contains(err.Error(), "API key") {
		t.Fatalf("API key in run.json: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, BaselineFile)); err == nil {
		t.Fatal("baseline.json written despite the leak")
	}
	_ = os.WriteFile(filepath.Join(dir, RunFile), []byte(strings.Replace(run, key, "2.1.327 (Claude Code)", 1)), 0o644)
	s, err := BaselineFromBuild(build, "claude-code", in.Lock, []string{key})
	if err != nil {
		t.Fatal(err)
	}
	if s.Reference == nil {
		t.Error("no TokenHound reference from build/results")
	}
	if _, err := ReadBaseline(filepath.Join(dir, BaselineFile)); err != nil {
		t.Fatal(err)
	}
}
