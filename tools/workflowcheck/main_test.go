package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const sha = "3d3c42e5aac5ba805825da76410c181273ba90b1"

const goodWorkflow = `name: ok
on: [push]
permissions:
  contents: read
jobs:
  build:
    runs-on: ubuntu-latest
    permissions:
      contents: write
      id-token: write
    steps:
      - uses: actions/checkout@` + sha + ` # v7.0.1
      - uses: ./.github/actions/local
      - uses: docker://alpine@sha256:` + "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef" + `
      - run: echo hi
  reuse:
    uses: org/repo/.github/workflows/x.yml@` + sha + `
`

func TestCheck(t *testing.T) {
	cases := []struct {
		name string
		yml  string
		want []string // substrings of each expected problem, in order
	}{
		{"pass", goodWorkflow, nil},
		{"unpinned step", strings.Replace(goodWorkflow, "actions/checkout@"+sha, "foo/bar@v1", 1),
			[]string{"w.yml:12: job \"build\": foo/bar@v1 is not pinned to a full 40-hex commit SHA"}},
		{"short sha", strings.Replace(goodWorkflow, "actions/checkout@"+sha, "foo/bar@3d3c42e", 1),
			[]string{"w.yml:12: job \"build\": foo/bar@3d3c42e is not pinned"}},
		{"unpinned reusable workflow", strings.Replace(goodWorkflow, "x.yml@"+sha, "x.yml@main", 1),
			[]string{"w.yml:17: job \"reuse\": org/repo/.github/workflows/x.yml@main is not pinned"}},
		{"docker by tag", strings.Replace(goodWorkflow, "docker://alpine@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef", "docker://alpine:3", 1),
			[]string{"w.yml:14: job \"build\": docker://alpine:3 is not pinned by @sha256: digest"}},
		{"broad top-level write", strings.Replace(goodWorkflow, "permissions:\n  contents: read\n", "permissions:\n  contents: write\n", 1),
			[]string{"w.yml:4: top-level permissions must be exactly contents: read"}},
		{"extra top-level scope", strings.Replace(goodWorkflow, "permissions:\n  contents: read\n", "permissions:\n  contents: read\n  id-token: write\n", 1),
			[]string{"top-level permissions must be exactly contents: read"}},
		{"top-level write-all", strings.Replace(goodWorkflow, "permissions:\n  contents: read\n", "permissions: write-all\n", 1),
			[]string{"w.yml:3: top-level permissions must be exactly contents: read"}},
		{"top-level empty", strings.Replace(goodWorkflow, "permissions:\n  contents: read\n", "permissions: {}\n", 1),
			[]string{"top-level permissions must be exactly contents: read"}},
		{"top-level missing", strings.Replace(goodWorkflow, "permissions:\n  contents: read\n", "", 1),
			[]string{"top-level permissions missing"}},
		{"job write-all", strings.Replace(goodWorkflow, "    permissions:\n      contents: write\n      id-token: write\n", "    permissions: write-all\n", 1),
			[]string{"w.yml:8: job \"build\": permissions write-all is too broad"}},
		{"flow style top-level", strings.Replace(goodWorkflow, "permissions:\n  contents: read\n", "permissions: {contents: read}\n", 1), nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			probs, err := check("w.yml", []byte(tc.yml))
			if err != nil {
				t.Fatalf("check: %v", err)
			}
			if len(probs) != len(tc.want) {
				t.Fatalf("got %d problems %v, want %d", len(probs), probs, len(tc.want))
			}
			for i, w := range tc.want {
				if !strings.Contains(probs[i].String(), w) {
					t.Errorf("problem %d = %q, want it to contain %q", i, probs[i].String(), w)
				}
			}
		})
	}
}

func TestCheckEmpty(t *testing.T) {
	for _, yml := range []string{"", "\n\n", "# only a comment\n", "---\n# comment\n"} {
		probs, err := check("w.yml", []byte(yml))
		if err != nil {
			t.Fatalf("check(%q): %v", yml, err)
		}
		if len(probs) != 1 || probs[0].String() != "w.yml:1: workflow is empty" {
			t.Errorf("check(%q) = %v, want one \"workflow is empty\"", yml, probs)
		}
	}
}

func TestRunFiles(t *testing.T) {
	dir := t.TempDir()
	good := filepath.Join(dir, "good.yml")
	bad := filepath.Join(dir, "bad.yml")
	broken := filepath.Join(dir, "broken.yml")
	write(t, good, goodWorkflow)
	write(t, bad, strings.Replace(goodWorkflow, "actions/checkout@"+sha, "foo/bar@v1", 1))
	write(t, broken, "jobs: [\n")

	var out, errOut bytes.Buffer
	if code := run([]string{good}, &out, &errOut); code != 0 {
		t.Fatalf("run(good) = %d, want 0; out=%q err=%q", code, out.String(), errOut.String())
	}
	out.Reset()
	errOut.Reset()
	if code := run([]string{good, bad}, &out, &errOut); code != 1 {
		t.Fatalf("run(bad) = %d, want 1", code)
	}
	want := filepath.ToSlash(bad) + ":12: job \"build\": foo/bar@v1 is not pinned"
	if !strings.Contains(out.String(), want) {
		t.Errorf("output %q does not name %q", out.String(), want)
	}
	if code := run([]string{broken}, &out, &errOut); code != 2 {
		t.Errorf("run(broken) = %d, want 2", code)
	}
	if code := run([]string{filepath.Join(dir, "missing.yml")}, &out, &errOut); code != 2 {
		t.Errorf("run(missing) = %d, want 2", code)
	}
}

// TestRepoWorkflows proves the repository's own workflows, release.yml included, pass.
func TestRepoWorkflows(t *testing.T) {
	files, err := workflowFiles(filepath.Join("..", "..", workflowsDir))
	if err != nil {
		t.Fatalf("list workflows: %v", err)
	}
	var sawRelease bool
	for _, f := range files {
		if filepath.Base(f) == "release.yml" {
			sawRelease = true
		}
	}
	if !sawRelease {
		t.Fatalf("release.yml not found among %v", files)
	}
	var out, errOut bytes.Buffer
	if code := run(files, &out, &errOut); code != 0 {
		t.Fatalf("repo workflows fail the check (exit %d):\n%s%s", code, out.String(), errOut.String())
	}
}

func write(t *testing.T, name, content string) {
	t.Helper()
	if err := os.WriteFile(name, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}
