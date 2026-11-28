package cli

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aiagentpro/tokenhound/internal/githook"
	"github.com/aiagentpro/tokenhound/internal/gitx/gitxtest"
)

const zeroSHA40 = "0000000000000000000000000000000000000000"

// hookDeps returns scan deps whose working directory is dir.
func hookDeps(t *testing.T, dir string) deps {
	t.Helper()
	d := scanDeps(t)
	d.getwd = func() (string, error) { return dir, nil }
	return d
}

func TestHookInstallUninstallCLI(t *testing.T) {
	repo := gitxtest.New(t)
	repo.Write("a.txt", "a\n")
	repo.Commit("one", "A", cliDay0)
	d := hookDeps(t, repo.Dir)
	// The tokenhound that runs the install is recorded in the script.
	exe := filepath.Join(t.TempDir(), "bin", "tokenhound")
	writeAt(t, exe, "#!/bin/sh\n")
	d.executable = func() (string, error) { return exe, nil }
	d.lookPath = func(string) []string { return nil }
	hook := filepath.Join(repo.Dir, ".git", "hooks", "pre-commit")

	r := runWith(t, d, "hook", "install", "--pre-commit")
	want := "Wrote .git/hooks/pre-commit: runs tokenhound scan --staged before each commit.\n" +
		"Undo: tokenhound hook uninstall --pre-commit\n"
	if r.code != ExitOK || r.stdout != want || r.stderr != "" {
		t.Fatalf("install: code=%d stdout=%q stderr=%q", r.code, r.stdout, r.stderr)
	}
	data, err := os.ReadFile(hook)
	// The script records the program with forward slashes (C:/... under Git Bash).
	if err != nil || string(data) != string(githook.ScriptFor(githook.PreCommit, filepath.ToSlash(exe))) {
		t.Fatalf("hook = %q %v", data, err)
	}
	r = runWith(t, d, "hook", "install", "--pre-commit")
	if r.code != ExitOK || r.stdout != "Already installed: .git/hooks/pre-commit runs tokenhound scan --staged.\n" {
		t.Errorf("reinstall: code=%d stdout=%q", r.code, r.stdout)
	}
	// Both targets, in order, one Undo line each.
	r = runWith(t, d, "hook", "install", "--pre-push", "--pre-commit")
	if r.code != ExitOK || strings.Count(r.stdout, "Undo: ") != 1 || !strings.HasPrefix(r.stdout, "Already installed") ||
		!strings.HasSuffix(r.stdout, "Undo: tokenhound hook uninstall --pre-push\n") {
		t.Errorf("both: code=%d stdout=%q", r.code, r.stdout)
	}
	r = runWith(t, d, "hook", "uninstall", "--pre-commit", "--pre-push")
	want = "Removed .git/hooks/pre-commit: tokenhound no longer runs before each commit.\n" +
		"Removed .git/hooks/pre-push: tokenhound no longer runs before each push.\n"
	if r.code != ExitOK || r.stdout != want {
		t.Errorf("uninstall: code=%d stdout=%q", r.code, r.stdout)
	}
	r = runWith(t, d, "hook", "uninstall", "--pre-commit")
	if r.code != ExitOK || r.stdout != "Not installed: no TokenHound hook at .git/hooks/pre-commit.\n" {
		t.Errorf("uninstall twice: code=%d stdout=%q", r.code, r.stdout)
	}

	// A chained slot that is taken: exit 2, one line, nothing changed.
	writeAt(t, hook, "#!/bin/sh\nexit 0\n")
	writeAt(t, hook+githook.ChainedSuffix, "#!/bin/sh\nexit 1\n")
	r = runWith(t, d, "hook", "install", "--pre-commit")
	if r.code != ExitUsage || r.stdout != "" || strings.Count(r.stderr, "\n") != 1 || !strings.HasPrefix(r.stderr, "Cannot chain .git/hooks/pre-commit:") {
		t.Errorf("slot taken: code=%d stdout=%q stderr=%q", r.code, r.stdout, r.stderr)
	}

	// A manager: nothing written, the snippet printed, exit 0.
	repo.Git("config", "core.hooksPath", ".husky/_")
	before, _ := os.ReadDir(filepath.Join(repo.Dir, ".git", "hooks"))
	r = runWith(t, d, "hook", "install", "--pre-push")
	if r.code != ExitOK || r.stdout != "Husky manages this repo's git hooks. Add this line to .husky/pre-push:\ntokenhound scan --pre-push\n" {
		t.Errorf("husky: code=%d stdout=%q", r.code, r.stdout)
	}
	if after, _ := os.ReadDir(filepath.Join(repo.Dir, ".git", "hooks")); len(after) != len(before) {
		t.Error("hooks dir written under a manager")
	}
}

func TestHookInstallErrors(t *testing.T) {
	plain := t.TempDir()
	tests := []struct {
		name string
		dir  string
		env  string // PATH override
		args []string
		want string
	}{
		{"not a repo", plain, "", []string{"hook", "install", "--pre-commit"}, "Not in a git repo: no git hook installed.\n"},
		{"not a repo uninstall", plain, "", []string{"hook", "uninstall", "--pre-push"}, "Not in a git repo: no git hook installed.\n"},
		{"no git", plain, "empty", []string{"hook", "install", "--pre-commit"}, "git not found: install git to install a git hook\n"},
		{"no target", plain, "", []string{"hook", "install"}, "Error: choose a hook: --pre-commit, --pre-push or --claude-code\nUsage: tokenhound hook install --pre-commit|--pre-push|--claude-code [flags]\n"},
		{"extra arg", plain, "", []string{"hook", "uninstall", "x"}, "Error: unknown command \"x\" for \"tokenhound hook uninstall\"\nUsage: tokenhound hook uninstall --pre-commit|--pre-push|--claude-code [flags]\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.env == "empty" {
				t.Setenv("PATH", t.TempDir())
			}
			r := runWith(t, hookDeps(t, tt.dir), tt.args...)
			if r.code != ExitUsage || r.stderr != tt.want || r.stdout != "" {
				t.Errorf("code=%d stdout=%q stderr=%q, want %q", r.code, r.stdout, r.stderr, tt.want)
			}
		})
	}
	// A broken tokenhound.yaml does not stop the hook commands (no config is read).
	repo := gitxtest.New(t)
	repo.Write("tokenhound.yaml", "bogus: [\n")
	t.Chdir(repo.Dir)
	if r := runWith(t, hookDeps(t, repo.Dir), "hook", "install", "--pre-commit"); r.code != ExitOK {
		t.Errorf("broken config: code=%d stderr=%q", r.code, r.stderr)
	}
}

// pushRepo is a repository with three commits, each adding one key file, and a
// remote-tracking ref at the first.
type pushRepo struct {
	repo       *gitxtest.Repo
	c1, c2, c3 string
}

func newPushRepo(t *testing.T) pushRepo {
	t.Helper()
	repo := gitxtest.New(t)
	repo.Write("one.env", "K="+cliKey(t, "openai", 41)+"\n")
	c1 := repo.Commit("one", "A", cliDay0)
	repo.Write("two.env", "K="+cliKey(t, "anthropic", 42)+"\n")
	c2 := repo.Commit("two", "A", cliDay0.Add(time.Hour))
	repo.Write("three.env", "K="+cliKey(t, "groq", 43)+"\n")
	c3 := repo.Commit("three", "A", cliDay0.Add(2*time.Hour))
	repo.Git("update-ref", "refs/remotes/origin/main", c1)
	return pushRepo{repo: repo, c1: c1, c2: c2, c3: c3}
}

// prePush runs scan --pre-push in the repo with stdin and env.
func (p pushRepo) prePush(t *testing.T, stdin string, env map[string]string, extra ...string) result {
	t.Helper()
	d := withEnv(scanDeps(t), env)
	d.stdin = strings.NewReader(stdin)
	args := append([]string{"scan", p.repo.Dir, "--pre-push", "--no-verify", "--include-test-keys", "--format", "json"}, extra...)
	return runWith(t, d, args...)
}

// paths returns the location paths of a JSON report, sorted (one per location).
func reportPaths(t *testing.T, stdout string) []string {
	t.Helper()
	var out []string
	for _, f := range decodeReport(t, stdout).Findings {
		for _, l := range f.Locations {
			out = append(out, l.Path)
		}
	}
	slices.Sort(out)
	return out
}

func TestScanPrePush(t *testing.T) {
	p := newPushRepo(t)
	line := func(local, remote string) string {
		return "refs/heads/main " + local + " refs/heads/main " + remote + "\n"
	}
	unknown := strings.Repeat("ab", 20)
	tests := []struct {
		name  string
		stdin string
		env   map[string]string
		want  []string // nil: no output at all
	}{
		{"update", line(p.c3, p.c2), nil, []string{"three.env"}},
		{"update two commits", line(p.c3, p.c1), nil, []string{"three.env", "two.env"}},
		{"new branch", line(p.c3, zeroSHA40), nil, []string{"three.env", "two.env"}},
		{"unknown remote sha", line(p.c2, unknown), nil, []string{"two.env"}},
		{"overlap", line(p.c3, p.c1) + "refs/heads/x " + p.c2 + " refs/heads/x " + zeroSHA40 + "\n", nil, []string{"three.env", "two.env"}},
		{"crlf and blank lines", "\r\n" + strings.TrimSuffix(line(p.c3, p.c2), "\n") + "\r\n\n", nil, []string{"three.env"}},
		{"pre-commit env", "garbage\n", map[string]string{envPreCommitFrom: p.c1, envPreCommitTo: p.c2}, []string{"two.env"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := p.prePush(t, tt.stdin, tt.env)
			if r.code != ExitOK {
				t.Fatalf("code=%d stderr=%q", r.code, r.stderr)
			}
			if got := reportPaths(t, r.stdout); !slices.Equal(got, tt.want) {
				t.Errorf("locations = %v, want %v", got, tt.want)
			}
		})
	}
	// Nothing pushed: no output, exit 0.
	for name, stdin := range map[string]string{
		"empty":  "",
		"delete": "(delete) " + zeroSHA40 + " refs/heads/old " + p.c1 + "\n",
	} {
		if r := p.prePush(t, stdin, nil); r.code != ExitOK || r.stdout != "" || r.stderr != "" {
			t.Errorf("%s: code=%d stdout=%q stderr=%q", name, r.code, r.stdout, r.stderr)
		}
	}
	// A live finding fails the push (exit 1) with the default fail_on.
	d := withEnv(scanDeps(t), nil)
	d.stdin = strings.NewReader(line(p.c3, p.c2))
	if r := runWith(t, d, "scan", p.repo.Dir, "--pre-push", "--include-test-keys", "--fail-on-status", "not-verified", "--no-verify"); r.code != ExitFindings {
		t.Errorf("finding: code=%d stderr=%q", r.code, r.stderr)
	}
}

func TestScanPrePushErrors(t *testing.T) {
	p := newPushRepo(t)
	const usage = "Usage: tokenhound scan [path|-] [flags]\n"
	badLine := "Error: --pre-push: each input line must be <local ref> <local sha> <remote ref> <remote sha>\n" + usage
	unknown := strings.Repeat("cd", 20)
	tests := []struct {
		name  string
		stdin string
		env   map[string]string
		extra []string
		want  string
	}{
		{"three fields", "refs/heads/main " + p.c2 + " refs/heads/main\n", nil, nil, badLine},
		{"five fields", "a " + p.c2 + " b " + p.c1 + " x\n", nil, nil, badLine},
		{"short sha", "a " + p.c2[:12] + " b " + p.c1 + "\n", nil, nil, badLine},
		{"not hex", "a " + strings.Repeat("z", 40) + " b " + p.c1 + "\n", nil, nil, badLine},
		{"double space", "a  " + p.c2 + " b " + p.c1 + "\n", nil, nil, badLine},
		{"unknown local", "a " + unknown + " b " + p.c1 + "\n", nil, nil,
			"Error: --pre-push: a pushed commit is not in this repository\n" + usage},
		{"unknown both", "a " + unknown + " b " + strings.Repeat("ef", 20) + "\n", nil, nil,
			"Error: --pre-push: a pushed commit is not in this repository\n" + usage},
		{"env bad ref", "", map[string]string{envPreCommitFrom: "nope", envPreCommitTo: p.c2}, nil,
			"Error: --pre-push: PRE_COMMIT_FROM_REF or PRE_COMMIT_TO_REF is not a commit in this repository\n" + usage},
		{"env half", "", map[string]string{envPreCommitTo: p.c2}, nil,
			"Error: --pre-push: set both PRE_COMMIT_FROM_REF and PRE_COMMIT_TO_REF, or neither\n" + usage},
	}
	combo := "Error: --pre-push reads the pushed ranges itself: drop --staged, --history, --since and -\n" + usage
	for _, extra := range [][]string{{"--staged"}, {"--history"}, {"--since", "main"}} {
		tests = append(tests, struct {
			name  string
			stdin string
			env   map[string]string
			extra []string
			want  string
		}{"with " + extra[0], "", nil, extra, combo})
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := p.prePush(t, tt.stdin, tt.env, tt.extra...)
			if r.code != ExitUsage || r.stderr != tt.want || r.stdout != "" {
				t.Errorf("code=%d stdout=%q stderr=%q, want %q", r.code, r.stdout, r.stderr, tt.want)
			}
		})
	}
	// Standard input as the path.
	d := scanDeps(t)
	if r := runWith(t, d, "scan", "-", "--pre-push"); r.code != ExitUsage || r.stderr != combo {
		t.Errorf("scan - --pre-push: code=%d stderr=%q", r.code, r.stderr)
	}
	// The bare command does not take --pre-push.
	if r := runWith(t, d, "--pre-push"); r.code != ExitUsage || !strings.Contains(r.stderr, "--pre-push applies to tokenhound scan") {
		t.Errorf("bare --pre-push: code=%d stderr=%q", r.code, r.stderr)
	}
	// baseline and fix report an empty push.
	d.stdin = strings.NewReader("")
	if r := runWith(t, d, "baseline", p.repo.Dir, "--pre-push"); r.code != ExitUsage || !strings.Contains(r.stderr, "--pre-push found no pushed commits") {
		t.Errorf("baseline: code=%d stderr=%q", r.code, r.stderr)
	}
}

// TestScanStagedOnly: --staged reads only the index, so a key elsewhere in the
// working tree does not block a commit.
func TestScanStagedOnly(t *testing.T) {
	repo := gitxtest.New(t)
	repo.Write("old.env", "K="+cliKey(t, "openai", 51)+"\n")
	repo.Commit("old key", "A", cliDay0)
	repo.Write("untracked.env", "K="+cliKey(t, "groq", 52)+"\n")
	r := runWith(t, scanDeps(t), "scan", repo.Dir, "--staged", "--no-verify", "--include-test-keys", "--format", "json")
	if got := reportPaths(t, r.stdout); r.code != ExitOK || len(got) != 0 {
		t.Errorf("nothing staged: code=%d locations=%v", r.code, got)
	}
	repo.Write("new.env", "K="+cliKey(t, "anthropic", 53)+"\n")
	repo.Stage("new.env")
	r = runWith(t, scanDeps(t), "scan", repo.Dir, "--staged", "--no-verify", "--include-test-keys", "--format", "json")
	if got := reportPaths(t, r.stdout); !slices.Equal(got, []string{"new.env"}) {
		t.Errorf("staged: locations=%v", got)
	}
	// The plain scan still reads the working tree.
	r = runWith(t, scanDeps(t), "scan", repo.Dir, "--no-verify", "--include-test-keys", "--format", "json")
	if got := reportPaths(t, r.stdout); len(got) != 3 {
		t.Errorf("plain: locations=%v", got)
	}
}
