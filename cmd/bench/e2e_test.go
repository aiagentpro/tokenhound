package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/aiagentpro/agent-leak-benchmark/internal/score"
	"github.com/aiagentpro/agent-leak-benchmark/internal/truth"
)

// TestEndToEndSmall runs the whole bench on a small corpus with the pinned
// TokenHound module and the pinned containers. It needs Docker, Go module access
// to TokenHound (GOPRIVATE and credentials while it is private) and the network
// for the TokenHound build and image pulls, so it runs only with BENCH_E2E=1.
func TestEndToEndSmall(t *testing.T) {
	if os.Getenv("BENCH_E2E") != "1" {
		t.Skip("set BENCH_E2E=1 to run the end-to-end bench (needs Docker)")
	}
	root, _ := filepath.Abs(filepath.Join("..", ".."))
	build := t.TempDir()
	common := []string{"--build", build, "--lock", filepath.Join(root, "tools.lock"), "--templates", filepath.Join(root, "templates")}
	rules := filepath.Join(root, "fairness", "rules.json")
	steps := [][]string{
		append([]string{"corpus", "--seed", "7", "--scale", "small"}, common...),
		append([]string{"run"}, common...),
		append([]string{"normalize", "--rules", rules}, common...),
		append([]string{"fairness", "--rules", rules}, common...),
		append([]string{"score"}, common...),
	}
	for _, s := range steps {
		var out, errb bytes.Buffer
		if c := mainCode(context.Background(), s, &out, &errb); c != 0 {
			t.Fatalf("bench %s: exit %d: %s%s", s[0], c, out.String(), errb.String())
		}
	}
	data, err := os.ReadFile(filepath.Join(build, "summary.json"))
	if err != nil {
		t.Fatal(err)
	}
	var s struct {
		Seed    uint64 `json:"seed"`
		Results map[string]struct {
			Overall struct {
				TP     int      `json:"tp"`
				Recall *float64 `json:"recall"`
			} `json:"overall"`
		} `json:"results"`
		Fairness struct{ Pass bool }  `json:"fairness"`
		NFR1     struct{ Pass *bool } `json:"nfr1"`
	}
	if err := json.Unmarshal(data, &s); err != nil {
		t.Fatal(err)
	}
	if s.Seed != 7 || len(s.Results) != 3 || s.NFR1.Pass == nil || !s.Fairness.Pass {
		t.Fatalf("summary %s", data)
	}
	// Real normalization and scoring: TokenHound finds every planted key (the
	// corpus is built from its registry) and each competitor finds some.
	if r := s.Results["tokenhound"].Overall.Recall; r == nil || *r != 1 {
		t.Errorf("tokenhound recall %v, want 1", r)
	}
	for _, tool := range []string{"gitleaks", "trufflehog"} {
		if s.Results[tool].Overall.TP == 0 {
			t.Errorf("%s has no TP: normalization or matching is broken", tool)
		}
	}
	// The normalized outputs and the summary hold no planted key.
	files, _ := filepath.Glob(filepath.Join(build, "results", "*", "normalized*"))
	if len(files) != 6 {
		t.Fatalf("normalized outputs: %v", files)
	}
	cases, err := truth.ReadJSONL(filepath.Join(build, "ground_truth.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if err := score.LeakCheck(append(files, filepath.Join(build, "summary.json")), score.PlantedHashes(cases)); err != nil {
		t.Fatal(err)
	}
}
