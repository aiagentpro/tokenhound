//go:build benchmark

package cli

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aiagentpro/tokenhound/internal/benchtruth"
	"github.com/aiagentpro/tokenhound/internal/netx"
	"github.com/aiagentpro/tokenhound/tools/testkeys/keygen"
)

// benchTestEnv points TOKENHOUND_BENCH_TRUTH at an empty, valid ground truth file, so a
// test that calls Run starts.
func benchTestEnv(t testing.TB) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "truth.json")
	if err := os.WriteFile(path, []byte(`{"schema_version":1,"credentials":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(netx.BenchTruthEnv, path)
	t.Cleanup(func() { netx.SetBenchTruth(nil) })
}

func shaHex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func writeTruth(t *testing.T, doc string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "truth.json")
	if err := os.WriteFile(path, []byte(doc), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestBenchmarkStartFailures: without a usable ground truth the benchmark build stops
// with one fixed line, exit 2, and runs nothing.
func TestBenchmarkStartFailures(t *testing.T) {
	t.Cleanup(func() { netx.SetBenchTruth(nil) })
	dir := t.TempDir()
	secretish := "sk-proj-SHOULDNOTAPPEAR"
	reg := embeddedRegistry(t)
	noVerify := ""
	for _, p := range reg.Providers() {
		if p.Verify == nil && noVerify == "" {
			has := false
			for _, pt := range p.Patterns {
				has = has || pt.Verify != nil
			}
			if !has {
				noVerify = p.ID
			}
		}
	}
	entry := func(i int, provider string) string {
		ok := `{"credential_sha256":"` + shaHex("a") + `","provider":"openai","status":"dead"}`
		bad := `{"credential_sha256":"` + shaHex("b") + `","provider":"` + provider + `","status":"live"}`
		if i == 0 {
			return `{"schema_version":1,"credentials":[` + bad + `]}`
		}
		return `{"schema_version":1,"credentials":[` + ok + `,` + bad + `]}`
	}
	cases := map[string]struct {
		path string
		set  bool
		want string
	}{
		"unset":            {"", false, "set TOKENHOUND_BENCH_TRUTH"},
		"empty path":       {"", true, "set TOKENHOUND_BENCH_TRUTH"},
		"blank path":       {"   ", true, "set TOKENHOUND_BENCH_TRUTH"},
		"missing file":     {filepath.Join(dir, "nope.json"), true, "cannot read"},
		"directory":        {dir, true, "not a regular file"},
		"invalid json":     {writeTruth(t, `{"schema_version":1,"credentials":[`+secretish), true, "does not match"},
		"schema invalid":   {writeTruth(t, `{"schema_version":1,"credentials":[{"credential_sha256":"`+secretish+`","provider":"openai","status":"live"}]}`), true, "does not match"},
		"wrong version":    {writeTruth(t, `{"schema_version":2,"credentials":[]}`), true, "does not match"},
		"duplicate hash":   {writeTruth(t, `{"schema_version":1,"credentials":[{"credential_sha256":"`+shaHex("a")+`","provider":"openai","status":"live"},{"credential_sha256":"`+shaHex("a")+`","provider":"openai","status":"dead"}]}`), true, "credentials[1]: credential_sha256 is listed twice"},
		"unknown provider": {writeTruth(t, entry(1, "no-such-provider")), true, "credentials[1]: provider is not in the registry"},
		"no verify block":  {writeTruth(t, entry(0, noVerify)), true, "credentials[0]: provider has no verify block"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			lookup := func(k string) (string, bool) {
				if k == netx.BenchTruthEnv && tc.set {
					return tc.path, true
				}
				return "", false
			}
			var errOut bytes.Buffer
			fe := benchmarkStart(lookup, &errOut)
			if fe == nil {
				t.Fatal("benchmarkStart accepted the ground truth")
			}
			if strings.Contains(fe.msg, "\n") || !strings.HasPrefix(fe.msg, "benchmark build: ") ||
				!strings.Contains(fe.msg, tc.want) || strings.Contains(fe.msg, "SHOULDNOTAPPEAR") {
				t.Errorf("message = %q", fe.msg)
			}
			if errOut.Len() != 0 {
				t.Errorf("stderr before failing = %q", errOut.String())
			}
		})
	}

	// Through Run: one stderr line, exit 2, no stdout.
	t.Setenv(netx.BenchTruthEnv, "")
	var out, errOut bytes.Buffer
	if code := Run([]string{"scan", t.TempDir()}, &out, &errOut); code != ExitUsage {
		t.Errorf("Run = %d, want %d", code, ExitUsage)
	}
	if out.Len() != 0 || strings.Count(errOut.String(), "\n") != 1 || !strings.HasPrefix(errOut.String(), "Error: benchmark build: set TOKENHOUND_BENCH_TRUTH") {
		t.Errorf("stdout=%q stderr=%q", out.String(), errOut.String())
	}
}

// TestBenchmarkVersionAndBanner: a benchmark build reports X.Y.Z+benchmark and prints
// the banner on stderr.
func TestBenchmarkVersionAndBanner(t *testing.T) {
	benchTestEnv(t)
	oldV := Version
	t.Cleanup(func() { Version = oldV })
	Version = "1.2.3"
	var out, errOut bytes.Buffer
	if code := Run([]string{"version"}, &out, &errOut); code != ExitOK {
		t.Fatalf("Run = %d, stderr=%q", code, errOut.String())
	}
	if first, _, _ := strings.Cut(out.String(), "\n"); first != "tokenhound 1.2.3+benchmark" {
		t.Errorf("version line = %q", first)
	}
	if errOut.String() != "Benchmark build: verification answers come from ground truth.\n" {
		t.Errorf("stderr = %q", errOut.String())
	}
	for in, want := range map[string]string{"1.2.3": "1.2.3+benchmark", "0.0.1-snapshot+54d9f7c": "0.0.1-snapshot+54d9f7c.benchmark", "1.2.3+dirty": "1.2.3+dirty.benchmark"} {
		if got := benchmarkVersion(in); got != want {
			t.Errorf("benchmarkVersion(%q) = %q, want %q", in, got, want)
		}
	}
	out.Reset()
	errOut.Reset()
	if code := Run([]string{"version", "--format", "json"}, &out, &errOut); code != ExitOK {
		t.Fatal(code)
	}
	var vi versionInfo
	if err := json.Unmarshal(out.Bytes(), &vi); err != nil || vi.Version != "1.2.3+benchmark" {
		t.Errorf("json version = %q (%v)", vi.Version, err)
	}
}

// TestBenchTruthSchemaAgreesWithParser: docs/schema/bench-truth.v1.json and the netx
// parser accept and refuse the same documents; only a repeated credential_sha256,
// which JSON Schema cannot express, is refused by the parser alone.
func TestBenchTruthSchemaAgreesWithParser(t *testing.T) {
	h := shaHex("k")
	e := func(extra string) string {
		return `{"schema_version":1,"credentials":[{"credential_sha256":"` + h + `","provider":"openai","status":"live"` + extra + `}]}`
	}
	docs := map[string]string{
		"minimal":        `{"schema_version":1,"credentials":[]}`,
		"live evidence":  e(`,"evidence":{"tier":"t","org":"o","project":"p","scopes":["a"],"limits":{"rpm":1,"tpm":"2"}}`),
		"dead":           strings.Replace(e(""), `"live"`, `"dead"`, 1),
		"rate-limited":   strings.Replace(e(""), `"live"`, `"rate-limited"`, 1),
		"unknown status": strings.Replace(e(""), `"live"`, `"unknown"`, 1),
		"no version":     `{"credentials":[]}`,
		"no creds":       `{"schema_version":1}`,
		"extra top":      `{"schema_version":1,"credentials":[],"x":1}`,
		"extra entry":    e(`,"key":"x"`),
		"short hash":     strings.Replace(e(""), h, h[:10], 1),
		"bad provider":   strings.Replace(e(""), `"openai"`, `"Open_AI"`, 1),
		"no status":      `{"schema_version":1,"credentials":[{"credential_sha256":"` + h + `","provider":"openai"}]}`,
		"evidence extra": e(`,"evidence":{"raw":"x"}`),
		"scopes string":  e(`,"evidence":{"scopes":"a"}`),
		"limit array":    e(`,"evidence":{"limits":{"rpm":[1]}}`),
		"not json":       `{`,
		"trailing token": `{"schema_version":1,"credentials":[]} ]`,
		"two documents":  `{"schema_version":1,"credentials":[]} {}`,
		"version 1.0":    `{"schema_version":1.0,"credentials":[]}`,
		"version string": `{"schema_version":"1","credentials":[]}`,
		"version 1e400":  `{"schema_version":1e400,"credentials":[]}`,
		"limit 1e400":    e(`,"evidence":{"limits":{"rpm":1e400}}`),
		"limit 2e15":     e(`,"evidence":{"limits":{"rpm":2e15}}`),
		"limit 1e15":     e(`,"evidence":{"limits":{"rpm":1e15}}`),
		"evidence null":  e(`,"evidence":null`),
		"org null":       e(`,"evidence":{"org":null}`),
		"scope null":     e(`,"evidence":{"scopes":[null]}`),
		"dead evidence":  strings.Replace(e(`,"evidence":{"org":"o"}`), `"live"`, `"dead"`, 1),
		"rate evidence":  strings.Replace(e(`,"evidence":{}`), `"live"`, `"rate-limited"`, 1),
		"dead null ev":   strings.Replace(e(`,"evidence":null`), `"live"`, `"dead"`, 1),
	}
	for name, doc := range docs {
		schemaOK := benchtruth.ValidSchema([]byte(doc))
		_, err := netx.ParseBenchTruth([]byte(doc))
		if schemaOK != (err == nil) {
			t.Errorf("%s: schema valid %v, parser error %v", name, schemaOK, err)
		}
	}
	dup := `{"schema_version":1,"credentials":[{"credential_sha256":"` + h + `","provider":"openai","status":"live"},{"credential_sha256":"` + h + `","provider":"openai","status":"dead"}]}`
	if _, err := netx.ParseBenchTruth([]byte(dup)); !benchtruth.ValidSchema([]byte(dup)) || err == nil {
		t.Errorf("duplicate: schema valid %v, parser error %v", benchtruth.ValidSchema([]byte(dup)), err)
	}
}

// TestBenchmarkScanThroughCLI scans generated (AD-16) keys with verification on: live,
// dead, rate-limited and unknown come from the ground truth, nothing dials, and
// neither stdout (the report) nor stderr (the -v debug log) holds a key.
func TestBenchmarkScanThroughCLI(t *testing.T) {
	t.Cleanup(func() { netx.SetBenchTruth(nil) })
	reg := embeddedRegistry(t)
	oai, err := keygen.Key(reg, "openai", 9)
	if err != nil {
		t.Fatal(err)
	}
	ant, err := keygen.Key(reg, "anthropic", 9)
	if err != nil {
		t.Fatal(err)
	}
	gem, err := keygen.Key(reg, "google-gemini", 9)
	if err != nil {
		t.Fatal(err)
	}
	grq, err := keygen.Key(reg, "groq", 9)
	if err != nil {
		t.Fatal(err)
	}
	truth := `{"schema_version":1,"credentials":[` +
		`{"credential_sha256":"` + shaHex(oai) + `","provider":"openai","status":"live","evidence":{"org":"org-bench"}},` +
		`{"credential_sha256":"` + shaHex(ant) + `","provider":"anthropic","status":"dead"},` +
		`{"credential_sha256":"` + shaHex(grq) + `","provider":"groq","status":"rate-limited"}]}`
	path := writeTruth(t, truth)
	var errOut bytes.Buffer
	lookup := func(k string) (string, bool) { return path, k == netx.BenchTruthEnv }
	if fe := benchmarkStart(lookup, &errOut); fe != nil {
		t.Fatal(fe.msg)
	}
	dir := t.TempDir()
	env := "OPENAI_API_KEY=" + oai + "\nANTHROPIC_API_KEY=" + ant + "\nGEMINI_API_KEY=" + gem + "\nGROQ_API_KEY=" + grq + "\n"
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte(env), 0o600); err != nil {
		t.Fatal(err)
	}
	d := scanDeps(t)
	d.scan = scanReport // verification on
	before := netx.Dials()
	r := runWith(t, d, "scan", dir, "-v", "--include-test-keys", "--format", "json")
	if r.code != ExitFindings && r.code != ExitOK {
		t.Fatalf("code=%d stderr=%q", r.code, r.stderr)
	}
	if n := netx.Dials() - before; n != 0 {
		t.Errorf("benchmark scan dialed %d times", n)
	}
	var rep struct {
		Findings []struct {
			Provider string `json:"provider"`
			Status   string `json:"status"`
			Reason   string `json:"status_reason"`
			Verified bool   `json:"verified"`
			Evidence *struct {
				Org string `json:"org"`
			} `json:"verify_evidence"`
		} `json:"findings"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &rep); err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, f := range rep.Findings {
		got[f.Provider] = f.Status + "/" + f.Reason
		if f.Provider == "openai" && (f.Evidence == nil || f.Evidence.Org != "org-bench" || !f.Verified) {
			t.Errorf("openai evidence = %+v verified %v", f.Evidence, f.Verified)
		}
	}
	want := map[string]string{"openai": "live/", "anthropic": "dead/", "google-gemini": "unknown/not_in_ground_truth", "groq": "rate-limited/rate_limited"}
	for p, s := range want {
		if got[p] != s {
			t.Errorf("%s status = %q, want %q (all %v)", p, got[p], s, got)
		}
	}
	// -v logs one debug line per verify call to stderr, so the log is really checked.
	if !strings.Contains(r.stderr, "verify") || !strings.Contains(r.stderr, "level=DEBUG") {
		t.Errorf("stderr holds no verify debug log: %q", r.stderr)
	}
	for where, s := range map[string]string{"stdout": r.stdout, "stderr": r.stderr} {
		if w, ok := leaks(s, []string{oai, ant, gem, grq}); ok {
			t.Errorf("%s leaks key substring %q", where, w)
		}
	}
}
