// Package schema_test validates every JSON golden of the repository against the
// published schemas, so a Report or baseline golden cannot drift from
// docs/schema/report.v1.json or docs/schema/baseline.v1.json.
package schema_test

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/aiagentpro/tokenhound/docs/schema"
)

// repoRoot is the repository root, two levels above this package.
const repoRoot = "../.."

// skip lists every JSON golden that is neither a Report nor a baseline file, by slash
// path from the repository root, with what it holds. A new golden must validate or be
// added here.
var skip = map[string]string{
	"benchmark/internal/score/testdata/summary.golden.json":        "agent leak benchmark summary (benchmark/, its own module)",
	"internal/cli/testdata/fix/live.json.golden":                   "fix --format json envelope",
	"internal/cli/testdata/fix/unverified.json.golden":             "fix --format json envelope",
	"pkg/report/testdata/fix-live.json.golden":                     "fix --format json envelope",
	"internal/cli/testdata/providers.json.golden":                  "providers --format json",
	"internal/cli/testdata/providers-fixture.json.golden":          "providers --format json",
	"internal/cli/testdata/providers-spend.json.golden":            "providers --spend --format json",
	"internal/cli/testdata/providers-spend-fixture.json.golden":    "providers --spend --format json",
	"internal/cli/testdata/version.json.golden":                    "version --format json",
	"internal/fixplan/testdata/dead.golden.json":                   "fix plan",
	"internal/fixplan/testdata/generic.golden.json":                "fix plan",
	"internal/fixplan/testdata/history-only.golden.json":           "fix plan",
	"internal/fixplan/testdata/image.golden.json":                  "fix plan",
	"internal/fixplan/testdata/live.golden.json":                   "fix plan",
	"internal/fixplan/testdata/multipart-aws.golden.json":          "fix plan",
	"internal/fixplan/testdata/multipart-azure-openai.golden.json": "fix plan",
	"internal/fixplan/testdata/short-key.golden.json":              "fix plan",
	"internal/fixplan/testdata/surface-only.golden.json":           "fix plan",
	"internal/fixplan/testdata/unverified.golden.json":             "fix plan",
}

func compile(t *testing.T, id string, data []byte) *jsonschema.Schema {
	t.Helper()
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	c := jsonschema.NewCompiler()
	c.DefaultDraft(jsonschema.Draft2020)
	c.AssertFormat()
	if err := c.AddResource(id, doc); err != nil {
		t.Fatal(err)
	}
	sch, err := c.Compile(id)
	if err != nil {
		t.Fatal(err)
	}
	return sch
}

// goldens returns the slash paths of every *.json.golden and *.golden.json file.
func goldens(t *testing.T) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(repoRoot, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if n := d.Name(); p != repoRoot && (n == ".git" || n == "bin" || n == "dist" || n == "node_modules") {
				return filepath.SkipDir
			}
			// The benchmark's generated corpus and tool output (gitignored).
			if p == filepath.Join(repoRoot, "benchmark", "build") {
				return filepath.SkipDir
			}
			return nil
		}
		if n := d.Name(); strings.HasSuffix(n, ".json.golden") || strings.HasSuffix(n, ".golden.json") {
			rel, err := filepath.Rel(repoRoot, p)
			if err != nil {
				return err
			}
			out = append(out, filepath.ToSlash(rel))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(out)
	return out
}

// TestGoldensValidate: every JSON golden with a top-level meta object is a Report and
// validates against report.v1.json; every other one is a baseline file and validates
// against baseline.v1.json, unless it is in the skip list.
func TestGoldensValidate(t *testing.T) {
	reportSchema := compile(t, schema.ReportV1ID, schema.ReportV1)
	baselineSchema := compile(t, schema.BaselineV1ID, schema.BaselineV1)
	all := goldens(t)
	reports, baselines := 0, 0
	for _, p := range all {
		if _, ok := skip[p]; ok {
			continue
		}
		t.Run(p, func(t *testing.T) {
			data, err := os.ReadFile(filepath.Join(repoRoot, filepath.FromSlash(p)))
			if err != nil {
				t.Fatal(err)
			}
			var top map[string]json.RawMessage
			if err := json.Unmarshal(data, &top); err != nil {
				t.Fatalf("not a JSON object: %v", err)
			}
			inst, err := jsonschema.UnmarshalJSON(bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			sch, kind := baselineSchema, "baseline.v1.json"
			if _, ok := top["meta"]; ok {
				sch, kind = reportSchema, "report.v1.json"
				reports++
			} else {
				baselines++
			}
			if err := sch.Validate(inst); err != nil {
				t.Errorf("does not validate against %s (add it to the skip list only if it is neither a Report nor a baseline): %v", kind, err)
			}
		})
	}
	// The Report goldens named in the spec, so the walk cannot silently find nothing.
	for _, p := range []string{
		"pkg/model/testdata/report-full.json.golden",
		"pkg/report/testdata/clean.json.golden",
		"pkg/report/testdata/findings.json.golden",
		"internal/cli/testdata/scan-fixture.json.golden",
		"internal/engine/testdata/determinism/report.golden.json",
		"internal/cli/testdata/baseline.json.golden",
	} {
		if !slices.Contains(all, p) {
			t.Errorf("golden %s not found", p)
		}
	}
	if reports < 5 || baselines < 1 {
		t.Errorf("validated %d Report and %d baseline goldens", reports, baselines)
	}
	// A stale skip entry hides nothing; drop it.
	for p := range skip {
		if !slices.Contains(all, p) {
			t.Errorf("skip list names %s, which does not exist", p)
		}
	}
}
