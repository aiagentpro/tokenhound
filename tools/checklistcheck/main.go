// Command checklistcheck keeps docs/release/v1-checklist.md honest (Story 4.19,
// NFR11): every adoption blocker of the PRD and every non-functional requirement NFR1
// to NFR10 has a row, and every row has evidence that exists.
//
// The checklist has two Markdown tables, recognised by their header row:
//
//	| Blocker | Promise | Scope | Evidence | Latest passing run |
//	| NFR | Requirement | Scope | Evidence | Latest passing run |
//
// Scope is `v1.0` or `v1.x`. A v1.0 row must cite at least one evidence reference in
// its Evidence cell (`test:<dir>.<Func>`, `job:<workflow>/<job id>` or `file:<path>`,
// resolved by tools/internal/evidence), and a v1.0 blocker row at least one test of the
// adoption suite (`test:e2e/adoption.<Func>`); its Latest passing run cell must link
// the runs page of a workflow that exists
// (https://github.com/aiagentpro/tokenhound/actions/workflows/<file>...). A v1.x row
// names the story that closes it ("Story 5.N"); Story 5.23 proves every v1.x row.
// Every reference anywhere in the document must exist, every PRD blocker and NFR1 to
// NFR10 must have a row, and every Test function of e2e/adoption must be cited, so the
// suite and the checklist cannot drift apart. An adoption test names the blocker it
// proves in its first `row(t, <blocker>, <promise>)` call (a string literal or a
// string constant of the suite); a blocker row may cite only tests of its own blocker.
//
// Each problem is reported as "file:line: message", naming the row.
//
// Usage: go run ./tools/checklistcheck [-doc docs/release/v1-checklist.md] [-root .]
//
// Exit codes: 0 every row has evidence that exists, 1 at least one problem, 2 the
// check could not run (unreadable document, bad flags).
package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/aiagentpro/tokenhound/tools/internal/evidence"
)

const (
	defaultDoc = "docs/release/v1-checklist.md"
	// suiteDir is the v1.0 adoption suite every blocker row cites.
	suiteDir = "e2e/adoption"
	// runsURL prefixes a link to a workflow's runs page.
	runsURL = "https://github.com/aiagentpro/tokenhound/actions/workflows/"
	// requiredNFRs is the number of NFRs that need a row (NFR1 to NFR10; NFR11 is the
	// checklist itself).
	requiredNFRs = 10
)

// Blockers are the adoption-blocker rows of the PRD ("Adoption blockers v1 must
// remove"), word for word. Planning documents never enter this repository, so the list
// lives here.
var Blockers = []string{
	"Too many false positives, CI goes red on day one",
	"It only scans the working tree",
	"Verification is scary",
	"It finds the leak but not what to do",
	"We already run gitleaks or TruffleHog",
	"We have dozens of repos",
	"Our internal gateway keys are custom",
	"Agents keep writing keys into config",
	"It does not fit our CI or OS",
	"Slow on our monorepo",
	"Nobody sees the results",
	"Our data cannot leave",
}

var (
	evidenceRef   = regexp.MustCompile("`(test|job|file):([^`]+)`")
	nfrID         = regexp.MustCompile(`^NFR([0-9]+)$`)
	story         = regexp.MustCompile(`\bStory 5\.[0-9]+\b`)
	runLink       = regexp.MustCompile(`\]\(` + regexp.QuoteMeta(runsURL) + `([A-Za-z0-9_.-]+\.ya?ml)(\?[^)]*)?\)`)
	separatorCell = regexp.MustCompile(`^:?-+:?$`)
	testFunc      = regexp.MustCompile(`(?m)^func (Test[A-Za-z0-9_]*)\(t \*testing\.T\)`)
	stringConst   = regexp.MustCompile(`(?m)^(?:const )?\s*([A-Za-z_][A-Za-z0-9_]*)\s*=\s*"((?:[^"\\]|\\.)*)"\s*$`)
	rowCall       = regexp.MustCompile(`\brow\(t, ([A-Za-z_][A-Za-z0-9_]*|"(?:[^"\\]|\\.)*"),`)
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("checklistcheck", flag.ContinueOnError)
	fs.SetOutput(stderr)
	doc := fs.String("doc", defaultDoc, "checklist document, relative to -root")
	root := fs.String("root", ".", "repository root")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 0 {
		_, _ = fmt.Fprintln(stderr, "usage: checklistcheck [-doc docs/release/v1-checklist.md] [-root .]")
		return 2
	}
	data, err := os.ReadFile(filepath.Join(*root, filepath.FromSlash(*doc)))
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "checklistcheck: %s: cannot read\n", *doc)
		return 2
	}
	probs, rows := check(evidence.New(*root), *doc, data)
	for _, p := range probs {
		_, _ = fmt.Fprintln(stdout, p)
	}
	if len(probs) > 0 {
		_, _ = fmt.Fprintf(stderr, "checklistcheck: %d problem(s) in %s\n", len(probs), *doc)
		return 1
	}
	_, _ = fmt.Fprintf(stdout, "checklistcheck: %d rows, every one with evidence that exists\n", rows)
	return 0
}

// table kinds, from the header row.
const (
	tableOther = iota
	tableBlockers
	tableNFRs
)

// columns of both tables.
const (
	colName = iota
	colPromise
	colScope
	colEvidence
	colRun
	numCols
)

// check returns every problem of one checklist as "file:line: message", and the
// number of rows.
func check(ev *evidence.Resolver, name string, data []byte) ([]string, int) {
	var probs []string
	add := func(n int, format string, a ...any) {
		probs = append(probs, fmt.Sprintf("%s:%d: %s", name, n, fmt.Sprintf(format, a...)))
	}
	known := map[string]bool{}
	for _, b := range Blockers {
		known[b] = true
	}
	proves := suiteBlockers(ev.Root())
	blockers := map[string]bool{}
	nfrs := map[int]bool{}
	cited := map[string]bool{}
	rows := 0
	inTable, kind := false, tableOther
	lines := strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
	for i, line := range lines {
		n := i + 1
		cells, isRow := tableCells(line)
		header := isRow && !inTable
		inTable = isRow
		if header {
			kind = classify(cells)
		}
		checklistRow := isRow && !header && kind != tableOther && !separatorRow(cells)
		// A broken reference in a checklist row names the row.
		prefix := ""
		if checklistRow && len(cells) == numCols {
			prefix = fmt.Sprintf("row %q / %q: ", strings.Trim(cells[colName], `"`), cells[colPromise])
		}
		for _, m := range evidenceRef.FindAllStringSubmatch(line, -1) {
			ref := strings.TrimSpace(m[2])
			if m[1] == "test" {
				cited[ref] = true
			}
			if msg := resolve(ev, m[1], ref); msg != "" {
				add(n, "%s%s", prefix, msg)
			}
		}
		if !checklistRow {
			continue
		}
		rows++
		if len(cells) != numCols {
			add(n, "row has %d cells, want %d (name, promise, scope, evidence, latest passing run)", len(cells), numCols)
			continue
		}
		label := strings.Trim(cells[colName], `"`)
		where := fmt.Sprintf("row %q / %q", label, cells[colPromise])
		switch kind {
		case tableBlockers:
			if !known[label] {
				add(n, "%s: %q is not an adoption blocker of the PRD", where, label)
			}
			blockers[label] = true
		case tableNFRs:
			m := nfrID.FindStringSubmatch(label)
			if m == nil {
				add(n, "%s: want an NFR id such as NFR3", where)
				break
			}
			var id int
			_, _ = fmt.Sscanf(m[1], "%d", &id)
			nfrs[id] = true
		}
		refs := evidenceRef.FindAllStringSubmatch(cells[colEvidence], -1)
		if kind == tableBlockers {
			for _, m := range refs {
				fn, ok := strings.CutPrefix(strings.TrimSpace(m[2]), suiteDir+".")
				if m[1] != "test" || !ok {
					continue
				}
				switch b, found := proves[fn]; {
				case !found:
					// a missing test is reported by the reference check
				case b == "":
					add(n, "%s: test %s.%s does not name its blocker in a row(t, <blocker>, <promise>) call", where, suiteDir, fn)
				case b != label:
					add(n, "%s: test %s.%s proves blocker %q, not this row's", where, suiteDir, fn, b)
				}
			}
		}
		switch scope := cells[colScope]; scope {
		case "v1.0":
			if len(refs) == 0 {
				add(n, "%s: a v1.0 row needs evidence: a `test:`, `job:` or `file:` reference", where)
			}
			if kind == tableBlockers && !citesSuite(refs) {
				add(n, "%s: a v1.0 adoption-blocker row needs its end-to-end test (`test:%s.<Func>`)", where, suiteDir)
			}
			if msg := checkRun(ev, cells[colRun]); msg != "" {
				add(n, "%s: %s", where, msg)
			}
		case "v1.x":
			if !story.MatchString(cells[colEvidence]) {
				add(n, "%s: a v1.x row must name the story that closes it (Story 5.N)", where)
			}
		default:
			add(n, "%s: scope %q is not v1.0 or v1.x", where, scope)
		}
	}
	for _, b := range Blockers {
		if !blockers[b] {
			add(1, "adoption blocker %q has no row", b)
		}
	}
	for i := 1; i <= requiredNFRs; i++ {
		if !nfrs[i] {
			add(1, "NFR%d has no row", i)
		}
	}
	for _, fn := range suiteTests(ev.Root()) {
		if !cited[suiteDir+"."+fn] {
			add(1, "test %s.%s is in the adoption suite but no row cites it", suiteDir, fn)
		}
	}
	if rows == 0 {
		add(1, "no checklist rows found (tables with header Blocker or NFR)")
	}
	return probs, rows
}

func resolve(ev *evidence.Resolver, kind, ref string) string {
	switch kind {
	case "test":
		return ev.Test(ref)
	case "job":
		return ev.Job(ref)
	default:
		return ev.File(ref)
	}
}

// citesSuite reports whether refs hold a test of the adoption suite.
func citesSuite(refs [][]string) bool {
	for _, m := range refs {
		if m[1] == "test" && strings.HasPrefix(strings.TrimSpace(m[2]), suiteDir+".") {
			return true
		}
	}
	return false
}

// checkRun returns why a Latest passing run cell is not a link to the runs page of an
// existing workflow, or "".
func checkRun(ev *evidence.Resolver, cell string) string {
	m := runLink.FindStringSubmatch(cell)
	if m == nil {
		return "the latest passing run must link " + runsURL + "<workflow file>"
	}
	if ev.Jobs(m[1]) == nil {
		return fmt.Sprintf("the latest passing run links workflow %s, which does not exist in %s", m[1], evidence.Workflows)
	}
	return ""
}

// suiteTests returns the Test functions of the adoption suite, sorted.
func suiteTests(root string) []string {
	files, _ := filepath.Glob(filepath.Join(root, filepath.FromSlash(suiteDir), "*_test.go"))
	var out []string
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		for _, m := range testFunc.FindAllSubmatch(data, -1) {
			if string(m[1]) != "TestMain" {
				out = append(out, string(m[1]))
			}
		}
	}
	sort.Strings(out)
	return out
}

// suiteBlockers maps each Test function of the adoption suite to the blocker its first
// row(t, ...) call names ("" when it has none or names an unknown constant).
func suiteBlockers(root string) map[string]string {
	files, _ := filepath.Glob(filepath.Join(root, filepath.FromSlash(suiteDir), "*_test.go"))
	consts := map[string]string{}
	var sources []string
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		sources = append(sources, string(data))
		for _, m := range stringConst.FindAllStringSubmatch(string(data), -1) {
			consts[m[1]] = unquote(m[2])
		}
	}
	out := map[string]string{}
	for _, src := range sources {
		locs := testFunc.FindAllStringSubmatchIndex(src, -1)
		for i, l := range locs {
			end := len(src)
			if i+1 < len(locs) {
				end = locs[i+1][0]
			}
			if next := strings.Index(src[l[1]:end], "\nfunc "); next >= 0 {
				end = l[1] + next
			}
			name := src[l[2]:l[3]]
			out[name] = ""
			if m := rowCall.FindStringSubmatch(src[l[1]:end]); m != nil {
				if strings.HasPrefix(m[1], `"`) {
					out[name] = unquote(m[1][1 : len(m[1])-1])
				} else {
					out[name] = consts[m[1]]
				}
			}
		}
	}
	return out
}

// unquote undoes the escapes of a Go interpreted string body.
func unquote(s string) string {
	if u, err := strconv.Unquote(`"` + s + `"`); err == nil {
		return u
	}
	return s
}

// tableCells returns the trimmed cells of a Markdown table row.
func tableCells(line string) ([]string, bool) {
	t := strings.TrimSpace(line)
	if !strings.HasPrefix(t, "|") {
		return nil, false
	}
	t = strings.TrimSuffix(t[1:], "|")
	cells := strings.Split(t, "|")
	for i := range cells {
		cells[i] = strings.TrimSpace(cells[i])
	}
	return cells, true
}

// classify returns the kind of a table from its header row.
func classify(header []string) int {
	if len(header) != numCols || header[colScope] != "Scope" || header[colEvidence] != "Evidence" {
		return tableOther
	}
	switch header[colName] {
	case "Blocker":
		return tableBlockers
	case "NFR":
		return tableNFRs
	}
	return tableOther
}

// separatorRow reports whether cells are a header separator such as | --- | :-: |.
func separatorRow(cells []string) bool {
	for _, c := range cells {
		if !separatorCell.MatchString(c) {
			return false
		}
	}
	return len(cells) > 0
}
