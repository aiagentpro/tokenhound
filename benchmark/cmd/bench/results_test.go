package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/aiagentpro/tokenhound/benchmark/internal/publish"
)

// TestResultsMDIsGenerated: the committed RESULTS.md is exactly what bench
// publish (and bench publish-baseline) renders from the newest committed summary
// and the newest published coding-agent baselines on its corpus, so neither is
// edited by hand.
func TestResultsMDIsGenerated(t *testing.T) {
	root := filepath.Join("..", "..")
	path, err := publish.Newest(filepath.Join(root, publish.ResultsDir))
	if err != nil {
		t.Fatal(err)
	}
	s, err := publish.ReadSummary(path)
	if err != nil {
		t.Fatal(err)
	}
	if s.RunDate == "" || filepath.Base(filepath.Dir(path)) != s.RunDate {
		t.Fatalf("%s: run_date %q does not match its directory", path, s.RunDate)
	}
	rel, _ := filepath.Rel(root, path)
	bls, err := publish.NewestBaselines(filepath.Join(root, publish.ResultsDir), s.CorpusSHA256)
	if err != nil {
		t.Fatal(err)
	}
	want := publish.RenderPage(s, filepath.ToSlash(rel), bls)
	// BENCH_UPDATE_RESULTS_MD=1 rewrites RESULTS.md from the committed files only
	// (for a change of the page layout; numbers come from make publish).
	if os.Getenv("BENCH_UPDATE_RESULTS_MD") == "1" {
		if err := os.WriteFile(filepath.Join(root, publish.ResultsMD), want, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got, err := os.ReadFile(filepath.Join(root, publish.ResultsMD))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("RESULTS.md differs from what %s renders; rerun make publish (or go run ./cmd/bench publish on the same build)", filepath.ToSlash(rel))
	}
	dated, err := os.ReadFile(filepath.Join(filepath.Dir(path), publish.ResultsMD))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(dated, publish.RenderAt(s, filepath.ToSlash(rel), "../../")) {
		t.Fatalf("%s/RESULTS.md differs from what %s renders; rerun make publish", filepath.ToSlash(filepath.Dir(rel)), filepath.ToSlash(rel))
	}
}
