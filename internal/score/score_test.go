package score

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aiagentpro/agent-leak-benchmark/internal/corpus"
	"github.com/aiagentpro/agent-leak-benchmark/internal/fairness"
	"github.com/aiagentpro/agent-leak-benchmark/internal/lock"
	"github.com/aiagentpro/agent-leak-benchmark/internal/normalize"
	"github.com/aiagentpro/agent-leak-benchmark/internal/run"
	"github.com/aiagentpro/agent-leak-benchmark/internal/truth"
)

var update = flag.Bool("update", false, "rewrite testdata/summary.golden.json")

var commit = strings.Repeat("ab", 20)

func h(c byte) string { return strings.Repeat(string(c), 64) }

// tinyInput is a hand-made result set covering every matching rule.
func tinyInput(t *testing.T) Input {
	t.Helper()
	l, err := lock.Load(filepath.Join("..", "..", "tools.lock"))
	if err != nil {
		t.Fatal(err)
	}
	k := func(id, cat, target, path string, line int, status string, verifiable bool, parts ...int) truth.Case {
		c := truth.Case{CaseID: id, Category: cat, Target: target, Path: path, Line: line, Provider: "openai",
			CredentialSHA256: h(id[1]), ExpectedStatus: status, Verifiable: verifiable, PartLines: parts}
		if target == truth.TargetRepo {
			c.Commit = commit
		}
		return c
	}
	d := func(id, cat, path string, line int) truth.Case {
		return truth.Case{CaseID: id, Category: cat, Target: truth.TargetTree, Path: path, Line: line, Decoy: true,
			CredentialSHA256: h('z'), ExpectedStatus: truth.StatusNone}
	}
	cases := []truth.Case{
		k("k1", truth.CatAgentSurface, truth.TargetTree, "agent-surface/a/01/x.json", 3, truth.StatusLive, true),
		k("k2", truth.CatAgentSurface, truth.TargetTree, "agent-surface/a/01/x.json", 5, truth.StatusDead, true, 6),
		k("k3", truth.CatEncoded, truth.TargetTree, "encoded/b/01/s.yaml", 4, truth.StatusLive, false),
		k("k4", truth.CatNotebook, truth.TargetTree, "notebook/c/01/n.ipynb", 12, truth.StatusRateLimited, true),
		k("k5", truth.CatGitHistory, truth.TargetRepo, "svc-01/a.yaml", 2, truth.StatusLive, true),
		k("k6", truth.CatRepoFile, truth.TargetTree, "repo-file/d/01/a.py", 7, truth.StatusLive, false),
		d("d1", truth.CatAgentSurface, "agent-surface/a/01/x.json", 8),
		d("d2", truth.CatRepoFile, "repo-file/d/01/a.py", 9),
	}
	rec := func(tool, target, path string, line int) normalize.Record {
		return normalize.Record{Tool: tool, Target: target, Path: path, Line: line}
	}
	th := func(target, path string, line int, cmt, status string, verified bool) normalize.Record {
		r := rec(lock.TokenHound, target, path, line)
		r.Commit, r.Status, r.Verified = cmt, status, verified
		return r
	}
	records := map[string][]normalize.Record{
		lock.TokenHound: {
			th(truth.TargetTree, "agent-surface/a/01/x.json", 3, "", "live", true),       // TP, verified correct
			th(truth.TargetTree, "agent-surface/a/01/x.json", 5, "", "live", true),       // TP, verified wrong status
			th(truth.TargetTree, "encoded/b/01/s.yaml", 4, "", "not-verified", false),    // TP
			th(truth.TargetTree, "notebook/c/01/n.ipynb", 12, "", "rate-limited", false), // TP
			th(truth.TargetRepo, "svc-01/a.yaml", 2, commit[:12], "live", true),          // TP by commit prefix
			th(truth.TargetTree, "repo-file/d/01/a.py", 9, "", "unknown", false),         // FP on decoy
		},
		lock.Gitleaks: {
			{Tool: lock.Gitleaks, Target: truth.TargetTree, Path: "agent-surface/a/01/x.json", Line: 2, EndLine: 6},           // span: TP k1
			rec(lock.Gitleaks, truth.TargetTree, "agent-surface/a/01/x.json", 6),                                              // part line: TP k2
			rec(lock.Gitleaks, truth.TargetTree, "agent-surface/a/01/x.json", 5),                                              // duplicate of k2
			rec(lock.Gitleaks, truth.TargetTree, "agent-surface/a/01/x.json", 8),                                              // FP on decoy
			rec(lock.Gitleaks, truth.TargetTree, "repo-file/d/01/a.py", 1),                                                    // FP elsewhere
			{Tool: lock.Gitleaks, Target: truth.TargetRepo, Path: "svc-01/a.yaml", Line: 2, Commit: strings.Repeat("cd", 20)}, // wrong commit: FP
		},
		lock.TruffleHog: {
			{Tool: lock.TruffleHog, Target: truth.TargetTree, Path: "encoded/b/01/s.yaml", Line: 4},           // TP
			{Tool: lock.TruffleHog, Target: truth.TargetTree, Path: "repo-file/d/01/a.py", Line: 9},           // FP on decoy
			{Tool: lock.TruffleHog, Target: truth.TargetRepo, Path: "svc-01/a.yaml", Line: 2, Commit: commit}, // TP
		},
	}
	return Input{
		Meta: corpus.Meta{Seed: 7, Scale: corpus.ScaleSmall, TreeSHA256: h('1'),
			Counts: corpus.Counts{Keys: 6, Decoys: 2, Providers: 1, Surfaces: 1, Categories: map[string]int{}}},
		Lock:     l,
		Versions: run.Versions{lock.Gitleaks: {Pinned: "v8.30.1", Reported: "v8.30.1"}},
		Cases:    cases,
		Records:  records,
		Fairness: &fairness.Result{Pass: true, Tools: map[string]*fairness.ToolResult{}},
	}
}

func TestGoldenSummary(t *testing.T) {
	s := Compute(tinyInput(t))
	got, err := Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	golden := filepath.Join("testdata", "summary.golden.json")
	if *update {
		if err := os.WriteFile(golden, got, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("summary differs from %s (go test ./internal/score -update to accept):\n%s", golden, got)
	}
}

func TestScoringRules(t *testing.T) {
	s := Compute(tinyInput(t))
	th, gl, tr := s.Results[lock.TokenHound], s.Results[lock.Gitleaks], s.Results[lock.TruffleHog]
	if th.Overall.TP != 5 || th.Overall.FP != 1 || th.Overall.FN != 1 || th.FPOnDecoys != 1 {
		t.Errorf("tokenhound %+v", th.Overall)
	}
	if gl.Overall.TP != 2 || gl.Overall.FP != 3 || gl.Overall.Duplicates != 1 || gl.FPOnDecoys != 1 {
		t.Errorf("gitleaks %+v", gl.Overall)
	}
	if tr.Overall.TP != 2 || tr.Overall.FP != 1 {
		t.Errorf("trufflehog %+v", tr.Overall)
	}
	if s.PrecisionVerified.Verified != 3 || s.PrecisionVerified.Correct != 2 {
		t.Errorf("precision_verified %+v", s.PrecisionVerified)
	}
	if s.UnionRecall.TP != 4 {
		t.Errorf("union %+v", s.UnionRecall)
	}
	// 2/3 verified precision is below 0.95, so NFR1 fails although recall is higher.
	if s.NFR1.Pass {
		t.Error("nfr1 passed with precision_verified 0.6667")
	}
}

func TestNFR1Pass(t *testing.T) {
	in := tinyInput(t)
	recs := in.Records[lock.TokenHound]
	recs[1].Status = "dead"
	s := Compute(in)
	if !s.NFR1.Pass || *s.NFR1.PrecisionVerified != 1 {
		t.Fatalf("nfr1 %+v", s.NFR1)
	}
	in.Records[lock.TokenHound] = recs[:2]
	if s := Compute(in); s.NFR1.Pass {
		t.Fatal("nfr1 passed with recall below the union")
	}
	in.Records[lock.TokenHound] = nil
	if s := Compute(in); s.NFR1.Pass || s.NFR1.PrecisionVerified != nil {
		t.Fatal("nfr1 passed without any verified finding")
	}
}

func TestLeakCheck(t *testing.T) {
	dir := t.TempDir()
	key := "zz" + strings.Repeat("Q7", 12) // a neutral key stand-in, built at test time
	sum := sha256.Sum256([]byte(key))
	planted := map[string]bool{hex.EncodeToString(sum[:]): true}
	files := map[string]string{
		"clean.json":   `{"path":"a/b.env","line":3,"rule":"x"}`,
		"neutral.json": `{"raw":"` + key + `"}`,
		"inline.txt":   "export X=" + key + " && run",
		"marker.json":  `{"k":"x-` + strings.ToUpper(hex.EncodeToString([]byte(corpus.Marker))) + `"}`,
	}
	for name, body := range files {
		_ = os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644)
	}
	if err := LeakCheck([]string{filepath.Join(dir, "clean.json")}, planted); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"neutral.json", "inline.txt", "marker.json"} {
		if err := LeakCheck([]string{filepath.Join(dir, bad)}, planted); err == nil || !strings.Contains(err.Error(), bad) {
			t.Errorf("%s: leak not found: %v", bad, err)
		}
	}
}

func TestNFR1FailsWhenFairnessFailed(t *testing.T) {
	in := tinyInput(t)
	in.Records[lock.TokenHound][1].Status = "dead"
	if s := Compute(in); !s.NFR1.Pass {
		t.Fatal("baseline should pass")
	}
	in.Fairness = &fairness.Result{Pass: false}
	if s := Compute(in); s.NFR1.Pass || s.NFR1.FairnessPass {
		t.Fatal("nfr1 passed although fairness failed")
	}
}

// writeBuild lays out a build directory from the tiny input.
func writeBuild(t *testing.T, in Input) string {
	t.Helper()
	dir := t.TempDir()
	mustJSON := func(rel string, v any) {
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		_ = os.MkdirAll(filepath.Dir(filepath.Join(dir, rel)), 0o755)
		if err := os.WriteFile(filepath.Join(dir, rel), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mustJSON(corpus.MetaFile, in.Meta)
	var gt bytes.Buffer
	_ = truth.WriteJSONL(&gt, in.Cases)
	_ = os.WriteFile(filepath.Join(dir, corpus.GroundTruthFile), gt.Bytes(), 0o644)
	mustJSON(filepath.Join("results", run.VersionsFile), run.RunRecord{Seed: in.Meta.Seed, CorpusSHA256: in.Meta.TreeSHA256, Tools: in.Versions})
	for _, tool := range lock.Tools {
		for _, target := range []string{truth.TargetTree, truth.TargetRepo} {
			var recs []normalize.Record
			for _, r := range in.Records[tool] {
				if r.Target == target {
					recs = append(recs, r)
				}
			}
			_ = os.MkdirAll(filepath.Join(dir, "results", tool), 0o755)
			if err := normalize.Write(filepath.Join(dir, "results", tool, normalize.NormalizedFile(target)), recs); err != nil {
				t.Fatal(err)
			}
		}
	}
	fr := *in.Fairness
	fr.Seed, fr.CorpusSHA256 = in.Meta.Seed, in.Meta.TreeSHA256
	mustJSON(fairness.ResultFile, fr)
	return dir
}

func TestFromBuildTiesResultsToCorpus(t *testing.T) {
	in := tinyInput(t)
	l := in.Lock
	dir := writeBuild(t, in)
	if _, err := FromBuild(dir, l); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, SummaryFile)); err != nil {
		t.Fatal("summary not written")
	}
	// Results of another corpus are refused.
	dir = writeBuild(t, in)
	in.Meta.TreeSHA256 = h('2')
	b, _ := json.Marshal(in.Meta)
	_ = os.WriteFile(filepath.Join(dir, corpus.MetaFile), b, 0o644)
	if _, err := FromBuild(dir, l); err == nil || !strings.Contains(err.Error(), "rerun the bench") {
		t.Fatalf("mismatched corpus: %v", err)
	}
	// A missing or unparsable versions file is an error.
	in = tinyInput(t)
	dir = writeBuild(t, in)
	_ = os.WriteFile(filepath.Join(dir, "results", run.VersionsFile), []byte("{"), 0o644)
	if _, err := FromBuild(dir, l); err == nil {
		t.Fatal("unparsable versions accepted")
	}
	_ = os.Remove(filepath.Join(dir, "results", run.VersionsFile))
	if _, err := FromBuild(dir, l); err == nil {
		t.Fatal("missing versions accepted")
	}
}

func TestSummaryNotWrittenOnLeak(t *testing.T) {
	in := tinyInput(t)
	dir := writeBuild(t, in)
	// A planted credential leaks into a normalized file: no summary.
	key := "zz" + strings.Repeat("K4", 10)
	sum := sha256.Sum256([]byte(key))
	in.Cases[0].CredentialSHA256 = hex.EncodeToString(sum[:])
	var gt bytes.Buffer
	_ = truth.WriteJSONL(&gt, in.Cases)
	_ = os.WriteFile(filepath.Join(dir, corpus.GroundTruthFile), gt.Bytes(), 0o644)
	f := filepath.Join(dir, "results", lock.Gitleaks, normalize.NormalizedFile(truth.TargetTree))
	_ = os.WriteFile(f, []byte(`{"tool":"gitleaks","target":"tree","path":"`+key+`","line":1,"commit":"","provider":"","rule":""}`+"\n"), 0o644)
	if _, err := FromBuild(dir, in.Lock); err == nil || !strings.Contains(err.Error(), "planted key") {
		t.Fatalf("leak not refused: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, SummaryFile)); err == nil {
		t.Fatal("summary written despite a leak")
	}
}

func TestUnmappedLocationsAreCountedApart(t *testing.T) {
	in := tinyInput(t)
	base := Compute(in).Results[lock.TokenHound].Overall
	in.Records[lock.TokenHound] = append(in.Records[lock.TokenHound],
		normalize.Record{Tool: lock.TokenHound, Target: truth.TargetTree, Path: "notebook/c/01/n.ipynb", Line: 2, Unmapped: true, Verified: true, Status: "live"})
	s := Compute(in)
	got := s.Results[lock.TokenHound]
	if got.Unmapped != 1 || got.Overall.TP != base.TP || got.Overall.FP != base.FP || s.PrecisionVerified.Verified != 3 {
		t.Fatalf("unmapped record changed the counts: %+v %+v", got, s.PrecisionVerified)
	}
}
