// Command covercore runs `go test -cover` on the core packages, prints a per-package
// coverage table and exits 1 when any package is below the minimum, naming it.
//
// Usage: go run ./tools/covercore [-min 85] [-go go] [-json file] [package pattern ...]
//
// With no patterns it covers the core packages of Story 1.23: internal/engine,
// internal/source/..., decode, detect, suppress, verify, enrich, grade, secret, netx,
// registry, gitx, internal/config, the public config package and internal/hook, plus
// the rest of the release gate's list (Story 4.18): the public report package,
// internal/fixplan, internal/candidate and internal/warnx. The public root package is
// gated by scripts/cover-library.sh, which also counts the black-box tests in
// tests/api. A package with no test files or no coverage line counts as 0.0%. -json
// writes every row to a file ({"min": 85, "packages": [{"package", "percent"}]}) for
// the release gates (tools/gates). Exit code 2 means the tests failed or the tool
// could not run.
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// corePackages are the package patterns gated by default.
var corePackages = []string{
	"./internal/engine", "./internal/source/...", "./internal/decode", "./internal/detect",
	"./internal/suppress", "./internal/verify", "./internal/enrich", "./internal/grade",
	"./internal/secret", "./internal/netx", "./internal/registry", "./internal/gitx",
	"./internal/config", "./pkg/config", "./internal/hook", "./internal/agenthook",
	"./pkg/report", "./internal/fixplan", "./internal/candidate", "./internal/warnx",
}

// Row is the coverage of one package.
type Row struct {
	Package string  `json:"package"`
	Percent float64 `json:"percent"`
}

// jsonReport is the -json file.
type jsonReport struct {
	Min      float64 `json:"min"`
	Packages []Row   `json:"packages"`
}

var (
	okLine       = regexp.MustCompile(`^ok\s+(\S+)\s.*coverage:\s+([0-9.]+)% of statements`)
	noStatements = regexp.MustCompile(`^ok\s+(\S+)\s.*coverage:\s+\[no statements\]`)
	noTests      = regexp.MustCompile(`^\?\s+(\S+)\s+\[no test files\]`)
	failLine     = regexp.MustCompile(`^(FAIL|---\s+FAIL|panic:)`)
)

// Parse reads `go test -cover` output and returns one row per package, sorted by
// package path, and whether any line reported a failing test. A package with no test
// files is 0.0%; a package with no statements is 100.0%.
func Parse(out string) (rows []Row, failed bool) {
	seen := map[string]bool{}
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimRight(line, "\r")
		switch {
		case failLine.MatchString(line):
			failed = true
		case okLine.MatchString(line):
			m := okLine.FindStringSubmatch(line)
			p, err := strconv.ParseFloat(m[2], 64)
			if err != nil {
				continue
			}
			if !seen[m[1]] {
				seen[m[1]] = true
				rows = append(rows, Row{m[1], p})
			}
		case noStatements.MatchString(line):
			m := noStatements.FindStringSubmatch(line)
			if !seen[m[1]] {
				seen[m[1]] = true
				rows = append(rows, Row{m[1], 100})
			}
		case noTests.MatchString(line):
			m := noTests.FindStringSubmatch(line)
			if !seen[m[1]] {
				seen[m[1]] = true
				rows = append(rows, Row{m[1], 0})
			}
		}
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Package < rows[j].Package })
	return rows, failed
}

// Report writes the table (module prefix stripped) and returns the rows below min.
func Report(w io.Writer, rows []Row, min float64) (below []Row) {
	prefix := commonPrefix(rows)
	width := len("PACKAGE")
	for _, r := range rows {
		width = max(width, len(strings.TrimPrefix(r.Package, prefix)))
	}
	_, _ = fmt.Fprintf(w, "%-*s  COVERAGE\n", width, "PACKAGE")
	for _, r := range rows {
		mark := ""
		if r.Percent < min {
			mark = "  BELOW " + strconv.FormatFloat(min, 'f', 1, 64) + "%"
			below = append(below, r)
		}
		_, _ = fmt.Fprintf(w, "%-*s  %5.1f%%%s\n", width, strings.TrimPrefix(r.Package, prefix), r.Percent, mark)
	}
	return below
}

// commonPrefix is the module path plus a slash: everything up to "/internal/" or the
// module root of the first row.
func commonPrefix(rows []Row) string {
	if len(rows) == 0 {
		return ""
	}
	p := rows[0].Package
	if i := strings.Index(p, "/internal/"); i >= 0 {
		return p[:i+1]
	}
	if i := strings.LastIndex(p, "/"); i >= 0 {
		return p[:i+1]
	}
	return ""
}

// goTest runs `go test -cover` on the patterns and returns its combined output. Tests
// replace it.
var goTest = func(goBin string, patterns []string) (string, error) {
	cmd := exec.Command(goBin, append([]string{"test", "-cover", "-count=1"}, patterns...)...)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	return out.String(), err
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("covercore", flag.ContinueOnError)
	fs.SetOutput(stderr)
	min := fs.Float64("min", 85, "minimum coverage percent per package")
	goBin := fs.String("go", "go", "go command")
	jsonOut := fs.String("json", "", "also write the rows as JSON to this file")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	patterns := fs.Args()
	if len(patterns) == 0 {
		patterns = corePackages
	}
	out, runErr := goTest(*goBin, patterns)
	rows, failed := Parse(out)
	if runErr != nil || failed {
		_, _ = io.WriteString(stderr, out)
		_, _ = fmt.Fprintln(stderr, "covercore: tests failed; coverage is not gated")
		return 2
	}
	if len(rows) == 0 {
		_, _ = fmt.Fprintln(stderr, "covercore: no coverage lines in go test output")
		return 2
	}
	if *jsonOut != "" {
		data, _ := json.MarshalIndent(jsonReport{Min: *min, Packages: rows}, "", "  ")
		if err := os.MkdirAll(filepath.Dir(*jsonOut), 0o755); err != nil {
			_, _ = fmt.Fprintf(stderr, "covercore: cannot write %s\n", *jsonOut)
			return 2
		}
		if err := os.WriteFile(*jsonOut, append(data, '\n'), 0o644); err != nil {
			_, _ = fmt.Fprintf(stderr, "covercore: cannot write %s\n", *jsonOut)
			return 2
		}
	}
	below := Report(stdout, rows, *min)
	if len(below) > 0 {
		names := make([]string, len(below))
		for i, r := range below {
			names[i] = strings.TrimPrefix(r.Package, commonPrefix(rows)) + " " + strconv.FormatFloat(r.Percent, 'f', 1, 64) + "%"
		}
		_, _ = fmt.Fprintf(stderr, "covercore: below %.1f%%: %s\n", *min, strings.Join(names, ", "))
		return 1
	}
	_, _ = fmt.Fprintf(stdout, "covercore: all %d packages at or above %.1f%%\n", len(rows), *min)
	return 0
}
