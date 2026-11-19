package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aiagentpro/tokenhound/benchmark/internal/thmod"
)

// repoFiles lists what git would commit: tracked files plus untracked files that
// are not ignored, so build/ and anything else gitignored is never read.
func repoFiles(t *testing.T) (string, []string) {
	t.Helper()
	root, _ := filepath.Abs(filepath.Join("..", ".."))
	cmd := exec.Command("git", "-C", root, "ls-files", "--cached", "--others", "--exclude-standard", "-z")
	cmd.Env = thmod.GitEnv()
	out, err := cmd.Output()
	if err != nil {
		t.Skip("not a git work tree")
	}
	var files []string
	for _, f := range strings.Split(string(out), "\x00") {
		if f != "" {
			files = append(files, f)
		}
	}
	if len(files) == 0 {
		t.Fatal("git lists no files")
	}
	return root, files
}

// TestRepoTextIsASCII: every committed text file is ASCII, so no em dash, en dash
// or ellipsis character can slip in.
func TestRepoTextIsASCII(t *testing.T) {
	root, files := repoFiles(t)
	for _, f := range files {
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(f)))
		if err != nil {
			continue // listed but deleted in the work tree
		}
		for i, b := range data {
			if b > 0x7e || (b < 0x20 && b != '\n' && b != '\t') {
				t.Errorf("%s: byte %d is not printable ASCII", f, i)
				break
			}
		}
	}
}

// TestNoTemplateIsIgnored: no template file is ignored by any git ignore rule,
// including the developer's own global excludes (agent files such as
// .claude/settings.local.json often are). An ignored template is never committed,
// so a clean clone would generate a different corpus and could not reproduce the
// published results. It runs git with the caller's config on purpose.
func TestNoTemplateIsIgnored(t *testing.T) {
	root, _ := filepath.Abs(filepath.Join("..", ".."))
	var tpls []string
	err := filepath.WalkDir(filepath.Join(root, "templates"), func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		tpls = append(tpls, filepath.ToSlash(rel))
		return nil
	})
	if err != nil || len(tpls) == 0 {
		t.Fatalf("no templates: %v", err)
	}
	cmd := exec.Command("git", "-C", root, "check-ignore", "--stdin", "-z")
	cmd.Stdin = strings.NewReader(strings.Join(tpls, "\x00") + "\x00")
	out, err := cmd.Output()
	var ee *exec.ExitError
	switch {
	case err == nil:
		t.Fatalf("ignored templates (add them to the !/templates/** rule in .gitignore): %s",
			strings.ReplaceAll(strings.TrimRight(string(out), "\x00"), "\x00", ", "))
	case errors.As(err, &ee) && ee.ExitCode() == 1:
		// exit 1: none of the paths is ignored
	default:
		t.Skip("not a git work tree")
	}
}
