// Command threatmodelcheck keeps docs/threat-model.md honest: every evidence
// reference it cites must exist in the repository, and every threat row must name a
// mitigating AD rule and at least one piece of evidence.
//
// Evidence references are backticked and carry a kind prefix:
//
//   - `test:<dir>.<Func>`: a func Test..., Fuzz..., Benchmark... or Example... named
//     <Func> in a *_test.go file directly in <dir> (repo-relative, forward slashes);
//   - `job:<workflow>/<job id>`: a job id under jobs: in .github/workflows/<workflow>;
//   - `lint:<rule>`: a forbidigo rule tag (`[AD-3 reveal]` is cited as
//     `lint:AD-3 reveal`) or a depguard rule name in .golangci.yml, which must also be
//     listed in internal/lintcheck/testdata/expect.txt so `make lint-selftest` proves
//     it fires;
//   - `file:<path>`: a repo-relative file or directory.
//
// Structure: a threat table is a Markdown table whose header starts with ID and has a
// Mitigation column. Every data row in it must start with a threat id Bn.m that is
// unique and sits under its "## Bn" section, name an AD-N rule in its Mitigation cell
// and cite at least one evidence reference. Every boundary Bn in the trust boundary
// table (header ID, Boundary) needs a "## Bn" section. A repo directory named in the
// "Evidence pending ..." section must not exist yet: once it does, its rows belong in
// the boundary tables.
// Each problem is reported as "file:line: message".
//
// Usage: go run ./tools/threatmodelcheck [-doc docs/threat-model.md] [-root .]
//
// Exit codes: 0 every reference exists, 1 at least one problem, 2 the check could not
// run (unreadable document, bad flags).
package main

import (
	"bytes"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/aiagentpro/tokenhound/tools/internal/evidence"
)

const (
	defaultDoc  = "docs/threat-model.md"
	golangciYML = ".golangci.yml"
	lintExpect  = "internal/lintcheck/testdata/expect.txt"
)

var (
	evidenceRef   = regexp.MustCompile("`(test|job|lint|file):([^`]+)`")
	threatID      = regexp.MustCompile(`^B[0-9]+\.[0-9]+$`)
	boundaryID    = regexp.MustCompile(`^B[0-9]+$`)
	sectionID     = regexp.MustCompile(`^(B[0-9]+)\b`)
	separatorCell = regexp.MustCompile(`^:?-+:?$`)
	// pendingDir matches a backticked repo path such as `internal/hook`.
	pendingDir = regexp.MustCompile("`([A-Za-z0-9_.-]+(?:/[A-Za-z0-9_.-]+)+)/?`")
	adRule     = regexp.MustCompile(`\bAD-[0-9]+\b`)
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// problem is one missing reference or malformed threat row.
type problem struct {
	file string
	line int
	msg  string
}

func (p problem) String() string { return fmt.Sprintf("%s:%d: %s", p.file, p.line, p.msg) }

func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("threatmodelcheck", flag.ContinueOnError)
	fs.SetOutput(stderr)
	doc := fs.String("doc", defaultDoc, "threat model document, relative to -root")
	root := fs.String("root", ".", "repository root")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 0 {
		_, _ = fmt.Fprintln(stderr, "usage: threatmodelcheck [-doc docs/threat-model.md] [-root .]")
		return 2
	}
	data, err := os.ReadFile(filepath.Join(*root, filepath.FromSlash(*doc)))
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "threatmodelcheck: %s: cannot read\n", *doc)
		return 2
	}
	c := &checker{root: *root, ev: evidence.New(*root)}
	probs, refs, threats := c.check(*doc, data)
	for _, p := range probs {
		_, _ = fmt.Fprintln(stdout, p.String())
	}
	if len(probs) > 0 {
		_, _ = fmt.Fprintf(stderr, "threatmodelcheck: %d problem(s) in %s\n", len(probs), *doc)
		return 1
	}
	_, _ = fmt.Fprintf(stdout, "threatmodelcheck: %d threats, %d evidence references exist\n", threats, refs)
	return 0
}

// checker resolves references against one repository root, caching parsed files.
type checker struct {
	root     string
	ev       *evidence.Resolver
	golangci []byte
	expect   []byte
	lintRead bool
}

// pendingHeading starts the section listing mitigations whose code is not in this tree.
const pendingHeading = "Evidence pending"

// table kinds, from the header row.
const (
	tableOther = iota
	tableThreats
	tableBoundaries
)

// check returns the problems in one threat model, the number of evidence references
// and the number of threat rows.
func (c *checker) check(name string, data []byte) ([]problem, int, int) {
	var probs []problem
	add := func(n int, format string, a ...any) {
		probs = append(probs, problem{name, n, fmt.Sprintf(format, a...)})
	}
	refs, threats := 0, 0
	section := ""    // boundary id of the current "## Bn" section, or ""
	pending := false // inside the "Evidence pending ..." section
	inTable := false // the previous line was a table row
	kind, mitigation := tableOther, -1
	seen := map[string]int{}      // threat id -> first line
	sections := map[string]bool{} // "## Bn" sections present
	type boundary struct {
		id   string
		line int
	}
	var boundaries []boundary
	lines := strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
	for i, line := range lines {
		n := i + 1
		matches := evidenceRef.FindAllStringSubmatch(line, -1)
		for _, m := range matches {
			refs++
			if msg := c.resolve(m[1], strings.TrimSpace(m[2])); msg != "" {
				add(n, "%s", msg)
			}
		}
		if h, ok := strings.CutPrefix(line, "## "); ok {
			section = ""
			if m := sectionID.FindStringSubmatch(h); m != nil {
				section = m[1]
				sections[section] = true
			}
			pending = strings.HasPrefix(strings.TrimSpace(h), pendingHeading)
		}
		if pending {
			for _, m := range pendingDir.FindAllStringSubmatch(line, -1) {
				rel := evidence.CleanRel(m[1])
				if rel == "" {
					continue
				}
				if fi, err := os.Stat(filepath.Join(c.root, filepath.FromSlash(rel))); err == nil && fi.IsDir() {
					add(n, "%s now exists: move its rows from %q into the boundary tables with `test:` references", rel, pendingHeading)
				}
			}
		}
		cells, isRow := tableCells(line)
		if !isRow {
			inTable = false
			continue
		}
		if !inTable {
			inTable = true
			kind, mitigation = classify(cells)
			continue
		}
		if separatorRow(cells) {
			continue
		}
		switch kind {
		case tableBoundaries:
			if bID := cells[0]; boundaryID.MatchString(bID) {
				boundaries = append(boundaries, boundary{bID, n})
			} else {
				add(n, "row in the trust boundary table has no valid boundary id (want Bn), got %q", bID)
			}
		case tableThreats:
			id := cells[0]
			if !threatID.MatchString(id) {
				add(n, "row in a threat table has no valid threat id (want Bn.m), got %q", id)
				continue
			}
			threats++
			if first, dup := seen[id]; dup {
				add(n, "threat %s is a duplicate of line %d", id, first)
			} else {
				seen[id] = n
			}
			if b := id[:strings.Index(id, ".")]; b != section {
				if section == "" {
					add(n, "threat %s is not under its \"## %s\" section", id, b)
				} else {
					add(n, "threat %s is under section %s; move it to \"## %s\"", id, section, b)
				}
			}
			if mitigation >= len(cells) || !adRule.MatchString(cells[mitigation]) {
				add(n, "threat %s names no mitigating AD rule (AD-N) in its Mitigation cell", id)
			}
			if len(matches) == 0 {
				add(n, "threat %s cites no evidence (`test:`, `job:`, `lint:` or `file:`)", id)
			}
		}
	}
	for _, b := range boundaries {
		if !sections[b.id] {
			add(b.line, "boundary %s has no \"## %s\" section", b.id, b.id)
		}
	}
	if threats == 0 {
		add(1, "no threat rows found (a threat table row whose first cell is an id such as B1.1)")
	}
	if refs == 0 {
		add(1, "no evidence references found")
	}
	return probs, refs, threats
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

// classify returns the kind of a table from its header row, and for a threat table
// the index of its Mitigation column. A threat table has the header cells ID and
// Mitigation; the trust boundary table has ID then Boundary.
func classify(header []string) (int, int) {
	if len(header) == 0 || header[0] != "ID" {
		return tableOther, -1
	}
	for i, h := range header {
		if h == "Mitigation" {
			return tableThreats, i
		}
	}
	if len(header) > 1 && header[1] == "Boundary" {
		return tableBoundaries, -1
	}
	return tableOther, -1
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

// resolve returns why a reference does not exist, or "" when it does.
func (c *checker) resolve(kind, ref string) string {
	switch kind {
	case "test":
		return c.ev.Test(ref)
	case "job":
		return c.ev.Job(ref)
	case "lint":
		return c.resolveLint(ref)
	default:
		return c.ev.File(ref)
	}
}

func (c *checker) resolveLint(ref string) string {
	if !c.lintRead {
		c.lintRead = true
		c.golangci, _ = os.ReadFile(filepath.Join(c.root, golangciYML))
		c.expect, _ = os.ReadFile(filepath.Join(c.root, filepath.FromSlash(lintExpect)))
	}
	if ref == "" || strings.ContainsAny(ref, "[]'\n") {
		return fmt.Sprintf("lint %s: want a forbidigo tag such as AD-3 reveal or a depguard rule name", ref)
	}
	tag := []byte("[" + ref + "]")
	ruleKey := regexp.MustCompile(`(?m)^[ \t]+` + regexp.QuoteMeta(ref) + `:[ \t]*$`)
	if !bytes.Contains(c.golangci, tag) && !ruleKey.Match(c.golangci) {
		return fmt.Sprintf("lint %s: no forbidigo rule tagged [%s] and no depguard rule %s in %s", ref, ref, ref, golangciYML)
	}
	if !bytes.Contains(c.expect, tag) && !bytes.Contains(c.expect, []byte("'"+ref+"'")) {
		return fmt.Sprintf("lint %s: not listed in %s, so lint-selftest does not prove it fires", ref, lintExpect)
	}
	return ""
}
