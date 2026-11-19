package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func code(t *testing.T, args ...string) (int, string) {
	t.Helper()
	var out, errb bytes.Buffer
	c := mainCode(context.Background(), args, &out, &errb)
	return c, out.String() + errb.String()
}

func TestExitCodes(t *testing.T) {
	root := filepath.Join("..", "..")
	lockPath := filepath.Join(root, "tools.lock")
	tpls := filepath.Join(root, "templates")
	build := t.TempDir()
	cases := []struct {
		name string
		args []string
		want int
		msg  string
	}{
		{"no command", nil, 2, "usage"},
		{"unknown command", []string{"bake"}, 2, "usage"},
		{"help", []string{"help"}, 0, "usage"},
		{"missing seed", []string{"corpus", "--build", build, "--lock", lockPath, "--templates", tpls}, 2, "--seed"},
		{"bad seed", []string{"corpus", "--seed", "-4", "--build", build, "--lock", lockPath, "--templates", tpls}, 2, "--seed"},
		{"stray argument", []string{"score", "extra"}, 2, "unexpected argument"},
		{"bad lock", []string{"score", "--lock", filepath.Join(build, "none.lock")}, 2, "tools.lock"},
		{"no corpus", []string{"score", "--build", build, "--lock", lockPath}, 1, "make corpus"},
	}
	for _, c := range cases {
		got, out := code(t, c.args...)
		if got != c.want || !strings.Contains(out, c.msg) {
			t.Errorf("%s: exit %d (want %d), output %q", c.name, got, c.want, out)
		}
	}
}

func TestBadTemplateExitsTwo(t *testing.T) {
	tpls := t.TempDir()
	for _, cat := range []string{"agent-surface", "repo-file", "git-history", "encoded", "notebook"} {
		if err := os.MkdirAll(filepath.Join(tpls, cat, "g"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(tpls, cat, "g", "f.txt"), []byte("x={{password}}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got, out := code(t, "corpus", "--seed", "1", "--build", t.TempDir(), "--templates", tpls,
		"--lock", filepath.Join("..", "..", "tools.lock"))
	if got != 2 || !strings.Contains(out, "bad template") {
		t.Fatalf("exit %d: %s", got, out)
	}
}

// TestCompareExitCodes: a summary that differs from the published one exits 1
// naming the first differing field; missing inputs exit 2.
func TestCompareExitCodes(t *testing.T) {
	build, res := t.TempDir(), t.TempDir()
	pub := `{"schema_version":2,"run_date":"2026-11-18","seed":20261113,"scale":"full","corpus_sha256":"aa","results":{"gitleaks":{"default":{"overall":{"tp":5}}}}}`
	_ = os.MkdirAll(filepath.Join(res, "2026-11-18"), 0o755)
	_ = os.WriteFile(filepath.Join(res, "2026-11-18", "summary.json"), []byte(pub), 0o644)
	if got, out := code(t, "compare", "--build", build, "--results", res); got != 2 || !strings.Contains(out, "run the bench first") {
		t.Fatalf("no summary: exit %d %s", got, out)
	}
	same := `{"schema_version":2,"seed":20261113,"scale":"full","corpus_sha256":"aa","results":{"gitleaks":{"default":{"overall":{"tp":5}}}}}`
	_ = os.WriteFile(filepath.Join(build, "summary.json"), []byte(same), 0o644)
	if got, out := code(t, "compare", "--build", build, "--results", res); got != 0 || !strings.Contains(out, "reproduces") {
		t.Fatalf("same: exit %d %s", got, out)
	}
	_ = os.WriteFile(filepath.Join(build, "summary.json"), []byte(strings.Replace(same, `"tp":5`, `"tp":6`, 1)), 0o644)
	if got, out := code(t, "compare", "--build", build, "--results", res); got != 1 || !strings.Contains(out, "results.gitleaks.default.overall.tp differs: published 5, this run 6") {
		t.Fatalf("differs: exit %d %s", got, out)
	}
	if got, out := code(t, "published", "--results", t.TempDir()); got != 2 || !strings.Contains(out, "nothing is published yet") {
		t.Fatalf("nothing published: exit %d %s", got, out)
	}
	if got, out := code(t, "published", "--results", res); got != 0 || !strings.Contains(out, "2026-11-18/summary.json") {
		t.Fatalf("published path: exit %d %s", got, out)
	}
}
