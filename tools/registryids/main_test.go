package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/goccy/go-yaml"
)

const openai = `id: openai
patterns:
  - name: project-key
  - name: user-key
`

func idsOf(files ...string) ids {
	s := newIDs()
	for _, f := range files {
		var pf providerFile
		if err := yaml.Unmarshal([]byte(f), &pf); err != nil {
			panic(err)
		}
		s.add(pf)
	}
	return s
}

func TestCompare(t *testing.T) {
	base := idsOf(openai, "id: anthropic\naliases: [claude]\npatterns:\n  - name: api-key\n")
	cases := []struct {
		name string
		cur  ids
		want []string
	}{
		{"unchanged", base, nil},
		{"pattern removed", idsOf("id: openai\npatterns:\n  - name: project-key\n", "id: anthropic\naliases: [claude]\npatterns:\n  - name: api-key\n"),
			[]string{"openai.user-key"}},
		{"provider renamed with alias", idsOf(
			"id: open-ai\naliases: [openai]\npatterns:\n  - name: project-key\n  - name: user-key\n",
			"id: anthropic\naliases: [claude]\npatterns:\n  - name: api-key\n"), nil},
		{"provider renamed without alias", idsOf(
			"id: open-ai\npatterns:\n  - name: project-key\n  - name: user-key\n",
			"id: anthropic\naliases: [claude]\npatterns:\n  - name: api-key\n"),
			[]string{"openai", "openai.project-key", "openai.user-key"}},
		{"aliased but pattern dropped", idsOf(
			"id: open-ai\naliases: [openai]\npatterns:\n  - name: project-key\n",
			"id: anthropic\naliases: [claude]\npatterns:\n  - name: api-key\n"),
			[]string{"openai.user-key"}},
		{"baseline alias removed", idsOf(openai, "id: anthropic\npatterns:\n  - name: api-key\n"), []string{"claude"}},
		{"deprecated keeps id", idsOf(openai, "id: anthropic\ndeprecated: true\naliases: [claude]\npatterns:\n  - name: api-key\n    deprecated: true\n"), nil},
	}
	for _, tc := range cases {
		if got := compare(base, tc.cur); !slices.Equal(got, tc.want) {
			t.Errorf("%s: compare = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestIsProviderFile(t *testing.T) {
	for name, want := range map[string]bool{
		"registry/providers/openai.yaml":    true,
		"registry/providers/x.yml":          true,
		"registry/providers/_template.yaml": false,
		"registry/providers/.gitkeep":       false,
		"registry/providers/README.md":      false,
	} {
		if isProviderFile(name) != want {
			t.Errorf("isProviderFile(%q) != %v", name, want)
		}
	}
}

func TestFakeGitErrors(t *testing.T) {
	var out, errOut bytes.Buffer
	none := func(string, ...string) ([]byte, bool) { return nil, false }
	if code := check(".", none, &out, &errOut); code != 2 {
		t.Errorf("no git: exit %d", code)
	}
	noBase := func(_ string, args ...string) ([]byte, bool) {
		if args[0] == "rev-parse" && args[1] == "--show-toplevel" {
			return []byte(t.TempDir() + "\n"), true
		}
		return nil, false
	}
	out.Reset()
	if code := check(".", noBase, &out, &errOut); code != 0 || !strings.Contains(out.String(), "nothing to check") {
		t.Errorf("no baseline: exit %d, %q", code, out.String())
	}
	lsFails := func(_ string, args ...string) ([]byte, bool) {
		switch args[0] {
		case "rev-parse":
			return []byte(t.TempDir() + "\n"), true
		case "-c": // -c versionsort.suffix=- tag ...
			return []byte("v0.2.0\n"), true
		}
		return nil, false
	}
	errOut.Reset()
	if code := check(".", lsFails, &out, &errOut); code != 2 || !strings.Contains(errOut.String(), "at v0.2.0") {
		t.Errorf("ls-tree fails: exit %d, %q", code, errOut.String())
	}
	badYAML := func(_ string, args ...string) ([]byte, bool) {
		switch args[0] {
		case "rev-parse":
			return []byte(t.TempDir() + "\n"), true
		case "-c": // -c versionsort.suffix=- tag ...
			return nil, true
		case "ls-tree":
			return []byte("registry/providers/x.yaml\n"), true
		case "show":
			return []byte("id: [unclosed"), true
		}
		return nil, false
	}
	errOut.Reset()
	if code := check(".", badYAML, &out, &errOut); code != 2 || !strings.Contains(errOut.String(), "cannot parse registry/providers/x.yaml") {
		t.Errorf("bad yaml: exit %d, %q", code, errOut.String())
	}
}

// gitRepo creates a repository whose main branch holds the given provider files.
func gitRepo(t *testing.T, files map[string]string) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	dir := t.TempDir()
	gitT(t, dir, "init", "-q", "-b", "main")
	gitT(t, dir, "config", "user.email", "test@example.com")
	gitT(t, dir, "config", "user.name", "test")
	gitT(t, dir, "config", "commit.gpgsign", "false")
	gitT(t, dir, "config", "tag.gpgsign", "false")
	writeProviders(t, dir, files)
	gitT(t, dir, "add", "registry")
	gitT(t, dir, "commit", "-q", "-m", "base")
	return dir
}

func gitT(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func writeProviders(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	p := filepath.Join(dir, "registry", "providers")
	if err := os.MkdirAll(p, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(p, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestRealGit(t *testing.T) {
	dir := gitRepo(t, map[string]string{"openai.yaml": openai, "_template.yaml": "id: example\n"})

	var out, errOut bytes.Buffer
	if code := run(dir, &out, &errOut); code != 0 || !strings.Contains(out.String(), "from main") {
		t.Fatalf("unchanged: exit %d, %q %q", code, out.String(), errOut.String())
	}

	// Remove a pattern: the id check fails naming it.
	writeProviders(t, dir, map[string]string{"openai.yaml": "id: openai\npatterns:\n  - name: project-key\n"})
	out.Reset()
	errOut.Reset()
	if code := run(dir, &out, &errOut); code != 1 || !strings.Contains(errOut.String(), "  openai.user-key\n") {
		t.Fatalf("removed: exit %d, %q", code, errOut.String())
	}

	// Rename the provider and keep the old id as an alias: passes.
	if err := os.Remove(filepath.Join(dir, "registry", "providers", "openai.yaml")); err != nil {
		t.Fatal(err)
	}
	writeProviders(t, dir, map[string]string{"open-ai.yaml": "id: open-ai\naliases: [openai]\npatterns:\n  - name: project-key\n  - name: user-key\n"})
	errOut.Reset()
	if code := run(dir, &out, &errOut); code != 0 {
		t.Fatalf("aliased: exit %d, %q", code, errOut.String())
	}

	// A v* tag wins over main; the latest by version order is used.
	gitT(t, dir, "add", "registry")
	gitT(t, dir, "commit", "-q", "-m", "rename")
	gitT(t, dir, "tag", "v0.9.0")
	gitT(t, dir, "tag", "v0.10.0")
	gitT(t, dir, "tag", "v0.10.0-rc.1")
	out.Reset()
	if code := run(dir, &out, &errOut); code != 0 || !strings.Contains(out.String(), "from v0.10.0 ") {
		t.Fatalf("tag baseline: exit %d, %q", code, out.String())
	}
}

// TestRealGitOriginMain covers the CI case before the first tag: a clone where only
// origin/main exists.
func TestRealGitOriginMain(t *testing.T) {
	src := gitRepo(t, map[string]string{"openai.yaml": openai})
	clone := filepath.Join(t.TempDir(), "clone")
	gitT(t, src, "clone", "-q", src, clone)
	gitT(t, clone, "checkout", "-q", "-b", "feature")
	gitT(t, clone, "branch", "-D", "main")
	writeProviders(t, clone, map[string]string{"openai.yaml": "id: openai\npatterns:\n  - name: project-key\n"})
	var out, errOut bytes.Buffer
	code := run(clone, &out, &errOut)
	if code != 1 || !strings.Contains(errOut.String(), "  openai.user-key\n") || !strings.Contains(errOut.String(), "origin/main") {
		t.Fatalf("origin/main baseline: exit %d, stdout %q, stderr %q", code, out.String(), errOut.String())
	}
}

func TestRealGitNoBaseline(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	dir := t.TempDir()
	gitT(t, dir, "init", "-q", "-b", "trunk")
	var out, errOut bytes.Buffer
	if code := run(dir, &out, &errOut); code != 0 || !strings.Contains(out.String(), "nothing to check") {
		t.Fatalf("no baseline: exit %d, %q %q", code, out.String(), errOut.String())
	}
}
