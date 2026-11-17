package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"

	tokenhound "github.com/aiagentpro/tokenhound"
)

// baselineSchemaPath is the absolute path of the baseline schema, so tests that change
// the working directory can still validate.
var baselineSchemaPath = func() string {
	_, file, _, _ := runtime.Caller(0)
	return filepath.Join(filepath.Dir(file), "..", "..", "docs", "schema", "baseline.v1.json")
}()

// validateBaseline checks data against docs/schema/baseline.v1.json and decodes it.
func validateBaseline(t *testing.T, data []byte) tokenhound.Baseline {
	t.Helper()
	raw, err := os.ReadFile(baselineSchemaPath)
	if err != nil {
		t.Fatal(err)
	}
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	c := jsonschema.NewCompiler()
	c.DefaultDraft(jsonschema.Draft2020)
	const url = "https://github.com/aiagentpro/tokenhound/docs/schema/baseline.v1.json"
	if err := c.AddResource(url, doc); err != nil {
		t.Fatal(err)
	}
	sch, err := c.Compile(url)
	if err != nil {
		t.Fatal(err)
	}
	inst, err := jsonschema.UnmarshalJSON(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("baseline is not JSON: %v\n%s", err, data)
	}
	if err := sch.Validate(inst); err != nil {
		t.Fatalf("baseline does not validate: %v\n%s", err, data)
	}
	var b tokenhound.Baseline
	if err := json.Unmarshal(data, &b); err != nil {
		t.Fatal(err)
	}
	return b
}

// baselineRepo writes 12 active keys (6 OpenAI, 6 Anthropic) and 2 keys under ignored/,
// which .tokenhound-ignore suppresses, into a new directory named repo.
func baselineRepo(t *testing.T) (dir string, keys []string) {
	t.Helper()
	files := map[string]string{".tokenhound-ignore": "path:ignored/**\n"}
	for i := range 6 {
		o, a := cliKey(t, "openai", uint64(100+i)), cliKey(t, "anthropic", uint64(100+i))
		keys = append(keys, o, a)
		files["src/o"+strconv.Itoa(i)+".env"] = "OPENAI_API_KEY=" + o + "\n"
		files["src/a"+strconv.Itoa(i)+".env"] = "ANTHROPIC_API_KEY=" + a + "\n"
	}
	for i := range 2 {
		k := cliKey(t, "openai", uint64(120+i))
		keys = append(keys, k)
		files["ignored/k"+strconv.Itoa(i)+".env"] = "OPENAI_API_KEY=" + k + "\n"
	}
	return ignoreTree(t, files), keys
}

func readFile(t *testing.T, p string) []byte {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func writeFile(t *testing.T, p, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// TestBaselineWrite: 12 active and 2 ignored findings give a schema-valid file with 12
// entries sorted by id (golden), the stdout line and exit 0; a second run, and a run
// over an existing invalid baseline, write the same bytes; --format json prints
// {path, count}.
func TestBaselineWrite(t *testing.T) {
	dir, _ := baselineRepo(t)
	t.Chdir(dir)
	file := filepath.Join(dir, ".tokenhound-baseline.json")

	r := runWith(t, scanDeps(t), "baseline", "--include-test-keys")
	if r.code != ExitOK || r.stdout != "Wrote 12 findings to .tokenhound-baseline.json\n" || r.stderr != "" {
		t.Fatalf("code=%d stdout=%q stderr=%q", r.code, r.stdout, r.stderr)
	}
	first := readFile(t, file)
	b := validateBaseline(t, first)
	if len(b.Findings) != 12 || b.SchemaVersion != 1 || b.ToolVersion != "1.2.3" || b.RegistrySnapshot == "" {
		t.Fatalf("baseline = %+v", b)
	}
	if !slices.IsSortedFunc(b.Findings, func(x, y tokenhound.BaselineFinding) int { return strings.Compare(x.ID, y.ID) }) {
		t.Error("findings are not sorted by id")
	}
	for _, banned := range []string{"status", "locations", "dollars", "generated_at", "path"} {
		if strings.Contains(string(first), `"`+banned) {
			t.Errorf("baseline holds %q", banned)
		}
	}
	if info, err := os.Stat(file); err != nil || (runtime.GOOS != "windows" && info.Mode().Perm() != 0o600) {
		t.Errorf("mode = %v (%v)", info.Mode(), err)
	}

	// Twice: byte-identical.
	if r := runWith(t, scanDeps(t), "baseline", "--include-test-keys"); r.code != ExitOK {
		t.Fatalf("second run: code=%d stderr=%q", r.code, r.stderr)
	}
	if got := readFile(t, file); !bytes.Equal(got, first) {
		t.Errorf("second run differs:\n%s", got)
	}
	// An existing invalid baseline is never read (AD-25).
	writeFile(t, file, `{"schema_version": 2, "junk": [`)
	r = runWith(t, scanDeps(t), "baseline", ".", "--include-test-keys")
	if r.code != ExitOK || r.stderr != "" {
		t.Fatalf("over invalid baseline: code=%d stderr=%q", r.code, r.stderr)
	}
	if got := readFile(t, file); !bytes.Equal(got, first) {
		t.Errorf("rewrite over invalid baseline differs:\n%s", got)
	}

	r = runWith(t, scanDeps(t), "baseline", "--include-test-keys", "--format", "json")
	if r.code != ExitOK || r.stdout != "{\n  \"path\": \".tokenhound-baseline.json\",\n  \"count\": 12\n}\n" {
		t.Errorf("json: code=%d stdout=%q stderr=%q", r.code, r.stdout, r.stderr)
	}
	for _, f := range []string{"sarif", "csv"} {
		if r := runWith(t, scanDeps(t), "baseline", "--format", f); r.code != ExitUsage || !strings.Contains(r.stderr, "Error: ") {
			t.Errorf("--format %s: code=%d stderr=%q", f, r.code, r.stderr)
		}
	}
	if r := runWith(t, scanDeps(t), "baseline", "-o", "x.json"); r.code != ExitUsage {
		t.Errorf("-o: code=%d stderr=%q", r.code, r.stderr)
	}

	// Without --include-test-keys every generated key is suppressed: an empty list,
	// and the singular form.
	r = runWith(t, scanDeps(t), "baseline")
	if r.code != ExitOK || r.stdout != "Wrote 0 findings to .tokenhound-baseline.json\n" {
		t.Errorf("empty: code=%d stdout=%q", r.code, r.stdout)
	}
	if got := string(readFile(t, file)); !strings.Contains(got, "\"findings\": []\n") {
		t.Errorf("empty baseline = %s", got)
	}
	single := ignoreTree(t, map[string]string{"a.env": "OPENAI_API_KEY=" + cliKey(t, "openai", 130) + "\n"})
	r = runWith(t, scanDeps(t), "baseline", single, "--include-test-keys")
	want := "Wrote 1 finding to " + filepath.ToSlash(filepath.Join(single, ".tokenhound-baseline.json")) + "\n"
	if r.code != ExitOK || r.stdout != want {
		t.Errorf("single outside cwd: stdout=%q, want %q", r.stdout, want)
	}

	// Self-detect: scanning the directory with the baseline in it adds no finding
	// located in the baseline file.
	if r := runWith(t, scanDeps(t), "baseline", "--include-test-keys"); r.code != ExitOK {
		t.Fatal(r.stderr)
	}
	r = runWith(t, scanDeps(t), "scan", "--include-test-keys", "--format", "json")
	rep := decodeReport(t, r.stdout)
	for _, f := range rep.Findings {
		for _, l := range f.Locations {
			if strings.HasSuffix(l.Path, ".tokenhound-baseline.json") {
				t.Errorf("finding %s located in the baseline file", f.ID)
			}
		}
	}
	if len(rep.Findings) != 14 {
		t.Errorf("%d findings, want 14", len(rep.Findings))
	}
}

// TestBaselineGolden: the written file of the 12-plus-2 fixture, byte for byte.
func TestBaselineGolden(t *testing.T) {
	dir, _ := baselineRepo(t)
	if r := runWith(t, scanDeps(t), "baseline", dir, "--include-test-keys"); r.code != ExitOK {
		t.Fatalf("code=%d stderr=%q", r.code, r.stderr)
	}
	got := readFile(t, filepath.Join(dir, ".tokenhound-baseline.json"))
	validateBaseline(t, got)
	golden(t, "baseline.json.golden", string(got))
}

// TestBaselineCompare: a committed baseline and one new finding give new_vs_baseline
// true on the new finding and false on the baselined ones; without a baseline the
// field is absent.
func TestBaselineCompare(t *testing.T) {
	dir, _ := baselineRepo(t)
	r := runWith(t, scanDeps(t), "scan", dir, "--include-test-keys", "--format", "json")
	if strings.Contains(r.stdout, "new_vs_baseline") {
		t.Fatal("new_vs_baseline set without a baseline")
	}
	if r := runWith(t, scanDeps(t), "baseline", dir, "--include-test-keys"); r.code != ExitOK {
		t.Fatal(r.stderr)
	}
	writeFile(t, filepath.Join(dir, "src", "new.env"), "OPENAI_API_KEY="+cliKey(t, "openai", 140)+"\n")
	r = runWith(t, scanDeps(t), "scan", dir, "--include-test-keys", "--format", "json")
	var newCount, old, suppressed int
	for _, f := range decodeReport(t, r.stdout).Findings {
		switch {
		case f.Suppressed:
			suppressed++
			if f.NewVsBaseline != nil {
				t.Errorf("suppressed finding %s has new_vs_baseline", f.ID)
			}
		case f.NewVsBaseline == nil:
			t.Errorf("finding %s has no new_vs_baseline", f.ID)
		case *f.NewVsBaseline:
			newCount++
			if f.Locations[0].Path != "src/new.env" {
				t.Errorf("new finding at %s", f.Locations[0].Path)
			}
		default:
			old++
		}
	}
	if newCount != 1 || old != 12 || suppressed != 2 {
		t.Errorf("new %d baselined %d suppressed %d", newCount, old, suppressed)
	}
}

// TestBaselineNewOnlyLive is the e2e flow: baseline (no verify call), then the only
// live finding is baselined: scan --new-only exits 0 with the count line, while
// without --new-only it exits 1; after a new live key is added, --new-only exits 1.
func TestBaselineNewOnlyLive(t *testing.T) {
	dir := ignoreTree(t, map[string]string{"a.env": "OPENAI_API_KEY=" + cliKey(t, "openai", 150) + "\n"})
	env, d := newLiveEnv(t, "api.openai.com")
	r := runWith(t, d, "baseline", dir, "--include-test-keys")
	if r.code != ExitOK || env.calls.Load() != 0 {
		t.Fatalf("baseline: code=%d calls=%d stderr=%q", r.code, env.calls.Load(), r.stderr)
	}

	r = runWith(t, d, "scan", dir, "--include-test-keys", "--new-only", "--plain")
	if r.code != ExitOK {
		t.Fatalf("new-only: code=%d stdout=%s", r.code, r.stdout)
	}
	if !strings.Contains(r.stdout, "\n1 baselined finding not counted for failure (--new-only)\n") || !strings.Contains(r.stdout, "LIVE") {
		t.Errorf("terminal lacks the count line or the live row:\n%s", r.stdout)
	}
	// Baselined findings are still verified and graded.
	r = runWith(t, d, "scan", dir, "--include-test-keys", "--new-only", "--format", "json")
	rep := decodeReport(t, r.stdout)
	if r.code != ExitOK || rep.Findings[0].Status != tokenhound.StatusLive || rep.Grade == tokenhound.GradeA {
		t.Errorf("baselined finding: code=%d status=%s grade=%s", r.code, rep.Findings[0].Status, rep.Grade)
	}
	r = runWith(t, d, "scan", dir, "--include-test-keys", "--plain")
	if r.code != ExitFindings || strings.Contains(r.stdout, "baselined") {
		t.Errorf("without --new-only: code=%d\n%s", r.code, r.stdout)
	}

	writeFile(t, filepath.Join(dir, "b.env"), "OPENAI_API_KEY="+cliKey(t, "openai", 151)+"\n")
	r = runWith(t, d, "scan", dir, "--include-test-keys", "--new-only", "--plain")
	if r.code != ExitFindings || !strings.Contains(r.stdout, "\n1 baselined finding not counted") {
		t.Errorf("new live key: code=%d\n%s", r.code, r.stdout)
	}
}

// TestBaselineMissing: --new-only without a baseline adds a baseline_missing warning,
// leaves new_vs_baseline absent and counts every finding (fails closed).
func TestBaselineMissing(t *testing.T) {
	dir := ignoreTree(t, map[string]string{"a.env": "OPENAI_API_KEY=" + cliKey(t, "openai", 152) + "\n"})
	t.Chdir(dir)
	_, d := newLiveEnv(t, "api.openai.com")
	r := runWith(t, d, "scan", "--include-test-keys", "--new-only", "--format", "json")
	if r.code != ExitFindings {
		t.Fatalf("code=%d stderr=%q", r.code, r.stderr)
	}
	rep := decodeReport(t, r.stdout)
	want := tokenhound.Warning{Code: tokenhound.CodeBaselineMissing, Location: ".tokenhound-baseline.json", DetailCode: "not_found"}
	if !slices.Contains(rep.Warnings, want) || rep.Findings[0].NewVsBaseline != nil {
		t.Errorf("warnings = %+v, new_vs_baseline = %v", rep.Warnings, rep.Findings[0].NewVsBaseline)
	}
	// Without --new-only an absent baseline is silent; the warning fails only when
	// listed in fail_on.warnings.
	r = runWith(t, scanDeps(t), "scan", "--include-test-keys", "--format", "json")
	if strings.Contains(r.stdout, "baseline_missing") || r.code != ExitOK {
		t.Errorf("silent absent: code=%d\n%s", r.code, r.stdout)
	}
	r = runWith(t, scanDeps(t), "scan", "--new-only", "--format", "json")
	if r.code != ExitOK || !strings.Contains(r.stdout, "baseline_missing") {
		t.Errorf("warning alone: code=%d", r.code)
	}
	r = runWith(t, scanDeps(t), "scan", "--new-only", "--fail-on-warnings", "baseline_missing", "--format", "json")
	if r.code != ExitFindings {
		t.Errorf("fail_on.warnings baseline_missing: code=%d", r.code)
	}
}

func TestBaselineInvalid(t *testing.T) {
	const f = ".tokenhound-baseline.json"
	good := `{"schema_version": 1, "tool_version": "1", "registry_snapshot": "s", "findings": [` +
		`{"id": "th_0123456789abcdef", "provider": "openai", "detector": "openai", "redacted": "sk-pro...a1b2 (51)"}]}`
	for _, tc := range []struct {
		name, body, want string
	}{
		{"malformed", `{"schema_version": 1,`, "Error: " + f + ": (root): invalid JSON syntax\n"},
		{"extra field", strings.Replace(good, `"tool_version"`, `"status": "live", "tool_version"`, 1), "Error: " + f + ": status: unknown field\n"},
		{"extra finding field", strings.Replace(good, `"provider"`, `"path": "a.env", "provider"`, 1), "Error: " + f + ": findings[0].path: unknown field\n"},
		{"bad id", strings.Replace(good, "th_0123456789abcdef", "th_XYZ", 1), "Error: " + f + ": findings[0].id: value must match ^th_[0-9a-f]{16}$\n"},
		{"missing field", strings.Replace(good, `"tool_version": "1", `, "", 1), "Error: " + f + ": tool_version: required field is missing\n"},
		{"version 2", strings.Replace(good, `"schema_version": 1`, `"schema_version": 2`, 1), "Error: " + f + ": schema_version: unsupported baseline version 2 (supported: 1)\n"},
		{"version 0", strings.Replace(good, `"schema_version": 1`, `"schema_version": 0`, 1), "Error: " + f + ": schema_version: value must be >= 1\n"},
		{"not an object", `[]`, "Error: " + f + ": (root): value must be of type object\n"},
		{"duplicate id", strings.Replace(good, `]}`, `, {"id": "th_0123456789abcdef", "provider": "o", "detector": "o", "redacted": "r"}]}`, 1),
			"Error: " + f + ": findings[1].id: duplicate id\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := ignoreTree(t, map[string]string{f: tc.body, "a.env": "OPENAI_API_KEY=" + cliKey(t, "openai", 153) + "\n"})
			t.Chdir(dir)
			r := runWith(t, scanDeps(t), "scan", "--format", "json")
			if r.code != ExitUsage || r.stderr != tc.want || r.stdout != "" {
				t.Errorf("code=%d stderr=%q stdout=%q", r.code, r.stderr, r.stdout)
			}
			// Verbs that do not compare findings never read it.
			for _, args := range [][]string{{"version"}, {"baseline", "--format", "json"}} {
				if r := runWith(t, scanDeps(t), args...); r.code != ExitOK {
					t.Errorf("%v: code=%d stderr=%q", args, r.code, r.stderr)
				}
			}
		})
	}
	// A valid file loads.
	dir := ignoreTree(t, map[string]string{f: good})
	if r := runWith(t, scanDeps(t), "scan", dir, "--format", "json"); r.code != ExitOK {
		t.Errorf("valid: code=%d stderr=%q", r.code, r.stderr)
	}
}

// TestBaselineConfiguredPath: the baseline key from the project and user tiers is
// where the verb writes and the scan reads; a project path that leads outside the
// root through a symlink exits 2 for both.
func TestBaselineConfiguredPath(t *testing.T) {
	key := "OPENAI_API_KEY=" + cliKey(t, "openai", 154) + "\n"
	dir := ignoreTree(t, map[string]string{"tokenhound.yaml": "baseline: ci/base.json\n", "a.env": key})
	r := runWith(t, scanDeps(t), "baseline", dir, "--include-test-keys", "--format", "json")
	want := filepath.ToSlash(filepath.Join(dir, "ci", "base.json"))
	if r.code != ExitOK || !strings.Contains(r.stdout, `"path": "`+want+`"`) {
		t.Fatalf("project: code=%d stdout=%q stderr=%q", r.code, r.stdout, r.stderr)
	}
	validateBaseline(t, readFile(t, filepath.Join(dir, "ci", "base.json")))
	r = runWith(t, scanDeps(t), "scan", dir, "--include-test-keys", "--format", "json")
	if !strings.Contains(r.stdout, `"new_vs_baseline": false`) {
		t.Errorf("project baseline not read:\n%s", r.stdout)
	}

	user := t.TempDir()
	writeFile(t, filepath.Join(user, "tokenhound", "config.yaml"), "baseline: ci/user.json\nnew_only: true\n")
	d := scanDeps(t)
	d.userConfigDir = func() (string, error) { return user, nil }
	dir2 := ignoreTree(t, map[string]string{"a.env": key})
	if r := runWith(t, d, "baseline", dir2, "--include-test-keys"); r.code != ExitOK {
		t.Fatalf("user: code=%d stderr=%q", r.code, r.stderr)
	}
	validateBaseline(t, readFile(t, filepath.Join(user, "tokenhound", "ci", "user.json")))
	r = runWith(t, d, "scan", dir2, "--include-test-keys", "--format", "json")
	if !strings.Contains(r.stdout, `"new_vs_baseline": false`) || strings.Contains(r.stdout, "baseline_missing") {
		t.Errorf("user baseline not read:\n%s", r.stdout)
	}

	if runtime.GOOS == "windows" {
		return // symlinks need privileges
	}
	outside := t.TempDir()
	dir3 := ignoreTree(t, map[string]string{"tokenhound.yaml": "baseline: ci/base.json\n", "a.env": key})
	if err := os.Symlink(outside, filepath.Join(dir3, "ci")); err != nil {
		t.Fatal(err)
	}
	for _, verb := range []string{"baseline", "scan"} {
		r := runWith(t, scanDeps(t), verb, dir3, "--include-test-keys")
		if r.code != ExitUsage || !strings.Contains(r.stderr, "is outside the project root") {
			t.Errorf("%s symlink escape: code=%d stderr=%q", verb, r.code, r.stderr)
		}
	}
	if _, err := os.Stat(filepath.Join(outside, "base.json")); err == nil {
		t.Error("baseline written outside the root")
	}
	// A committed default baseline that is a symlink out of the root is refused too.
	dir4 := ignoreTree(t, map[string]string{"a.env": key})
	if err := os.Symlink(filepath.Join(outside, "x.json"), filepath.Join(dir4, ".tokenhound-baseline.json")); err != nil {
		t.Fatal(err)
	}
	if r := runWith(t, scanDeps(t), "baseline", dir4, "--include-test-keys"); r.code != ExitUsage {
		t.Errorf("default symlink escape: code=%d stderr=%q", r.code, r.stderr)
	}
	// A lexical escape is dropped as before (config_path_outside_root) and the
	// default file is used.
	dir5 := ignoreTree(t, map[string]string{"tokenhound.yaml": "baseline: ../b.json\n", "a.env": key})
	if r := runWith(t, scanDeps(t), "baseline", dir5, "--include-test-keys"); r.code != ExitOK {
		t.Fatalf("lexical escape: code=%d stderr=%q", r.code, r.stderr)
	}
	readFile(t, filepath.Join(dir5, ".tokenhound-baseline.json"))
}

// TestBaselineNewOnlyTiers: project-tier new_only is ignored with
// untrusted_config_key (gate_loosening); the user tier, the environment and the flag
// are honoured.
func TestBaselineNewOnlyTiers(t *testing.T) {
	files := map[string]string{"a.env": "OPENAI_API_KEY=" + cliKey(t, "openai", 155) + "\n"}
	dir := ignoreTree(t, files)
	_, d := newLiveEnv(t, "api.openai.com")
	if r := runWith(t, d, "baseline", dir, "--include-test-keys"); r.code != ExitOK {
		t.Fatal(r.stderr)
	}
	writeFile(t, filepath.Join(dir, "tokenhound.yaml"), "new_only: true\n")
	r := runWith(t, d, "scan", dir, "--include-test-keys", "--format", "json")
	if r.code != ExitFindings {
		t.Errorf("project new_only honoured: code=%d", r.code)
	}
	if !strings.Contains(r.stdout, `"code": "untrusted_config_key",`) || !strings.Contains(r.stdout, `"location": "tokenhound.yaml:1:new_only",`) ||
		!strings.Contains(r.stdout, `"detail_code": "gate_loosening"`) {
		t.Errorf("no untrusted_config_key warning:\n%s", r.stdout)
	}
	if r := runWith(t, d, "scan", dir, "--include-test-keys", "--new-only"); r.code != ExitOK {
		t.Errorf("flag: code=%d", r.code)
	}
	d.lookupEnv = func(k string) (string, bool) {
		if k == "TOKENHOUND_NEW_ONLY" {
			return "true", true
		}
		return "", false
	}
	if r := runWith(t, d, "scan", dir, "--include-test-keys"); r.code != ExitOK {
		t.Errorf("env: code=%d", r.code)
	}
	if r := runWith(t, d, "scan", dir, "--include-test-keys", "--new-only=false"); r.code != ExitFindings {
		t.Errorf("--new-only=false over env: code=%d", r.code)
	}
	_, d = newLiveEnv(t, "api.openai.com")
	user := t.TempDir()
	writeFile(t, filepath.Join(user, "tokenhound", "config.yaml"), "new_only: true\n")
	d.userConfigDir = func() (string, error) { return user, nil }
	if r := runWith(t, d, "scan", dir, "--include-test-keys"); r.code != ExitOK {
		t.Errorf("user tier: code=%d stderr=%q", r.code, r.stderr)
	}
	// agents takes no --new-only.
	if r := runWith(t, scanDeps(t), "agents", "--new-only"); r.code != ExitUsage {
		t.Errorf("agents --new-only: code=%d", r.code)
	}
}

// TestLeakBaseline: the baseline file, stdout and stderr of the baseline verb never
// hold a key substring longer than the redacted form.
func TestLeakBaseline(t *testing.T) {
	dir, _, keys := leakCorpus(t)
	repo, repoKeys := baselineRepo(t)
	keys = append(keys, repoKeys...)
	for _, target := range []string{dir, repo} {
		for _, args := range [][]string{
			{"baseline", target, "--include-test-keys", "-v"},
			{"baseline", target, "--include-test-keys", "--format", "json", "--log-format", "json", "-v"},
			{"baseline", target, "-v"},
		} {
			r := runWith(t, scanDeps(t), args...)
			if r.code != ExitOK {
				t.Fatalf("%q: code=%d stderr=%q", args, r.code, r.stderr)
			}
			file := readFile(t, filepath.Join(target, ".tokenhound-baseline.json"))
			for where, s := range map[string]string{"file": string(file), "stdout": r.stdout, "stderr": r.stderr} {
				if w, ok := leaks(s, keys); ok {
					t.Fatalf("%q: %s holds a key substring of %d chars", args, where, len(w))
				}
			}
			if args[2] == "--include-test-keys" && !strings.Contains(string(file), `"redacted": "`) {
				t.Fatalf("%q: corpus produced no baseline entries", args)
			}
		}
		// A scan with the baseline loaded and --new-only does not leak either.
		r := runWith(t, scanDeps(t), "scan", target, "--include-test-keys", "--new-only", "--all", "-v")
		if w, ok := leaks(r.stdout+r.stderr, keys); ok {
			t.Fatalf("scan --new-only holds a key substring of %d chars", len(w))
		}
	}
}
