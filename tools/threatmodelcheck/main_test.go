package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aiagentpro/tokenhound/tools/internal/evidence"
)

// fixture writes a small repository with one test, one workflow, one forbidigo rule,
// one depguard rule and the lint self-test expectations, and returns its root.
func fixture(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	files := map[string]string{
		"internal/gitx/gitx_test.go":             "package gitx\n\nfunc TestMaliciousConfigNeverRuns(t *testing.T) {}\n\nfunc FuzzParse(f *testing.F) {}\n",
		"internal/gitx/gitx.go":                  "package gitx\n\nfunc TestNotATest() {}\n",
		".github/workflows/ci.yml":               "name: CI\non: [push]\npermissions:\n  contents: read\njobs:\n  self-scan:\n    runs-on: ubuntu-latest\n  workflow-lint:\n    runs-on: ubuntu-latest\n",
		".github/workflows/bad.yml":              "name: bad\non: [push]\n",
		".golangci.yml":                          "linters:\n  settings:\n    forbidigo:\n      forbid:\n        - msg: \"[AD-3 reveal] no\"\n        - msg: \"[AD-7 http] no\"\n    depguard:\n      rules:\n        stage-detect:\n          files: [x]\n\nstage-top:\n  x: 1\n",
		"internal/lintcheck/testdata/expect.txt": "internal/enrich/reveal.go 2 [AD-3 reveal]\ninternal/detect/imports_verify.go 1 list 'stage-detect'\ninternal/x.go 1 list 'stage-top'\n",
		"SECURITY.md":                            "# Security\n",
	}
	for name, content := range files {
		p := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

const goodDoc = "# Threat model\n\n" +
	"| ID | Boundary | Untrusted side |\n" +
	"| --- | --- | --- |\n" +
	"| B1 | Scanned content | Files |\n\n" +
	"## B1: Scanned content\n\n" +
	"| ID | STRIDE | Threat | Mitigation | Evidence |\n" +
	"| --- | --- | --- | --- | --- |\n" +
	"| B1.1 | E | Hostile git config runs code | AD-14 | `test:internal/gitx.TestMaliciousConfigNeverRuns`, `job:ci.yml/self-scan` |\n" +
	"| B1.2 | I | Key printed | AD-3 | `lint:AD-3 reveal`, `lint:stage-detect`, `file:SECURITY.md`, `test:internal/gitx.FuzzParse` |\n" +
	"| B1.3 | T | Directory | AD-16 | `file:internal/gitx/` |\n\n" +
	"## Evidence pending the Epic 3 merge\n\n" +
	"| Boundary | Threat | Mitigation | Evidence to cite after the merge |\n" +
	"| --- | --- | --- | --- |\n" +
	"| B5 | Hook JSON | AD-18 | `internal/hook` TestClaudeCodeProtocol |\n"

func TestCheck(t *testing.T) {
	cases := []struct {
		name string
		doc  string
		want []string // substrings of each expected problem, in order
	}{
		{"pass", goodDoc, nil},
		{"missing test", strings.Replace(goodDoc, "TestMaliciousConfigNeverRuns", "TestGone", 1),
			[]string{"tm.md:11: test internal/gitx.TestGone: no func TestGone in internal/gitx/*_test.go"}},
		{"func outside a test file", strings.Replace(goodDoc, "TestMaliciousConfigNeverRuns", "TestNotATest", 1),
			[]string{"no func TestNotATest"}},
		{"test in a directory without tests", strings.Replace(goodDoc, "internal/gitx.TestMaliciousConfigNeverRuns", "internal/none.TestX", 1),
			[]string{"test internal/none.TestX: no *_test.go files in internal/none"}},
		{"not a test name", strings.Replace(goodDoc, "TestMaliciousConfigNeverRuns", "helper", 1),
			[]string{"helper is not a Test, Fuzz, Benchmark or Example function name"}},
		{"test without dir", strings.Replace(goodDoc, "internal/gitx.TestMaliciousConfigNeverRuns", "TestMaliciousConfigNeverRuns", 1),
			[]string{"want <dir>.<TestName>"}},
		{"test escaping root", strings.Replace(goodDoc, "internal/gitx.TestMaliciousConfigNeverRuns", "../x.TestA", 1),
			[]string{"directory must be relative to the repository root"}},
		{"missing job", strings.Replace(goodDoc, "ci.yml/self-scan", "ci.yml/history-scan", 1),
			[]string{`tm.md:11: job ci.yml/history-scan: ci.yml has no job "history-scan"`}},
		{"missing workflow", strings.Replace(goodDoc, "ci.yml/self-scan", "gone.yml/self-scan", 1),
			[]string{"job gone.yml/self-scan: .github/workflows/gone.yml does not exist or is not a workflow"}},
		{"workflow without jobs", strings.Replace(goodDoc, "ci.yml/self-scan", "bad.yml/self-scan", 1),
			[]string{"bad.yml does not exist or is not a workflow"}},
		{"job without workflow", strings.Replace(goodDoc, "ci.yml/self-scan", "self-scan", 1),
			[]string{"want <workflow file>/<job id>"}},
		{"missing forbidigo tag", strings.Replace(goodDoc, "AD-3 reveal", "AD-3 gone", 1),
			[]string{"lint AD-3 gone: no forbidigo rule tagged [AD-3 gone]"}},
		{"rule not in the self-test", strings.Replace(goodDoc, "AD-3 reveal", "AD-7 http", 1),
			[]string{"lint AD-7 http: not listed in internal/lintcheck/testdata/expect.txt"}},
		{"missing depguard rule", strings.Replace(goodDoc, "lint:stage-detect", "lint:stage-gone", 1),
			[]string{"lint stage-gone: no forbidigo rule"}},
		{"missing file", strings.Replace(goodDoc, "file:SECURITY.md", "file:THREATS.md", 1),
			[]string{"tm.md:12: file THREATS.md: does not exist"}},
		{"absolute file", strings.Replace(goodDoc, "file:SECURITY.md", "file:/etc/passwd", 1),
			[]string{"file /etc/passwd: path must be relative"}},
		{"threat without AD rule", strings.Replace(goodDoc, "| AD-16 |", "| none |", 1),
			[]string{"tm.md:13: threat B1.3 names no mitigating AD rule (AD-N) in its Mitigation cell"}},
		{"threat without evidence", strings.Replace(goodDoc, "`file:internal/gitx/`", "Story 5.17", 1),
			[]string{"tm.md:13: threat B1.3 cites no evidence"}},
		{"AD rule only outside the Mitigation cell", strings.Replace(goodDoc, "| Directory | AD-16 |", "| Directory, see AD-16 | none |", 1),
			[]string{"tm.md:13: threat B1.3 names no mitigating AD rule (AD-N) in its Mitigation cell"}},
		{"duplicate threat id", strings.Replace(goodDoc, "| B1.3 |", "| B1.2 |", 1),
			[]string{"tm.md:13: threat B1.2 is a duplicate of line 12"}},
		{"threat in another boundary's section", strings.Replace(goodDoc, "| B1.3 |", "| B2.1 |", 1),
			[]string{`tm.md:13: threat B2.1 is under section B1; move it to "## B2"`}},
		{"threats outside any boundary section", strings.Replace(goodDoc, "## B1: Scanned content", "## Scanned content", 1),
			[]string{`tm.md:11: threat B1.1 is not under its "## B1" section`, `tm.md:12: threat B1.2`, `tm.md:13: threat B1.3`,
				`tm.md:5: boundary B1 has no "## B1" section`}},
		{"threat table row without a valid id", strings.Replace(goodDoc, "| B1.3 |", "| X1 |", 1),
			[]string{`tm.md:13: row in a threat table has no valid threat id (want Bn.m), got "X1"`}},
		{"boundary row without a valid id", strings.Replace(goodDoc, "| B1 | Scanned content", "| Bx | Scanned content", 1),
			[]string{`tm.md:5: row in the trust boundary table has no valid boundary id (want Bn), got "Bx"`}},
		{"pending directory now exists", strings.Replace(goodDoc, "`internal/hook`", "`internal/gitx`", 1),
			[]string{`tm.md:19: internal/gitx now exists: move its rows from "Evidence pending" into the boundary tables`}},
		{"depguard key at column 0 is not a rule", strings.Replace(goodDoc, "lint:stage-detect", "lint:stage-top", 1),
			[]string{"tm.md:12: lint stage-top: no forbidigo rule"}},
		{"no threats", "# Threat model\n\nSee `file:SECURITY.md`.\n",
			[]string{"no threat rows found"}},
		{"nothing at all", "# Threat model\n",
			[]string{"no threat rows found", "no evidence references found"}},
	}
	root := fixture(t)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := &checker{root: root, ev: evidence.New(root)}
			probs, _, _ := c.check("tm.md", []byte(tc.doc))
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

func TestRun(t *testing.T) {
	root := fixture(t)
	if err := os.MkdirAll(filepath.Join(root, "docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	doc := filepath.Join(root, "docs", "threat-model.md")
	if err := os.WriteFile(doc, []byte(goodDoc), 0o600); err != nil {
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer
	if code := run([]string{"-root", root}, &out, &errOut); code != 0 {
		t.Fatalf("exit %d, want 0:\n%s%s", code, out.String(), errOut.String())
	}
	if !strings.Contains(out.String(), "3 threats, 7 evidence references exist") {
		t.Errorf("stdout = %q", out.String())
	}

	// A threat model citing a nonexistent test fails with exit 1 and names it.
	bad := strings.Replace(goodDoc, "TestMaliciousConfigNeverRuns", "TestRenamed", 1)
	if err := os.WriteFile(doc, []byte(bad), 0o600); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	errOut.Reset()
	if code := run([]string{"-root", root}, &out, &errOut); code != 1 {
		t.Fatalf("exit %d, want 1", code)
	}
	if !strings.Contains(out.String(), "docs/threat-model.md:11: test internal/gitx.TestRenamed: no func TestRenamed") {
		t.Errorf("stdout = %q", out.String())
	}

	for _, args := range [][]string{
		{"-root", root, "-doc", "missing.md"},
		{"-bogus"},
		{"-root", root, "extra"},
	} {
		out.Reset()
		errOut.Reset()
		if code := run(args, &out, &errOut); code != 2 {
			t.Errorf("run(%v) = %d, want 2", args, code)
		}
	}
}

// TestRepoThreatModel checks the real docs/threat-model.md against this repository.
func TestRepoThreatModel(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := run([]string{"-root", filepath.Join("..", "..")}, &out, &errOut); code != 0 {
		t.Fatalf("docs/threat-model.md fails the check (exit %d):\n%s%s", code, out.String(), errOut.String())
	}
}
