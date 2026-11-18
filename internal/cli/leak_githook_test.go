package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aiagentpro/tokenhound/internal/githook"
	"github.com/aiagentpro/tokenhound/internal/gitx/gitxtest"
)

// TestLeakGitHookOutputs is the AD-3 check of the git hook front door: every install
// and uninstall output (fresh, already installed, updated, chained, slot taken, each
// manager, not a repo, no target) and every scan the hooks run (--staged and
// --pre-push, in every terminal mode and JSON) over the full corpus hold no more of a
// key than its redacted form.
func TestLeakGitHookOutputs(t *testing.T) {
	repo := gitxtest.New(t)
	repo.Write("README", "x\n")
	base := repo.Commit("base", "A", cliDay0)
	repo.Git("update-ref", "refs/remotes/origin/main", base)
	stream, keys := leakCorpusIn(t, repo.Dir)
	tip := repo.Commit("corpus", "A", cliDay0)
	repo.Write("staged.json", stream)
	repo.Stage("staged.json")
	outputs := map[string]string{}
	add := func(label string, r result) {
		outputs[label+" stdout"] = r.stdout
		outputs[label+" stderr"] = r.stderr
	}

	d := hookDeps(t, repo.Dir)
	hooks := filepath.Join(repo.Dir, ".git", "hooks")
	for _, args := range [][]string{
		{"hook", "install", "--pre-commit", "--pre-push"},
		{"hook", "install", "--pre-commit", "--pre-push"},
		{"hook", "uninstall", "--pre-commit", "--pre-push"},
		{"hook", "uninstall", "--pre-commit"},
		{"hook", "install"},
	} {
		add(strings.Join(args, " "), runWith(t, d, args...))
	}
	writeAt(t, filepath.Join(hooks, "pre-commit"), "#!/bin/sh\nexit 0\n")
	add("install chained", runWith(t, d, "hook", "install", "--pre-commit"))
	writeAt(t, filepath.Join(hooks, "pre-commit"), "#!/bin/sh\nexit 0\n")
	add("install slot taken", runWith(t, d, "hook", "install", "--pre-commit"))
	add("uninstall restore", runWith(t, d, "hook", "uninstall", "--pre-commit"))
	writeAt(t, filepath.Join(hooks, "pre-commit"), "#!/bin/sh\n"+githook.Marker+"\n")
	add("install updated", runWith(t, d, "hook", "install", "--pre-commit"))
	for _, f := range []string{"lefthook.yml", ".pre-commit-config.yaml"} {
		writeAt(t, filepath.Join(repo.Dir, f), "#\n")
		add("manager "+f, runWith(t, d, "hook", "install", "--pre-commit", "--pre-push"))
		if err := os.Remove(filepath.Join(repo.Dir, f)); err != nil {
			t.Fatal(err)
		}
	}
	repo.Git("config", "core.hooksPath", ".husky/_")
	add("manager husky", runWith(t, d, "hook", "install", "--pre-push"))
	add("not a repo", runWith(t, hookDeps(t, t.TempDir()), "hook", "install", "--pre-commit"))

	// The scans the hooks run.
	pushLine := "refs/heads/main " + tip + " refs/heads/main " + base + "\n"
	for _, mode := range [][]string{{"--format", "json"}, nil, {"--plain"}, {"--quiet"}, {"--all"}} {
		for _, scan := range [][]string{{"--staged"}, {"--pre-push"}} {
			args := append(append([]string{"scan", repo.Dir, "--no-verify", "--include-test-keys"}, scan...), mode...)
			sd := scanDeps(t)
			sd.stdin = strings.NewReader(pushLine)
			r := runWith(t, sd, args...)
			// --quiet prints the headline alone; the other modes show redacted rows.
			if r.code != ExitOK || (mode == nil || mode[0] != "--quiet") && !strings.Contains(r.stdout, "...") {
				t.Errorf("%v: code=%d, want findings shown redacted", args, r.code)
			}
			add(strings.Join(args, " "), r)
		}
	}
	assertNoLeaks(t, "githook", outputs, keys)
}
