package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/aiagentpro/agent-leak-benchmark/internal/publish"
)

// TestResultsMDIsGenerated: the committed RESULTS.md is exactly what bench
// publish renders from the newest committed summary, so neither is edited by
// hand.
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
	want := publish.Render(s, filepath.ToSlash(rel))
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
