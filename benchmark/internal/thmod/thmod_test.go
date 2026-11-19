package thmod

import (
	"archive/tar"
	"bytes"
	"context"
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
// is exported from the checkout that holds RepoDir, a subdirectory included,
// and reused on the next call.
func TestResolveExportsThePinnedTree(t *testing.T) {
	repo, first, _, _ := gitRepo(t)
	cache := t.TempDir()
	s := Source{Commit: first, RepoDir: filepath.Join(repo, "benchmark"), CacheDir: cache}
	dir, commit, err := s.Resolve(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if commit != first || dir != filepath.Join(cache, first) {
		t.Fatalf("Resolve = %s %s", dir, commit)
	}
	got, err := os.ReadFile(filepath.Join(dir, "registry", "a.yaml"))
	if err != nil || string(got) != "id: a\n" {
		t.Fatalf("exported registry/a.yaml = %q, %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "benchmark")); !os.IsNotExist(err) {
		t.Error("a file of a later commit is in the export")
	}
	// A second call reuses the export (a marker file proves completeness).
	if err := os.WriteFile(filepath.Join(dir, "registry", "a.yaml"), []byte("reused\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	dir2, _, err := s.Resolve(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir2, "registry", "a.yaml")); string(b) != "reused\n" {
		t.Error("the export was not reused")
	}
	entries, _ := os.ReadDir(cache)
	if len(entries) != 1 {
		t.Errorf("cache holds %d entries, want only the export (no temporary directory left)", len(entries))
	}
}

func TestResolveRejects(t *testing.T) {
	repo, _, _, side := gitRepo(t)
	cache := t.TempDir()
	cases := map[string]Source{
		"short commit":      {Commit: side[:12], RepoDir: repo, CacheDir: cache},
		"not in history":    {Commit: side, RepoDir: repo, CacheDir: cache},
		"not in this clone": {Commit: strings.Repeat("a", 40), RepoDir: repo, CacheDir: cache},
		"not a checkout":    {Commit: side, RepoDir: t.TempDir(), CacheDir: cache},
	}
	for name, s := range cases {
		if _, _, err := s.Resolve(context.Background()); err == nil {
			t.Errorf("%s: resolved", name)
		}
	}
	if entries, _ := os.ReadDir(cache); len(entries) != 0 {
		t.Errorf("a rejected pin left %d cache entries", len(entries))
	}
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
		"device entry": mk(&tar.Header{Name: "d", Typeflag: tar.TypeChar}, ""),
	}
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
