package evidence

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func fixture(t *testing.T) *Resolver {
	t.Helper()
	root := t.TempDir()
	for name, content := range map[string]string{
		"e2e/adoption/a_test.go":    "//go:build e2e\n\npackage adoption_test\n\nfunc TestTagged(t *testing.T) {}\n",
		".github/workflows/ci.yml":  "on: push\njobs:\n  test:\n    runs-on: ubuntu-latest\n",
		".github/workflows/bad.yml": "not: [valid\n",
		"docs/x.md":                 "x\n",
		"e2e/adoption/b_test.go":    "//go:build e2e && !benchmark\n\npackage adoption_test\n\nfunc TestNegated(t *testing.T) {\n}\n\nfunc TestHelper(name string) {}\n\nfunc FuzzParse(f *testing.F) {}\n\nfunc ExampleScan() {}\n",
		"e2e/adoption/c_test.go":    "//go:build ignore\n\npackage adoption_test\n\nfunc TestIgnored(t *testing.T) {}\n",
		"e2e/adoption/d_test.go":    "//go:build ignore && e2e\n\npackage adoption_test\n\nfunc TestIgnoredToo(t *testing.T) {}\n",
	} {
		p := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return New(root)
}

func TestResolve(t *testing.T) {
	r := fixture(t)
	for _, c := range []struct {
		name, got, want string
	}{
		{"tagged test", r.Test("e2e/adoption.TestTagged"), ""},
		{"missing test", r.Test("e2e/adoption.TestGone"), "no func TestGone in e2e/adoption/*_test.go (with the go test signature"},
		{"negated tag", r.Test("e2e/adoption.TestNegated"), ""},
		{"fuzz", r.Test("e2e/adoption.FuzzParse"), ""},
		{"example", r.Test("e2e/adoption.ExampleScan"), ""},
		{"not a test signature", r.Test("e2e/adoption.TestHelper"), "no func TestHelper in"},
		{"ignore tag", r.Test("e2e/adoption.TestIgnored"), "no func TestIgnored"},
		{"ignore and another tag", r.Test("e2e/adoption.TestIgnoredToo"), "no func TestIgnoredToo"},
		{"not a test name", r.Test("e2e/adoption.helper"), "is not a Test"},
		{"no dot", r.Test("TestTagged"), "want <dir>.<TestName>"},
		{"absolute dir", r.Test("/abs.TestTagged"), "must be relative"},
		{"no test files", r.Test("docs.TestX"), "no *_test.go files in docs"},
		{"job", r.Job("ci.yml/test"), ""},
		{"missing job", r.Job("ci.yml/lint"), `ci.yml has no job "lint"`},
		{"missing workflow", r.Job("nope.yml/test"), "does not exist or is not a workflow"},
		{"invalid workflow", r.Job("bad.yml/test"), "does not exist or is not a workflow"},
		{"malformed job", r.Job("ci.yml"), "want <workflow file>/<job id>"},
		{"file", r.File("docs/x.md"), ""},
		{"dir", r.File("docs/"), ""},
		{"missing file", r.File("docs/y.md"), "does not exist"},
		{"escaping file", r.File("../x"), "must be relative"},
	} {
		if (c.want == "") != (c.got == "") || !strings.Contains(c.got, c.want) {
			t.Errorf("%s: got %q, want %q", c.name, c.got, c.want)
		}
	}
	if r.Root() == "" {
		t.Error("Root is empty")
	}
}
