package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"github.com/aiagentpro/tokenhound/internal/registry"
	"github.com/aiagentpro/tokenhound/tools/testkeys/keygen"
	"github.com/aiagentpro/tokenhound/tools/testkeys/leakcheck"
)

// tokenhoundBin is the CLI built once for the self-test.
var tokenhoundBin string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "issueguard-test")
	if err != nil {
		panic("temp dir")
	}
	tokenhoundBin = filepath.Join(dir, "tokenhound")
	if runtime.GOOS == "windows" {
		tokenhoundBin += ".exe"
	}
	build := exec.Command("go", "build", "-o", tokenhoundBin, "github.com/aiagentpro/tokenhound/cmd/tokenhound")
	build.Stdout, build.Stderr = os.Stdout, os.Stderr
	if build.Run() != nil {
		_ = os.RemoveAll(dir)
		panic("cannot build cmd/tokenhound")
	}
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

// payload expands a fake event payload template with generated keys (AD-16) and
// returns its path and the keys it holds.
func payload(t *testing.T, name string) (string, []string) {
	t.Helper()
	tmpl, err := os.ReadFile(filepath.Join("testdata", name+".json.tmpl"))
	if err != nil {
		t.Fatal(err)
	}
	reg, _, err := registry.Default()
	if err != nil {
		t.Fatal(err)
	}
	const seed = 4
	// The payloads are JSON, so their templates are written {{key \"id\"}}; keys need
	// no JSON escaping, so unescaping the calls keeps the expanded payload valid JSON.
	call := regexp.MustCompile(`\{\{key \\"([^"\\]+)\\"\}\}`)
	text, err := keygen.Expand(reg, call.ReplaceAllString(string(tmpl), `{{key "$1"}}`), seed)
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
	for _, m := range call.FindAllStringSubmatch(string(tmpl), -1) {
		k, err := keygen.Key(reg, m[1], seed)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(text, k) {
			t.Fatalf("expanded payload lacks the %s key", m[1])
		}
		keys = append(keys, k)
	}
	p := filepath.Join(t.TempDir(), name+".json")
	if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return p, keys
}

type result struct {
	code            int
	stdout, stderr  string
	output, comment string
	commentWritten  bool
}

func guard(t *testing.T, event string) result {
	t.Helper()
	dir := t.TempDir()
	outFile := filepath.Join(dir, "github_output")
	commentFile := filepath.Join(dir, "comment.md")
	env := map[string]string{"GITHUB_EVENT_PATH": event, "GITHUB_OUTPUT": outFile}
	var stdout, stderr bytes.Buffer
	code := run([]string{"-tokenhound", tokenhoundBin, "-comment-file", commentFile}, func(k string) string { return env[k] }, &stdout, &stderr)
	r := result{code: code, stdout: stdout.String(), stderr: stderr.String()}
	if b, err := os.ReadFile(outFile); err == nil {
		r.output = string(b)
	}
	if b, err := os.ReadFile(commentFile); err == nil {
		r.comment, r.commentWritten = string(b), true
	}
	return r
}

// noLeak fails if any captured output holds more of a key than its redacted form.
func noLeak(t *testing.T, r result, keys []string) {
	t.Helper()
	for name, data := range map[string]string{"stdout": r.stdout, "stderr": r.stderr, "GITHUB_OUTPUT": r.output, "comment": r.comment} {
		if hits := leakcheck.Check("issue-guard", name, []byte(data), leakcheck.Keys(keys...)); len(hits) > 0 {
			t.Errorf("%s leaks a key: %v", name, hits)
		}
		for _, k := range keys {
			if strings.Contains(data, leakcheck.Redacted(k)) {
				t.Errorf("%s holds a redacted form; the guard prints none", name)
			}
		}
	}
}

// TestIssueWithKey is the self-test of the acceptance criterion: a payload holding a
// generated key decides to label and comment, and no output holds the key.
func TestIssueWithKey(t *testing.T) {
	event, keys := payload(t, "issue-opened")
	r := guard(t, event)
	if r.code != 0 {
		t.Fatalf("exit %d: %s", r.code, r.stderr)
	}
	if r.output != "possible-secret=true\nnumber=42\n" {
		t.Errorf("GITHUB_OUTPUT = %q", r.output)
	}
	if !r.commentWritten || r.comment != Comment {
		t.Errorf("comment file = %q, want the fixed comment", r.comment)
	}
	if !strings.Contains(r.stdout, "issue on #42 holds 1 possible key; decision: add the possible-secret label and post the rotation comment") {
		t.Errorf("stdout = %q", r.stdout)
	}
	noLeak(t, r, keys)
}

func TestCommentWithKey(t *testing.T) {
	event, keys := payload(t, "comment-created")
	r := guard(t, event)
	if r.code != 0 || r.output != "possible-secret=true\nnumber=7\n" || r.comment != Comment {
		t.Fatalf("exit %d output %q comment written %v: %s", r.code, r.output, r.commentWritten, r.stderr)
	}
	if !strings.Contains(r.stdout, "comment on #7 holds 1 possible key") {
		t.Errorf("stdout = %q", r.stdout)
	}
	noLeak(t, r, keys)
}

func TestCleanIssue(t *testing.T) {
	event, _ := payload(t, "issue-clean")
	r := guard(t, event)
	if r.code != 0 || r.output != "possible-secret=false\nnumber=9\n" || r.commentWritten {
		t.Fatalf("exit %d output %q comment written %v: %s", r.code, r.output, r.commentWritten, r.stderr)
	}
	if !strings.Contains(r.stdout, "no key; decision: no label, no comment") {
		t.Errorf("stdout = %q", r.stdout)
	}
}

// TestCommentEventScansTheCommentOnly: an edited comment with no body is clean even
// when the issue body holds a key (the issue's own events cover its body).
func TestCommentEventScansTheCommentOnly(t *testing.T) {
	event, keys := payload(t, "comment-null-body")
	r := guard(t, event)
	if r.code != 0 || r.output != "possible-secret=false\nnumber=11\n" || r.commentWritten {
		t.Fatalf("exit %d output %q: %s", r.code, r.output, r.stderr)
	}
	noLeak(t, r, keys)
}

func TestCommentIsFixed(t *testing.T) {
	for _, want := range []string{"Revoke and rotate the key now", "finding id", "redacted form", "does not repeat what was found"} {
		if !strings.Contains(Comment, want) {
			t.Errorf("comment lacks %q", want)
		}
	}
	if strings.ContainsAny(Comment, "\u2013\u2014\u2026") {
		t.Error("comment holds an em dash, en dash or ellipsis character")
	}
}

func TestErrors(t *testing.T) {
	dir := t.TempDir()
	bad := filepath.Join(dir, "bad.json")
	if err := os.WriteFile(bad, []byte(`{"action":"opened"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	good, keys := payload(t, "issue-opened")
	failing := filepath.Join(dir, "fail.sh")
	if err := os.WriteFile(failing, []byte("#!/bin/sh\necho \"$(cat)\" >&2\nexit 2\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		args []string
		env  map[string]string
		want string
	}{
		{"no binary", []string{"-event", good}, nil, "usage:"},
		{"no event", []string{"-tokenhound", tokenhoundBin}, nil, "usage:"},
		{"missing event", []string{"-tokenhound", tokenhoundBin, "-event", filepath.Join(dir, "none.json")}, nil, "cannot read the event payload"},
		{"no issue", []string{"-tokenhound", tokenhoundBin, "-event", bad}, nil, "has no issue number"},
		{"binary missing", []string{"-tokenhound", filepath.Join(dir, "nope"), "-event", good}, nil, "cannot run tokenhound"},
	}
	if runtime.GOOS != "windows" {
		cases = append(cases, struct {
			name string
			args []string
			env  map[string]string
			want string
		}{"scan error", []string{"-tokenhound", failing, "-event", good}, nil, "tokenhound scan exited 2"})
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			code := run(c.args, func(k string) string { return c.env[k] }, &stdout, &stderr)
			if code != 2 || !strings.Contains(stderr.String(), c.want) {
				t.Fatalf("exit %d stderr %q, want 2 and %q", code, stderr.String(), c.want)
			}
			noLeak(t, result{stdout: stdout.String(), stderr: stderr.String()}, keys)
		})
	}
}

// TestMoreSources: an inline tokenhound:allow does not hide a key, the title of an
// issue is scanned, and a pull request conversation comment is scanned.
func TestMoreSources(t *testing.T) {
	for _, c := range []struct{ name, output string }{
		{"issue-allow", "possible-secret=true\nnumber=12\n"},
		{"issue-title", "possible-secret=true\nnumber=13\n"},
		{"pr-comment", "possible-secret=true\nnumber=14\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			event, keys := payload(t, c.name)
			r := guard(t, event)
			if r.code != 0 || r.output != c.output || r.comment != Comment {
				t.Fatalf("exit %d output %q comment written %v: %s", r.code, r.output, r.commentWritten, r.stderr)
			}
			noLeak(t, r, keys)
		})
	}
}
