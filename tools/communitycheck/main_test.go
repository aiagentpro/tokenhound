package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// files are the repository files communitycheck reads.
var files = []string{
	".github/ISSUE_TEMPLATE/bug.yml", ".github/ISSUE_TEMPLATE/false-positive.yml",
	".github/ISSUE_TEMPLATE/provider.yml", ".github/ISSUE_TEMPLATE/surface.yml",
	".github/ISSUE_TEMPLATE/config.yml", ".github/labels.yml", ".github/CODEOWNERS",
	".github/pull_request_template.md", "CITATION.cff", ".all-contributorsrc",
	".pre-commit-hooks.yaml", "examples/pre-commit/.pre-commit-config.yaml",
	"examples/claude-code/settings.json", "examples/github-actions/tokenhound.yml",
}

// copyRepo copies the files communitycheck reads into a new root.
func copyRepo(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	for _, f := range files {
		data, err := os.ReadFile(filepath.Join("..", "..", filepath.FromSlash(f)))
		if err != nil {
			t.Fatal(err)
		}
		dst := filepath.Join(root, filepath.FromSlash(f))
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dst, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func edit(t *testing.T, root, file, old, new string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(file))
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), old) {
		t.Fatalf("%s lacks %q", file, old)
	}
	if err := os.WriteFile(p, []byte(strings.Replace(string(data), old, new, 1)), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestRepositoryPasses(t *testing.T) {
	var out, errb bytes.Buffer
	if code := run([]string{"-root", filepath.Join("..", "..")}, &out, &errb); code != 0 {
		t.Fatalf("exit %d:\n%s%s", code, out.String(), errb.String())
	}
}

// oldActionRepo is the separate Action repository that was never created; it is spelled
// in two parts so a grep for it finds only CHANGELOG history.
const oldActionRepo = "aiagentpro/tokenhound" + "-action"

// TestActionPinnedRefsPass: the example may pin the Action to a pre-release tag or to a
// full commit SHA with the tag in a comment.
func TestActionPinnedRefsPass(t *testing.T) {
	for _, ref := range []string{
		"v1.2.3-rc.1",
		"0123456789abcdef0123456789abcdef01234567 # v1.0.0",
	} {
		t.Run(ref, func(t *testing.T) {
			root := copyRepo(t)
			edit(t, root, "examples/github-actions/tokenhound.yml", "uses: aiagentpro/tokenhound/dist/github-action@v1.0.0", "uses: aiagentpro/tokenhound/dist/github-action@"+ref)
			var out, errb bytes.Buffer
			if code := run([]string{"-root", root}, &out, &errb); code != 0 {
				t.Fatalf("exit %d:\n%s%s", code, out.String(), errb.String())
			}
		})
	}
}

func TestProblems(t *testing.T) {
	fp := ".github/ISSUE_TEMPLATE/false-positive.yml"
	cases := []struct {
		name string
		mut  func(t *testing.T, root string)
		want string
	}{
		{"missing form", func(t *testing.T, root string) {
			if err := os.Remove(filepath.Join(root, ".github", "ISSUE_TEMPLATE", "surface.yml")); err != nil {
				t.Fatal(err)
			}
		}, ".github/ISSUE_TEMPLATE/surface.yml:1: missing or unreadable"},
		{"no warning", func(t *testing.T, root string) {
			edit(t, root, ".github/ISSUE_TEMPLATE/bug.yml", "**Never paste a full key**", "Please be careful")
		}, `bug.yml:5: body[0]: the first element must warn "Never paste a full key"`},
		{"extra false-positive field", func(t *testing.T, root string) {
			edit(t, root, fp, "  - type: input\n    id: detector", "  - type: textarea\n    id: context\n    attributes:\n      label: Context\n  - type: input\n    id: detector")
		}, "the false-positive form must ask only for [finding-id detector redacted]"},
		{"bad finding id placeholder", func(t *testing.T, root string) {
			edit(t, root, fp, "placeholder: th_0123456789abcdef", "placeholder: th_0123")
		}, `finding id placeholder "th_0123"`},
		{"unknown label", func(t *testing.T, root string) {
			edit(t, root, ".github/ISSUE_TEMPLATE/provider.yml", "labels: [registry, provider]", "labels: [registry, providers]")
		}, `provider.yml:3: label "providers" is not in .github/labels.yml`},
		{"duplicate id", func(t *testing.T, root string) {
			edit(t, root, ".github/ISSUE_TEMPLATE/bug.yml", "id: expected", "id: command")
		}, `duplicate id "command"`},
		{"unknown element type", func(t *testing.T, root string) {
			edit(t, root, ".github/ISSUE_TEMPLATE/bug.yml", "type: dropdown", "type: select")
		}, `unknown type "select"`},
		{"blank issues", func(t *testing.T, root string) {
			edit(t, root, ".github/ISSUE_TEMPLATE/config.yml", "blank_issues_enabled: false", "blank_issues_enabled: true")
		}, "config.yml:3: blank_issues_enabled must be false"},
		{"no advisory link", func(t *testing.T, root string) {
			edit(t, root, ".github/ISSUE_TEMPLATE/config.yml", "/security/advisories/new", "/issues/new")
		}, "no contact link to private security advisories"},
		{"bad labels file", func(t *testing.T, root string) {
			edit(t, root, ".github/labels.yml", "  - name: fuzz\n", "  - name: fuzzing\n")
		}, `.github/labels.yml:1: required label "fuzz" is missing`},
		{"possible-secret label", func(t *testing.T, root string) {
			edit(t, root, ".github/labels.yml", "  - name: possible-secret\n", "  - name: possible-secrets\n")
		}, "the possible-secret label that .github/workflows/issue-guard.yml adds is missing"},
		{"citation email", func(t *testing.T, root string) {
			edit(t, root, "CITATION.cff", "  - alias: aiagentpro", "  - alias: aiagentpro\n    email: someone@example.org")
		}, "authors[0]: email is set"},
		{"all-contributors json", func(t *testing.T, root string) {
			edit(t, root, ".all-contributorsrc", `"projectName"`, `projectName`)
		}, ".all-contributorsrc:1: not valid JSON"},
		{"codeowners", func(t *testing.T, root string) {
			edit(t, root, ".github/CODEOWNERS", "/internal/netx/ @aiagentpro", "")
		}, ".github/CODEOWNERS:1: /internal/netx/ has no owner line"},
		{"pr template", func(t *testing.T, root string) {
			edit(t, root, ".github/pull_request_template.md", "em or en dashes", "fancy punctuation")
		}, `the checklist lacks "em or en dashes"`},
		{"pre-commit hook id", func(t *testing.T, root string) {
			edit(t, root, "examples/pre-commit/.pre-commit-config.yaml", "- id: tokenhound-pre-push", "- id: tokenhound-push")
		}, `hook "tokenhound-push" is not defined`},
		{"claude code hook", func(t *testing.T, root string) {
			edit(t, root, "examples/claude-code/settings.json", `"tokenhound hook run --agent claude-code --event session-end"`, `"echo"`)
		}, "no SessionEnd hook running tokenhound"},
		{"action example", func(t *testing.T, root string) {
			edit(t, root, "examples/github-actions/tokenhound.yml", "uses: aiagentpro/tokenhound/dist/github-action@v1.0.0", "uses: someone/else@v1")
		}, "examples/github-actions/tokenhound.yml:1: not a workflow using aiagentpro/tokenhound/dist/github-action@<release tag or commit SHA>"},
		{"action moving tag", func(t *testing.T, root string) {
			edit(t, root, "examples/github-actions/tokenhound.yml", "uses: aiagentpro/tokenhound/dist/github-action@v1.0.0", "uses: aiagentpro/tokenhound/dist/github-action@v1")
		}, "examples/github-actions/tokenhound.yml:26: aiagentpro/tokenhound/dist/github-action@v1 is not pinned to a release tag (vX.Y.Z) or a full commit SHA"},
		{"action branch ref", func(t *testing.T, root string) {
			edit(t, root, "examples/github-actions/tokenhound.yml", "uses: aiagentpro/tokenhound/dist/github-action@v1.0.0", "uses: aiagentpro/tokenhound/dist/github-action@main")
		}, "github-action@main is not pinned"},
		{"action old repository", func(t *testing.T, root string) {
			edit(t, root, "examples/github-actions/tokenhound.yml", "uses: aiagentpro/tokenhound/dist/github-action@v1.0.0", "uses: "+oldActionRepo+"@v1.0.0")
		}, "examples/github-actions/tokenhound.yml:26: " + oldActionRepo + " is not the Action"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			root := copyRepo(t)
			c.mut(t, root)
			var out, errb bytes.Buffer
			if code := run([]string{"-root", root}, &out, &errb); code != 1 {
				t.Fatalf("exit %d, want 1:\n%s", code, out.String())
			}
			if !strings.Contains(out.String(), c.want) {
				t.Fatalf("output lacks %q:\n%s", c.want, out.String())
			}
		})
	}
}

func TestUsage(t *testing.T) {
	var out, errb bytes.Buffer
	if code := run([]string{"extra"}, &out, &errb); code != 2 {
		t.Errorf("extra argument: exit %d", code)
	}
	if code := run([]string{"-root", t.TempDir()}, &out, &errb); code != 2 {
		t.Errorf("no .github: exit %d", code)
	}
}
