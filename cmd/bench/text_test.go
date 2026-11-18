package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aiagentpro/agent-leak-benchmark/internal/thmod"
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
