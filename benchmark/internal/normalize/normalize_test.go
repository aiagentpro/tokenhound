package normalize

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aiagentpro/agent-leak-benchmark/internal/lock"
	"github.com/aiagentpro/agent-leak-benchmark/internal/truth"
)

// secret is a stand-in for a secret value; it must never reach a record. It is
// built at test time so the source holds no secret-like literal.
var secret = strings.Repeat("FAKE", 2) + "-stand-in"

func providerOf(tool, rule string) string {
	if rule == "openai-api-key" || rule == "OpenAI" {
		return "openai"
	}
	return ""
}

func noSecret(t *testing.T, recs []Record) {
	t.Helper()
	b, _ := json.Marshal(recs)
	if strings.Contains(string(b), secret) || strings.Contains(string(b), "FAKEFAKE") {
		t.Fatalf("a record carries a secret field: %s", b)
	}
}

func TestGitleaks(t *testing.T) {
	raw := `[{"RuleID":"openai-api-key","File":"/work/corpus/tree/repo-file/x/01/a.py","StartLine":3,"EndLine":3,
	"Commit":"","Secret":"` + secret + `","Match":"key=` + secret + `"},
	{"RuleID":"kubernetes-secret-yaml","File":"/work/corpus/tree/encoded/k.yaml","StartLine":2,"EndLine":9,"Secret":"` + secret + `"}]`
	recs, err := Gitleaks([]byte(raw), truth.TargetTree, "/work/corpus/tree", providerOf)
	if err != nil {
		t.Fatal(err)
	}
	noSecret(t, recs)
	if recs[0].Path != "repo-file/x/01/a.py" || recs[0].Line != 3 || recs[0].Provider != "openai" || recs[0].EndLine != 0 {
		t.Errorf("record %+v", recs[0])
	}
	if recs[1].EndLine != 9 || recs[1].Provider != "" {
		t.Errorf("multi-line record %+v", recs[1])
	}
	git := `[{"RuleID":"openai-api-key","File":"svc-01/a.yaml","StartLine":4,"Commit":"` + strings.Repeat("a", 40) + `","Secret":"` + secret + `"}]`
	recs, _ = Gitleaks([]byte(git), truth.TargetRepo, "/work/corpus/repo", providerOf)
	if recs[0].Commit != strings.Repeat("a", 40) || recs[0].Path != "svc-01/a.yaml" {
		t.Errorf("git record %+v", recs[0])
	}
	if recs, err := Gitleaks([]byte("  "), truth.TargetTree, "/work", providerOf); err != nil || len(recs) != 0 {
		t.Error("empty report")
	}
	if _, err := Gitleaks([]byte("{"), truth.TargetTree, "/work", providerOf); err == nil {
		t.Error("bad report accepted")
	}
}

func TestTruffleHog(t *testing.T) {
	raw := `{"level":"info-0","msg":"running source"}
{"SourceMetadata":{"Data":{"Filesystem":{"file":"/work/corpus/tree/a/b.env","line":2}}},"DetectorName":"OpenAI","Raw":"` + secret + `","RawV2":"` + secret + `","Redacted":"` + secret + `","SecretParts":{"key":"` + secret + `"},"ExtraData":{"x":"` + secret + `"}}
{"SourceMetadata":{"Data":{"Git":{"file":"svc/a.sh","line":5,"commit":"` + strings.Repeat("b", 40) + `"}}},"DetectorName":"Groq","Raw":"` + secret + `"}
`
	recs, err := TruffleHog([]byte(raw), truth.TargetTree, "/work/corpus/tree", providerOf)
	if err != nil {
		t.Fatal(err)
	}
	noSecret(t, recs)
	if len(recs) != 2 || recs[0].Path != "a/b.env" || recs[0].Line != 2 || recs[0].Provider != "openai" {
		t.Fatalf("records %+v", recs)
	}
	if recs[1].Commit != "" {
		t.Error("tree target keeps no commit")
	}
}

func TestTokenHoundRepoKeepsHistoryOnly(t *testing.T) {
	raw := `{"findings":[{"provider":"openai","detector":"openai.project-key","redacted":"` + secret + `","status":"live","verified":true,
	"locations":[{"kind":"commit","path":"svc-01/a.yaml","line":4,"commit":"` + strings.Repeat("c", 40) + `"},
	{"kind":"file","path":"svc-01/a.yaml","line":4}]}]}`
	recs, err := TokenHound([]byte(raw), truth.TargetRepo, "/work/corpus/repo", "")
	if err != nil {
		t.Fatal(err)
	}
	noSecret(t, recs)
	if len(recs) != 1 || recs[0].Commit == "" || !recs[0].Verified || recs[0].Status != "live" || recs[0].Rule != "openai.project-key" {
		t.Fatalf("records %+v", recs)
	}
}

func TestTokenHoundNotebookLine(t *testing.T) {
	dir := t.TempDir()
	nb := `{
 "cells": [
  {"cell_type": "markdown", "source": ["# t\n"]},
  {
   "cell_type": "code",
   "source": [
    "import os\n",
    "k = 1\n",
    "print(k)\n"
   ]
  }
 ]
}
`
	if err := os.MkdirAll(filepath.Join(dir, "nb"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "nb", "a.ipynb"), []byte(nb), 0o644); err != nil {
		t.Fatal(err)
	}
	raw := `{"findings":[{"provider":"openai","detector":"openai.user-key","status":"unknown","verified":false,
	"locations":[{"kind":"notebook","path":"nb/a.ipynb","line":2,"cell":2}]}]}`
	recs, err := TokenHound([]byte(raw), truth.TargetTree, "/work/corpus/tree", dir)
	if err != nil {
		t.Fatal(err)
	}
	if recs[0].Line != 8 {
		t.Fatalf("notebook cell 2 line 2 mapped to raw line %d, want 8", recs[0].Line)
	}
	if l, ok := NotebookLine([]byte(nb), 1, 1); !ok || l != 3 {
		t.Errorf("cell 1 line 1 -> %d %t", l, ok)
	}
	if _, ok := NotebookLine([]byte(nb), 3, 1); ok {
		t.Error("cell 3 does not exist")
	}
	// An unmappable cell is flagged, not silently kept at its cell line.
	raw = `{"findings":[{"provider":"openai","detector":"openai.user-key","status":"unknown","verified":false,
	"locations":[{"kind":"notebook","path":"nb/a.ipynb","line":9,"cell":7}]}]}`
	recs, err = TokenHound([]byte(raw), truth.TargetTree, "/work/corpus/tree", dir)
	if err != nil || !recs[0].Unmapped {
		t.Fatalf("unmapped cell: %v %+v", err, recs)
	}
	// An unreadable notebook is an error.
	raw = strings.Replace(raw, "nb/a.ipynb", "nb/missing.ipynb", 1)
	if _, err := TokenHound([]byte(raw), truth.TargetTree, "/work/corpus/tree", dir); err == nil {
		t.Fatal("unreadable notebook accepted")
	}
}

func TestDedupe(t *testing.T) {
	recs := Dedupe([]Record{
		{Tool: lock.TruffleHog, Path: "b", Line: 1, Rule: "X"},
		{Tool: lock.TruffleHog, Path: "a", Line: 1, Rule: "X"},
		{Tool: lock.TruffleHog, Path: "a", Line: 1, Rule: "X"},
	})
	if len(recs) != 2 || recs[0].Path != "a" {
		t.Fatalf("dedupe %+v", recs)
	}
}

func TestWriteRead(t *testing.T) {
	f := filepath.Join(t.TempDir(), "n.jsonl")
	in := []Record{{Tool: lock.Gitleaks, Target: truth.TargetTree, Path: "a", Line: 1}}
	if err := Write(f, in); err != nil {
		t.Fatal(err)
	}
	out, err := Read(f)
	if err != nil || len(out) != 1 || out[0] != in[0] {
		t.Fatalf("round trip %v %+v", err, out)
	}
}

// TestRunTagsTheVariant: a tuned run is read from its own results directory and
// its records carry the variant.
func TestRunTagsTheVariant(t *testing.T) {
	build := t.TempDir()
	dir := filepath.Join(build, "results", "gitleaks-tuned")
	_ = os.MkdirAll(dir, 0o755)
	raw := `[{"RuleID":"openai-api-key","File":"/work/corpus/tree/a/b.env","StartLine":3,"EndLine":3,"Commit":""}]`
	_ = os.WriteFile(filepath.Join(dir, RawFile("gitleaks", "tree")), []byte(raw), 0o644)
	recs, err := Run(build, lock.RunID{Tool: lock.Gitleaks, Variant: lock.Tuned}, "tree", func(string, string) string { return "openai" })
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 1 || recs[0].Variant != lock.Tuned || recs[0].Path != "a/b.env" || recs[0].Tool != lock.Gitleaks {
		t.Fatalf("records %+v", recs)
	}
	if _, err := Run(build, lock.RunID{Tool: lock.TruffleHog, Variant: lock.Tuned}, "tree", nil); err == nil || !strings.Contains(err.Error(), "trufflehog-tuned") {
		t.Fatalf("missing raw output: %v", err)
	}
}
