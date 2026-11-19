// Package gitxtest builds throwaway git repositories for tests. Identity and dates
// are pinned through the environment, the user's and the system's git config are
// ignored, and nothing here touches the network.
package gitxtest

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Repo is a temporary repository.
type Repo struct {
	t   *testing.T
	Dir string
}

// New initialises an empty repository on branch main in a temporary directory. It
// points HOME and the global config at an empty directory for the whole test, so the
// code under test sees no user configuration either.
func New(t *testing.T) *Repo {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	r := &Repo{t: t, Dir: t.TempDir()}
	r.Git("init", "-q", "-b", "main")
	return r
}

// Git runs git in the repository with author and committer pinned to "Test Author"
// at the Unix epoch, and returns its trimmed stdout. It fails the test on error.
func (r *Repo) Git(args ...string) string {
	r.t.Helper()
	return r.GitAs("Test Author", time.Unix(0, 0).UTC(), args...)
}

// GitAs is Git with the given author name (also the committer) and date.
func (r *Repo) GitAs(name string, when time.Time, args ...string) string {
	r.t.Helper()
	date := when.Format("2006-01-02T15:04:05-07:00")
	cmd := exec.Command("git", args...)
	cmd.Dir = r.Dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME="+name, "GIT_AUTHOR_EMAIL=author@example.invalid", "GIT_AUTHOR_DATE="+date,
		"GIT_COMMITTER_NAME="+name, "GIT_COMMITTER_EMAIL=author@example.invalid", "GIT_COMMITTER_DATE="+date,
		"GIT_TERMINAL_PROMPT=0", "GIT_PAGER=cat",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		r.t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

// Write writes content to the slash path rel in the working tree, creating directories.
func (r *Repo) Write(rel, content string) {
	r.t.Helper()
	p := filepath.Join(r.Dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		r.t.Fatal(err)
	}
}

// Remove deletes the slash path rel from the working tree.
func (r *Repo) Remove(rel string) {
	r.t.Helper()
	if err := os.Remove(filepath.Join(r.Dir, filepath.FromSlash(rel))); err != nil {
		r.t.Fatal(err)
	}
}

// Commit stages everything and commits with message msg by author at when. It returns
// the full commit id. A commit with no changes is allowed.
func (r *Repo) Commit(msg, author string, when time.Time) string {
	r.t.Helper()
	r.Git("add", "-A")
	r.GitAs(author, when, "commit", "-q", "--allow-empty", "--no-verify", "-m", msg)
	return r.Git("rev-parse", "HEAD")
}

// Stage stages the slash path rel.
func (r *Repo) Stage(rel string) {
	r.t.Helper()
	r.Git("add", "--", rel)
}

// Result is the outcome of Exec.
type Result struct {
	Stdout, Stderr string
	// Code is the exit code (-1 when the process did not exit normally).
	Code int
}

// Exec runs name with args in dir for an end-to-end test, with env as its whole
// environment (nil inherits the test's) and stdin as its standard input. A failure to
// start fails the test; a non-zero exit does not.
func Exec(t testing.TB, dir string, env []string, stdin, name string, args ...string) Result {
	t.Helper()
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	cmd.Env = env
	cmd.Stdin = strings.NewReader(stdin)
	var out, errOut strings.Builder
	cmd.Stdout, cmd.Stderr = &out, &errOut
	err := cmd.Run()
	code := 0
	if err != nil {
		var ee *exec.ExitError
		if !errors.As(err, &ee) {
			t.Fatalf("%s: %v", name, err)
		}
		code = ee.ExitCode()
	}
	return Result{Stdout: out.String(), Stderr: errOut.String(), Code: code}
}
