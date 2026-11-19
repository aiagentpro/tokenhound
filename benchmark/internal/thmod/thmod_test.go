package thmod

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// gitRepo makes a repository with two commits on main and a third on a side
// branch, and returns its directory and the three commits.
func gitRepo(t *testing.T) (dir, first, second, side string) {
	t.Helper()
	dir = t.TempDir()
	run := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = GitEnv("GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull,
			"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.invalid", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.invalid")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	write := func(rel, content string) {
		t.Helper()
		p := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	run("init", "-q", "-b", "main")
	write(".gitattributes", "* text=auto eol=lf\n")
	write("registry/a.yaml", "id: a\n")
	run("add", "-A")
	run("commit", "-q", "-m", "first")
	first = run("rev-parse", "HEAD")
	write("registry/a.yaml", "id: b\n")
	write("benchmark/go.mod", "module x\n")
	run("add", "-A")
	run("commit", "-q", "-m", "second")
	second = run("rev-parse", "HEAD")
	run("checkout", "-q", "-b", "side")
	write("side.txt", "side\n")
	run("add", "-A")
	run("commit", "-q", "-m", "side")
	side = run("rev-parse", "HEAD")
	run("checkout", "-q", "main")
	return dir, first, second, side
}

// TestResolveExportsThePinnedTree: the pinned commit's tree (not the work tree)
// is exported from the checkout that holds RepoDir into a fresh temporary
// directory, reused within the run and removed by Cleanup; a later run never
// reuses an earlier tree, tampered or not.
func TestResolveExportsThePinnedTree(t *testing.T) {
	t.Cleanup(Cleanup)
	repo, first, _, _ := gitRepo(t)
	scratch := t.TempDir()
	s := Source{Commit: first, RepoDir: filepath.Join(repo, "benchmark"), ScratchDir: scratch}
	dir, commit, err := s.Resolve(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if commit != first || filepath.Dir(dir) != scratch {
		t.Fatalf("Resolve = %s %s", dir, commit)
	}
	got, err := os.ReadFile(filepath.Join(dir, "registry", "a.yaml"))
	if err != nil || string(got) != "id: a\n" {
		t.Fatalf("exported registry/a.yaml = %q, %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "benchmark")); !os.IsNotExist(err) {
		t.Error("a file of a later commit is in the export")
	}
	// Within the run the same export is returned.
	if again, _, err := s.Resolve(context.Background()); err != nil || again != dir {
		t.Fatalf("second Resolve = %s, %v; want %s", again, err, dir)
	}
	// Tamper with it, then start a new run: a fresh export, the old tree unused.
	if err := os.WriteFile(filepath.Join(dir, "registry", "a.yaml"), []byte("tampered\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, ".gitattributes")); err != nil {
		t.Fatal(err)
	}
	exports.Lock()
	exports.dirs = map[string]string{} // a new run: forget this run's exports
	exports.Unlock()
	dir2, _, err := s.Resolve(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if dir2 == dir {
		t.Fatal("a new run reused the earlier export")
	}
	if b, _ := os.ReadFile(filepath.Join(dir2, "registry", "a.yaml")); string(b) != "id: a\n" {
		t.Errorf("new export holds %q", b)
	}
	if _, err := os.Stat(filepath.Join(dir2, ".gitattributes")); err != nil {
		t.Error("new export is partial")
	}
	_ = os.RemoveAll(dir)
	Cleanup()
	if _, err := os.Stat(dir2); !os.IsNotExist(err) {
		t.Error("Cleanup left the export")
	}
	if entries, _ := os.ReadDir(scratch); len(entries) != 0 {
		t.Errorf("scratch root holds %d entries after Cleanup", len(entries))
	}
}

func TestResolveRejects(t *testing.T) {
	t.Cleanup(Cleanup)
	repo, _, _, side := gitRepo(t)
	scratch := t.TempDir()
	cases := map[string]struct {
		s        Source
		notClone bool
	}{
		"short commit":      {Source{Commit: side[:12], RepoDir: repo, ScratchDir: scratch}, false},
		"not in history":    {Source{Commit: side, RepoDir: repo, ScratchDir: scratch}, false},
		"not in this clone": {Source{Commit: strings.Repeat("a", 40), RepoDir: repo, ScratchDir: scratch}, true},
		"not a checkout":    {Source{Commit: side, RepoDir: t.TempDir(), ScratchDir: scratch}, true},
	}
	for name, c := range cases {
		_, _, err := c.s.Resolve(context.Background())
		if err == nil {
			t.Errorf("%s: resolved", name)
			continue
		}
		if errors.Is(err, ErrNotInClone) != c.notClone {
			t.Errorf("%s: ErrNotInClone = %v, want %v (%v)", name, !c.notClone, c.notClone, err)
		}
	}
	if entries, _ := os.ReadDir(scratch); len(entries) != 0 {
		t.Errorf("a rejected pin left %d scratch entries", len(entries))
	}
}

// TestPinMissing: only ErrNotInClone may skip, and never with BENCH_REQUIRE_PIN=1.
func TestPinMissing(t *testing.T) {
	t.Setenv(EnvRequirePin, "")
	if !PinMissing(fmt.Errorf("x: %w", ErrNotInClone)) || PinMissing(errors.New("not in the history of HEAD")) || PinMissing(nil) {
		t.Error("PinMissing without BENCH_REQUIRE_PIN")
	}
	t.Setenv(EnvRequirePin, "1")
	if PinMissing(fmt.Errorf("x: %w", ErrNotInClone)) {
		t.Error("BENCH_REQUIRE_PIN=1 still allows a skip")
	}
}

// TestExportFailures: a git archive failure and an export that does not match
// git ls-tree both fail and leave nothing behind.
func TestExportFailures(t *testing.T) {
	repo, first, _, _ := gitRepo(t)
	scratch := t.TempDir()
	if _, err := export(context.Background(), repo, strings.Repeat("b", 40), scratch); err == nil || !strings.Contains(err.Error(), "git archive") {
		t.Errorf("unknown commit: %v", err)
	}
	dir := t.TempDir()
	if err := untarCommit(t, repo, first, dir); err != nil {
		t.Fatal(err)
	}
	if err := checkTree(context.Background(), repo, first, dir); err != nil {
		t.Fatalf("a faithful export fails: %v", err)
	}
	_ = os.WriteFile(filepath.Join(dir, "extra.txt"), []byte("x"), 0o644)
	if err := checkTree(context.Background(), repo, first, dir); err == nil {
		t.Error("an extra file passes")
	}
	_ = os.Remove(filepath.Join(dir, "extra.txt"))
	_ = os.Remove(filepath.Join(dir, "registry", "a.yaml"))
	if err := checkTree(context.Background(), repo, first, dir); err == nil {
		t.Error("a missing file passes")
	}
	if entries, _ := os.ReadDir(scratch); len(entries) != 0 {
		t.Errorf("a failed export left %d entries", len(entries))
	}
}

// TestResolveRefusesCommittedSymlink: a pinned commit holding a symlink cannot
// be exported.
func TestResolveRefusesCommittedSymlink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need privileges on Windows")
	}
	t.Cleanup(Cleanup)
	repo, _, _, _ := gitRepo(t)
	if err := os.Symlink("registry/a.yaml", filepath.Join(repo, "link")); err != nil {
		t.Fatal(err)
	}
	git := func(args ...string) string {
		cmd := exec.Command("git", append([]string{"-C", repo}, args...)...)
		cmd.Env = GitEnv("GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull,
			"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.invalid", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.invalid")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("add", "link")
	git("commit", "-q", "-m", "link")
	scratch := t.TempDir()
	s := Source{Commit: git("rev-parse", "HEAD"), RepoDir: repo, ScratchDir: scratch}
	if _, _, err := s.Resolve(context.Background()); err == nil || !strings.Contains(err.Error(), "unsupported type") {
		t.Fatalf("Resolve = %v, want the symlink refused", err)
	}
	if entries, _ := os.ReadDir(scratch); len(entries) != 0 {
		t.Errorf("a refused export left %d entries", len(entries))
	}
}

// untarCommit extracts commit's git archive into dir.
func untarCommit(t *testing.T, repo, commit, dir string) error {
	t.Helper()
	out, err := exec.Command("git", "-C", repo, "archive", "--format=tar", commit).Output()
	if err != nil {
		return err
	}
	return untar(bytes.NewReader(out), dir)
}

// TestUntarRejectsEscapes: an archive entry or symlink that leaves the export
// directory is refused.
func TestUntarRejectsEscapes(t *testing.T) {
	mk := func(h *tar.Header, body string) []byte {
		var buf bytes.Buffer
		tw := tar.NewWriter(&buf)
		h.Size = int64(len(body))
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		_, _ = tw.Write([]byte(body))
		_ = tw.Close()
		return buf.Bytes()
	}
	bad := map[string][]byte{
		"dotdot":       mk(&tar.Header{Name: "../x", Typeflag: tar.TypeReg, Mode: 0o644}, "x"),
		"absolute":     mk(&tar.Header{Name: "/x", Typeflag: tar.TypeReg, Mode: 0o644}, "x"),
		"symlink out":  mk(&tar.Header{Name: "a/l", Typeflag: tar.TypeSymlink, Linkname: "../../x"}, ""),
		"symlink abs":  mk(&tar.Header{Name: "l", Typeflag: tar.TypeSymlink, Linkname: "/etc"}, ""),
		"symlink in":   mk(&tar.Header{Name: "a/l", Typeflag: tar.TypeSymlink, Linkname: "b"}, ""),
		"hard link":    mk(&tar.Header{Name: "h", Typeflag: tar.TypeLink, Linkname: "x"}, ""),
		"device entry": mk(&tar.Header{Name: "d", Typeflag: tar.TypeChar}, ""),
	}
	// A chain of symlinks (a -> b -> outside) is refused at its first link.
	var chain bytes.Buffer
	tw := tar.NewWriter(&chain)
	for _, h := range []*tar.Header{
		{Name: "a", Typeflag: tar.TypeSymlink, Linkname: "b"},
		{Name: "b", Typeflag: tar.TypeSymlink, Linkname: "../../etc"},
	} {
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
	}
	_ = tw.Close()
	bad["symlink chain"] = chain.Bytes()
	for name, data := range bad {
		if err := untar(bytes.NewReader(data), t.TempDir()); err == nil {
			t.Errorf("%s: extracted", name)
		}
	}
	dir := t.TempDir()
	if err := untar(bytes.NewReader(mk(&tar.Header{Name: "bin/run.sh", Typeflag: tar.TypeReg, Mode: 0o755}, "#!/bin/sh\n")), dir); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(filepath.Join(dir, "bin", "run.sh"))
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && fi.Mode()&0o111 == 0 {
		t.Error("executable bit lost")
	}
}
