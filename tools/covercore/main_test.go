package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const sample = `ok  	github.com/aiagentpro/tokenhound/internal/engine	1.2s	coverage: 88.2% of statements
ok  	github.com/aiagentpro/tokenhound/internal/source/surface	(cached)	coverage: 84.9% of statements
?   	github.com/aiagentpro/tokenhound/internal/source/empty	[no test files]
ok  	github.com/aiagentpro/tokenhound/internal/secret	0.3s	coverage: [no statements]
ok  	github.com/aiagentpro/tokenhound/pkg/config	0.2s	coverage: 85.0% of statements
`

func TestParseAndReport(t *testing.T) {
	rows, failed := Parse(sample)
	if failed || len(rows) != 5 {
		t.Fatalf("rows = %+v failed = %v", rows, failed)
	}
	var b bytes.Buffer
	below := Report(&b, rows, 85)
	if len(below) != 2 || below[0].Package != "github.com/aiagentpro/tokenhound/internal/source/empty" ||
		below[1].Package != "github.com/aiagentpro/tokenhound/internal/source/surface" {
		t.Errorf("below = %+v", below)
	}
	out := b.String()
	for _, want := range []string{"PACKAGE", "internal/engine", " 88.2%", "internal/source/surface", " 84.9%  BELOW 85.0%", "config", " 85.0%"} {
		if !strings.Contains(out, want) {
			t.Errorf("table lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "github.com") {
		t.Errorf("module prefix not stripped:\n%s", out)
	}
}

func TestParseFailure(t *testing.T) {
	if _, failed := Parse("--- FAIL: TestX (0.00s)\nFAIL\nFAIL\tpkg\t0.1s\n"); !failed {
		t.Error("a failing test is not reported")
	}
	if rows, failed := Parse("ok  \tpkg\t0.1s\tcoverage: 90.0% of statements\r\n"); failed || len(rows) != 1 || rows[0].Percent != 90 {
		t.Errorf("CRLF line: %+v %v", rows, failed)
	}
}

func TestRunUsageError(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := run([]string{"-bogus"}, &out, &errOut); code != 2 {
		t.Errorf("bad flag: code = %d", code)
	}
}

func TestRunBelowAndAbove(t *testing.T) {
	old := goTest
	defer func() { goTest = old }()
	var gotArgs []string
	goTest = func(_ string, patterns []string) (string, error) { gotArgs = patterns; return sample, nil }
	var out, errOut bytes.Buffer
	if code := run(nil, &out, &errOut); code != 1 || !strings.Contains(errOut.String(), "below 85.0%: internal/source/empty 0.0%, internal/source/surface 84.9%") {
		t.Errorf("default bar: code = %d stderr = %q", code, errOut.String())
	}
	if len(gotArgs) != len(corePackages) {
		t.Errorf("default patterns = %v", gotArgs)
	}
	out.Reset()
	errOut.Reset()
	if code := run([]string{"-min", "0", "./x"}, &out, &errOut); code != 0 || !strings.Contains(out.String(), "all 5 packages at or above 0.0%") || len(gotArgs) != 1 {
		t.Errorf("min 0: code = %d stdout = %q stderr = %q", code, out.String(), errOut.String())
	}
	goTest = func(string, []string) (string, error) { return "FAIL\tpkg [build failed]\n", errors.New("exit 1") }
	out.Reset()
	errOut.Reset()
	if code := run(nil, &out, &errOut); code != 2 || !strings.Contains(errOut.String(), "tests failed") {
		t.Errorf("failing tests: code = %d stderr = %q", code, errOut.String())
	}
	goTest = func(string, []string) (string, error) { return "nothing useful\n", nil }
	if code := run(nil, &out, &errOut); code != 2 {
		t.Errorf("no coverage lines: code = %d", code)
	}
}

// TestRunJSON: -json writes every row, below the bar or not, for the release gates.
func TestRunJSON(t *testing.T) {
	old := goTest
	defer func() { goTest = old }()
	goTest = func(string, []string) (string, error) { return sample, nil }
	// The directory does not exist yet (release-gates writes into metrics/).
	file := filepath.Join(t.TempDir(), "metrics", "coverage.json")
	var out, errOut bytes.Buffer
	if code := run([]string{"-json", file}, &out, &errOut); code != 1 {
		t.Fatalf("code = %d stderr = %q", code, errOut.String())
	}
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var got jsonReport
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if got.Min != 85 || len(got.Packages) != 5 || got.Packages[4].Package != "github.com/aiagentpro/tokenhound/pkg/config" || got.Packages[4].Percent != 85 {
		t.Errorf("json = %+v", got)
	}
	blocker := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocker, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if code := run([]string{"-json", filepath.Join(blocker, "c.json")}, &out, &errOut); code != 2 {
		t.Errorf("unwritable -json: code = %d", code)
	}
}
