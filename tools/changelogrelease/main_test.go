package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func fixture(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// copyFixture copies a fixture into a temp dir so cut can rewrite it.
func copyFixture(t *testing.T, name string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "CHANGELOG.md")
	if err := os.WriteFile(p, []byte(fixture(t, name)), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestCut(t *testing.T) {
	cases := []struct {
		in, want, version, date string
	}{
		{"first.md", "first.want.md", "0.1.0", "2026-11-17"},
		{"second.md", "second.want.md", "0.1.1", "2026-11-20"},
	}
	for _, tc := range cases {
		t.Run(tc.in, func(t *testing.T) {
			p := copyFixture(t, tc.in)
			var out, errOut bytes.Buffer
			if code := run([]string{"cut", "-file", p, tc.version, tc.date}, &out, &errOut); code != 0 {
				t.Fatalf("cut = %d, stderr %q", code, errOut.String())
			}
			got, _ := os.ReadFile(p)
			if want := fixture(t, tc.want); string(got) != want {
				t.Errorf("cut result:\n%s\nwant:\n%s", got, want)
			}
		})
	}
}

func TestCutNoLinkDefinitions(t *testing.T) {
	got, reason := cut(fixture(t, "nolinks.md"), "1.0.0", "2026-12-01")
	if reason != "" {
		t.Fatal(reason)
	}
	want := "# Changelog\n\n## [Unreleased]\n\n## [1.0.0] - 2026-12-01\n\n- Only change.\n"
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestCutRefuses(t *testing.T) {
	cases := []struct {
		name, fixture, version, date string
		code                         int
		msg                          string
	}{
		{"empty unreleased", "empty.md", "0.2.0", "2026-11-17", 1, "Unreleased section is empty"},
		{"version exists", "second.md", "0.1.0", "2026-11-17", 1, "version 0.1.0 already has a section"},
		{"already cut is not cut twice", "first.want.md", "0.1.0", "2026-11-17", 1, "already has a section"},
		{"bad version", "first.md", "v0.1.0", "2026-11-17", 2, "is not X.Y.Z"},
		{"bad date", "first.md", "0.1.0", "17 Nov 2026", 2, "is not YYYY-MM-DD"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := copyFixture(t, tc.fixture)
			before, _ := os.ReadFile(p)
			var out, errOut bytes.Buffer
			if code := run([]string{"cut", "-file", p, tc.version, tc.date}, &out, &errOut); code != tc.code {
				t.Fatalf("cut = %d, want %d; stderr %q", code, tc.code, errOut.String())
			}
			if !strings.Contains(errOut.String(), tc.msg) {
				t.Errorf("stderr %q does not contain %q", errOut.String(), tc.msg)
			}
			if after, _ := os.ReadFile(p); !bytes.Equal(before, after) {
				t.Error("a refused cut changed the file")
			}
		})
	}
	if _, reason := cut("# Changelog\n", "0.1.0", "2026-11-17"); reason == "" {
		t.Error("cut without an Unreleased section succeeded")
	}
}

func TestNotes(t *testing.T) {
	p := copyFixture(t, "second.want.md")
	var out, errOut bytes.Buffer
	if code := run([]string{"notes", "-file", p, "0.1.1"}, &out, &errOut); code != 0 {
		t.Fatalf("notes = %d, stderr %q", code, errOut.String())
	}
	if want := "### Fixed\n\n- A bug.\n"; out.String() != want {
		t.Errorf("notes 0.1.1 = %q, want %q", out.String(), want)
	}
	out.Reset()
	// The last section stops before the link definitions.
	if code := run([]string{"notes", "-file", p, "0.1.0"}, &out, &errOut); code != 0 {
		t.Fatalf("notes 0.1.0 = %d", code)
	}
	if want := "### Added\n\n- First feature.\n"; out.String() != want {
		t.Errorf("notes 0.1.0 = %q, want %q", out.String(), want)
	}
	errOut.Reset()
	if code := run([]string{"notes", "-file", p, "9.9.9"}, &out, &errOut); code != 1 {
		t.Errorf("notes for a missing version = %d, want 1", code)
	}
	if code := run([]string{"notes", "-file", p, unreleased}, &out, &errOut); code != 1 {
		t.Errorf("notes for an empty section = %d, want 1", code)
	}
}

func TestUsage(t *testing.T) {
	for _, args := range [][]string{nil, {"cut"}, {"notes"}, {"tag", "1.0.0"}, {"cut", "-nope", "1.0.0", "2026-11-17"}} {
		var out, errOut bytes.Buffer
		if code := run(args, &out, &errOut); code != 2 {
			t.Errorf("run(%q) = %d, want 2", args, code)
		}
	}
	var out, errOut bytes.Buffer
	if code := run([]string{"notes", "-file", filepath.Join(t.TempDir(), "missing.md"), "1.0.0"}, &out, &errOut); code != 2 {
		t.Errorf("notes on a missing file = %d, want 2", code)
	}
}
