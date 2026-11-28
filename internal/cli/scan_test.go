package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go/parser"
	"go/token"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/aiagentpro/tokenhound/internal/registry"
	tokenhound "github.com/aiagentpro/tokenhound/pkg/tokenhound"
	"github.com/aiagentpro/tokenhound/tools/testkeys/keygen"
)

// fixtureSeed is the keygen seed of the scan fixture; the goldens depend on it.
const fixtureSeed = 7

func embeddedRegistry(t *testing.T) *registry.Registry {
	t.Helper()
	reg, _, err := registry.Default()
	if err != nil {
		t.Fatal(err)
	}
	return reg
}

// scanDeps are testDeps with the embedded registry and the real public scan.
func scanDeps(t *testing.T) deps {
	t.Helper()
	return testDeps(fixedLoader(embeddedRegistry(t)))
}

// expandTemplates expands every testdata/scan template (path minus ".tmpl") into dir
// with seed, returning the expanded contents by slash path.
func expandTemplates(t *testing.T, dir string, seed uint64) map[string]string {
	t.Helper()
	reg := embeddedRegistry(t)
	out := map[string]string{}
	root := filepath.Join("testdata", "scan")
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".tmpl") {
			return err
		}
		tmpl, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		text, err := keygen.Expand(reg, string(tmpl), seed)
		if err != nil {
			return fmt.Errorf("%s: %w", p, err)
		}
		rel, err := filepath.Rel(root, strings.TrimSuffix(p, ".tmpl"))
		if err != nil {
			return err
		}
		dst := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		out[filepath.ToSlash(rel)] = text
		return os.WriteFile(dst, []byte(text), 0o600)
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(out) == 0 {
		t.Fatal("no fixture templates")
	}
	return out
}

// fixtureRepo expands the scan fixture into a directory named fixture-repo, so the
// target id is stable.
func fixtureRepo(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "fixture-repo")
	expandTemplates(t, dir, fixtureSeed)
	return dir
}

func writeFiles(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// reportSchemaPath is the absolute path of the report schema, so tests that change the
// working directory can still validate.
var reportSchemaPath = func() string {
	_, file, _, _ := runtime.Caller(0)
	return filepath.Join(filepath.Dir(file), "..", "..", "docs", "schema", "report.v1.json")
}()

func reportSchema(t *testing.T) *jsonschema.Schema {
	t.Helper()
	data, err := os.ReadFile(reportSchemaPath)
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

// decodeReport validates s against the report schema and decodes it.
func decodeReport(t *testing.T, s string) tokenhound.Report {
	t.Helper()
	inst, err := jsonschema.UnmarshalJSON(strings.NewReader(s))
	if err != nil {
		t.Fatalf("not JSON: %v\n%s", err, s)
	}
	if err := reportSchema(t).Validate(inst); err != nil {
		t.Fatalf("report does not validate: %v\n%s", err, s)
	}
	var rep tokenhound.Report
	if err := json.Unmarshal([]byte(s), &rep); err != nil {
		t.Fatal(err)
	}
	return rep
}

func TestScanJSON(t *testing.T) {
	dir := fixtureRepo(t)
	r := runWith(t, scanDeps(t), "scan", dir, "--include-test-keys", "--format", "json")
	if r.code != ExitOK {
		t.Fatalf("code=%d stderr=%q", r.code, r.stderr)
	}
	rep := decodeReport(t, r.stdout)
	if rep.Meta.SchemaVersion != 1 || rep.Meta.RegistrySnapshot == "" || rep.Meta.FilesScanned != 5 || rep.Meta.ToolVersion != "1.2.3" {
		t.Errorf("meta = %+v", rep.Meta)
	}
	if len(rep.Findings) != 36 {
		t.Errorf("got %d findings, want 36 (9 OpenAI and Anthropic, 12 frontier and 15 more with the AWS, Azure and Langfuse pairs as one each)", len(rep.Findings))
	}
	// frontier.env: the AWS and Azure pairs are one finding each, every other key one
	// finding of its provider.
	byDetector := map[string]int{}
	for _, f := range rep.Findings {
		if len(f.Locations) > 0 && f.Locations[0].Path == "frontier.env" {
			byDetector[f.Detector]++
		}
	}
	wantFrontier := map[string]int{
		"aws.access-key-id": 1, "aws.bedrock-api-key": 1, "azure-openai.api-key": 1,
		"google-gemini.api-key": 1, "google-vertex.api-key": 1, "mistral.api-key": 1, "cohere.api-key": 1,
		"groq.api-key": 1, "xai.api-key": 1, "deepseek.api-key": 1, "openrouter.api-key": 1, "perplexity.api-key": 1,
		"together.api-key-v1": 1, "together.api-key": 1, "fireworks.api-key": 1, "huggingface.user-token": 1,
		"huggingface.org-token": 1, "replicate.api-token": 1, "elevenlabs.api-key": 1, "stability.api-key": 1,
		"voyage.api-key": 1, "jina.api-key": 1, "pinecone.api-key": 1, "langsmith.api-key": 1,
		"langfuse.secret-key": 1, "helicone.api-key": 1, "cerebras.api-key": 1,
	}
	if !maps.Equal(byDetector, wantFrontier) {
		t.Errorf("frontier.env findings by detector = %v, want %v", byDetector, wantFrontier)
	}
	for _, f := range rep.Findings {
		if f.Detector == "aws.access-key-id" && (f.Confidence == "low" || f.StatusReason != "verification_off") {
			t.Errorf("aws pair reported as unpaired: %+v", f)
		}
	}
	// Every encoding in encoded.txt yields a finding at the start of its encoded span.
	var encoded []string
	for _, f := range rep.Findings {
		for _, l := range f.Locations {
			if l.Path == "encoded.txt" {
				encoded = append(encoded, strconv.Itoa(l.Line)+":"+strconv.Itoa(l.Column))
			}
		}
	}
	slices.Sort(encoded)
	if want := []string{"2:9", "3:12", "4:35", "5:14", "6:24", "7:9"}; !slices.Equal(encoded, want) {
		t.Errorf("encoded.txt locations = %v, want %v", encoded, want)
	}
	for _, f := range rep.Findings {
		if f.Suppressed {
			t.Errorf("finding suppressed with --include-test-keys: %+v", f)
		}
	}
	if !strings.HasPrefix(r.stderr, "TokenHound 1.2.3  registry "+rep.Meta.RegistrySnapshot+"  scanned fixture-repo (5 files) in ") ||
		!strings.Contains(r.stderr, "\n  No live keys confirmed. 36 keys not verified, potential $") ||
		!strings.Contains(r.stderr, " a day at risk, grade C.\n") || !strings.Contains(r.stderr, "verification off") ||
		strings.Count(r.stderr, "\n  Next:  ") != 1 {
		t.Errorf("stderr is not the terminal summary: %q", r.stderr)
	}
	// Without --include-test-keys every finding is suppressed.
	r = runWith(t, scanDeps(t), "scan", dir, "--format", "json")
	for _, f := range decodeReport(t, r.stdout).Findings {
		if !f.Suppressed || f.SuppressionReason != "test_marker" {
			t.Errorf("test key not suppressed: %+v", f)
		}
	}
}

func TestScanDeterministicGoldens(t *testing.T) {
	dir := fixtureRepo(t)
	d := scanDeps(t)
	first := runWith(t, d, "scan", dir, "--include-test-keys", "--deterministic", "--format", "json")
	second := runWith(t, d, "scan", dir, "--include-test-keys", "--deterministic", "--format", "json")
	if first.code != ExitOK || first.stdout != second.stdout {
		t.Fatalf("code=%d, runs differ:\n%s\n%s", first.code, first.stdout, second.stdout)
	}
	rep := decodeReport(t, first.stdout)
	if !strings.Contains(first.stdout, `"generated_at": "1970-01-01T00:00:00Z"`) || rep.Meta.DurationMS != 0 {
		t.Errorf("meta not deterministic: %+v", rep.Meta)
	}
	golden(t, "scan-fixture.json.golden", first.stdout)

	term := runWith(t, d, "scan", dir, "--include-test-keys", "--deterministic")
	if term.code != ExitOK || term.stderr != "" {
		t.Fatalf("terminal: code=%d stderr=%q", term.code, term.stderr)
	}
	// The Next line reruns the scan of the temporary fixture directory.
	if !strings.Contains(term.stdout, "\n  Next:  verification was off; to check which keys are live run: tokenhound scan "+shellQuote(asciiText(dir))+" --include-test-keys --deterministic --verify\n") {
		t.Errorf("Next does not rerun the scan:\n%s", term.stdout)
	}
	golden(t, "scan-fixture.txt.golden", strings.ReplaceAll(term.stdout, shellQuote(asciiText(dir)), "<dir>"))
}

func TestScanStdin(t *testing.T) {
	key, err := keygen.Key(embeddedRegistry(t), "openai", 3)
	if err != nil {
		t.Fatal(err)
	}
	d := scanDeps(t)
	d.stdin = strings.NewReader("line one\nOPENAI_API_KEY=" + key + "\n")
	r := runWith(t, d, "scan", "-", "--include-test-keys", "--format", "json")
	if r.code != ExitOK {
		t.Fatalf("code=%d stderr=%q", r.code, r.stderr)
	}
	rep := decodeReport(t, r.stdout)
	if rep.Meta.FilesScanned != 1 || len(rep.Findings) != 1 {
		t.Fatalf("meta=%+v findings=%d", rep.Meta, len(rep.Findings))
	}
	l := rep.Findings[0].Locations[0]
	if l.Kind != tokenhound.LocationStdin || l.Path != "-" || l.Line != 2 {
		t.Errorf("location = %+v", l)
	}
	if !strings.Contains(r.stderr, "scanned stdin (1 file)") || !strings.Contains(r.stderr, "  stdin:2\n") {
		t.Errorf("stderr = %q", r.stderr)
	}
}

func TestScanDefaultPath(t *testing.T) {
	d := scanDeps(t)
	var got []string
	d.scan = func(_ context.Context, opts tokenhound.Options) (*tokenhound.Report, error) {
		for _, s := range opts.Sources {
			got = append(got, s.String())
		}
		if opts.ToolVersion != "1.2.3" || !opts.Deterministic || !opts.IncludeTestKeys {
			t.Errorf("options = %+v", opts)
		}
		return &tokenhound.Report{}, nil
	}
	if r := runWith(t, d, "scan", "--deterministic", "--include-test-keys"); r.code != ExitOK {
		t.Fatalf("code=%d stderr=%q", r.code, r.stderr)
	}
	if strings.Join(got, ",") != "." {
		t.Errorf("sources = %v, want .", got)
	}
}

func TestScanClean(t *testing.T) {
	dir := writeFiles(t, map[string]string{"a.txt": "a", "b.txt": "b", "c.txt": "c"})
	r := runWith(t, scanDeps(t), "scan", dir)
	if r.code != ExitOK || r.stderr != "" {
		t.Fatalf("code=%d stderr=%q", r.code, r.stderr)
	}
	if !strings.HasPrefix(r.stdout, "TokenHound 1.2.3  registry ") ||
		!strings.Contains(r.stdout, "\n  No AI keys found in 3 files. Grade A.\n") ||
		strings.Contains(r.stdout, "\x1b") {
		t.Errorf("stdout = %q", r.stdout)
	}
	d := scanDeps(t)
	d.stdin = strings.NewReader("x")
	if r := runWith(t, d, "scan", "-"); !strings.Contains(r.stdout, "\n  No AI keys found in 1 file. Grade A.\n") {
		t.Errorf("stdin clean = %q", r.stdout)
	}
}

func TestScanUsageErrors(t *testing.T) {
	d := scanDeps(t)
	tests := []struct {
		args []string
		want string
	}{
		{[]string{"scan", "./nope"}, "Error: path \"./nope\" cannot be scanned\nUsage: tokenhound scan [path|-] [flags]\n"},
		{[]string{"scan", "a", "b"}, "Error: scan takes one path or -, got 2 arguments\nUsage: tokenhound scan [path|-] [flags]\n"},
		{[]string{"scan", "--format", "json,terminal"},
			"Error: several formats need -o <dir>\nUsage: tokenhound scan [path|-] --format json,terminal -o <dir>\n"},
		{[]string{"scan", "--format", "json,json", "-o", "out"}, "Error: format \"json\" listed twice\nUsage: tokenhound scan [path|-] [flags]\n"},
		{[]string{"scan", "--format", "terminal,json,terminal", "-o", "out"}, "Error: format \"terminal\" listed twice\nUsage: tokenhound scan [path|-] [flags]\n"},
		{[]string{"scan", "--format", "csv"}, "Error: format csv is not available in this version\nUsage: tokenhound scan [path|-] [flags]\n"},
		{[]string{"scan", "--format", "json,csv", "-o", "x"}, "Error: format csv is not available in this version\nUsage: tokenhound scan [path|-] [flags]\n"},
		{[]string{"scan", "-o"}, "Error: flag needs an argument: 'o' in -o\nUsage: tokenhound scan [path|-] [flags]\n"},
	}
	for _, tt := range tests {
		t.Run(strings.Join(tt.args, " "), func(t *testing.T) {
			r := runWith(t, d, tt.args...)
			if r.code != ExitUsage || r.stderr != tt.want || r.stdout != "" {
				t.Errorf("code=%d stdout=%q stderr=%q, want %q", r.code, r.stdout, r.stderr, tt.want)
			}
		})
	}
}

func TestScanOutput(t *testing.T) {
	dir := fixtureRepo(t)
	d := scanDeps(t)
	base := []string{"scan", dir, "--include-test-keys", "--deterministic"}
	jsonOut := runWith(t, d, append(base, "--format", "json")...).stdout
	termOut := runWith(t, d, base...).stdout

	t.Run("several formats", func(t *testing.T) {
		out := filepath.Join(t.TempDir(), "new", "out")
		r := runWith(t, d, append(base, "--format", "json,terminal", "-o", out)...)
		if r.code != ExitOK || withoutNext(r.stdout) != withoutNext(termOut) || r.stderr != "" {
			t.Fatalf("code=%d stdout=%q stderr=%q", r.code, r.stdout, r.stderr)
		}
		checkFile(t, filepath.Join(out, "tokenhound.json"), jsonOut)
		entries, _ := os.ReadDir(out)
		if len(entries) != 1 {
			t.Errorf("out dir has %d entries, want only tokenhound.json", len(entries))
		}
	})
	t.Run("several formats, duplicates", func(t *testing.T) {
		out := filepath.Join(t.TempDir(), "out")
		r := runWith(t, d, append(base, "--format", "json,json", "-o", out)...)
		if r.code != ExitUsage || r.stdout != "" {
			t.Fatalf("code=%d stdout=%q", r.code, r.stdout)
		}
		if _, err := os.Stat(out); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("-o target created on a usage error: %v", err)
		}
	})
	t.Run("existing file mode tightened", func(t *testing.T) {
		file := filepath.Join(t.TempDir(), "r.json")
		if err := os.WriteFile(file, []byte("old content that is longer than nothing"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(file, 0o644); err != nil {
			t.Fatal(err)
		}
		r := runWith(t, d, append(base, "--format", "json", "-o", file, "--quiet")...)
		if r.code != ExitOK {
			t.Fatalf("code=%d stderr=%q", r.code, r.stderr)
		}
		checkFile(t, file, jsonOut) // asserts 0600 except on Windows
	})
	t.Run("single format file", func(t *testing.T) {
		file := filepath.Join(t.TempDir(), "r.json")
		r := runWith(t, d, append(base, "--format", "json", "-o", file)...)
		if r.code != ExitOK || r.stdout != "" || withoutNext(r.stderr) != withoutNext(termOut) {
			t.Fatalf("code=%d stdout=%q stderr=%q", r.code, r.stdout, r.stderr)
		}
		checkFile(t, file, jsonOut)
	})
	t.Run("terminal to file", func(t *testing.T) {
		file := filepath.Join(t.TempDir(), "r.txt")
		r := runWith(t, d, append(base, "--output", file, "--quiet")...)
		if r.code != ExitOK || r.stdout != "" || r.stderr != "" {
			t.Fatalf("code=%d stdout=%q stderr=%q", r.code, r.stdout, r.stderr)
		}
		checkFile(t, file, headlineOf(termOut)+"\n")
	})
	t.Run("quiet", func(t *testing.T) {
		r := runWith(t, d, append(base, "--format", "json", "--quiet")...)
		if r.code != ExitOK || r.stdout != jsonOut || r.stderr != "" {
			t.Fatalf("code=%d stdout changed=%v stderr=%q", r.code, r.stdout != jsonOut, r.stderr)
		}
	})
	t.Run("unwritable file", func(t *testing.T) {
		file := filepath.Join(t.TempDir(), "missing", "r.json")
		r := runWith(t, d, append(base, "--format", "json", "-o", file)...)
		want := "Error: could not write " + strconv.Quote(filepath.ToSlash(file)) + "\n"
		if r.code != ExitUsage || r.stdout != "" || r.stderr != asciiText(want) {
			t.Errorf("code=%d stdout=%q stderr=%q, want %q", r.code, r.stdout, r.stderr, want)
		}
	})
	t.Run("directory is a file", func(t *testing.T) {
		file := filepath.Join(writeFiles(t, map[string]string{"f": "x"}), "f")
		r := runWith(t, d, append(base, "--format", "json,terminal", "-o", file)...)
		want := "Error: could not create directory " + strconv.Quote(filepath.ToSlash(file)) + "\n"
		if r.code != ExitUsage || r.stdout != "" || r.stderr != asciiText(want) {
			t.Errorf("code=%d stdout=%q stderr=%q, want %q", r.code, r.stdout, r.stderr, want)
		}
	})
	t.Run("verbose", func(t *testing.T) {
		r := runWith(t, d, append(base, "--format", "json", "-v")...)
		if r.stdout != jsonOut || !strings.Contains(r.stderr, `msg="scan started"`) || !strings.Contains(r.stderr, "files_scanned=5") {
			t.Errorf("stderr = %q", r.stderr)
		}
	})
}

func checkFile(t *testing.T, path, want string) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != want {
		t.Errorf("%s = %q, want %q", path, got, want)
	}
	if runtime.GOOS != "windows" {
		if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
			t.Errorf("%s mode = %v (%v), want 0600", path, info.Mode().Perm(), err)
		}
	}
}

func TestScanErrors(t *testing.T) {
	tests := []struct {
		name string
		err  error
		rep  *tokenhound.Report
		want string
	}{
		{"registry", fmt.Errorf("wrapped: %w", tokenhound.ErrRegistry), nil, "Error: embedded registry failed to load\n"},
		{"other", errors.New("secret foreign detail"), nil, "Error: scan of \".\" failed\n"},
		{"nil report", nil, nil, "Error: scan of \".\" failed\n"},
		{"render", nil, unencodable(), "Error: could not render the json report\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := scanDeps(t)
			d.scan = func(context.Context, tokenhound.Options) (*tokenhound.Report, error) { return tt.rep, tt.err }
			r := runWith(t, d, "scan", "--format", "json")
			if r.code != ExitUsage || r.stdout != "" || r.stderr != tt.want {
				t.Errorf("code=%d stdout=%q stderr=%q, want %q", r.code, r.stdout, r.stderr, tt.want)
			}
		})
	}
	d := scanDeps(t)
	d.scan = func(context.Context, tokenhound.Options) (*tokenhound.Report, error) { return unencodable(), nil }
	out := t.TempDir()
	for _, args := range [][]string{
		{"scan", "-o", filepath.Join(out, "r.json"), "--format", "json"},
		{"scan", "-o", out, "--format", "terminal,json"},
	} {
		if r := runWith(t, d, args...); r.code != ExitUsage || !strings.HasPrefix(r.stderr, "Error: could not render") {
			t.Errorf("%q: code=%d stderr=%q", args, r.code, r.stderr)
		}
	}
	// A failed stdout write is fatal.
	var errOut bytes.Buffer
	d = scanDeps(t)
	d.stdin = strings.NewReader("x")
	if code := run([]string{"scan", "-"}, failWriter{}, &errOut, d); code != ExitUsage || errOut.String() != "Error: could not write output\n" {
		t.Errorf("write failure: code=%d stderr=%q", code, errOut.String())
	}
}

// unencodable is a Report whose JSON encoding fails (negative dollars).
func unencodable() *tokenhound.Report {
	neg := tokenhound.USD(-1)
	return &tokenhound.Report{Findings: []tokenhound.Finding{{ID: "th_1", Status: tokenhound.StatusDead, DollarsAtRiskPerDay: &neg}}}
}

// liveOnly is the default fail_on outside CI.
var liveOnly = tokenhound.FailOn{Statuses: []tokenhound.Status{tokenhound.StatusLive}}

func TestFailOn(t *testing.T) {
	f := func(status tokenhound.Status, suppressed bool) tokenhound.Finding {
		return tokenhound.Finding{ID: "th_1", Provider: "openai", Redacted: "sk-pro...a1b2 (51)", Status: status, Suppressed: suppressed}
	}
	tests := []struct {
		name     string
		findings []tokenhound.Finding
		want     int
	}{
		{"live", []tokenhound.Finding{f(tokenhound.StatusLive, false)}, ExitFindings},
		{"dead", []tokenhound.Finding{f(tokenhound.StatusDead, false)}, ExitOK},
		{"suppressed live", []tokenhound.Finding{f(tokenhound.StatusLive, true)}, ExitOK},
		{"not verified", []tokenhound.Finding{f(tokenhound.StatusNotVerified, false)}, ExitOK},
		{"unknown", []tokenhound.Finding{f(tokenhound.StatusUnknown, false)}, ExitOK},
		{"rate limited", []tokenhound.Finding{f(tokenhound.StatusRateLimited, false)}, ExitOK},
		{"empty", nil, ExitOK},
		{"dead then live", []tokenhound.Finding{f(tokenhound.StatusDead, false), f(tokenhound.StatusLive, false)}, ExitFindings},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rep := &tokenhound.Report{Findings: tt.findings}
			if got := exitCode(rep, liveOnly); got != tt.want {
				t.Errorf("exitCode = %d, want %d", got, tt.want)
			}
			d := scanDeps(t)
			d.scan = func(context.Context, tokenhound.Options) (*tokenhound.Report, error) { return rep, nil }
			for _, format := range []string{"terminal", "json"} {
				r := runWith(t, d, "scan", "--format", format)
				if r.code != tt.want || r.stdout == "" {
					t.Errorf("%s: code=%d stdout=%q stderr=%q, want code %d", format, r.code, r.stdout, r.stderr, tt.want)
				}
				if tt.want == ExitFindings && strings.Contains(r.stderr, "Error") {
					t.Errorf("%s: exit 1 printed an error: %q", format, r.stderr)
				}
			}
		})
	}
	if exitCode(nil, liveOnly) != ExitOK {
		t.Error("nil report")
	}
	if (&exitError{code: 1}).Error() != "exit 1" {
		t.Error("exitError text")
	}
}

// TestCLIImports checks the AD-13 boundary directly: internal/cli imports the public
// API, never the engine or a stage package.
func TestCLIImports(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	banned := []string{"engine", "source", "decode", "detect", "suppress", "verify", "enrich", "grade", "fixplan"}
	sawRoot := false
	for _, name := range files {
		f, err := parser.ParseFile(token.NewFileSet(), name, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, imp := range f.Imports {
			path, _ := strconv.Unquote(imp.Path.Value)
			sawRoot = sawRoot || path == "github.com/aiagentpro/tokenhound/pkg/tokenhound"
			for _, b := range banned {
				if p := "github.com/aiagentpro/tokenhound/internal/" + b; path == p || strings.HasPrefix(path, p+"/") {
					t.Errorf("%s imports %s", name, path)
				}
			}
		}
	}
	if !sawRoot {
		t.Error("internal/cli does not import the public tokenhound package")
	}
}

// headlineOf is the headline sentence of a terminal summary: the first line after
// the meta lines (which start with TokenHound or two spaces).
func headlineOf(summary string) string {
	_, rest, _ := strings.Cut(summary, "\n\n")
	head, _, _ := strings.Cut(rest, "\n")
	return strings.TrimPrefix(head, "  ")
}

// withoutNext drops the Next line of a terminal summary: it reruns the invocation's
// own arguments, so runs with different flags differ there.
func withoutNext(summary string) string {
	lines := strings.Split(summary, "\n")
	out := lines[:0]
	for _, l := range lines {
		if !strings.HasPrefix(strings.TrimLeft(l, " "), "Next:") {
			out = append(out, l)
		}
	}
	return strings.Join(out, "\n")
}
