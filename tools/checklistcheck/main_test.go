package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const runCell = "[CI on main](https://github.com/aiagentpro/tokenhound/actions/workflows/ci.yml?query=branch%3Amain+is%3Asuccess)"

// suite is the fixture adoption suite: one test per v1.0 row.
const suite = "//go:build e2e\n\npackage adoption_test\n\nimport \"testing\"\n\n" +
	"const blockerFalsePositives = \"Too many false positives, CI goes red on day one\"\n\n" +
	"func TestMain(m *testing.M) {}\n\n" +
	"func TestFalsePositivesIgnoreFile(t *testing.T) {\n\te := row(t, blockerFalsePositives, \"ignore file\")\n\t_ = e\n}\n\n" +
	"func TestDataCannotLeave(t *testing.T) {\n\trow(t, \"Our data cannot leave\", \"egress\")\n}\n"

// checklist builds a valid checklist: two v1.0 blocker rows with their adoption test,
// every other blocker as v1.x, and NFR1 to NFR10.
func checklist() string {
	var b strings.Builder
	b.WriteString("# v1.0 release checklist\n\n## Adoption blockers\n\n| Blocker | Promise | Scope | Evidence | Latest passing run |\n| --- | --- | --- | --- | --- |\n")
	for i, bl := range Blockers {
		switch bl {
		case "Too many false positives, CI goes red on day one":
			fmt.Fprintf(&b, "| %s | ignore file | v1.0 | `test:e2e/adoption.TestFalsePositivesIgnoreFile`, `job:ci.yml/e2e-adoption` | %s |\n", bl, runCell)
		case "Our data cannot leave":
			fmt.Fprintf(&b, "| %s | egress | v1.0 | `test:e2e/adoption.TestDataCannotLeave` | %s |\n", bl, runCell)
		default:
			fmt.Fprintf(&b, "| %s | later %d | v1.x | Story 5.%d | - |\n", bl, i, i+1)
		}
	}
	b.WriteString("\n## Non-functional requirements\n\n| NFR | Requirement | Scope | Evidence | Latest passing run |\n| --- | --- | --- | --- | --- |\n")
	for i := 1; i <= 10; i++ {
		if i == 2 {
			b.WriteString("| NFR2 | speed | v1.x | Story 5.8 | - |\n")
			continue
		}
		fmt.Fprintf(&b, "| NFR%d | req %d | v1.0 | `job:ci.yml/test`, `file:SECURITY.md` | %s |\n", i, i, runCell)
	}
	return b.String()
}

// fixture writes a repository with the suite, a CI workflow and the checklist doc.
func fixture(t *testing.T, doc string) string {
	t.Helper()
	root := t.TempDir()
	for name, content := range map[string]string{
		"e2e/adoption/adoption_test.go": suite,
		".github/workflows/ci.yml":      "on: push\njobs:\n  test:\n    runs-on: ubuntu-latest\n  e2e-adoption:\n    runs-on: ubuntu-latest\n",
		"SECURITY.md":                   "# Security\n",
		defaultDoc:                      doc,
	} {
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

func runCheck(t *testing.T, root string) (int, string) {
	t.Helper()
	var out, errOut bytes.Buffer
	code := run([]string{"-root", root}, &out, &errOut)
	return code, out.String() + errOut.String()
}

func TestValidChecklistPasses(t *testing.T) {
	code, out := runCheck(t, fixture(t, checklist()))
	if code != 0 || !strings.Contains(out, "checklistcheck: 22 rows, every one with evidence that exists") {
		t.Fatalf("code %d\n%s", code, out)
	}
}

// TestRenamedTestFails: renaming a cited adoption test fails the check, naming the row
// whose evidence is gone and the test no row cites any more.
func TestRenamedTestFails(t *testing.T) {
	root := fixture(t, checklist())
	p := filepath.Join(root, "e2e", "adoption", "adoption_test.go")
	renamed := strings.Replace(suite, "TestDataCannotLeave", "TestDataStaysLocal", 1)
	if err := os.WriteFile(p, []byte(renamed), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out := runCheck(t, root)
	if code != 1 {
		t.Fatalf("code %d, want 1\n%s", code, out)
	}
	for _, want := range []string{
		`row "Our data cannot leave" / "egress": test e2e/adoption.TestDataCannotLeave: no func TestDataCannotLeave in e2e/adoption/*_test.go`,
		"test e2e/adoption.TestDataStaysLocal is in the adoption suite but no row cites it",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q\n%s", want, out)
		}
	}
}

// TestBlockerMismatch: a blocker row citing an adoption test that proves another
// blocker fails, naming both; so does a cited test that names no blocker.
func TestBlockerMismatch(t *testing.T) {
	doc := strings.Replace(checklist(), "`test:e2e/adoption.TestFalsePositivesIgnoreFile`, `job:ci.yml/e2e-adoption`",
		"`test:e2e/adoption.TestFalsePositivesIgnoreFile`, `test:e2e/adoption.TestDataCannotLeave`, `job:ci.yml/e2e-adoption`", 1)
	code, out := runCheck(t, fixture(t, doc))
	want := `row "Too many false positives, CI goes red on day one" / "ignore file": test e2e/adoption.TestDataCannotLeave proves blocker "Our data cannot leave", not this row's`
	if code != 1 || !strings.Contains(out, want) {
		t.Errorf("code %d, want 1 and %q in\n%s", code, want, out)
	}

	root := fixture(t, checklist())
	p := filepath.Join(root, "e2e", "adoption", "adoption_test.go")
	if err := os.WriteFile(p, []byte(strings.Replace(suite, "row(t, \"Our data cannot leave\", \"egress\")", "_ = t", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out = runCheck(t, root)
	if want := "test e2e/adoption.TestDataCannotLeave does not name its blocker"; code != 1 || !strings.Contains(out, want) {
		t.Errorf("code %d, want 1 and %q in\n%s", code, want, out)
	}
}

func TestProblems(t *testing.T) {
	ok := checklist()
	ignoreRow := "| Too many false positives, CI goes red on day one | ignore file | v1.0 | `test:e2e/adoption.TestFalsePositivesIgnoreFile`, `job:ci.yml/e2e-adoption` | " + runCell + " |"
	for _, c := range []struct {
		name, doc, want string
	}{
		{"missing blocker row", strings.Replace(ok, "| We have dozens of repos |", "| Slow on our monorepo |", 1),
			`adoption blocker "We have dozens of repos" has no row`},
		{"unknown blocker", strings.Replace(ok, "| We have dozens of repos |", "| We have dozens of repos and more |", 1),
			`"We have dozens of repos and more" is not an adoption blocker of the PRD`},
		{"missing NFR", strings.Replace(ok, "| NFR7 |", "| NFR11 |", 1), "NFR7 has no row"},
		{"bad NFR id", strings.Replace(ok, "| NFR7 |", "| N7 |", 1), "want an NFR id such as NFR3"},
		{"v1.0 without evidence", strings.Replace(ok, "| NFR3 | req 3 | v1.0 | `job:ci.yml/test`, `file:SECURITY.md` |", "| NFR3 | req 3 | v1.0 | tested by hand |", 1),
			`row "NFR3" / "req 3": a v1.0 row needs evidence`},
		{"blocker without adoption test", strings.Replace(ok, ignoreRow,
			"| Too many false positives, CI goes red on day one | ignore file | v1.0 | `job:ci.yml/e2e-adoption` | "+runCell+" |", 1),
			"needs its end-to-end test (`test:e2e/adoption.<Func>`)"},
		{"missing job", strings.Replace(ok, "`job:ci.yml/e2e-adoption`", "`job:ci.yml/e2e`", 1),
			`row "Too many false positives, CI goes red on day one" / "ignore file": job ci.yml/e2e: ci.yml has no job "e2e"`},
		{"missing file", strings.Replace(ok, "`file:SECURITY.md`", "`file:SECURITY.txt`", 1), "file SECURITY.txt: does not exist"},
		{"v1.x without story", strings.Replace(ok, "| NFR2 | speed | v1.x | Story 5.8 |", "| NFR2 | speed | v1.x | later |", 1),
			`row "NFR2" / "speed": a v1.x row must name the story that closes it (Story 5.N)`},
		{"bad scope", strings.Replace(ok, "| NFR2 | speed | v1.x |", "| NFR2 | speed | v2 |", 1), `scope "v2" is not v1.0 or v1.x`},
		{"run link missing", strings.Replace(ok, ignoreRow, strings.Replace(ignoreRow, runCell, "green", 1), 1),
			"the latest passing run must link https://github.com/aiagentpro/tokenhound/actions/workflows/"},
		{"run link to a missing workflow", strings.Replace(ok, ignoreRow, strings.Replace(ignoreRow, "ci.yml?query", "nightly.yml?query", 1), 1),
			"links workflow nightly.yml, which does not exist"},
		{"wrong cell count", strings.Replace(ok, "| NFR2 | speed | v1.x | Story 5.8 | - |", "| NFR2 | speed | v1.x | Story 5.8 |", 1), "row has 4 cells, want 5"},
		{"uncited suite test", strings.Replace(ok, ignoreRow, strings.Replace(ignoreRow, "`test:e2e/adoption.TestFalsePositivesIgnoreFile`, ", "`test:e2e/adoption.TestDataCannotLeave`, ", 1), 1),
			"test e2e/adoption.TestFalsePositivesIgnoreFile is in the adoption suite but no row cites it"},
		{"no tables", "# empty\n", "no checklist rows found"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if c.doc == ok {
				t.Fatal("the case did not change the checklist")
			}
			code, out := runCheck(t, fixture(t, c.doc))
			if code != 1 || !strings.Contains(out, c.want) {
				t.Errorf("code %d, want 1 and %q in\n%s", code, c.want, out)
			}
		})
	}
}

func TestUsage(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := run([]string{"extra"}, &out, &errOut); code != 2 {
		t.Errorf("extra argument: code %d", code)
	}
	if code := run([]string{"-root", t.TempDir()}, &out, &errOut); code != 2 || !strings.Contains(errOut.String(), "cannot read") {
		t.Errorf("missing doc: code %d %q", code, errOut.String())
	}
	if code := run([]string{"-nope"}, &out, &errOut); code != 2 {
		t.Errorf("bad flag: code %d", code)
	}
}

// TestRepoChecklist: the checklist of this repository passes.
func TestRepoChecklist(t *testing.T) {
	code, out := runCheck(t, filepath.Join("..", ".."))
	if code != 0 {
		t.Fatalf("docs/release/v1-checklist.md: code %d\n%s", code, out)
	}
}
