package main

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunFixture(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := run([]string{filepath.Join("testdata", "pulls.json")}, nil, &out, &errOut); code != 0 {
		t.Fatalf("run = %d, stderr %q", code, errOut.String())
	}
	want := "### Registry contributors\n\n" +
		"Thanks to everyone who improved the provider registry in this release:\n\n" +
		"- @Alice\n- @bob\n- @zoe-dev\n"
	if out.String() != want {
		t.Errorf("got:\n%s\nwant:\n%s", out.String(), want)
	}
}

func TestRunStdinSingleObject(t *testing.T) {
	in := strings.NewReader(`{"number": 1, "merged_at": "2026-11-10T09:00:00Z", "user": {"login": "carol", "type": "User"}}`)
	var out, errOut bytes.Buffer
	if code := run(nil, in, &out, &errOut); code != 0 {
		t.Fatalf("run = %d, stderr %q", code, errOut.String())
	}
	if !strings.HasSuffix(out.String(), "- @carol\n") {
		t.Errorf("got %q", out.String())
	}
}

func TestRunNoContributors(t *testing.T) {
	for _, name := range []string{"none.json"} {
		var out, errOut bytes.Buffer
		if code := run([]string{filepath.Join("testdata", name)}, nil, &out, &errOut); code != 0 {
			t.Fatalf("run(%s) = %d", name, code)
		}
		if out.Len() != 0 {
			t.Errorf("run(%s) printed %q, want nothing", name, out.String())
		}
	}
	var out, errOut bytes.Buffer
	if code := run(nil, strings.NewReader(""), &out, &errOut); code != 0 || out.Len() != 0 {
		t.Errorf("empty input: code %d, output %q", code, out.String())
	}
}

func TestRunBadInput(t *testing.T) {
	for _, in := range []string{"not json", `"a string"`, `[{"number": "x"}]`, `[1, 2]`} {
		var out, errOut bytes.Buffer
		if code := run(nil, strings.NewReader(in), &out, &errOut); code != 2 {
			t.Errorf("run(%q) = %d, want 2", in, code)
		}
	}
	var out, errOut bytes.Buffer
	if code := run([]string{filepath.Join(t.TempDir(), "missing.json")}, nil, &out, &errOut); code != 2 {
		t.Errorf("missing file = %d, want 2", code)
	}
	if code := run([]string{"a", "b"}, nil, &out, &errOut); code != 2 {
		t.Errorf("two args = %d, want 2", code)
	}
}

func TestReleaseBranchesCreditNobody(t *testing.T) {
	in := strings.NewReader(`[
  {"number": 1, "merged_at": "2026-11-10T09:00:00Z", "user": {"login": "maint", "type": "User"}, "head": {"ref": "dev"}},
  {"number": 2, "merged_at": "2026-11-10T10:00:00Z", "user": {"login": "maint", "type": "User"}, "head": {"ref": "release-please--branches--main"}},
  {"number": 3, "merged_at": "2026-11-10T11:00:00Z", "user": {"login": "dana", "type": "User"}, "head": {"ref": "feat/registry-groq"}}
]`)
	var out, errOut bytes.Buffer
	if code := run(nil, in, &out, &errOut); code != 0 {
		t.Fatalf("run = %d, stderr %q", code, errOut.String())
	}
	if strings.Contains(out.String(), "@maint") || !strings.HasSuffix(out.String(), "- @dana\n") {
		t.Errorf("got %q, want only @dana credited", out.String())
	}
}
