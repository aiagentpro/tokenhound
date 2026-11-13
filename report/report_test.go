package report

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/santhosh-tekuri/jsonschema/v6"

	tokenhound "github.com/aiagentpro/tokenhound"
)

var updateGolden = flag.Bool("update", false, "rewrite golden files under testdata")

func golden(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join("testdata", name)
	if *updateGolden {
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("missing %s; run go test ./report/... -update", path)
	}
	if got != string(want) {
		t.Errorf("%s mismatch\n got: %q\nwant: %q", path, got, string(want))
	}
}

var (
	repo  = tokenhound.Target{Kind: tokenhound.TargetRepo, ID: "fixture-repo", Visibility: tokenhound.VisibilityUnknown}
	stdin = tokenhound.Target{Kind: tokenhound.TargetStdin, ID: "stdin", Visibility: tokenhound.VisibilityUnknown}
)

func meta(files int, ms int64) tokenhound.Meta {
	return tokenhound.Meta{
		SchemaVersion:    tokenhound.SchemaVersion,
		ToolVersion:      "1.2.3",
		RegistrySnapshot: "2026.11.13",
		GeneratedAt:      tokenhound.Timestamp(time.Unix(0, 0).UTC()),
		DurationMS:       ms,
		FilesScanned:     files,
	}
}

func cleanReport() *tokenhound.Report {
	return &tokenhound.Report{Meta: meta(3, 0), Targets: []tokenhound.Target{repo}, Grade: tokenhound.GradeA}
}

func finding(id, provider, redacted string, status tokenhound.Status, locs ...tokenhound.Location) tokenhound.Finding {
	return tokenhound.Finding{
		ID: id, Provider: provider, Detector: provider + ".key", Confidence: tokenhound.ConfidenceHigh,
		Redacted: redacted, Locations: locs, Status: status,
	}
}

func fileLoc(path string, line int) tokenhound.Location {
	return tokenhound.Location{Target: repo, Kind: tokenhound.LocationFile, Path: path, Line: line}
}

// findingsReport has one row of every status, a suppressed row, a stdin row, +N more
// and a long, non-ASCII provider name.
func findingsReport() *tokenhound.Report {
	sup := finding("th_0000000000000005", "openai", "sk-pro...a1b2 (164)", tokenhound.StatusNotVerified,
		fileLoc("config/app.json", 12), fileLoc("config/b.json", 1), tokenhound.Location{Target: stdin, Kind: tokenhound.LocationStdin, Path: "-", Line: 2})
	sup.Suppressed, sup.SuppressionReason = true, "test_key"
	return &tokenhound.Report{
		Meta:    meta(3, 1250),
		Targets: []tokenhound.Target{repo, stdin},
		Providers: map[string]tokenhound.ProviderInfo{
			"anthropic": {Name: "Anthropic"},
			"openai":    {Name: "OpenAI"},
			"longname":  {Name: "A Very Long Provider Name \xc3\xa9"},
		},
		Findings: []tokenhound.Finding{
			finding("th_0000000000000001", "openai", "sk-pro...zzzz (164)", tokenhound.StatusLive, fileLoc("a.env", 1)),
			finding("th_0000000000000002", "anthropic", "sk-ant...x9Qa (108)", tokenhound.StatusNotVerified, fileLoc(".env", 3)),
			finding("th_0000000000000003", "longname", "ln-k...yy (12)", tokenhound.StatusUnknown,
				tokenhound.Location{Target: stdin, Kind: tokenhound.LocationStdin, Path: "-", Line: 7}),
			finding("th_0000000000000004", "noname", "nn-abc...wxyz (40)", tokenhound.StatusRateLimited, fileLoc("no-line.txt", 0)),
			finding("th_0000000000000006", "openai", "sk-pro...dead (164)", tokenhound.StatusDead, fileLoc("old/key.txt", 4), fileLoc("old/key2.txt", 4)),
			finding("th_0000000000000007", "openai", "sk-pro...odd1 (164)", tokenhound.Status("weird\x1b[31m")),
			sup,
		},
		Grade: tokenhound.GradeD,
	}
}

func warningsReport() *tokenhound.Report {
	r := cleanReport()
	r.Meta.FilesScanned = 1
	r.Warnings = []tokenhound.Warning{{Code: tokenhound.CodeFileUnreadable, Location: "x", DetailCode: "permission_denied"}}
	return r
}

func render(t *testing.T, format string, r *tokenhound.Report) string {
	t.Helper()
	var buf bytes.Buffer
	if err := Render(&buf, format, r); err != nil {
		t.Fatal(err)
	}
	for i, c := range buf.Bytes() {
		if c >= 0x80 || c == 0x1b || (c < 0x20 && c != '\n') {
			t.Fatalf("%s byte %d is 0x%02x, want printable ASCII", format, i, c)
		}
	}
	return buf.String()
}

func TestTerminalGoldens(t *testing.T) {
	two := warningsReport()
	two.Warnings = append(two.Warnings, tokenhound.Warning{Code: tokenhound.CodeTimeout, Location: "-", DetailCode: "deadline_exceeded"})
	empty := &tokenhound.Report{Meta: meta(0, 0)}
	for name, r := range map[string]*tokenhound.Report{
		"clean.txt.golden":      cleanReport(),
		"findings.txt.golden":   findingsReport(),
		"warning.txt.golden":    warningsReport(),
		"warnings.txt.golden":   two,
		"no-targets.txt.golden": empty,
	} {
		t.Run(name, func(t *testing.T) { golden(t, name, render(t, FormatTerminal, r)) })
	}
}

func TestTerminalShape(t *testing.T) {
	out := render(t, FormatTerminal, findingsReport())
	lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	if want := "TokenHound 1.2.3  registry 2026.11.13  scanned fixture-repo, stdin (3 files) in 1.3s"; lines[0] != want {
		t.Errorf("meta line = %q, want %q", lines[0], want)
	}
	if want := "Found 7 AI keys: 1 live, 4 not verified, 1 dead, 1 suppressed."; lines[1] != want {
		t.Errorf("count line = %q, want %q", lines[1], want)
	}
	for _, want := range []string{
		"LIVE      OpenAI   ",
		"UNVER     Anthropic",
		"  stdin:7",
		"  no-line.txt",
		"RATE-LTD  noname",
		"  old/key.txt:4 +1 more",
		"  config/app.json:12 +2 more  (suppressed: test_key)",
		"A Very Long Provider Name ?  ln-k...yy (12)",
		"WEIRD?[31M",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, " \n") {
		t.Errorf("trailing space in output:\n%s", out)
	}
	if got := render(t, FormatTerminal, cleanReport()); !strings.HasSuffix(got, "\nNo AI keys found in 3 files.\n") {
		t.Errorf("clean = %q", got)
	}
	one := cleanReport()
	one.Meta.FilesScanned = 1
	one.Findings = []tokenhound.Finding{finding("th_1", "openai", "k", tokenhound.StatusLive, fileLoc("a", 1))}
	if got := render(t, FormatTerminal, one); !strings.Contains(got, "(1 file)") || !strings.Contains(got, "Found 1 AI key: 1 live,") {
		t.Errorf("singular = %q", got)
	}
}

func compileSchema(t *testing.T) *jsonschema.Schema {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "docs", "schema", "report.v1.json"))
	if err != nil {
		t.Fatal(err)
	}
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	c := jsonschema.NewCompiler()
	c.DefaultDraft(jsonschema.Draft2020)
	c.AssertFormat()
	const url = "https://github.com/aiagentpro/tokenhound/docs/schema/report.v1.json"
	if err := c.AddResource(url, doc); err != nil {
		t.Fatal(err)
	}
	sch, err := c.Compile(url)
	if err != nil {
		t.Fatal(err)
	}
	return sch
}

func TestJSON(t *testing.T) {
	sch := compileSchema(t)
	r := findingsReport()
	r.Findings = r.Findings[:5] // drop the invalid status
	for name, rep := range map[string]*tokenhound.Report{"clean.json.golden": cleanReport(), "findings.json.golden": r} {
		t.Run(name, func(t *testing.T) {
			out := render(t, FormatJSON, rep)
			golden(t, name, out)
			if !strings.HasSuffix(out, "}\n") || !strings.Contains(out, "\n  \"meta\": {\n    \"schema_version\": 1,") {
				t.Errorf("not two-space indented and newline-terminated:\n%s", out)
			}
			inst, err := jsonschema.UnmarshalJSON(strings.NewReader(out))
			if err != nil {
				t.Fatal(err)
			}
			if err := sch.Validate(inst); err != nil {
				t.Errorf("does not validate: %v", err)
			}
			var back tokenhound.Report
			if err := json.Unmarshal([]byte(out), &back); err != nil {
				t.Fatal(err)
			}
			if back.Meta != rep.Meta {
				t.Errorf("meta round trip = %+v, want %+v", back.Meta, rep.Meta)
			}
		})
	}
	out := render(t, FormatJSON, findingsReport())
	if !strings.Contains(out, `"name": "A Very Long Provider Name \u00e9"`) {
		t.Errorf("non-ASCII not escaped")
	}
	h := cleanReport()
	h.Meta.ToolVersion = "<a&b>\U0001F600"
	if out := render(t, FormatJSON, h); !strings.Contains(out, `"tool_version": "<a&b>\ud83d\ude00"`) {
		t.Errorf("HTML escaped or surrogates wrong:\n%s", out)
	}
	h.Meta.ToolVersion = `\u003c"\`
	out = render(t, FormatJSON, h)
	var back tokenhound.Report
	if err := json.Unmarshal([]byte(out), &back); err != nil || back.Meta.ToolVersion != h.Meta.ToolVersion {
		t.Errorf("escaped backslash not preserved: %q (%v)", back.Meta.ToolVersion, err)
	}
}

type failWriter struct{}

func (failWriter) Write([]byte) (int, error) { return 0, errors.New("closed") }

func TestRenderErrors(t *testing.T) {
	var buf bytes.Buffer
	if err := Render(&buf, FormatJSON, nil); !errors.Is(err, ErrNilReport) {
		t.Errorf("nil report: %v", err)
	}
	if err := Render(&buf, "sarif", cleanReport()); !errors.Is(err, ErrUnknownFormat) {
		t.Errorf("unknown format: %v", err)
	}
	if buf.Len() != 0 {
		t.Errorf("wrote %q on error", buf.String())
	}
	for _, f := range Formats() {
		if err := Render(failWriter{}, f, cleanReport()); !errors.Is(err, ErrWrite) {
			t.Errorf("%s: write failure: %v", f, err)
		}
	}
	bad := cleanReport()
	bad.Findings = []tokenhound.Finding{finding("th_1", "openai", "k", tokenhound.StatusLive)}
	neg := tokenhound.USD(-1)
	bad.Findings[0].DollarsAtRiskPerDay = &neg
	if err := Render(&buf, FormatJSON, bad); err == nil {
		t.Error("unencodable report rendered")
	}
	if got := Formats(); strings.Join(got, ",") != "terminal,json" {
		t.Errorf("Formats = %v", got)
	}
}

func TestPure(t *testing.T) {
	r := findingsReport()
	for _, f := range Formats() {
		if a, b := render(t, f, r), render(t, f, r); a != b {
			t.Errorf("%s not deterministic", f)
		}
	}
}
