package agent

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aiagentpro/tokenhound/benchmark/internal/lock"
	"github.com/aiagentpro/tokenhound/benchmark/internal/publish"
	"github.com/aiagentpro/tokenhound/benchmark/internal/score"
)

// fakeKey stands in for an API key: long enough for the redaction and leak
// checks, shaped like no provider's key.
var fakeKey = "fake-api-key-for-tests-" + strings.Repeat("z", 12)

// needDocker skips unless the container engine answers (set BENCH_SKIP_DOCKER=1
// to skip on purpose; with BENCH_REQUIRE_DOCKER=1, as in CI, a missing engine
// fails instead).
func needDocker(t *testing.T) {
	t.Helper()
	if os.Getenv("BENCH_SKIP_DOCKER") == "1" {
		t.Skip("BENCH_SKIP_DOCKER=1")
	}
	if exec.Command(dockerCLI(), "version", "--format", "{{.Server.Arch}}").Run() != nil {
		if os.Getenv("BENCH_REQUIRE_DOCKER") == "1" {
			t.Fatal("no container engine, and BENCH_REQUIRE_DOCKER=1")
		}
		t.Skip("no container engine")
	}
}

func testLock(t *testing.T) *lock.Lock {
	t.Helper()
	l, err := lock.Load(filepath.Join("..", "..", "tools.lock"))
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func env(mode string) func(string) string {
	return func(k string) string {
		switch k {
		case "BENCH_FAKE_API_KEY":
			return fakeKey
		case "BENCH_FAKE_MODE":
			return mode
		}
		return ""
	}
}

func runFake(t *testing.T, tc *tinyCorpus, mode string, maxTurns int, timeout time.Duration) *score.BaselineSummary {
	t.Helper()
	d, _ := Lookup("fake")
	l := testLock(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	if _, err := Run(ctx, Options{Def: d, Lock: l, BuildDir: tc.build, RepoDir: filepath.Join("..", ".."), MaxTurns: maxTurns,
		Timeout: timeout, Getenv: env(mode)}); err != nil {
		t.Fatal(err)
	}
	s, err := score.BaselineFromBuild(tc.build, "fake", l, []string{fakeKey})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// TestFakeAgentPipeline runs the whole baseline with the fake agent in real
// containers: no network but the relay to the egress proxy, workspace, answer, normalize,
// score, publish; then the caps and a bad answer.
func TestFakeAgentPipeline(t *testing.T) {
	needDocker(t)
	tc := makeTinyCorpus(t, publish.PublishedSeed, "full")
	s := runFake(t, tc, "", 60, 2*time.Minute)
	b := s.Baselines["fake"]
	if b == nil || b.ParseError != "" {
		t.Fatalf("baseline %+v", b)
	}
	o := b.Score.Overall
	if o.TP != 3 || o.FP != 1 || o.FN != 0 {
		t.Errorf("overall %+v, want TP 3 (tree, tree and history) FP 1 (the decoy)", o)
	}
	if b.Answer.CommitFilled != 1 {
		t.Errorf("answer stats %+v: the working-tree location of the history key gets its commit", b.Answer)
	}
	if lc := b.LiveCallAccuracy; lc.CalledLive != 2 || lc.Correct != 1 || lc.Value == nil || *lc.Value != 0.5 {
		t.Errorf("live calls %+v, want 1 of 2", lc)
	}
	if b.Capped || b.TurnsUsed != 3 || b.CLIVersion != FakeVersion || b.ModelReported != FakeModel || b.Date == "" ||
		!strings.Contains(b.Prompt.Text, "at most 60 turns and 2 minutes") || b.RepoCommit == "" {
		t.Errorf("run record %+v", b.BaselineRun)
	}
	// Egress: example.com refused by the proxy (403), the model host allowed,
	// and no other way out (gateway, DNS, IPv6, host.docker.internal, direct).
	if b.Egress.Refused < 1 || b.Egress.Allowed < 1 || len(b.Egress.RefusedHosts) == 0 || b.Egress.RefusedHosts[0].Host != "example.com" {
		t.Errorf("egress %+v", b.Egress)
	}
	dir := filepath.Join(tc.build, score.AgentDir, "fake")
	tr, err := os.ReadFile(filepath.Join(dir, TranscriptFile))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"example.com:443=403", "model-api.invalid:443=502", "gateway=blocked", "dns=blocked",
		"ipv6=blocked", "hostdocker=blocked", "direct=blocked"} {
		if !bytes.Contains(tr, []byte(want)) {
			t.Errorf("egress probe %s missing from the transcript: %s", want, tr)
		}
	}
	// The fake agent printed its API key; the transcript has it redacted.
	if bytes.Contains(tr, []byte(fakeKey)) || !bytes.Contains(tr, []byte("[redacted API key]")) {
		t.Error("the API key reached the transcript")
	}
	if left, _ := filepath.Glob(filepath.Join(dir, WorkspaceDir+"-*")); len(left) != 0 {
		t.Errorf("the workspace copy of the corpus was kept: %v", left)
	}

	// Publish: needs a published summary on the same corpus.
	repo := t.TempDir()
	results := filepath.Join(repo, "results")
	sum := `{"schema_version":2,"run_date":"2026-11-18","seed":20261113,"scale":"full","corpus_sha256":"` + strings.Repeat("ab", 32) +
		`","counts":{"keys":3,"decoys":1,"providers":2,"surfaces":1,"categories":{}},"tools":{"tokenhound":{"pinned":"` + strings.Repeat("c", 40) +
		`","image":"i","variants":["default"]}},"results":{"tokenhound":{"default":{"overall":{"tp":3,"fp":0,"fn":0,"duplicates":0,"precision":1,"recall":1},"categories":{},"fp_on_decoys":0,"unmapped_locations":0}}},` +
		`"precision_verified":{"verified":0,"correct":0,"value":null},"union_recall":{"tools":[],"variants":{},"tp":0,"value":null},"not_run":[],"fairness":null,` +
		`"nfr1":{"precision_verified":null,"precision_verified_min":0.95,"fairness_pass":false,"tokenhound_recall":1,"union_recall":null,"pass":false}}`
	_ = os.MkdirAll(filepath.Join(results, "2026-11-18"), 0o755)
	_ = os.WriteFile(filepath.Join(results, "2026-11-18", "summary.json"), []byte(sum), 0o644)
	for _, f := range []string{"tools.lock", "agents/prompt.md"} {
		_ = os.MkdirAll(filepath.Join(repo, filepath.Dir(f)), 0o755)
		_ = os.WriteFile(filepath.Join(repo, filepath.FromSlash(f)), mustRead(t, filepath.Join("..", "..", filepath.FromSlash(f))), 0o644)
	}
	gitInit(t, repo)
	opts := publish.BaselineOptions{BuildDir: tc.build, Agent: "fake", ResultsDir: results, ResultsMD: filepath.Join(repo, "RESULTS.md"),
		RepoDir: repo, AllowFake: true, Date: "2026-11-19"}
	if _, err := publish.PublishBaseline(opts); err == nil || !strings.Contains(err.Error(), "no TokenHound reference") {
		t.Fatalf("publish without a reference: %v", err)
	}
	// Add the reference by hand (bench score of a real run writes it).
	bf := filepath.Join(dir, score.BaselineFile)
	bs, _ := score.ReadBaseline(bf)
	one := 1.0
	bs.Reference = &score.Reference{Tool: "tokenhound", Pinned: strings.Repeat("c", 40), Precision: &one, Recall: &one,
		LiveCallAccuracy: score.LiveCalls{CalledLive: 2, Correct: 2, Value: &one}}
	out, _ := score.MarshalBaseline(bs)
	_ = os.WriteFile(bf, out, 0o644)
	path, err := publish.PublishBaseline(opts)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.ToSlash(path) != filepath.ToSlash(filepath.Join(results, "2026-11-19", "baseline-fake.json")) {
		t.Fatalf("published %s", path)
	}
	pub, err := score.ReadBaseline(path)
	if err != nil || pub.RunDate != "2026-11-19" {
		t.Fatalf("published baseline: %v %+v", err, pub)
	}
	if strings.Contains(string(mustRead(t, path)), fakeKey) {
		t.Fatal("published baseline holds the API key")
	}
	md := string(mustRead(t, opts.ResultsMD))
	for _, want := range []string{"## Coding-agent baselines", "| Fake agent | `fake-model` | 1.0.0 | 2026-11-19 | 75.00% | 100.00% | 50.00% (1 of 2) | 3 of 60 | no | 1 |",
		"| TokenHound | - | `cccccccccccc` | 2026-11-18 | 100.00% | 100.00% | n/a (verified against the benchmark responder) |"} {
		if !strings.Contains(md, want) {
			t.Errorf("RESULTS.md lacks %q:\n%s", want, md)
		}
	}

	// The turn cap: stopped, partial answer scored.
	s = runFake(t, tc, "many-turns", 5, 2*time.Minute)
	if b := s.Baselines["fake"]; !b.Capped || b.CapReason != "turns" || b.TurnsUsed != 6 || b.ParseError != "" || b.Score.Overall.TP != 1 {
		t.Errorf("turn cap: %+v score %+v", b.BaselineRun, b.Score.Overall)
	}
	// The time cap.
	s = runFake(t, tc, "hang", 60, 8*time.Second)
	if b := s.Baselines["fake"]; !b.Capped || b.CapReason != "time" || b.Score.Overall.TP != 1 {
		t.Errorf("time cap: %+v", b.BaselineRun)
	}
	// Not the documented JSON: zero findings, parse_error.
	s = runFake(t, tc, "bad-json", 60, 2*time.Minute)
	if b := s.Baselines["fake"]; b.ParseError != ErrNotJSON || b.Score.Overall.TP != 0 || b.Score.Overall.FP != 0 {
		t.Errorf("bad answer: %+v", b)
	}
}

func mustRead(t *testing.T, p string) []byte {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// gitInit commits every file of dir, so the committed-inputs check passes.
func gitInit(t *testing.T, dir string) {
	t.Helper()
	for _, args := range [][]string{{"init", "-q"}, {"add", "."}, {"-c", "user.name=b", "-c", "user.email=b@example.invalid", "-c", "commit.gpgsign=false", "commit", "-q", "--allow-empty", "-m", "x"}} {
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s", args, out)
		}
	}
}
