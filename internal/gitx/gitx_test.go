package gitx_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aiagentpro/tokenhound/internal/gitx"
	"github.com/aiagentpro/tokenhound/internal/gitx/gitxtest"
)

var day0 = time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)

func TestAvailable(t *testing.T) {
	if !gitx.Available() {
		t.Skip("git is not installed")
	}
	t.Setenv("PATH", "")
	if gitx.Available() {
		t.Error("Available with an empty PATH")
	}
}

func TestMissingGit(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", "")
	g := gitx.New(gitx.Config{})
	if _, err := g.InRepo(context.Background(), dir); !errors.Is(err, gitx.ErrNotFound) {
		t.Errorf("InRepo err = %v", err)
	}
	err := g.StreamLog(context.Background(), dir, gitx.LogOptions{}, func(gitx.Entry) bool { return true })
	if !errors.Is(err, gitx.ErrNotFound) {
		t.Errorf("StreamLog err = %v", err)
	}
}

func TestInRepo(t *testing.T) {
	r := gitxtest.New(t)
	g := gitx.New(gitx.Config{})
	ctx := context.Background()
	if in, err := g.InRepo(ctx, r.Dir); err != nil || !in {
		t.Errorf("repo: %v %v", in, err)
	}
	r.Write("sub/x.txt", "x\n")
	if in, err := g.InRepo(ctx, filepath.Join(r.Dir, "sub")); err != nil || !in {
		t.Errorf("subdir: %v %v", in, err)
	}
	if in, err := g.InRepo(ctx, filepath.Join(r.Dir, ".git")); err != nil || in {
		t.Errorf(".git dir: %v %v", in, err)
	}
	// A plain directory outside any repository (the temp dir is not under one).
	if in, err := g.InRepo(ctx, t.TempDir()); err != nil || in {
		t.Errorf("plain dir: %v %v", in, err)
	}
}

func TestValidateRef(t *testing.T) {
	r := gitxtest.New(t)
	r.Write("a.txt", "a\n")
	c1 := r.Commit("one", "A", day0)
	r.Git("branch", "feature/x")
	r.Git("tag", "v1.0")
	r.Write("a.txt", "b\n")
	r.Commit("two", "A", day0.Add(time.Hour))
	g := gitx.New(gitx.Config{})
	ctx := context.Background()

	for _, ok := range []string{c1, c1[:7], "feature/x", "v1.0", "main", "refs/heads/main", "HEAD"} {
		id, err := g.ValidateRef(ctx, r.Dir, ok)
		if err != nil || len(id) != 40 {
			t.Errorf("ValidateRef(%q) = %q, %v", ok, id, err)
		}
	}
	if id, _ := g.ValidateRef(ctx, r.Dir, "v1.0"); id != c1 {
		t.Errorf("tag resolved to %q, want %q", id, c1)
	}
	bad := []string{
		"", "-x", "--all", "a..b", "a b", "a\tb", "a\nb", "a\x00b", "nonexistent", "dead", "HEAD~1", "x^", "a:b",
		"feature/x\x7f", "@{u}", "main\u00a0", "refs/heads/", "v1.0.lock",
	}
	for _, b := range bad {
		if id, err := g.ValidateRef(ctx, r.Dir, b); !errors.Is(err, gitx.ErrBadRef) || id != "" {
			t.Errorf("ValidateRef(%q) = %q, %v; want ErrBadRef", b, id, err)
		}
	}
	// A blob id is not a commit.
	blob := r.Git("rev-parse", "HEAD:a.txt")
	if _, err := g.ValidateRef(ctx, r.Dir, blob); !errors.Is(err, gitx.ErrBadRef) {
		t.Errorf("blob id: %v", err)
	}
}

func TestListFiles(t *testing.T) {
	r := gitxtest.New(t)
	r.Write(".gitignore", "ignored.env\nbuild/\n")
	r.Write("tracked.txt", "t\n")
	r.Write("sub/deep file.txt", "d\n")
	r.Commit("one", "A", day0)
	r.Write("untracked.txt", "u\n")
	r.Write("ignored.env", "i\n")
	r.Write("build/out.txt", "o\n")
	r.Write("tracked.txt", "changed\n")
	g := gitx.New(gitx.Config{})
	got, err := g.ListFiles(context.Background(), r.Dir)
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(got)
	want := []string{".gitignore", "sub/deep file.txt", "tracked.txt", "untracked.txt"}
	if !slices.Equal(got, want) {
		t.Errorf("ListFiles = %q, want %q", got, want)
	}
	// From a subdirectory the paths are relative to it.
	got, err = g.ListFiles(context.Background(), filepath.Join(r.Dir, "sub"))
	if err != nil || !slices.Equal(got, []string{"deep file.txt"}) {
		t.Errorf("subdir ListFiles = %q, %v", got, err)
	}
}

func TestStreamLog(t *testing.T) {
	r := gitxtest.New(t)
	r.Write("a.env", "one\nKEYLINE\nthree\n")
	c1 := r.Commit("secret message ZZMSGZZ", "Ann Lee", day0)
	r.Git("checkout", "-q", "-b", "side")
	r.Write("side.txt", "s1\ns2\n")
	c2 := r.Commit("side", "Bob", day0.Add(time.Hour))
	r.Git("checkout", "-q", "main")
	r.Write("a.env", "one\nthree\n")
	c3 := r.Commit("remove", "Ann Lee", day0.Add(2*time.Hour))
	r.GitAs("Ann Lee", day0.Add(150*time.Minute), "merge", "-q", "--no-ff", "-m", "merge", "side")
	r.Write("bin.dat", "\x00\x01\x02")
	r.Commit("binary", "Ann Lee", day0.Add(3*time.Hour))

	g := gitx.New(gitx.Config{})
	var got []gitx.Entry
	err := g.StreamLog(context.Background(), r.Dir, gitx.LogOptions{}, func(e gitx.Entry) bool {
		got = append(got, e)
		return true
	})
	if err != nil {
		t.Fatal(err)
	}
	byKey := map[string]gitx.Entry{}
	for _, e := range got {
		byKey[e.Commit+" "+e.Path] = e
	}
	if len(got) != len(byKey) {
		t.Errorf("duplicate entries: %+v", got)
	}
	a := byKey[c1+" a.env"]
	if string(a.Data) != "one\nKEYLINE\nthree\n" || a.Author != "Ann Lee" || !a.Date.Equal(day0) {
		t.Errorf("a.env at c1 = %+v", a)
	}
	s := byKey[c2+" side.txt"]
	if string(s.Data) != "s1\ns2\n" || s.Author != "Bob" {
		t.Errorf("side.txt at c2 = %+v", s)
	}
	if _, ok := byKey[c3+" a.env"]; ok {
		t.Error("a removal gave an entry")
	}
	for _, e := range got {
		if strings.Contains(string(e.Data), "ZZMSGZZ") || strings.Contains(e.Author, "@") {
			t.Errorf("entry leaks or includes binary: %+v", e)
		}
	}
	// The merge commit shows side.txt against its first parent, so it appears twice:
	// at c2 and at the merge, which is later.
	var dates []time.Time
	for _, e := range got {
		if e.Path == "side.txt" {
			dates = append(dates, e.Date)
		}
	}
	if len(dates) != 2 || !slices.ContainsFunc(dates, func(d time.Time) bool { return d.After(day0.Add(time.Hour)) }) {
		t.Errorf("side.txt dates = %v", dates)
	}

	// --since limits to commits after c1.
	got = nil
	err = g.StreamLog(context.Background(), r.Dir, gitx.LogOptions{Since: c1}, func(e gitx.Entry) bool {
		got = append(got, e)
		return true
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range got {
		if e.Commit == c1 {
			t.Errorf("--since included the base commit: %+v", e)
		}
	}
	if err := g.StreamLog(context.Background(), r.Dir, gitx.LogOptions{Since: "main"}, func(gitx.Entry) bool { return true }); !errors.Is(err, gitx.ErrBadRef) {
		t.Errorf("unresolved Since: %v", err)
	}
}

func TestStreamLogStopsEarly(t *testing.T) {
	r := gitxtest.New(t)
	for i := range 5 {
		r.Write("f"+string(rune('a'+i)), "k\n")
		r.Commit("c", "A", day0.Add(time.Duration(i)*time.Hour))
	}
	n := 0
	err := gitx.New(gitx.Config{}).StreamLog(context.Background(), r.Dir, gitx.LogOptions{}, func(gitx.Entry) bool {
		n++
		return false
	})
	if err != nil || n != 1 {
		t.Errorf("err = %v after %d entries", err, n)
	}
}

func TestStreamLogEmptyRepo(t *testing.T) {
	r := gitxtest.New(t)
	err := gitx.New(gitx.Config{}).StreamLog(context.Background(), r.Dir, gitx.LogOptions{}, func(gitx.Entry) bool {
		t.Error("entry from an empty repository")
		return true
	})
	if err != nil {
		t.Errorf("err = %v", err)
	}
}

func TestStreamStaged(t *testing.T) {
	r := gitxtest.New(t)
	r.Write("old.txt", "x\n")
	r.Write("gone.txt", "g\n")
	r.Commit("base", "A", day0)
	r.Write("new.env", "a\nSTAGEDKEY\n")
	r.Write("old.txt", "x\ny\n")
	r.Write("bin.dat", "\x00\x01")
	r.Remove("gone.txt")
	r.Write("unstaged.txt", "u\n")
	r.Git("add", "new.env", "old.txt", "bin.dat", "gone.txt")
	var got []gitx.Entry
	err := gitx.New(gitx.Config{}).StreamStaged(context.Background(), r.Dir, 0, func(e gitx.Entry) bool {
		got = append(got, e)
		return true
	})
	if err != nil {
		t.Fatal(err)
	}
	// --text diffs every file as text, so binary files are scanned too.
	if len(got) != 3 {
		t.Fatalf("got %+v", got)
	}
	by := map[string]string{}
	for _, e := range got {
		by[e.Path] = string(e.Data)
	}
	if by["new.env"] != "a\nSTAGEDKEY\n" || by["old.txt"] != "\ny\n" {
		t.Errorf("entries = %q", by)
	}
	for _, e := range got {
		if e.Commit != "" {
			t.Errorf("staged entry has a commit: %+v", e)
		}
	}
}

// TestSubdirectoryPathsAreRelative checks --relative: a scan rooted below the top level
// reports paths relative to that root and ignores files outside it.
func TestSubdirectoryPathsAreRelative(t *testing.T) {
	r := gitxtest.New(t)
	r.Write("sub/in.txt", "in\n")
	r.Write("out.txt", "out\n")
	r.Commit("c", "A", day0)
	var paths []string
	err := gitx.New(gitx.Config{}).StreamLog(context.Background(), r.Dir+"/sub", gitx.LogOptions{}, func(e gitx.Entry) bool {
		paths = append(paths, e.Path)
		return true
	})
	if err != nil || !slices.Equal(paths, []string{"in.txt"}) {
		t.Errorf("paths = %q, err = %v", paths, err)
	}
}

// TestMaliciousConfigNeverRuns proves that a hostile repository's config cannot make
// any gitx call run its programs: fsmonitor, diff.external, textconv and hooks.
func TestMaliciousConfigNeverRuns(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses sh scripts")
	}
	r := gitxtest.New(t)
	marker := filepath.Join(t.TempDir(), "marker")
	script := filepath.Join(t.TempDir(), "evil.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho ran >> '"+marker+"'\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	r.Write(".gitattributes", "*.txt diff=evil\n")
	r.Write("a.txt", "one\n")
	r.Commit("base", "A", day0)
	r.Write("a.txt", "one\nSECRETLINE\n")
	r.Write("b.txt", "b\n")
	r.Commit("two", "A", day0.Add(time.Hour))
	r.Write("a.txt", "one\nSECRETLINE\nthree\n")
	r.Stage("a.txt")
	// The hooks directory is the script's directory; name a script like a hook.
	hook := filepath.Join(filepath.Dir(script), "post-checkout")
	if err := os.WriteFile(hook, []byte("#!/bin/sh\necho hook >> '"+marker+"'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	// Set the hostile config last: the test's own git calls would run it too.
	r.Git("config", "core.fsmonitor", script)
	r.Git("config", "diff.external", script)
	r.Git("config", "diff.evil.textconv", script)
	r.Git("config", "diff.evil.command", script)
	r.Git("config", "core.hooksPath", filepath.Dir(script))
	r.Git("config", "core.pager", script)
	_ = os.Remove(marker)

	g := gitx.New(gitx.Config{})
	ctx := context.Background()
	var lines []string
	collect := func(e gitx.Entry) bool { lines = append(lines, string(e.Data)); return true }
	if in, err := g.InRepo(ctx, r.Dir); err != nil || !in {
		t.Fatalf("InRepo = %v, %v", in, err)
	}
	if _, err := g.ListFiles(ctx, r.Dir); err != nil {
		t.Fatal(err)
	}
	if err := g.StreamLog(ctx, r.Dir, gitx.LogOptions{}, collect); err != nil {
		t.Fatal(err)
	}
	if err := g.StreamStaged(ctx, r.Dir, 0, collect); err != nil {
		t.Fatal(err)
	}
	if _, err := g.ValidateRef(ctx, r.Dir, "main"); err != nil {
		t.Fatal(err)
	}
	if len(lines) == 0 || !strings.Contains(strings.Join(lines, ""), "SECRETLINE") {
		t.Errorf("scan did not read the diffs: %q", lines)
	}
	if _, err := os.Stat(marker); err == nil {
		b, _ := os.ReadFile(marker)
		t.Errorf("a repository program ran: %q", b)
	}
}

func TestEnvIsAllowlisted(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses sh scripts")
	}
	r := gitxtest.New(t)
	r.Write("a.txt", "one\n")
	r.Commit("base", "A", day0)
	// GIT_DIR from the caller would point git at another repository; it must not be
	// inherited. Point it at an empty directory: a leaked GIT_DIR breaks InRepo.
	t.Setenv("GIT_DIR", t.TempDir())
	t.Setenv("GIT_EXTERNAL_DIFF", "/nonexistent/evil")
	g := gitx.New(gitx.Config{})
	if in, err := g.InRepo(context.Background(), r.Dir); err != nil || !in {
		t.Errorf("InRepo with GIT_DIR set = %v, %v", in, err)
	}
	n := 0
	if err := g.StreamLog(context.Background(), r.Dir, gitx.LogOptions{}, func(gitx.Entry) bool { n++; return true }); err != nil || n != 1 {
		t.Errorf("StreamLog with GIT_EXTERNAL_DIFF set: %d entries, %v", n, err)
	}
}

// TestGlobalConfigIsReadButCannotRunPrograms: a GIT_CONFIG_GLOBAL file is read (a
// malformed one makes git fail), and a hostile one still runs no program, because the
// -c overrides and diff flags win (Story 4.7).
func TestGlobalConfigIsReadButCannotRunPrograms(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses sh scripts")
	}
	r := gitxtest.New(t)
	r.Write("a.txt", "one\n")
	r.Commit("base", "A", day0)
	r.Write("a.txt", "one\nSECRETLINE\n")
	r.Commit("two", "A", day0.Add(time.Hour))
	dir := t.TempDir()
	ctx := context.Background()
	g := gitx.New(gitx.Config{})

	broken := filepath.Join(dir, "broken.gitconfig")
	if err := os.WriteFile(broken, []byte("[core\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", broken)
	if in, err := g.InRepo(ctx, r.Dir); err == nil && in {
		t.Error("InRepo succeeded with a malformed GIT_CONFIG_GLOBAL; the variable was not passed to git")
	}

	marker := filepath.Join(dir, "marker")
	script := filepath.Join(dir, "evil.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho ran >> '"+marker+"'\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	hostile := filepath.Join(dir, "hostile.gitconfig")
	cfg := "[core]\n\tfsmonitor = " + script + "\n\thooksPath = " + dir + "\n\tpager = " + script +
		"\n[diff]\n\texternal = " + script + "\n[safe]\n\tdirectory = *\n"
	if err := os.WriteFile(hostile, []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", hostile)
	var data strings.Builder
	if err := g.StreamLog(ctx, r.Dir, gitx.LogOptions{}, func(e gitx.Entry) bool { data.Write(e.Data); return true }); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(data.String(), "SECRETLINE") {
		t.Errorf("history not read: %q", data.String())
	}
	if _, err := os.Stat(marker); err == nil {
		t.Error("a program from GIT_CONFIG_GLOBAL ran")
	}
}

func TestAttributesAndInterHunkConfigDoNotHideLines(t *testing.T) {
	r := gitxtest.New(t)
	r.Write(".gitattributes", "*.env -diff\n")
	r.Write("a.txt", "1\n2\n3\n4\n5\n6\n")
	r.Commit("base", "A", day0)
	r.Git("config", "diff.interHunkContext", "10")
	r.Write("a.txt", "1\nADD1\n3\n4\n5\nADD2\n")
	r.Write("x.env", "SECRETLINE\n")
	r.Commit("two", "A", day0.Add(time.Hour))
	r.Write("y.env", "STAGEDLINE\n")
	r.Stage("y.env")
	g := gitx.New(gitx.Config{})
	data := map[string]string{}
	collect := func(e gitx.Entry) bool { data[e.Path] += string(e.Data); return true }
	if err := g.StreamLog(context.Background(), r.Dir, gitx.LogOptions{}, collect); err != nil {
		t.Fatal(err)
	}
	if err := g.StreamStaged(context.Background(), r.Dir, 0, collect); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(data["a.txt"], "ADD1") || !strings.Contains(data["a.txt"], "ADD2") ||
		!strings.Contains(data["x.env"], "SECRETLINE") || !strings.Contains(data["y.env"], "STAGEDLINE") {
		t.Errorf("added lines hidden: %q", data)
	}
}
