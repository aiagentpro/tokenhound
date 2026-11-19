package gitx_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/aiagentpro/tokenhound/internal/gitx"
	"github.com/aiagentpro/tokenhound/internal/gitx/gitxtest"
)

func evalPath(t *testing.T, p string) string {
	t.Helper()
	r, err := filepath.EvalSymlinks(p)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestHookInfo(t *testing.T) {
	r := gitxtest.New(t)
	r.Write("sub/a.txt", "a\n")
	r.Commit("one", "A", day0)
	g := gitx.New(gitx.Config{})
	ctx := context.Background()
	info, err := g.HookInfo(ctx, filepath.Join(r.Dir, "sub"))
	if err != nil {
		t.Fatal(err)
	}
	top := evalPath(t, r.Dir)
	if evalPath(t, info.TopLevel) != top || evalPath(t, info.CommonDir) != filepath.Join(top, ".git") || info.HooksPath != "" {
		t.Errorf("info = %+v", info)
	}

	// A linked worktree shares the common dir of the main repository.
	wt := filepath.Join(t.TempDir(), "wt")
	r.Git("worktree", "add", "-q", wt)
	info, err = g.HookInfo(ctx, wt)
	if err != nil {
		t.Fatal(err)
	}
	if evalPath(t, info.CommonDir) != filepath.Join(top, ".git") || evalPath(t, info.TopLevel) != evalPath(t, wt) {
		t.Errorf("worktree info = %+v", info)
	}

	// core.hooksPath from the repository config and from the global config is read,
	// even though every other call forces it to the null device.
	r.Git("config", "core.hooksPath", ".husky/_")
	if info, err = g.HookInfo(ctx, r.Dir); err != nil || info.HooksPath != ".husky/_" {
		t.Errorf("repo hooksPath: %+v %v", info, err)
	}
	r.Git("config", "--unset", "core.hooksPath")
	global := filepath.Join(t.TempDir(), "gitconfig")
	if err := os.WriteFile(global, []byte("[core]\n\thooksPath = /opt/hooks\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", global)
	if info, err = g.HookInfo(ctx, r.Dir); err != nil || info.HooksPath != "/opt/hooks" {
		t.Errorf("global hooksPath: %+v %v", info, err)
	}

	if _, err := g.HookInfo(ctx, t.TempDir()); !errors.Is(err, gitx.ErrNotRepo) {
		t.Errorf("plain dir err = %v", err)
	}
	t.Setenv("PATH", "")
	if _, err := g.HookInfo(ctx, r.Dir); !errors.Is(err, gitx.ErrNotFound) {
		t.Errorf("no git err = %v", err)
	}
}

func logCommits(t *testing.T, dir string, opt gitx.LogOptions) ([]string, error) {
	t.Helper()
	var got []string
	err := gitx.New(gitx.Config{}).StreamLog(context.Background(), dir, opt, func(e gitx.Entry) bool {
		got = append(got, e.Commit)
		return true
	})
	slices.Sort(got)
	return slices.Compact(got), err
}

func TestStreamLogUntilAndRemotes(t *testing.T) {
	r := gitxtest.New(t)
	r.Write("a.txt", "a\n")
	c1 := r.Commit("one", "A", day0)
	r.Write("b.txt", "b\n")
	c2 := r.Commit("two", "A", day0.Add(time.Hour))
	r.Write("c.txt", "c\n")
	c3 := r.Commit("three", "A", day0.Add(2*time.Hour))
	// Pretend c1 was pushed: a remote-tracking ref points at it.
	r.Git("update-ref", "refs/remotes/origin/main", c1)

	tests := []struct {
		name string
		opt  gitx.LogOptions
		want []string
	}{
		{"until", gitx.LogOptions{Until: c2}, sorted(c1, c2)},
		{"since until", gitx.LogOptions{Since: c1, Until: c2}, sorted(c2)},
		{"remotes", gitx.LogOptions{ExcludeRemotes: true}, sorted(c2, c3)},
		{"until remotes", gitx.LogOptions{Until: c2, ExcludeRemotes: true}, sorted(c2)},
		{"since until remotes", gitx.LogOptions{Since: c2, Until: c3, ExcludeRemotes: true}, sorted(c3)},
	}
	for _, tt := range tests {
		got, err := logCommits(t, r.Dir, tt.opt)
		if err != nil || !slices.Equal(got, tt.want) {
			t.Errorf("%s: commits = %v err = %v, want %v", tt.name, got, err, tt.want)
		}
	}
	for _, bad := range []gitx.LogOptions{{Until: "HEAD"}, {Until: "-x"}, {Since: c1, Until: "main"}} {
		if _, err := logCommits(t, r.Dir, bad); !errors.Is(err, gitx.ErrBadRef) {
			t.Errorf("%+v: err = %v, want ErrBadRef", bad, err)
		}
	}
}

func sorted(ids ...string) []string {
	slices.Sort(ids)
	return ids
}

func TestStreamStagedReadsGitIndexFile(t *testing.T) {
	r := gitxtest.New(t)
	r.Write("a.txt", "a\n")
	r.Commit("base", "A", day0)
	// A temporary index holds a change the default index does not.
	idx := filepath.Join(t.TempDir(), "index")
	r.Write("tmp.env", "TMPINDEX\n")
	t.Setenv("GIT_INDEX_FILE", idx)
	r.Git("read-tree", "HEAD")
	r.Git("add", "tmp.env")
	var got []string
	err := gitx.New(gitx.Config{}).StreamStaged(context.Background(), r.Dir, 0, func(e gitx.Entry) bool {
		got = append(got, e.Path)
		return true
	})
	if err != nil || !slices.Equal(got, []string{"tmp.env"}) {
		t.Errorf("with GIT_INDEX_FILE: %v %v", got, err)
	}
	t.Setenv("GIT_INDEX_FILE", "")
	got = nil
	err = gitx.New(gitx.Config{}).StreamStaged(context.Background(), r.Dir, 0, func(e gitx.Entry) bool {
		got = append(got, e.Path)
		return true
	})
	if err != nil || len(got) != 0 {
		t.Errorf("default index: %v %v", got, err)
	}
}
