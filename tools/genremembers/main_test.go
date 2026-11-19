package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aiagentpro/tokenhound/internal/registry"
)

const repoRoot = "../.."

func call(args ...string) (int, string) {
	var out, errb bytes.Buffer
	code := run(args, &out, &errb)
	return code, out.String() + errb.String()
}

func TestRepositoryPageMatchesRegistry(t *testing.T) {
	if code, out := call("-root", repoRoot, "-check"); code != 0 {
		t.Fatalf("exit %d: %s", code, out)
	}
}

func TestPageListsEverySurface(t *testing.T) {
	reg, _, err := registry.Default()
	if err != nil {
		t.Fatal(err)
	}
	page := Render(reg.Surfaces())
	for _, s := range reg.Surfaces() {
		for _, want := range []string{"## " + s.Name + "\n", "### Surface `" + s.ID + "`", "- Format: " + FormatName(s.Parse)} {
			if !strings.Contains(page, want) {
				t.Errorf("surface %s: page lacks %q", s.ID, want)
			}
		}
		for _, p := range append(append(append([]string{}, s.Paths.MacOS...), s.Paths.Linux...), s.Paths.Windows...) {
			if !strings.Contains(page, "`"+p+"`") {
				t.Errorf("surface %s: page lacks path %q", s.ID, p)
			}
		}
		for _, f := range s.Fields {
			if !strings.Contains(page, "`"+f+"`") {
				t.Errorf("surface %s: page lacks field %q", s.ID, f)
			}
		}
	}
	// The Claude Code allowlist note is the post's lead example.
	for _, want := range []string{"permissions.allow[] holds the commands approved with 'don't ask again'", "`~/.claude/settings.local.json`", "| Windows | `%USERPROFILE%\\.claude\\settings.json`"} {
		if !strings.Contains(page, want) {
			t.Errorf("page lacks %q", want)
		}
	}
	for _, r := range page {
		if r > 0x7e && r != '\n' {
			t.Fatalf("page holds non-ASCII %U", r)
		}
	}
}

func TestRenderGroupsByNameAndNotesUnconfirmedVersions(t *testing.T) {
	page := Render([]registry.Surface{
		{ID: "a-one", Name: "Agent A", Parse: "json", Fields: []string{"env.*"}, Note: "First. " + unconfirmedNote, TestedVersion: "1.0",
			Paths: registry.SurfacePaths{MacOS: []string{"~/.a"}, Linux: []string{"~/.a"}}},
		{ID: "b", Name: "Agent B", Parse: "new-format", Fields: []string{"x|y"}},
		{ID: "a-two", Name: "Agent A", Parse: "jsonl", Note: "Plain note."},
	})
	if strings.Count(page, "## Agent A\n") != 1 || strings.Index(page, "`a-two`") > strings.Index(page, "## Agent B") {
		t.Errorf("surfaces not grouped by name in first-seen order:\n%s", page)
	}
	for _, want := range []string{
		"- Registry note: First.\n", "- Tested version: `1.0` (see [tested versions](#tested-versions))\n",
		"## Tested versions\n\nThe tested versions of these surfaces come from vendor documentation and are\nnot yet confirmed on an install: `a-one`.\n",
		"- Format: `new-format`", "`x\\|y`", "| Windows | none |", "- Registry note: Plain note.\n",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("page lacks %q:\n%s", want, page)
		}
	}
	if strings.Contains(page, unconfirmedNote) {
		t.Error("the unconfirmed sentence was kept in the note")
	}
}

func TestCheckFailsOnDriftAndWriteFixesIt(t *testing.T) {
	root := t.TempDir()
	if code, out := call("-root", root, "-check"); code != 1 || !strings.Contains(out, Page+" is missing") {
		t.Fatalf("missing page: exit %d: %s", code, out)
	}
	if code, out := call("-root", root); code != 0 || !strings.Contains(out, "wrote") {
		t.Fatalf("write: exit %d: %s", code, out)
	}
	if code, out := call("-root", root); code != 0 || !strings.Contains(out, "up to date") {
		t.Fatalf("second write: exit %d: %s", code, out)
	}
	path := filepath.Join(root, Page)
	data, _ := os.ReadFile(path)
	if err := os.WriteFile(path, bytes.Replace(data, []byte("Format: JSON"), []byte("Format: XML"), 1), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, out := call("-root", root, "-check"); code != 1 || !strings.Contains(out, "differs from what the surface registry generates") {
		t.Fatalf("drift: exit %d: %s", code, out)
	}
	if code, _ := call("-root", root, "extra"); code != 2 {
		t.Fatalf("stray argument: exit %d, want 2", code)
	}
	if code, _ := call("-bogus"); code != 2 {
		t.Fatalf("bad flag: exit %d, want 2", code)
	}
}
