package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aiagentpro/tokenhound/benchmark/internal/lock"
	"github.com/aiagentpro/tokenhound/benchmark/internal/thmod"
)

// TestBuildIsGitignored: the marker-free corpus lives only under build/, which
// git ignores (internal/corpus tests that the generator refuses an unignored
// build directory).
func TestBuildIsGitignored(t *testing.T) {
	root, _ := filepath.Abs(filepath.Join("..", ".."))
	if exec.Command("git", "-C", root, "rev-parse").Run() != nil {
		t.Skip("not a git work tree")
	}
	for _, p := range []string{"build/corpus/tree/x/.env", "build/corpus/repo/a", "build/fairness/gitleaks/tree/k1.env", "build/results/x", "build/agent/claude-code/transcript.jsonl"} {
		if err := exec.Command("git", "-C", root, "check-ignore", "-q", "--no-index", p).Run(); err != nil {
			t.Errorf("%s is not gitignored", p)
		}
	}
}

// TestNoKeyOutsideBuild: no file git would commit (git ls-files, tracked and
// untracked-not-ignored) lies under build/ or matches a pinned TokenHound pattern
// that needs no keyword context, marker or not. Needs
// the pinned commit (skipped only when it is not in this clone and
// BENCH_REQUIRE_PIN is not 1).
func TestNoKeyOutsideBuild(t *testing.T) {
	l, err := lock.Load(filepath.Join("..", "..", "tools.lock"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(thmod.Cleanup)
	dir, err := thmod.FromLock(l).Dir(context.Background())
	if thmod.PinMissing(err) {
		t.Skip("pinned TokenHound commit not in this clone: " + err.Error())
	}
	if err != nil {
		t.Fatal(err)
	}
	reg, err := thmod.LoadRegistry(dir)
	if err != nil {
		t.Fatal(err)
	}
	root, files := repoFiles(t)
	for _, f := range files {
		if strings.HasPrefix(f, "build/") {
			t.Errorf("%s: git would commit a file under build/", f)
			continue
		}
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(f)))
		if err != nil {
			continue
		}
		for _, prov := range reg.Providers {
			for _, pat := range prov.Patterns {
				if pat.RequiresKeywords {
					continue
				}
				if pat.Regex.Match(data) {
					t.Errorf("%s matches %s.%s outside build/", f, prov.ID, pat.Name)
				}
			}
		}
	}
}
