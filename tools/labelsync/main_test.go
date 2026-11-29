package main

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDryRunRepositoryFile(t *testing.T) {
	var out, errb bytes.Buffer
	called := false
	gh := func([]string, io.Writer, io.Writer) bool { called = true; return true }
	code := run([]string{"-dry-run", "-file", filepath.Join("..", "..", ".github", "labels.yml")}, &out, &errb, gh)
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errb.String())
	}
	if called {
		t.Error("dry run called gh")
	}
	for _, want := range []string{
		"gh label create --color b60205 --description ",
		"--force -- possible-secret\n",
		"--force -- 'good first issue'\n",
		"--force -- 'backport release/v",
		"labelsync: would sync ",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output lacks %q:\n%s", want, out.String())
		}
	}
}

func TestSyncCallsGHPerLabel(t *testing.T) {
	file := writeLabels(t, minimal)
	var calls [][]string
	gh := func(args []string, _, _ io.Writer) bool { calls = append(calls, args); return true }
	var out, errb bytes.Buffer
	if code := run([]string{"-file", file}, &out, &errb, gh); code != 0 {
		t.Fatalf("exit %d: %s", code, errb.String())
	}
	if len(calls) != 11 {
		t.Fatalf("gh called %d times, want 11", len(calls))
	}
	want := "label create --color 7057ff --description It's small --force -- good first issue"
	if got := strings.Join(calls[0], " "); got != want {
		t.Errorf("first call = %q, want %q", got, want)
	}
}

func TestInvalidFileSyncsNothing(t *testing.T) {
	file := writeLabels(t, strings.Replace(minimal, `color: "7057ff"`, `color: "#7057ff"`, 1))
	called := false
	gh := func([]string, io.Writer, io.Writer) bool { called = true; return true }
	var out, errb bytes.Buffer
	if code := run([]string{"-file", file}, &out, &errb, gh); code != 1 {
		t.Fatalf("exit %d, want 1", code)
	}
	if called || !strings.Contains(errb.String(), ".github/labels.yml:3: label \"good first issue\": color") {
		t.Errorf("called=%v stderr=%s", called, errb.String())
	}
}

func TestGHFailureAndUsage(t *testing.T) {
	file := writeLabels(t, minimal)
	gh := func(args []string, _, _ io.Writer) bool { return args[len(args)-1] != "fuzz" }
	var out, errb bytes.Buffer
	if code := run([]string{"-file", file}, &out, &errb, gh); code != 1 || !strings.Contains(errb.String(), `gh label create "fuzz" failed`) {
		t.Errorf("exit %d stderr %s", code, errb.String())
	}
	if code := run([]string{"extra"}, &out, &errb, gh); code != 2 {
		t.Errorf("extra argument: exit %d, want 2", code)
	}
	if code := run([]string{"-file", filepath.Join(t.TempDir(), "none.yml")}, &out, &errb, gh); code != 2 {
		t.Errorf("missing file: exit %d, want 2", code)
	}
}

func TestQuote(t *testing.T) {
	if got := quote([]string{"a", "b c", "it's", ""}); got != `a 'b c' 'it'\''s' ''` {
		t.Errorf("quote = %s", got)
	}
}

const minimal = `supported_branches: [release/v1.0]
labels:
  - {name: good first issue, color: "7057ff", description: It's small}
  - {name: registry, color: "f2a93b", description: d}
  - {name: false-positive, color: "e99695", description: d}
  - {name: provider, color: "fbca04", description: d}
  - {name: surface, color: "fef2c0", description: d}
  - {name: security, color: "b60205", description: d}
  - {name: fuzz, color: "5319e7", description: d}
  - {name: possible-secret, color: "b60205", description: d}
  - {name: release-blocker, color: "d93f0b", description: d}
  - {name: ci-nightly, color: "e4e669", description: d}
  - {name: backport release/v1.0, color: "c5def5", description: d}
`

func writeLabels(t *testing.T, s string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "labels.yml")
	if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}
