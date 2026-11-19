// Package githook_test is the end-to-end suite of the git hooks: real git, the built
// tokenhound binary behind a shim on PATH, and live verification against a loopback
// server through a strict proxy (configured through TOKENHOUND_NETWORK_* env).
package githook_test

import (
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/aiagentpro/tokenhound/internal/githook"
	"github.com/aiagentpro/tokenhound/internal/gitx/gitxtest"
	"github.com/aiagentpro/tokenhound/internal/netx/netxtest"
	"github.com/aiagentpro/tokenhound/internal/registry"
	"github.com/aiagentpro/tokenhound/tools/testkeys/keygen"
	"github.com/aiagentpro/tokenhound/tools/testkeys/leakcheck"
)

var day0 = time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)

// env is the shared end-to-end environment.
type env struct {
	bin     string // the built binary
	shimDir string // holds the tokenhound shim
	sh      string
	keys    []string
	outputs map[string]string // every hook and install output, for the leak check
}

func (e *env) key(t *testing.T, id string, seed uint64) string {
	t.Helper()
	reg, _, err := registry.Default()
	if err != nil {
		t.Fatal(err)
	}
	k, err := keygen.Key(reg, id, seed)
	if err != nil {
		t.Fatal(err)
	}
	e.keys = append(e.keys, k)
	return k
}

func (e *env) record(label string, r gitxtest.Result) {
	e.outputs[label+" stdout"] = r.Stdout
	e.outputs[label+" stderr"] = r.Stderr
}

// setup builds the binary, writes the shim, starts the verification server and
// points PATH and the TOKENHOUND_NETWORK_* env at them.
func setup(t *testing.T) *env {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the hook scripts need a POSIX sh; covered on Linux and macOS")
	}
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("sh is not installed")
	}
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("go is not on PATH to build the binary")
	}
	e := &env{sh: sh, outputs: map[string]string{}}
	dir := t.TempDir()
	e.bin = filepath.Join(dir, "tokenhound-real")
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	if r := gitxtest.Exec(t, root, nil, "", goBin, "build", "-o", e.bin, "./cmd/tokenhound"); r.Code != 0 {
		t.Fatalf("go build: %s", r.Stderr)
	}
	// Generated keys carry the test marker, so the shim keeps them unsuppressed.
	e.shimDir = filepath.Join(dir, "shim")
	writeFile(t, filepath.Join(e.shimDir, "tokenhound"),
		"#!/bin/sh\nif [ \"$1\" = scan ]; then exec '"+e.bin+"' \"$@\" --include-test-keys; fi\nexec '"+e.bin+"' \"$@\"\n", 0o755)

	ca := netxtest.NewCA(t)
	srv := netxtest.NewTLSServer(t, ca, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("openai-organization", "org-live")
		w.WriteHeader(http.StatusOK)
	}), "api.openai.com")
	proxy := netxtest.NewStrictProxy(t, map[string]string{"api.openai.com:443": srv.Listener.Addr().String()}, "")
	caFile := filepath.Join(dir, "ca.pem")
	writeFile(t, caFile, string(ca.PEM()), 0o600)
	t.Setenv("TOKENHOUND_NETWORK_HTTPS_PROXY", proxy.URL("", ""))
	t.Setenv("TOKENHOUND_NETWORK_CA_BUNDLE", caFile)
	t.Setenv("PATH", e.shimDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	// A GitHub runner sets GITHUB_ACTIONS=true, which switches the binary to the plain
	// summary plus workflow commands (status: LIVE, ::error). These tests pin the
	// output a hook shows on a developer machine, so the job's variable is removed.
	unsetenv(t, "GITHUB_ACTIONS")
	return e
}

// unsetenv removes k for the test and restores it afterwards.
func unsetenv(t *testing.T, k string) {
	t.Helper()
	t.Setenv(k, "")
	if err := os.Unsetenv(k); err != nil {
		t.Fatal(err)
	}
}

func writeFile(t *testing.T, p, data string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(data), mode); err != nil {
		t.Fatal(err)
	}
}

// git runs git in dir with a pinned identity and the test's environment (so hooks
// see the shim and the network env). A non-zero exit is returned, not fatal.
func git(t *testing.T, dir, stdin string, args ...string) gitxtest.Result {
	t.Helper()
	date := day0.Format(time.RFC3339)
	envv := append(os.Environ(),
		"GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=t@example.invalid", "GIT_AUTHOR_DATE="+date,
		"GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=t@example.invalid", "GIT_COMMITTER_DATE="+date,
		"GIT_TERMINAL_PROMPT=0")
	return gitxtest.Exec(t, dir, envv, stdin, "git", args...)
}

func (e *env) tokenhound(t *testing.T, dir string, envv []string, stdin string, args ...string) gitxtest.Result {
	t.Helper()
	if envv == nil {
		envv = os.Environ()
	}
	return gitxtest.Exec(t, dir, envv, stdin, filepath.Join(e.shimDir, "tokenhound"), args...)
}

// blocked asserts a hook run failed and showed the redacted key, never the key.
func blocked(t *testing.T, label string, r gitxtest.Result, key string) {
	t.Helper()
	out := r.Stdout + r.Stderr
	if r.Code == 0 {
		t.Errorf("%s: exit 0, want blocked\n%s", label, out)
	}
	if !strings.Contains(out, leakcheck.Redacted(key)) {
		t.Errorf("%s: output lacks the redacted key %q\n%s", label, leakcheck.Redacted(key), out)
	}
	if !strings.Contains(out, "LIVE ") {
		t.Errorf("%s: the key was not verified live\n%s", label, out)
	}
	if strings.Contains(out, key) {
		t.Errorf("%s: output holds the full key", label)
	}
}

func TestGitHooksEndToEnd(t *testing.T) {
	e := setup(t)
	repo := gitxtest.New(t)
	repo.Write("README", "hello\n")
	repo.Commit("init", "Test", day0)

	// Install the pre-commit hook.
	r := gitxtest.Exec(t, repo.Dir, nil, "", e.bin, "hook", "install", "--pre-commit")
	e.record("install --pre-commit", r)
	if r.Code != 0 || !strings.HasSuffix(r.Stdout, "Undo: tokenhound hook uninstall --pre-commit\n") {
		t.Fatalf("install: %d %q %q", r.Code, r.Stdout, r.Stderr)
	}
	hook := filepath.Join(repo.Dir, ".git", "hooks", "pre-commit")
	if fi, err := os.Stat(hook); err != nil || fi.Mode().Perm()&0o111 == 0 {
		t.Fatalf("hook not executable: %v", err)
	}
	r = gitxtest.Exec(t, repo.Dir, nil, "", e.bin, "hook", "install", "--pre-commit")
	e.record("reinstall", r)
	if r.Code != 0 || !strings.HasPrefix(r.Stdout, "Already installed") {
		t.Errorf("reinstall: %q", r.Stdout)
	}

	// A staged live key blocks the commit.
	liveKey := e.key(t, "openai", 61)
	repo.Write("app.env", "OPENAI_API_KEY="+liveKey+"\n")
	repo.Stage("app.env")
	r = git(t, repo.Dir, "", "commit", "-q", "-m", "add key")
	e.record("commit staged key", r)
	blocked(t, "commit staged key", r, liveKey)
	repo.Git("reset", "-q", "--", "app.env")
	repo.Remove("app.env")

	// A clean change commits; an old key elsewhere in the tree does not block it.
	repo.Write("notes.txt", "clean\n")
	repo.Stage("notes.txt")
	if r = git(t, repo.Dir, "", "commit", "-q", "-m", "clean"); r.Code != 0 {
		t.Errorf("clean commit failed: %s%s", r.Stdout, r.Stderr)
	}
	e.record("commit clean", r)

	// commit -a: git hands the hook a temporary index, which is what gets scanned.
	repo.Write("notes.txt", "clean\nOPENAI_API_KEY="+liveKey+"\n")
	r = git(t, repo.Dir, "", "commit", "-q", "-a", "-m", "commit -a")
	e.record("commit -a", r)
	blocked(t, "commit -a", r, liveKey)
	repo.Write("notes.txt", "clean\n")

	// A missing binary: one line, exit 0.
	empty := t.TempDir()
	r = gitxtest.Exec(t, repo.Dir, []string{"PATH=" + empty}, "", e.sh, hook)
	e.record("hook without binary", r)
	if r.Code != 0 || r.Stderr != "tokenhound not found on PATH: pre-commit scan skipped\n" || r.Stdout != "" {
		t.Errorf("missing binary: %d %q %q", r.Code, r.Stdout, r.Stderr)
	}

	// pre-push to a local bare remote.
	remote := filepath.Join(t.TempDir(), "remote.git")
	if r = git(t, repo.Dir, "", "init", "-q", "--bare", remote); r.Code != 0 {
		t.Fatal(r.Stderr)
	}
	repo.Git("remote", "add", "origin", remote)
	r = gitxtest.Exec(t, repo.Dir, nil, "", e.bin, "hook", "install", "--pre-push")
	e.record("install --pre-push", r)
	if r.Code != 0 || !strings.HasSuffix(r.Stdout, "Undo: tokenhound hook uninstall --pre-push\n") {
		t.Fatalf("install --pre-push: %q %q", r.Stdout, r.Stderr)
	}
	if r = git(t, repo.Dir, "", "push", "-q", "origin", "main"); r.Code != 0 {
		t.Fatalf("clean push failed: %s%s", r.Stdout, r.Stderr)
	}
	pushed := repo.Git("rev-parse", "HEAD")
	repo.Write("deploy.env", "OPENAI_API_KEY="+liveKey+"\n")
	repo.Stage("deploy.env")
	repo.Git("commit", "-q", "--no-verify", "-m", "deploy")
	r = git(t, repo.Dir, "", "push", "origin", "main")
	e.record("push live key", r)
	blocked(t, "push live key", r, liveKey)
	if got := strings.TrimSpace(git(t, remote, "", "rev-parse", "main").Stdout); got != pushed {
		t.Errorf("push was not aborted: remote main = %s, want %s", got, pushed)
	}
	// A new branch with the same commit is blocked too.
	r = git(t, repo.Dir, "", "push", "origin", "main:refs/heads/other")
	e.record("push new branch", r)
	blocked(t, "push new branch", r, liveKey)

	// Uninstall both; the hooks dir is empty again.
	r = gitxtest.Exec(t, repo.Dir, nil, "", e.bin, "hook", "uninstall", "--pre-commit", "--pre-push")
	e.record("uninstall", r)
	if r.Code != 0 || strings.Count(r.Stdout, "Removed ") != 2 {
		t.Errorf("uninstall: %q", r.Stdout)
	}

	e.checkLeaks(t)
}

// TestChainedHookEndToEnd: a foreign hook runs first while installed (either failing
// fails the commit) and is restored byte for byte.
func TestChainedHookEndToEnd(t *testing.T) {
	e := setup(t)
	repo := gitxtest.New(t)
	repo.Write("README", "hello\n")
	repo.Commit("init", "Test", day0)
	hook := filepath.Join(repo.Dir, ".git", "hooks", "pre-commit")
	marker := filepath.Join(t.TempDir(), "ran")
	original := "#!/bin/sh\necho ran >>'" + marker + "'\n[ -f STOP ] && exit 7\nexit 0\n"
	writeFile(t, hook, original, 0o755)

	r := gitxtest.Exec(t, repo.Dir, nil, "", e.bin, "hook", "install", "--pre-commit")
	e.record("install chained", r)
	if r.Code != 0 || !strings.HasPrefix(r.Stdout, "Moved .git/hooks/pre-commit to .git/hooks/pre-commit.tokenhound-chained") {
		t.Fatalf("install: %q %q", r.Stdout, r.Stderr)
	}
	// The original fails: the commit fails, and tokenhound never ran.
	repo.Write("STOP", "x\n")
	repo.Stage("STOP")
	if r = git(t, repo.Dir, "", "commit", "-q", "-m", "stop"); r.Code == 0 {
		t.Error("a failing chained hook did not fail the commit")
	}
	repo.Git("rm", "-q", "--cached", "STOP")
	repo.Remove("STOP")
	// The original passes, tokenhound blocks the key.
	key := e.key(t, "openai", 62)
	repo.Write("k.env", "OPENAI_API_KEY="+key+"\n")
	repo.Stage("k.env")
	r = git(t, repo.Dir, "", "commit", "-q", "-m", "key")
	e.record("chained commit", r)
	blocked(t, "chained commit", r, key)
	if data, _ := os.ReadFile(marker); strings.Count(string(data), "ran") != 2 {
		t.Errorf("chained hook ran %q", data)
	}
	r = gitxtest.Exec(t, repo.Dir, nil, "", e.bin, "hook", "uninstall", "--pre-commit")
	e.record("uninstall chained", r)
	if data, err := os.ReadFile(hook); err != nil || string(data) != original {
		t.Errorf("original not restored: %q %v", data, err)
	}
	e.checkLeaks(t)
}

// TestManagerSnippetsEndToEnd: with Husky, lefthook or the pre-commit framework,
// install writes nothing and prints the snippet, and the snippet command, run as the
// manager runs it, blocks a live key.
func TestManagerSnippetsEndToEnd(t *testing.T) {
	e := setup(t)
	newRepo := func(t *testing.T, file string) *gitxtest.Repo {
		repo := gitxtest.New(t)
		repo.Write("README", "hello\n")
		if file != "" {
			repo.Write(file, "# managed\n")
		}
		repo.Commit("init", "Test", day0)
		return repo
	}
	install := func(t *testing.T, repo *gitxtest.Repo, target githook.Target, want string) {
		t.Helper()
		r := gitxtest.Exec(t, repo.Dir, nil, "", e.bin, "hook", "install", target.Flag())
		e.record(t.Name()+" install", r)
		if r.Code != 0 || !strings.HasPrefix(r.Stdout, want) {
			t.Errorf("install: %d %q %q", r.Code, r.Stdout, r.Stderr)
		}
		if entries, _ := os.ReadDir(filepath.Join(repo.Dir, ".git", "hooks")); hasHook(entries) {
			t.Errorf("a hook was written under a manager: %v", entries)
		}
	}

	t.Run("husky", func(t *testing.T) {
		repo := newRepo(t, "")
		repo.Git("config", "core.hooksPath", ".husky/_")
		install(t, repo, githook.PreCommit, "Husky manages this repo's git hooks. Add this line to .husky/pre-commit:\n")
		// Husky's dispatcher in .husky/_ sources the user's .husky/<hook> file.
		writeFile(t, filepath.Join(repo.Dir, ".husky", "pre-commit"), githook.HuskySnippet(githook.PreCommit), 0o644)
		writeFile(t, filepath.Join(repo.Dir, ".husky", "_", "pre-commit"), "#!/bin/sh\n. \"$(dirname \"$0\")/../pre-commit\"\n", 0o755)
		key := e.key(t, "openai", 63)
		repo.Write("h.env", "OPENAI_API_KEY="+key+"\n")
		repo.Stage("h.env")
		r := git(t, repo.Dir, "", "commit", "-q", "-m", "husky")
		e.record("husky commit", r)
		blocked(t, "husky commit", r, key)
	})

	t.Run("lefthook", func(t *testing.T) {
		repo := newRepo(t, "lefthook.yml")
		install(t, repo, githook.PrePush, "lefthook manages this repo's git hooks. Add this to lefthook.yml:\n")
		base := repo.Git("rev-parse", "HEAD")
		key := e.key(t, "openai", 64)
		repo.Write("l.env", "OPENAI_API_KEY="+key+"\n")
		tip := repo.Commit("lefthook", "Test", day0)
		// lefthook runs `run` through sh in the top level with the hook's stdin
		// (use_stdin: true).
		stdin := "refs/heads/main " + tip + " refs/heads/main " + base + "\n"
		r := gitxtest.Exec(t, repo.Dir, nil, stdin, e.sh, "-c", "tokenhound scan --pre-push")
		e.record("lefthook run", r)
		blocked(t, "lefthook run", r, key)
		t.Run("real", func(t *testing.T) {
			lefthook, err := exec.LookPath("lefthook")
			if err != nil {
				t.Skip("lefthook is not installed: the real-tool case is skipped")
			}
			writeFile(t, filepath.Join(repo.Dir, "lefthook.yml"),
				githook.LefthookSnippet(githook.PreCommit)+githook.LefthookSnippet(githook.PrePush), 0o644)
			r := gitxtest.Exec(t, repo.Dir, nil, stdin, lefthook, "run", "pre-push")
			e.record("lefthook real pre-push", r)
			blocked(t, "lefthook real pre-push", r, key)
			repo.Write("m.env", "OPENAI_API_KEY="+key+"\n")
			repo.Stage("m.env")
			r = gitxtest.Exec(t, repo.Dir, nil, "", lefthook, "run", "pre-commit")
			e.record("lefthook real pre-commit", r)
			blocked(t, "lefthook real pre-commit", r, key)
		})
	})

	t.Run("pre-commit", func(t *testing.T) {
		repo := newRepo(t, ".pre-commit-config.yaml")
		install(t, repo, githook.PrePush, "pre-commit manages this repo's git hooks. Add this to .pre-commit-config.yaml:\n")
		install(t, repo, githook.PreCommit, "pre-commit manages this repo's git hooks. Add this to .pre-commit-config.yaml:\n")
		base := repo.Git("rev-parse", "HEAD")
		key := e.key(t, "openai", 65)
		repo.Write("p.env", "OPENAI_API_KEY="+key+"\n")
		tip := repo.Commit("pre-commit", "Test", day0)
		// The framework runs the manifest entry with the range in PRE_COMMIT_*.
		envv := append(os.Environ(), "PRE_COMMIT_FROM_REF="+base, "PRE_COMMIT_TO_REF="+tip)
		r := e.tokenhound(t, repo.Dir, envv, "", "scan", "--pre-push")
		e.record("pre-commit pre-push entry", r)
		blocked(t, "pre-commit pre-push entry", r, key)
		repo.Write("q.env", "OPENAI_API_KEY="+key+"\n")
		repo.Stage("q.env")
		r = e.tokenhound(t, repo.Dir, nil, "", "scan", "--staged")
		e.record("pre-commit staged entry", r)
		blocked(t, "pre-commit staged entry", r, key)
		t.Run("real", func(t *testing.T) {
			preCommit, err := exec.LookPath("pre-commit")
			if err != nil {
				t.Skip("the pre-commit framework is not installed: the real-tool case is skipped")
			}
			// The shipped hooks as local hooks: same ids, entries, stages and
			// pass_filenames, but language system so nothing is built or fetched.
			writeFile(t, filepath.Join(repo.Dir, ".pre-commit-config.yaml"), localHooks(t), 0o644)
			repo.Stage(".pre-commit-config.yaml")
			r := gitxtest.Exec(t, repo.Dir, nil, "", preCommit, "run", "--hook-stage", "pre-push",
				"--from-ref", base, "--to-ref", tip)
			e.record("pre-commit real pre-push", r)
			blocked(t, "pre-commit real pre-push", r, key)
			r = gitxtest.Exec(t, repo.Dir, nil, "", preCommit, "run", "--hook-stage", "pre-commit")
			e.record("pre-commit real pre-commit", r)
			blocked(t, "pre-commit real pre-commit", r, key)
		})
	})
	e.checkLeaks(t)
}

// localHooks turns the repository's .pre-commit-hooks.yaml into a
// .pre-commit-config.yaml with one local repo: every hook keeps its fields, with
// language system instead of golang.
func localHooks(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", ".pre-commit-hooks.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	b.WriteString("repos:\n  - repo: local\n    hooks:\n")
	for _, line := range strings.Split(string(data), "\n") {
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.Replace(line, "language: golang", "language: system", 1)
		b.WriteString("      " + line + "\n")
	}
	return b.String()
}

func hasHook(entries []os.DirEntry) bool {
	for _, d := range entries {
		if !strings.HasSuffix(d.Name(), ".sample") {
			return true
		}
	}
	return false
}

// checkLeaks is the AD-3 assertion over every install and hook output: no more of a
// key than its redacted form, raw or encoded.
func (e *env) checkLeaks(t *testing.T) {
	t.Helper()
	keys := leakcheck.Keys(e.keys...)
	for label, out := range e.outputs {
		for _, h := range leakcheck.CheckOutput("githook", label, []byte(out), keys) {
			t.Errorf("leak: %s", h)
		}
	}
}
