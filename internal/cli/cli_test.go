package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io/fs"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/spf13/pflag"

	"github.com/aiagentpro/tokenhound/internal/registry"
	"github.com/aiagentpro/tokenhound/pkg/tokenhound"
	regdata "github.com/aiagentpro/tokenhound/registry"
)

var updateGolden = flag.Bool("update", false, "rewrite golden files under testdata")

const wantDescription = "TokenHound finds leaked AI keys, verifies them safely and prices the exposure."

// fixtureProviders are provider files for the fixture registry. "zeta" has no verify
// block and a non-ASCII name.
var fixtureProviders = map[string]string{
	"alpha.yaml": `id: alpha
name: Alpha
docs_url: https://alpha.example.com/docs
revoke_url: https://alpha.example.com/keys
rotate_doc: https://alpha.example.com/rotate
usage_url: https://alpha.example.com/usage
patterns:
  - name: secret-key
    regex: '\bal-sk-[a-z0-9]{32}\b'
    confidence: high
  - name: admin-key
    regex: '\bal-ad-[a-z0-9]{32}\b'
    confidence: high
verify:
  method: GET
  url: https://user@api.alpha.example.com:8443/v1/me?x=1
  auth: {scheme: bearer}
  live_when: {status: [200]}
  dead_when: {status: [401]}
`,
	"zeta.yaml": "id: zeta\nname: \"Z\xc3\xa9ta \U0001F600\"\n" + `docs_url: https://zeta.example.com/docs
revoke_url: https://zeta.example.com/keys
rotate_doc: https://zeta.example.com/rotate
usage_url: https://zeta.example.com/usage
patterns:
  - name: token
    regex: '\bzt-[a-z0-9]{32}\b'
    confidence: medium
`,
}

// fixtureSpend is the spend file of provider "alpha"; "zeta" has none.
const fixtureSpend = `provider: alpha
as_of: "2026-11-13"
source_url: https://alpha.example.com/pricing
default_tier: pro
tiers:
  - id: pro
    name: Pro
    limit_per_min: 200000
    limit_unit: tokens
    model: "alpha-large"
    unit_price_usd: 10.00
    price_unit_size: 1000000
  - id: free
    name: Free
    limit_per_min: 20
    limit_unit: requests
    model: "alpha-small"
    unit_price_usd: 0.05
    spend_cap_usd_per_day: 1.50
`

// fixtureRegistry loads a registry pinned to snapshot 2026.11.13 from fixture files.
func fixtureRegistry(t *testing.T) *registry.Registry {
	t.Helper()
	schema, err := fs.ReadFile(regdata.FS, "schema/provider.json")
	if err != nil {
		t.Fatalf("read embedded schema: %v", err)
	}
	spendSchema, err := fs.ReadFile(regdata.FS, "schema/spend.json")
	if err != nil {
		t.Fatalf("read embedded spend schema: %v", err)
	}
	fsys := fstest.MapFS{
		"snapshot.yaml":        {Data: []byte("snapshot_version: \"2026.11.13\"\nschema_version: 1\nmin_binary_version: \"0.1.0\"\nlinks:\n  scopekeeper: https://github.com/aiagentpro/scopekeeper\n")},
		"schema/provider.json": {Data: schema},
		"schema/spend.json":    {Data: spendSchema},
		"spend/alpha.yaml":     {Data: []byte(fixtureSpend)},
	}
	for name, body := range fixtureProviders {
		fsys["providers/"+name] = &fstest.MapFile{Data: []byte(body)}
	}
	reg, warnings, err := registry.Load(fsys)
	if err != nil {
		t.Fatalf("load fixture registry: %v", err)
	}
	if len(warnings) != 0 {
		t.Fatalf("fixture registry warnings: %+v", warnings)
	}
	return reg
}

// testDeps pins build, toolchain and OS values and uses loader for the registry. The
// environment is empty and there is no user config directory, so config resolution
// is hermetic (CI sets CI=true in the real environment).
func testDeps(loader func() (*registry.Registry, []registry.Warning, error)) deps {
	return deps{
		buildInfo:     func() (string, string, string) { return "1.2.3", "abc123", "2026-11-13T00:00:00Z" },
		goVersion:     "go1.27.0",
		goos:          "linux",
		goarch:        "amd64",
		loadRegistry:  loader,
		stdin:         strings.NewReader(""),
		scan:          offlineScan,
		lookupEnv:     func(string) (string, bool) { return "", false },
		userConfigDir: func() (string, error) { return "", errNoUserDir },
		openURL:       noBrowser,
	}
}

// noBrowser is the openURL of testDeps: a test that reaches the browser opener
// without injecting a fake fails loudly instead of launching a browser.
func noBrowser(url string) error {
	panic("test reached the browser opener without a fake openURL: " + url)
}

// offlineScan is the scan seam of tests: it forces verification off, so no test can
// reach a real provider by accident. Tests of live verification use liveScan.
func offlineScan(ctx context.Context, opts tokenhound.Options) (*tokenhound.Report, error) {
	opts.Verify.Disabled = true
	return scanReport(ctx, opts)
}

var errNoUserDir = errors.New("no user config directory in tests")

func fixedLoader(reg *registry.Registry, warnings ...registry.Warning) func() (*registry.Registry, []registry.Warning, error) {
	return func() (*registry.Registry, []registry.Warning, error) { return reg, warnings, nil }
}

type result struct {
	code           int
	stdout, stderr string
}

func runWith(t *testing.T, d deps, args ...string) result {
	t.Helper()
	var out, errOut bytes.Buffer
	code := run(args, &out, &errOut, d)
	r := result{code: code, stdout: out.String(), stderr: errOut.String()}
	assertASCII(t, args, r)
	return r
}

// assertASCII checks that every captured byte is ASCII without ESC (no ANSI codes).
func assertASCII(t *testing.T, args []string, r result) {
	t.Helper()
	for name, s := range map[string]string{"stdout": r.stdout, "stderr": r.stderr} {
		for i := 0; i < len(s); i++ {
			if s[i] >= 0x80 || s[i] == 0x1b {
				t.Errorf("%q: %s byte %d is 0x%02x, want ASCII without ESC", args, name, i, s[i])
				break
			}
		}
	}
}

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
		t.Fatalf("missing %s; run go test ./internal/cli/... -update", path)
	}
	if got != string(want) {
		t.Errorf("%s mismatch\n got: %q\nwant: %q", path, got, string(want))
	}
}

func TestGoldens(t *testing.T) {
	embedded, _, err := registry.Default()
	if err != nil {
		t.Fatalf("embedded registry: %v", err)
	}
	pinned := testDeps(fixedLoader(fixtureRegistry(t)))
	live := testDeps(fixedLoader(embedded))
	tests := []struct {
		golden string
		d      deps
		args   []string
	}{
		{"version.txt.golden", pinned, []string{"version"}},
		{"version.json.golden", pinned, []string{"version", "--format", "json"}},
		{"providers.txt.golden", live, []string{"providers"}},
		{"providers.json.golden", live, []string{"providers", "--format", "json"}},
		{"providers-fixture.txt.golden", pinned, []string{"providers"}},
		{"providers-fixture.json.golden", pinned, []string{"providers", "--format=json"}},
		{"providers-spend.txt.golden", live, []string{"providers", "--spend"}},
		{"providers-spend.json.golden", live, []string{"providers", "--spend", "--format", "json"}},
		{"providers-spend-fixture.txt.golden", pinned, []string{"providers", "--spend"}},
		{"providers-spend-fixture.json.golden", pinned, []string{"providers", "--spend", "--format=json"}},
	}
	for _, tt := range tests {
		t.Run(tt.golden, func(t *testing.T) {
			r := runWith(t, tt.d, tt.args...)
			if r.code != ExitOK || r.stderr != "" {
				t.Fatalf("code=%d stderr=%q", r.code, r.stderr)
			}
			golden(t, tt.golden, r.stdout)
		})
	}
}

func TestVersionJSONKeys(t *testing.T) {
	r := runWith(t, testDeps(fixedLoader(fixtureRegistry(t))), "version", "--format", "json")
	var got map[string]any
	if err := json.Unmarshal([]byte(r.stdout), &got); err != nil {
		t.Fatalf("stdout is not one JSON object: %v", err)
	}
	want := []string{"version", "commit", "date", "registry_snapshot", "registry_schema_version", "go_version", "os", "arch"}
	if len(got) != len(want) {
		t.Errorf("got %d keys %v, want %v", len(got), got, want)
	}
	for _, k := range want {
		if _, ok := got[k]; !ok {
			t.Errorf("missing key %q", k)
		}
	}
	if got["registry_snapshot"] != "2026.11.13" || got["registry_schema_version"] != float64(1) {
		t.Errorf("registry fields = %v, %v", got["registry_snapshot"], got["registry_schema_version"])
	}
}

func TestProvidersEmbedded(t *testing.T) {
	r := runWith(t, defaultDeps(), "providers", "--format", "json")
	if r.code != ExitOK {
		t.Fatalf("code=%d stderr=%q", r.code, r.stderr)
	}
	var got providersOutput
	if err := json.Unmarshal([]byte(r.stdout), &got); err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, p := range got.Providers {
		ids = append(ids, p.ID)
	}
	// Every embedded provider, sorted by id. Derived from the registry so a new
	// provider file needs no edit here (CONTRIBUTING.md, "Add a provider in 10
	// minutes"); internal/registry pins the ids themselves.
	embedded, _, err := registry.Default()
	if err != nil {
		t.Fatal(err)
	}
	var want []string
	for _, p := range embedded.Providers() {
		want = append(want, p.ID)
	}
	slices.Sort(want)
	if len(want) < 26 || strings.Join(ids, ",") != strings.Join(want, ",") {
		t.Errorf("provider ids = %v, want the %d embedded providers sorted: %v", ids, len(want), want)
	}
}

func TestFixtureProviders(t *testing.T) {
	d := testDeps(fixedLoader(fixtureRegistry(t)))
	text := runWith(t, d, "providers").stdout
	if !strings.Contains(text, "zeta   Z?ta ?  token") || !strings.Contains(text, "  -  ") {
		t.Errorf("text output does not sanitise the name or show '-' for no verify:\n%s", text)
	}
	if !strings.Contains(text, "admin-key,secret-key  api.alpha.example.com:8443") {
		t.Errorf("text output lacks sorted detectors or verify host:\n%s", text)
	}
	js := runWith(t, d, "providers", "--format", "json").stdout
	if !strings.Contains(js, `"name": "Z\u00e9ta \ud83d\ude00"`) || !strings.Contains(js, `"verify_host": ""`) {
		t.Errorf("JSON output does not escape the name or empty the verify host:\n%s", js)
	}
	var got providersOutput
	if err := json.Unmarshal([]byte(js), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Providers) != 2 {
		t.Fatalf("got %d providers, want 2", len(got.Providers))
	}
	if got.Providers[1].Name != "Z\xc3\xa9ta \U0001F600" {
		t.Errorf("escaped name decodes to %q", got.Providers[1].Name)
	}
}

func TestProvidersSpendOrderAndShape(t *testing.T) {
	d := testDeps(fixedLoader(fixtureRegistry(t)))
	var got spendOutput
	if err := json.Unmarshal([]byte(runWith(t, d, "providers", "--spend", "--format", "json").stdout), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Spend) != 2 || got.Spend[0].Tier != "free" || got.Spend[1].Tier != "pro" || !got.Spend[1].Default {
		t.Fatalf("spend rows = %+v, want alpha free then pro (default)", got.Spend)
	}
	if got.Spend[0].SpendCapUSDPerDay == nil || got.Spend[1].SpendCapUSDPerDay != nil {
		t.Errorf("caps = %v, %v", got.Spend[0].SpendCapUSDPerDay, got.Spend[1].SpendCapUSDPerDay)
	}
	// The embedded registry has a spend row for every provider.
	r := runWith(t, defaultDeps(), "providers", "--spend", "--format", "json")
	var all spendOutput
	if err := json.Unmarshal([]byte(r.stdout), &all); err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, row := range all.Spend {
		seen[row.Provider] = true
	}
	embedded, _, err := registry.Default()
	if err != nil {
		t.Fatal(err)
	}
	if n := len(embedded.Providers()); len(seen) != n || n < 26 {
		t.Errorf("spend covers %d providers, want all %d embedded providers", len(seen), n)
	}
}

func TestUsageErrors(t *testing.T) {
	d := testDeps(fixedLoader(fixtureRegistry(t)))
	allFormats := "terminal, json, csv, junit, sarif, gha, gitlab, html, card, badge, slack, teams, webhook"
	tests := []struct {
		args []string
		want string
	}{
		{[]string{"bogus"}, "Error: unknown command \"bogus\" for \"tokenhound\"\nUsage: tokenhound <command> [flags]\n"},
		{[]string{"version", "--nope"}, "Error: unknown flag: --nope\nUsage: tokenhound version [flags]\n"},
		{[]string{"--no-such-flag"}, "Error: unknown flag: --no-such-flag\nUsage: tokenhound <command> [flags]\n"},
		{[]string{"providers", "-x"}, "Error: unknown shorthand flag: 'x' in -x\nUsage: tokenhound providers [flags]\n"},
		{[]string{"providers", "--format"}, "Error: flag needs an argument: --format\nUsage: tokenhound providers [flags]\n"},
		{[]string{"version", "extra"}, "Error: unknown command \"extra\" for \"tokenhound version\"\nUsage: tokenhound version [flags]\n"},
		{[]string{"providers", "a", "b"}, "Error: unknown command \"a\" for \"tokenhound providers\"\nUsage: tokenhound providers [flags]\n"},
		{[]string{"version", "--format", "csv"}, "Error: format csv is not available in this version\nUsage: tokenhound version [flags]\n"},
		{[]string{"--format", "csv"}, "Error: format csv is not available in this version\nUsage: tokenhound <command> [flags]\n"},
		{[]string{"version", "--format", "xml"}, "Error: unknown format \"xml\" (formats: " + allFormats + ")\nUsage: tokenhound version [flags]\n"},
		{[]string{"--format", "xml"}, "Error: unknown format \"xml\" (formats: " + allFormats + ")\nUsage: tokenhound <command> [flags]\n"},
		{[]string{"providers", "--format", "json,sarif"}, "Error: several formats need -o <dir>, which is not available in this version\nUsage: tokenhound providers [flags]\n"},
		{[]string{"providers", "--format", "json,xml"}, "Error: unknown format \"xml\" (formats: " + allFormats + ")\nUsage: tokenhound providers [flags]\n"},
		{[]string{"version", "--log-format", "xml"}, "Error: unknown log format \"xml\" (use text or json)\nUsage: tokenhound version [flags]\n"},
		{[]string{"version", "--quiet=maybe"}, "Error: invalid argument \"maybe\" for \"--quiet\" flag\nUsage: tokenhound version [flags]\n"},
		{[]string{"version", "-qv"}, "Error: unknown shorthand flag: 'q' in -qv\nUsage: tokenhound version [flags]\n"},
		{[]string{"bogus\xc3\xa9\x1b[31m"}, "Error: unknown command \"bogus\xc3\xa9\\x1b[31m\" for \"tokenhound\"\nUsage: tokenhound <command> [flags]\n"},
	}
	for _, tt := range tests {
		t.Run(strings.Join(tt.args, " "), func(t *testing.T) {
			r := runWith(t, d, tt.args...)
			if r.code != ExitUsage {
				t.Errorf("code = %d, want %d", r.code, ExitUsage)
			}
			want := asciiText(tt.want)
			if r.stderr != want {
				t.Errorf("stderr = %q, want %q", r.stderr, want)
			}
			if r.stdout != "" {
				t.Errorf("stdout = %q, want empty", r.stdout)
			}
		})
	}
}

// emptyConfig writes a valid config file and returns its path.
func emptyConfig(t *testing.T) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "tokenhound.yaml")
	if err := os.WriteFile(p, []byte("version: 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestGlobalFlagsOnEveryVerb(t *testing.T) {
	// The bare command scans: keep it away from the real home directory and cwd.
	isolateMachine(t)
	d := testDeps(fixedLoader(fixtureRegistry(t)))
	flags := [][]string{
		{"--format", "terminal"},
		{"--config", emptyConfig(t)},
		{"--no-verify"},
		{"--deterministic"},
		{"--no-color"},
		{"--plain"},
		{"--quiet"},
		{"-v"},
		{"--verbose"},
		{"--log-format", "text"},
		{"--log-format", "json"},
	}
	for _, verb := range [][]string{nil, {"version"}, {"providers"}} {
		for _, f := range flags {
			args := append(append([]string{}, verb...), f...)
			t.Run(strings.Join(args, " "), func(t *testing.T) {
				r := runWith(t, d, args...)
				if r.code != ExitOK {
					t.Errorf("code = %d, stderr = %q", r.code, r.stderr)
				}
			})
		}
	}
	// Persistent flags also parse before the verb.
	if r := runWith(t, d, "--format", "json", "version"); r.code != ExitOK || !strings.HasPrefix(r.stdout, "{") {
		t.Errorf("--format before verb: code=%d stdout=%q", r.code, r.stdout)
	}
}

func TestStoredGlobals(t *testing.T) {
	a := newApp(&bytes.Buffer{}, &bytes.Buffer{}, testDeps(fixedLoader(fixtureRegistry(t))))
	root := a.root()
	cfg := emptyConfig(t)
	root.SetArgs([]string{"version", "--config", cfg, "--no-verify", "--deterministic", "--no-color", "--plain", "--quiet", "-v", "--log-format", "json"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	want := globals{format: "terminal", config: cfg, noVerify: true, deterministic: true, noColor: true, plain: true, quiet: true, verbose: true, logFormat: "json"}
	if a.flags != want {
		t.Errorf("globals = %+v, want %+v", a.flags, want)
	}
}

func TestJSONLogging(t *testing.T) {
	d := testDeps(fixedLoader(fixtureRegistry(t)))
	plain := runWith(t, d, "providers")
	r := runWith(t, d, "providers", "--log-format", "json", "-v")
	if r.code != ExitOK || r.stdout != plain.stdout {
		t.Fatalf("code=%d, stdout changed by logging flags", r.code)
	}
	lines := strings.Split(strings.TrimSuffix(r.stderr, "\n"), "\n")
	found := false
	for _, l := range lines {
		var rec map[string]any
		if err := json.Unmarshal([]byte(l), &rec); err != nil {
			t.Fatalf("stderr line %q is not JSON: %v", l, err)
		}
		if rec["level"] == "DEBUG" && rec["msg"] == "registry loaded" && rec["snapshot"] == "2026.11.13" {
			found = true
		}
	}
	if !found {
		t.Errorf("no DEBUG registry loaded record in %q", r.stderr)
	}
	// Without -v the debug record is not written.
	if r := runWith(t, d, "providers", "--log-format", "json"); r.stderr != "" {
		t.Errorf("stderr without -v = %q, want empty", r.stderr)
	}
	// Text logs with -v.
	if r := runWith(t, d, "version", "-v"); !strings.Contains(r.stderr, "level=DEBUG msg=\"registry loaded\" snapshot=2026.11.13") {
		t.Errorf("text debug log missing: %q", r.stderr)
	}
}

func TestRegistryWarningLogged(t *testing.T) {
	w := registry.Warning{Code: registry.CodeEntrySkipped, Location: "registry/providers/n\xc3\xa9w.yaml", DetailCode: registry.DetailUnknownAuthScheme}
	d := testDeps(fixedLoader(fixtureRegistry(t), w))
	r := runWith(t, d, "providers")
	if r.code != ExitOK || !strings.HasPrefix(r.stdout, "ID ") {
		t.Fatalf("code=%d stdout=%q", r.code, r.stdout)
	}
	for _, want := range []string{"level=WARN", `msg="registry entry skipped"`, "code=registry_entry_skipped",
		"location=registry/providers/n?w.yaml", "detail_code=unknown_auth_scheme"} {
		if !strings.Contains(r.stderr, want) {
			t.Errorf("stderr %q lacks %q", r.stderr, want)
		}
	}
	r = runWith(t, d, "version", "--log-format", "json")
	if !strings.Contains(r.stderr, `"location":"registry/providers/n\u00e9w.yaml"`) {
		t.Errorf("JSON warning not escaped: %q", r.stderr)
	}
	// --quiet keeps only errors.
	if r := runWith(t, d, "providers", "--quiet"); r.stderr != "" {
		t.Errorf("--quiet stderr = %q, want empty", r.stderr)
	}
}

func TestRegistryFailureIsFatal(t *testing.T) {
	d := testDeps(func() (*registry.Registry, []registry.Warning, error) {
		return nil, nil, errors.New("schema/provider.json: secret loader detail")
	})
	for _, verb := range []string{"version", "providers"} {
		r := runWith(t, d, verb, "--format", "json")
		if r.code != ExitUsage {
			t.Errorf("%s: code = %d, want %d", verb, r.code, ExitUsage)
		}
		if r.stderr != "Error: embedded registry failed to load\n" {
			t.Errorf("%s: stderr = %q", verb, r.stderr)
		}
		if r.stdout != "" {
			t.Errorf("%s: stdout = %q, want empty", verb, r.stdout)
		}
	}
}

func TestNoColor(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	d := testDeps(fixedLoader(fixtureRegistry(t)))
	for _, args := range [][]string{
		{"version"}, {"providers"}, {"providers", "--no-color"}, {"version", "--no-color", "-v"},
		{"providers", "--format", "json", "--no-color"}, {"--help"}, {"bogus", "--no-color"},
	} {
		runWith(t, d, args...) // runWith asserts ASCII without ESC
	}
}

func TestRunHelpExitsZero(t *testing.T) {
	d := testDeps(fixedLoader(fixtureRegistry(t)))
	for _, args := range [][]string{{"--help"}, {"-h"}, {"help"}} {
		r := runWith(t, d, args...)
		if r.code != ExitOK {
			t.Fatalf("Run(%q) = %d, want %d; stderr=%q", args, r.code, ExitOK, r.stderr)
		}
		if !strings.HasPrefix(r.stdout, wantDescription+"\n") {
			t.Errorf("Run(%q) stdout does not start with the description: %q", args, r.stdout)
		}
		for _, want := range []string{"Usage:\n  tokenhound [flags]", "version", "providers", "--log-format"} {
			if !strings.Contains(r.stdout, want) {
				t.Errorf("Run(%q) stdout missing %q", args, want)
			}
		}
		if strings.Contains(r.stdout, "completion") || strings.Contains(r.stdout, "Build:") {
			t.Errorf("Run(%q) help still shows completion or the Build line", args)
		}
		if r.stderr != "" {
			t.Errorf("Run(%q) stderr = %q, want empty", args, r.stderr)
		}
	}
	for _, args := range [][]string{{"version", "--help"}, {"providers", "-h"}} {
		r := runWith(t, d, args...)
		if r.code != ExitOK || !strings.Contains(r.stdout, "Usage:\n  tokenhound "+args[0]+" [flags]") || r.stderr != "" {
			t.Errorf("Run(%q): code=%d stdout=%q stderr=%q", args, r.code, r.stdout, r.stderr)
		}
	}
}

func TestRunDefaultDeps(t *testing.T) {
	benchTestEnv(t)
	var out, errOut bytes.Buffer
	if code := Run([]string{"version"}, &out, &errOut); code != ExitOK {
		t.Fatalf("Run(version) = %d, stderr=%q", code, errOut.String())
	}
	embedded, _, err := registry.Default()
	if err != nil {
		t.Fatal(err)
	}
	if want := "\nregistry " + embedded.Snapshot().Version + "\n"; !strings.Contains(out.String(), want) {
		t.Errorf("version output lacks %q: %q", want, out.String())
	}
	if NewRoot(&out, &errOut).Name() != "tokenhound" {
		t.Error("NewRoot name")
	}
}

func TestVersionUsesLdflagsVars(t *testing.T) {
	oldV, oldC, oldD := Version, Commit, Date
	t.Cleanup(func() { Version, Commit, Date = oldV, oldC, oldD })
	Version, Commit, Date = "9.8.7-sentinel", "sentinelcommit", "2030-01-02T03:04:05Z"
	benchTestEnv(t)

	var out, errOut bytes.Buffer
	if code := Run([]string{"version", "--format", "json"}, &out, &errOut); code != ExitOK {
		t.Fatalf("Run = %d, stderr=%q", code, errOut.String())
	}
	var got versionInfo
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Version != benchmarkVersion(Version) || got.Commit != Commit || got.Date != Date {
		t.Errorf("version info = (%q, %q, %q), want ldflags sentinels", got.Version, got.Commit, got.Date)
	}
}

func TestResolveBuild(t *testing.T) {
	info := &debug.BuildInfo{
		Main: debug.Module{Version: "v0.1.0"},
		Settings: []debug.BuildSetting{
			{Key: "vcs.revision", Value: "deadbeef"},
			{Key: "vcs.time", Value: "2026-11-13T12:00:00Z"},
		},
	}
	tests := []struct {
		name                string
		v, c, d             string
		info                *debug.BuildInfo
		ok                  bool
		wantV, wantC, wantD string
	}{
		{"ldflags win", "1.0.0", "abc", "2026-01-01T00:00:00Z", info, true, "1.0.0", "abc", "2026-01-01T00:00:00Z"},
		{"fallback to build info", defaultVersion, defaultCommit, defaultDate, info, true, "0.1.0", "deadbeef", "2026-11-13T12:00:00Z"},
		{"go install tag strips one v", defaultVersion, defaultCommit, defaultDate,
			&debug.BuildInfo{Main: debug.Module{Version: "v1.2.3"}}, true, "1.2.3", defaultCommit, defaultDate},
		{"pseudo-version as-is without v", defaultVersion, defaultCommit, defaultDate,
			&debug.BuildInfo{Main: debug.Module{Version: "v0.0.0-20261117120000-abcdef123456"}}, true,
			"0.0.0-20261117120000-abcdef123456", defaultCommit, defaultDate},
		{"vcs-stamped pseudo-version with dirty suffix", defaultVersion, defaultCommit, defaultDate,
			&debug.BuildInfo{Main: debug.Module{Version: "v1.2.4-0.20261117120000-abcdef123456+dirty"}}, true,
			"1.2.4-0.20261117120000-abcdef123456+dirty", defaultCommit, defaultDate},
		{"only one leading v stripped", defaultVersion, defaultCommit, defaultDate,
			&debug.BuildInfo{Main: debug.Module{Version: "vv1.0.0"}}, true, "v1.0.0", defaultCommit, defaultDate},
		{"ldflags version kept with build info present", "1.2.3", defaultCommit, defaultDate,
			&debug.BuildInfo{Main: debug.Module{Version: "v9.9.9"}}, true, "1.2.3", defaultCommit, defaultDate},
		{"devel version kept as dev", defaultVersion, defaultCommit, defaultDate,
			&debug.BuildInfo{Main: debug.Module{Version: "(devel)"}}, true, defaultVersion, defaultCommit, defaultDate},
		{"no build info", defaultVersion, defaultCommit, defaultDate, nil, false, defaultVersion, defaultCommit, defaultDate},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v, c, d := resolveBuild(tt.v, tt.c, tt.d, tt.info, tt.ok)
			if v != tt.wantV || c != tt.wantC || d != tt.wantD {
				t.Errorf("resolveBuild = (%q, %q, %q), want (%q, %q, %q)", v, c, d, tt.wantV, tt.wantC, tt.wantD)
			}
		})
	}
}

func TestVersionGoInstallBuild(t *testing.T) {
	// A go install build: ldflags unset, module version from BuildInfo.
	v, _, _ := resolveBuild(defaultVersion, defaultCommit, defaultDate, &debug.BuildInfo{Main: debug.Module{Version: "v0.1.0"}}, true)
	d := testDeps(fixedLoader(fixtureRegistry(t)))
	d.buildInfo = func() (string, string, string) { return v, defaultCommit, defaultDate }
	if r := runWith(t, d, "version"); !strings.HasPrefix(r.stdout, "tokenhound 0.1.0\n") {
		t.Errorf("stdout = %q", r.stdout)
	}
}

type failWriter struct{}

func (failWriter) Write([]byte) (int, error) { return 0, errors.New("closed") }

func TestWriteFailureIsFatal(t *testing.T) {
	d := testDeps(fixedLoader(fixtureRegistry(t)))
	for _, args := range [][]string{{"version"}, {"providers", "--format", "json"}} {
		var errOut bytes.Buffer
		if code := run(args, failWriter{}, &errOut, d); code != ExitUsage || errOut.String() != "Error: could not write output\n" {
			t.Errorf("%q: code=%d stderr=%q", args, code, errOut.String())
		}
	}
	if _, err := (asciiWriter{w: failWriter{}}).Write([]byte("x")); err == nil {
		t.Error("asciiWriter hides write errors")
	}
	if err := writeJSON(&bytes.Buffer{}, func() {}); err == nil {
		t.Error("writeJSON accepted an unencodable value")
	}
}

func TestFlagErrorFallbacks(t *testing.T) {
	if err := flagError(nil, pflag.ErrHelp); !errors.Is(err, pflag.ErrHelp) {
		t.Errorf("ErrHelp not passed through: %v", err)
	}
	var u *usageError
	if err := flagError(nil, errors.New("other")); !errors.As(err, &u) || u.msg != "invalid command line" {
		t.Errorf("unknown error = %v", err)
	}
	fs := pflag.NewFlagSet("t", pflag.ContinueOnError)
	fs.SetOutput(&bytes.Buffer{})
	fs.String("name", "", "")
	fs.StringP("out", "o", "", "")
	for _, tt := range []struct {
		args []string
		want string
	}{
		{[]string{"---x"}, "bad flag syntax: ---x"},
		{[]string{"-o"}, "flag needs an argument: 'o' in -o"},
	} {
		err := flagError(nil, fs.Parse(tt.args))
		if !errors.As(err, &u) || u.msg != tt.want {
			t.Errorf("%q: got %v, want %q", tt.args, err, tt.want)
		}
	}
	if firstRune("") != '?' || firstLine("a\nb") != "a" {
		t.Error("helpers")
	}
	if got := urlHost("not a url"); got != "" {
		t.Errorf("urlHost = %q", got)
	}
}

func TestASCIIHelpers(t *testing.T) {
	if got := asciiText("a\xc3\xa9\x1b\tb\n"); got != "a??\tb\n" {
		t.Errorf("asciiText = %q", got)
	}
	if got := string(asciiJSON([]byte("\"\xc3\xa9\U0001F600\xff\""))); got != `"\u00e9\ud83d\ude00\ufffd"` {
		t.Errorf("asciiJSON = %q", got)
	}
	tests := map[string]string{
		"https://api.openai.com/v1/models":      "api.openai.com",
		"https://u:p@h.example.com:8443?q#f":    "h.example.com:8443",
		"https://{resource}.openai.azure.com/x": "{resource}.openai.azure.com",
	}
	for in, want := range tests {
		if got := urlHost(in); got != want {
			t.Errorf("urlHost(%q) = %q, want %q", in, got, want)
		}
	}
}
