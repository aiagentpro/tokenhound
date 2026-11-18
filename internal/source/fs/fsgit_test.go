package fs

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/aiagentpro/tokenhound/internal/gitx/gitxtest"
	"github.com/aiagentpro/tokenhound/internal/source"
	"github.com/aiagentpro/tokenhound/pkg/model"
)

var day0 = time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)

func sorted(paths []string) []string {
	out := slices.Clone(paths)
	slices.Sort(out)
	return out
}

func gitRepo(t *testing.T) *gitxtest.Repo {
	t.Helper()
	r := gitxtest.New(t)
	r.Write(".gitignore", "secret.env\nbuild/\n")
	r.Write("tracked.txt", "t\n")
	r.Write("gone.txt", "g\n")
	r.Write("secret.env", "ignored\n")
	r.Write("build/out.txt", "o\n")
	r.Git("add", "-A")
	r.Git("add", "-f", "secret.env") // tracked even though ignored: git still lists it
	r.Commit("one", "A", day0)
	return r
}

func TestWorkTreeUsesGitListing(t *testing.T) {
	r := gitRepo(t)
	r.Remove("gone.txt") // tracked but deleted: skipped silently
	r.Write("untracked.txt", "u\n")
	r.Write("ignored2.tmp", "x\n")
	r.Write(".gitignore", "secret.env\nbuild/\nignored2.tmp\n")
	r.Write("newignored/x.txt", "x\n")
	if runtime.GOOS != "windows" {
		if err := os.Symlink("tracked.txt", filepath.Join(r.Dir, "link.txt")); err != nil {
			t.Fatal(err)
		}
	}
	c := scan(t, newFS(t, source.Spec{Path: r.Dir}))
	want := []string{".gitignore", "newignored/x.txt", "secret.env", "tracked.txt", "untracked.txt"}
	if got := sorted(c.paths); !slices.Equal(got, want) {
		t.Errorf("paths = %q, want %q", got, want)
	}
	if len(c.warns) != 0 {
		t.Errorf("warns = %+v", c.warns)
	}
}

func TestUntrackedIgnoredFileIsSkippedUnlessIncluded(t *testing.T) {
	r := gitxtest.New(t)
	r.Write(".gitignore", "secret.env\n")
	r.Write("a.txt", "a\n")
	r.Commit("one", "A", day0)
	r.Write("secret.env", "KEY\n")
	r.Write("new.txt", "n\n")

	c := scan(t, newFS(t, source.Spec{Path: r.Dir}))
	if got, want := sorted(c.paths), []string{".gitignore", "a.txt", "new.txt"}; !slices.Equal(got, want) {
		t.Errorf("default paths = %q, want %q", got, want)
	}
	c = scan(t, newFS(t, source.Spec{Path: r.Dir, IncludeIgnored: true}))
	if got, want := sorted(c.paths), []string{".gitignore", "a.txt", "new.txt", "secret.env"}; !slices.Equal(got, want) {
		t.Errorf("include-ignored paths = %q, want %q", got, want)
	}
}

func TestSubdirectoryRootListsRelativePaths(t *testing.T) {
	r := gitRepo(t)
	r.Write("sub/in.txt", "i\n")
	c := scan(t, newFS(t, source.Spec{Path: filepath.Join(r.Dir, "sub")}))
	if !slices.Equal(c.paths, []string{"in.txt"}) {
		t.Errorf("paths = %q", c.paths)
	}
}

func TestSingleFileAndPlainDirectoryUnaffected(t *testing.T) {
	r := gitRepo(t)
	c := scan(t, newFS(t, source.Spec{Path: filepath.Join(r.Dir, "secret.env")}))
	if !slices.Equal(c.paths, []string{"secret.env"}) {
		t.Errorf("single file paths = %q", c.paths)
	}
	plain := t.TempDir()
	if err := os.WriteFile(filepath.Join(plain, "x.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	c = scan(t, newFS(t, source.Spec{Path: plain}))
	if !slices.Equal(c.paths, []string{"x.txt"}) || len(c.warns) != 0 {
		t.Errorf("plain dir paths = %q warns %+v", c.paths, c.warns)
	}
}

func TestWithoutGitWarnsForRepoAndWalks(t *testing.T) {
	r := gitRepo(t)
	r.Write("untracked.txt", "u\n")
	t.Setenv("PATH", "")
	c := scan(t, newFS(t, source.Spec{Path: r.Dir}))
	// The walk has no .gitignore, so ignored files are read too; .git is skipped.
	want := []string{".gitignore", "build/out.txt", "gone.txt", "secret.env", "tracked.txt", "untracked.txt"}
	if got := sorted(c.paths); !slices.Equal(got, want) {
		t.Errorf("paths = %q, want %q", got, want)
	}
	if len(c.warns) != 1 || c.warns[0].Code != model.CodeGitNotFound || c.warns[0].Location != filepath.ToSlash(r.Dir) {
		t.Errorf("warns = %+v", c.warns)
	}
	// A plain directory without .git gets no warning.
	plain := t.TempDir()
	if err := os.WriteFile(filepath.Join(plain, "x.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if c := scan(t, newFS(t, source.Spec{Path: plain})); len(c.warns) != 0 {
		t.Errorf("plain dir warns = %+v", c.warns)
	}
}

func TestRepoTargetMatchesSource(t *testing.T) {
	r := gitxtest.New(t)
	r.Git("remote", "add", "origin", "git@GitHub.com:Acme/Repo.git")
	r.Write("a", "1\n")
	r.Commit("one", "A", day0)
	want := model.Target{Kind: model.TargetRepo, ID: "github.com/acme/repo", Visibility: model.VisibilityUnknown}
	got, err := RepoTarget(r.Dir)
	if err != nil || got != want {
		t.Errorf("RepoTarget = %+v, %v", got, err)
	}
	if s := newFS(t, source.Spec{Path: r.Dir}); s.Target() != want {
		t.Errorf("Source target = %+v", s.Target())
	}
}

func TestSymlinkedParentDirectoryIsNotFollowed(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need privileges")
	}
	r := gitxtest.New(t)
	r.Write("dir/a.txt", "a\n")
	r.Write("ok.txt", "o\n")
	r.Commit("one", "A", day0)
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "a.txt"), []byte("OUTSIDE"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(r.Dir, "dir")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(r.Dir, "dir")); err != nil {
		t.Fatal(err)
	}
	c := scan(t, newFS(t, source.Spec{Path: r.Dir}))
	if !slices.Equal(sorted(c.paths), []string{"ok.txt"}) {
		t.Errorf("paths = %q", c.paths)
	}
}
