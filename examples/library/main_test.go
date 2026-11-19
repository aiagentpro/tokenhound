package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aiagentpro/tokenhound/internal/registry"
	"github.com/aiagentpro/tokenhound/tools/testkeys/keygen"
	"github.com/aiagentpro/tokenhound/tools/testkeys/leakcheck"
)

// fixtureDir expands testdata/fixture.env.tmpl into a new directory and returns it
// with the generated keys.
func fixtureDir(t *testing.T) (string, []string) {
	t.Helper()
	reg, _, err := registry.Default()
	if err != nil {
		t.Fatal(err)
	}
	tmpl, err := os.ReadFile(filepath.Join("testdata", "fixture.env.tmpl"))
	if err != nil {
		t.Fatal(err)
	}
	const seed = 3
	text, err := keygen.Expand(reg, string(tmpl), seed)
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
	for _, id := range []string{"openai", "anthropic"} {
		k, err := keygen.Key(reg, id, seed)
		if err != nil {
			t.Fatal(err)
		}
		keys = append(keys, k)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir, keys
}

func TestExampleFindsGeneratedKeys(t *testing.T) {
	dir, keys := fixtureDir(t)
	var out, errb bytes.Buffer
	if code := run([]string{"-offline", "-include-test-keys", dir}, &out, &errb); code != 1 {
		t.Fatalf("exit %d, want 1 (keys found); stderr %q", code, errb.String())
	}
	got := out.String()
	for _, want := range []string{"openai.project-key  not-verified  ", "anthropic.api-key  not-verified  ", "Revoke the key", "2 finding(s), grade "} {
		if !strings.Contains(got, want) {
			t.Errorf("output lacks %q:\n%s", want, got)
		}
	}
	if hits := leakcheck.Check("example", "stdout", out.Bytes(), leakcheck.Keys(keys...)); len(hits) > 0 {
		t.Errorf("output leaks a key: %v", hits)
	}
}

// TestExampleSkipsTestKeysByDefault: generated test keys are suppressed unless asked.
func TestExampleSkipsTestKeysByDefault(t *testing.T) {
	dir, _ := fixtureDir(t)
	var out, errb bytes.Buffer
	if code := run([]string{"-offline", dir}, &out, &errb); code != 0 || !strings.Contains(out.String(), "0 finding(s), grade A") {
		t.Fatalf("exit %d output %q stderr %q", code, out.String(), errb.String())
	}
}

func TestExampleUsage(t *testing.T) {
	var out, errb bytes.Buffer
	if code := run([]string{"a", "b"}, &out, &errb); code != 2 || !strings.Contains(errb.String(), "usage:") {
		t.Errorf("exit %d stderr %q", code, errb.String())
	}
	errb.Reset()
	if code := run([]string{"-offline", filepath.Join(t.TempDir(), "missing")}, &out, &errb); code != 2 || !strings.Contains(errb.String(), "library: invalid scan options") {
		t.Errorf("missing dir: exit %d stderr %q, want 2 and invalid scan options", code, errb.String())
	}
}
