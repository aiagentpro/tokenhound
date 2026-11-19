package registry

import (
	"errors"
	"flag"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/aiagentpro/tokenhound/internal/fuzzcheck"
	"github.com/aiagentpro/tokenhound/pkg/model"
	regdata "github.com/aiagentpro/tokenhound/registry"
)

var updateGolden = flag.Bool("update", false, "rewrite golden files under testdata")

// baseFS returns a registry file system holding the embedded snapshot and schema plus
// the given files (path -> content).
func baseFS(t testing.TB, files map[string]string) fstest.MapFS {
	t.Helper()
	m := fstest.MapFS{}
	for _, name := range []string{snapshotFile, schemaFile} {
		data, err := fs.ReadFile(regdata.FS, name)
		if err != nil {
			t.Fatalf("read embedded %s: %v", name, err)
		}
		m[name] = &fstest.MapFile{Data: data}
	}
	m[providersDir] = &fstest.MapFile{Mode: fs.ModeDir}
	for name, content := range files {
		m[name] = &fstest.MapFile{Data: []byte(content)}
	}
	return m
}

func embedded(t testing.TB, name string) string {
	t.Helper()
	data, err := fs.ReadFile(regdata.FS, name)
	if err != nil {
		t.Fatalf("read embedded %s: %v", name, err)
	}
	return string(data)
}

func onDisk(t testing.TB, rel string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.FromSlash(rel))
	if err != nil {
		t.Fatalf("read %s: %v", rel, err)
	}
	return string(data)
}

// render formats a load outcome for golden files.
func render(r *Registry, warns []Warning, err error) string {
	var b strings.Builder
	if err != nil {
		var le *LoadError
		if !errors.As(err, &le) {
			return "unexpected error type\n"
		}
		b.WriteString("error\n")
		for _, is := range le.Issues {
			b.WriteString(is.String() + "\n")
		}
		return b.String()
	}
	b.WriteString("ok\n")
	for _, p := range r.Providers() {
		b.WriteString("provider " + p.ID + "\n")
	}
	for _, d := range r.Detectors() {
		b.WriteString("detector " + d.ID + "\n")
	}
	for _, w := range warns {
		b.WriteString("warning " + w.Code + " " + w.Location + " " + w.DetailCode + "\n")
	}
	return b.String()
}

func checkGolden(t *testing.T, path, got string) {
	t.Helper()
	if *updateGolden {
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("missing golden %s; run go test ./internal/registry/... -update", path)
	}
	if got != strings.ReplaceAll(string(want), "\r\n", "\n") {
		t.Errorf("%s mismatch\n--- got\n%s--- want\n%s", path, got, want)
	}
}

// TestLoadGolden loads each testdata/load/<case>.yaml as the only provider file and
// compares the outcome (errors as file:line: field: message, or providers, detectors
// and warnings) with testdata/load/<case>.golden.
func TestLoadGolden(t *testing.T) {
	inputs, err := filepath.Glob(filepath.Join("testdata", "load", "*.yaml"))
	if err != nil || len(inputs) == 0 {
		t.Fatalf("no load cases found")
	}
	for _, in := range inputs {
		base := filepath.Base(in)
		t.Run(strings.TrimSuffix(base, ".yaml"), func(t *testing.T) {
			data, err := os.ReadFile(in)
			if err != nil {
				t.Fatal(err)
			}
			r, w, err := Load(baseFS(t, map[string]string{"providers/" + base: string(data)}))
			checkGolden(t, strings.TrimSuffix(in, ".yaml")+".golden", render(r, w, err))
		})
	}
}

func TestBadEnumMessageFormat(t *testing.T) {
	data := onDisk(t, "testdata/load/bad-enum.yaml")
	_, _, err := Load(baseFS(t, map[string]string{"providers/foo.yaml": data}))
	want := "registry/providers/foo.yaml:12: patterns[0].confidence: value must be one of high, medium, low"
	if err == nil || err.Error() != want {
		t.Fatalf("Load error = %v, want %q", err, want)
	}
}

func TestPostWithoutReadOnlyFailsAtMethod(t *testing.T) {
	data := onDisk(t, "testdata/load/post-without-read-only.yaml")
	_, _, err := Load(baseFS(t, map[string]string{"providers/foo.yaml": data}))
	var le *LoadError
	if !errors.As(err, &le) || len(le.Issues) != 1 || le.Issues[0].Field != "verify.method" {
		t.Fatalf("Load error = %v, want one issue at verify.method", err)
	}
}

func TestUnknownSchemeSkipsProviderOnly(t *testing.T) {
	r, warns, err := Load(baseFS(t, map[string]string{
		"providers/openai.yaml": embedded(t, "providers/openai.yaml"),
		"providers/x.yaml":      onDisk(t, "testdata/load/unknown-scheme.yaml"),
	}))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	want := []Warning{{Code: "registry_entry_skipped", Location: "registry/providers/x.yaml", DetailCode: "unknown_auth_scheme"}}
	if !slices.Equal(warns, want) {
		t.Errorf("warnings = %+v, want %+v", warns, want)
	}
	if got := len(r.Providers()); got != 1 {
		t.Errorf("providers = %d, want 1 (openai)", got)
	}
	if _, ok := r.Provider("foo"); ok {
		t.Error("skipped provider foo is loaded")
	}
}

// TestLoaderWarningIsReportWarning asserts loader warnings are report warnings whose
// code is documented in the report schema.
func TestLoaderWarningIsReportWarning(t *testing.T) {
	_, warns, err := Load(baseFS(t, map[string]string{
		"providers/x.yaml": onDisk(t, "testdata/load/unknown-scheme.yaml"),
	}))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(warns) != 1 {
		t.Fatalf("warnings = %+v, want 1", warns)
	}
	w := warns[0]
	if reflect.TypeOf(w) != reflect.TypeFor[model.Warning]() {
		t.Errorf("Warning is %T, want model.Warning", w)
	}
	if !slices.Contains(model.WarningCodes(), w.Code) {
		t.Errorf("loader code %q is not in model.WarningCodes() %v", w.Code, model.WarningCodes())
	}
	if CodeEntrySkipped != "registry_entry_skipped" {
		t.Errorf("CodeEntrySkipped = %q", CodeEntrySkipped)
	}
}

func TestDefaultSnapshot(t *testing.T) {
	r, warns, err := Default()
	if err != nil {
		t.Fatalf("Default: %v", err)
	}
	if len(warns) != 0 {
		t.Errorf("warnings = %+v, want none", warns)
	}
	// snapshot_version is bumped with every registry change, so only its shape is
	// pinned here.
	snap := r.Snapshot()
	if !regexp.MustCompile(`^[0-9]{4}\.[0-9]{2}\.[0-9]{2}(\.[0-9]+)?$`).MatchString(snap.Version) ||
		snap.SchemaVersion != 1 || snap.MinBinaryVersion == "" ||
		snap.Links.ScopeKeeper != "https://github.com/aiagentpro/scopekeeper" {
		t.Errorf("Snapshot() = %+v", snap)
	}
	var pids, dids []string
	for _, p := range r.Providers() {
		pids = append(pids, p.ID)
	}
	for _, d := range r.Detectors() {
		dids = append(dids, d.ID)
	}
	// The shipped providers and detectors must be present; a contributor's new
	// provider may add more, so the exact set is pinned by the golden files.
	for _, id := range []string{"anthropic", "openai"} {
		if !slices.Contains(pids, id) {
			t.Errorf("provider %s missing from %v", id, pids)
		}
	}
	for _, id := range []string{
		"anthropic.admin-key", "anthropic.api-key",
		"openai.admin-key", "openai.project-key", "openai.service-account-key", "openai.user-key",
	} {
		if !slices.Contains(dids, id) {
			t.Errorf("detector %s missing from %v", id, dids)
		}
	}
	if !slices.IsSorted(pids) || !slices.IsSorted(dids) {
		t.Errorf("iteration not sorted: %v %v", pids, dids)
	}
	files, _ := fs.Glob(regdata.FS, "providers/*.yaml")
	if len(pids) != len(files) {
		t.Errorf("providers = %d, embedded provider files = %d", len(pids), len(files))
	}
	r2, _, _ := Default()
	if r2 != r {
		t.Error("Default() loaded the registry twice")
	}
}

func TestEmbeddedExcludesUnderscoreFiles(t *testing.T) {
	if _, err := fs.Stat(regdata.FS, "providers/_template.yaml"); err == nil {
		t.Error("providers/_template.yaml is embedded")
	}
	r, _, err := Load(baseFS(t, map[string]string{
		"providers/_template.yaml": onDisk(t, "../../registry/providers/_template.yaml"),
		"providers/.hidden.yaml":   "not: [valid",
		"providers/README.md":      "not yaml",
		"providers/sub/x.yaml":     "not: [valid",
	}))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if n := len(r.Providers()); n != 0 {
		t.Errorf("providers = %d, want 0", n)
	}
}

func TestTemplateIsSchemaValid(t *testing.T) {
	r, warns, err := Load(baseFS(t, map[string]string{
		"providers/foo.yaml": onDisk(t, "../../registry/providers/_template.yaml"),
	}))
	if err != nil {
		t.Fatalf("a copy of _template.yaml must load: %v", err)
	}
	if len(warns) != 0 {
		t.Errorf("warnings = %+v", warns)
	}
	if _, ok := r.Detector("example.api-key"); !ok {
		t.Error("detector example.api-key missing")
	}
}

func TestDeterministicIteration(t *testing.T) {
	files := map[string]string{
		"providers/zeta.yaml":  strings.Replace(embedded(t, "providers/openai.yaml"), "id: openai", "id: zeta", 1),
		"providers/alpha.yaml": strings.Replace(embedded(t, "providers/anthropic.yaml"), "id: anthropic", "id: alpha", 1),
		"providers/mid.yaml":   embedded(t, "providers/openai.yaml"),
	}
	r, _, err := Load(baseFS(t, files))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	var first []string
	for range 5 {
		var ids []string
		for _, p := range r.Providers() {
			ids = append(ids, p.ID)
		}
		for _, d := range r.Detectors() {
			ids = append(ids, d.ID)
		}
		if first == nil {
			first = ids
		} else if !slices.Equal(ids, first) {
			t.Fatalf("iteration changed: %v vs %v", ids, first)
		}
	}
	if !slices.IsSorted(first[:3]) || !slices.IsSorted(first[3:]) {
		t.Errorf("ids not sorted: %v", first)
	}
	// Patterns keep file order inside a provider.
	p, _ := r.Provider("openai")
	if p.Patterns[0].Name != "project-key" || p.Patterns[3].Name != "user-key" {
		t.Errorf("patterns not in file order: %v", p.Patterns)
	}
	if p.Source != "registry/providers/mid.yaml" {
		t.Errorf("Source = %q", p.Source)
	}
}

func TestLookupsReturnCopies(t *testing.T) {
	r, _, err := Default()
	if err != nil {
		t.Fatal(err)
	}
	p, _ := r.Provider("anthropic")
	p.Name = "changed"
	p.Patterns[0].Keywords[0] = "changed"
	p.Patterns[0].NegativeExamples[0] = "changed"
	p.Patterns[0].Entropy.Min = 99
	p.Patterns[0].TestMarker.Position = "changed"
	p.Verify.Headers["anthropic-version"] = "changed"
	p.Verify.LiveWhen.Status[0] = 999
	p.Verify.DeadWhen.Status[0] = 999
	p.Verify.Rate.Burst = 99
	all := r.Providers()
	all[0].Patterns = nil

	d, _ := r.Detector("anthropic.api-key")
	d.Pattern.Keywords[0] = "changed"
	ds := r.Detectors()
	for i := range ds {
		ds[i].Pattern.Name = "changed"
	}

	q, _ := r.Provider("anthropic")
	if q.Name != "Anthropic" || q.Patterns[0].Keywords[0] != "anthropic" ||
		q.Patterns[0].NegativeExamples[0] == "changed" || q.Patterns[0].Entropy.Min == 99 ||
		q.Patterns[0].TestMarker.Position == "changed" ||
		q.Verify.Headers["anthropic-version"] != "2023-06-01" ||
		q.Verify.LiveWhen.Status[0] != 200 || q.Verify.DeadWhen.Status[0] != 401 || q.Verify.Rate.Burst != 2 {
		t.Errorf("mutating a returned provider changed the registry: %+v", q)
	}
	if len(r.Providers()[0].Patterns) == 0 {
		t.Error("mutating Providers() changed the registry")
	}
	if d2, _ := r.Detector("anthropic.api-key"); d2.Pattern.Keywords[0] != "anthropic" {
		t.Error("mutating a returned detector changed the registry")
	}
	if d3, _ := r.Detector("anthropic.admin-key"); d3.Pattern.Name != "admin-key" {
		t.Error("mutating Detectors() changed the registry")
	}
	o, _ := r.Provider("openai")
	o.Verify.Extract.Org.Header = "changed"
	if o2, _ := r.Provider("openai"); o2.Verify.Extract.Org.Header != "openai-organization" {
		t.Error("mutating extract changed the registry")
	}
}

const multipart = `id: cloud
name: Cloud
aliases: [cloud-old, legacy-cloud]
docs_url: https://cloud.example.com/docs
revoke_url: https://cloud.example.com/keys
rotate_doc: https://cloud.example.com/rotate
usage_url: https://cloud.example.com/usage
credential:
  parts:
    - {name: key-id, pattern: key-id}
    - {name: secret, pattern: secret}
  pairing: same-file
patterns:
  - name: key-id
    regex: '\bCLD([A-Z0-9]{16})\b'
    confidence: medium
    secret_group: 1
  - name: secret
    regex: '\b[A-Za-z0-9]{40}\b'
    confidence: low
verify:
  method: HEAD
  url: https://api.cloud.example.com/v1/whoami
  auth: {scheme: aws-sigv4}
  live_when: {status: [200]}
  dead_when: {status: [401, 403]}
  extract:
    tier: {json_path: "$.tier"}
    project: {header: x-project}
    scopes: {json_path: "$.scopes"}
    limits: {header: x-limit}
`

func TestAliasLookupAndMultipart(t *testing.T) {
	r, _, err := Load(baseFS(t, map[string]string{"providers/cloud.yaml": multipart}))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	for _, id := range []string{"cloud", "cloud-old", "legacy-cloud"} {
		p, ok := r.Provider(id)
		if !ok || p.ID != "cloud" {
			t.Errorf("Provider(%q) = %q, %v; want cloud", id, p.ID, ok)
		}
	}
	for _, id := range []string{"cloud.key-id", "cloud-old.key-id", "legacy-cloud.secret"} {
		if d, ok := r.Detector(id); !ok || d.Provider != "cloud" {
			t.Errorf("Detector(%q) = %+v, %v", id, d, ok)
		}
	}
	for _, id := range []string{"nope", "cloud.", "cloud-old.", "cloud.nope", ""} {
		if _, ok := r.Detector(id); ok {
			t.Errorf("Detector(%q) found", id)
		}
		if _, ok := r.Provider(id + "x"); ok {
			t.Errorf("Provider(%q) found", id+"x")
		}
	}
	p, _ := r.Provider("cloud")
	p.Credential.Parts[0].Name = "changed"
	p.Verify.Extract.Tier.JSONPath = "changed"
	q, _ := r.Provider("cloud")
	if q.Credential.Parts[0].Name != "key-id" || q.Verify.Extract.Tier.JSONPath != "$.tier" {
		t.Error("mutating credential or extract changed the registry")
	}
	d, _ := r.Detector("cloud.key-id")
	m := d.FindAllSubmatchIndex([]byte("x CLD0123456789ABCDEF y"), -1)
	if len(m) != 1 || len(m[0]) != 4 {
		t.Errorf("FindAllSubmatchIndex = %v", m)
	}
	if !d.MatchString("CLD0123456789ABCDEF") || d.MatchString("CLD0123") {
		t.Error("MatchString wrong")
	}
	var zero Detector
	if zero.MatchString("x") || zero.FindAllSubmatchIndex([]byte("x"), -1) != nil {
		t.Error("zero Detector matches")
	}
}

func TestDuplicateIDsAcrossFiles(t *testing.T) {
	other := strings.Replace(multipart, "id: cloud\n", "id: cloud-old\n", 1)
	other = strings.Replace(other, "aliases: [cloud-old, legacy-cloud]", "aliases: [legacy-cloud]", 1)
	_, _, err := Load(baseFS(t, map[string]string{
		"providers/a.yaml": multipart,
		"providers/b.yaml": other,
		"providers/c.yaml": multipart,
	}))
	want := strings.Join([]string{
		`registry/providers/b.yaml:1: id: duplicate provider id "cloud-old" (already used in registry/providers/a.yaml)`,
		`registry/providers/b.yaml:3: aliases[0]: duplicate alias "legacy-cloud" (already used in registry/providers/a.yaml)`,
		`registry/providers/c.yaml:1: id: duplicate provider id "cloud" (already used in registry/providers/a.yaml)`,
		`registry/providers/c.yaml:3: aliases[0]: duplicate alias "cloud-old" (already used in registry/providers/a.yaml)`,
		`registry/providers/c.yaml:3: aliases[1]: duplicate alias "legacy-cloud" (already used in registry/providers/a.yaml)`,
	}, "\n")
	if err == nil || err.Error() != want {
		t.Fatalf("Load error =\n%v\nwant\n%s", err, want)
	}
}

func TestSnapshotAndLayoutErrors(t *testing.T) {
	cases := []struct {
		name  string
		edit  func(m fstest.MapFS)
		wants []string
	}{
		{"missing snapshot", func(m fstest.MapFS) { delete(m, snapshotFile) },
			[]string{"registry/snapshot.yaml:1: (root): cannot read file"}},
		{"unsupported schema version", func(m fstest.MapFS) {
			m[snapshotFile] = &fstest.MapFile{Data: []byte("snapshot_version: \"2026.11.13\"\nschema_version: 2\nmin_binary_version: \"0.1.0\"\n")}
		}, []string{"registry/snapshot.yaml:2: schema_version: value must be 1"}},
		{"bad snapshot fields", func(m fstest.MapFS) {
			m[snapshotFile] = &fstest.MapFile{Data: []byte("snapshot_version: today\nmin_binary_version: 1\nextra: x\n")}
		}, []string{
			"registry/snapshot.yaml:1: schema_version: required field is missing",
			"registry/snapshot.yaml:1: snapshot_version: value must match",
			"registry/snapshot.yaml:2: min_binary_version: value must be of type string",
			"registry/snapshot.yaml:3: extra: unknown field",
		}},
		{"missing links", func(m fstest.MapFS) {
			m[snapshotFile] = &fstest.MapFile{Data: []byte("snapshot_version: \"2026.11.13\"\nschema_version: 1\nmin_binary_version: \"0.1.0\"\n")}
		}, []string{"registry/snapshot.yaml:1: links: required field is missing"}},
		{"bad links", func(m fstest.MapFS) {
			m[snapshotFile] = &fstest.MapFile{Data: []byte("snapshot_version: \"2026.11.13\"\nschema_version: 1\nmin_binary_version: \"0.1.0\"\nlinks:\n  scopekeeper: http://example.com\n  other: https://example.com\n")}
		}, []string{
			"registry/snapshot.yaml:5: links.scopekeeper: value must match",
			"registry/snapshot.yaml:6: links.other: unknown field",
		}},
		{"bad env_vars", func(m fstest.MapFS) {
			m["providers/bad.yaml"] = &fstest.MapFile{Data: []byte(strings.Replace(multipart, "usage_url:", "env_vars: [lower_case, A, A]\nusage_url:", 1))}
		}, []string{"env_vars[0]: value must match", "env_vars: items must be unique"}},
		{"snapshot syntax", func(m fstest.MapFS) {
			m[snapshotFile] = &fstest.MapFile{Data: []byte("a: [1\n")}
		}, []string{"registry/snapshot.yaml:1: (root): invalid YAML syntax"}},
		{"missing schema", func(m fstest.MapFS) { delete(m, schemaFile) },
			[]string{"registry/schema/provider.json:1: (root): cannot read file"}},
		{"invalid schema", func(m fstest.MapFS) {
			m[schemaFile] = &fstest.MapFile{Data: []byte(`{"type": 7}`)}
		}, []string{"registry/schema/provider.json:1: (root): invalid JSON Schema"}},
		{"schema not json", func(m fstest.MapFS) {
			m[schemaFile] = &fstest.MapFile{Data: []byte(`{`)}
		}, []string{"registry/schema/provider.json:1: (root): invalid JSON Schema"}},
		{"missing providers dir", func(m fstest.MapFS) { delete(m, providersDir) },
			[]string{"registry/providers:1: (root): cannot read the providers directory"}},
		{"file too large", func(m fstest.MapFS) {
			m["providers/big.yaml"] = &fstest.MapFile{Data: make([]byte, maxFileSize+1)}
		}, []string{"registry/providers/big.yaml:1: (root): file is larger than 1 MiB"}},
		{"not json representable", func(m fstest.MapFS) {
			m["providers/nan.yaml"] = &fstest.MapFile{Data: []byte("id: .nan\n")}
		}, []string{"registry/providers/nan.yaml:1: (root): value cannot be represented as JSON"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := baseFS(t, nil)
			tc.edit(m)
			_, _, err := Load(m)
			if err == nil {
				t.Fatalf("Load succeeded, want %q", tc.wants)
			}
			got := err.Error()
			for _, w := range tc.wants {
				if !strings.Contains(got, w) {
					t.Errorf("error\n%s\nmissing %q", got, w)
				}
			}
		})
	}
}

// failingFS serves a MapFS but fails every Read of one file.
type failingFS struct {
	fstest.MapFS
	name string
}

type failingFile struct{ fs.File }

func (failingFile) Read([]byte) (int, error) { return 0, errors.New("read failed") }

func (f failingFS) Open(name string) (fs.File, error) {
	file, err := f.MapFS.Open(name)
	if err != nil || name != f.name {
		return file, err
	}
	return failingFile{file}, nil
}

func TestUnreadableProvider(t *testing.T) {
	m := baseFS(t, map[string]string{"providers/x.yaml": embedded(t, "providers/openai.yaml")})
	r, _, err := Load(failingFS{MapFS: m, name: "providers/x.yaml"})
	want := "registry/providers/x.yaml:1: (root): cannot read file"
	if r != nil || err == nil || err.Error() != want {
		t.Fatalf("Load = %v, %v; want nil registry and %q", r, err, want)
	}
}

func TestAuthSchemes(t *testing.T) {
	want := []string{"aws-sigv4", "azure-key", "basic", "bearer", "gcp-key", "header", "query"}
	if got := AuthSchemes(); !slices.Equal(got, want) {
		t.Errorf("AuthSchemes() = %v, want %v", got, want)
	}
	if w := checkKnown(authSchemes, 7, "f", "d"); w != nil {
		t.Error("non-string value must be left to the schema")
	}
}

func TestIssueHelpers(t *testing.T) {
	var l issues
	l.add("f", 0, "", "m")
	if got := l.err().Error(); got != "f:1: (root): m" {
		t.Errorf("issue = %q", got)
	}
	if (issues{}).err() != nil {
		t.Error("empty issues must be a nil error")
	}
	if got := fieldPath(nil, nil); got != rootField {
		t.Errorf("fieldPath(nil) = %q", got)
	}
	if got := fieldPath([]any{}, []string{"5", "x"}); got != "[5].x" {
		t.Errorf("fieldPath = %q", got)
	}
	if got := locate(nil, []string{"x"}); got != 1 {
		t.Errorf("locate(nil) = %d", got)
	}
	if show(nil) != "null" || show(true) != "true" || show(1.5) != "1.5" {
		t.Error("show")
	}
	if rat(nil) != "?" {
		t.Error("rat(nil)")
	}
}

func FuzzLoad(f *testing.F) {
	for _, name := range []string{"providers/openai.yaml", "providers/anthropic.yaml"} {
		data, err := fs.ReadFile(regdata.FS, name)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(data)
	}
	inputs, _ := filepath.Glob(filepath.Join("testdata", "load", "*.yaml"))
	for _, in := range inputs {
		if data, err := os.ReadFile(in); err == nil {
			f.Add(data)
		}
	}
	f.Add([]byte(multipart))
	f.Add([]byte("a: &a [x, x, x, x]\nb: &b [*a, *a, *a, *a]\nc: &c [*b, *b, *b, *b]\nd: [*c, *c, *c, *c]\n"))
	f.Fuzz(func(t *testing.T, data []byte) {
		r, warns, err := Load(baseFS(t, map[string]string{"providers/f.yaml": string(data)}))
		// A skipped entry is named by its file and a detail code, never its content.
		fuzzcheck.Warnings(t, data, warns, display("providers/f.yaml"), DetailUnknownAuthScheme)
		if err != nil {
			var le *LoadError
			if !errors.As(err, &le) || len(le.Issues) == 0 {
				t.Fatalf("error is not a non-empty *LoadError: %T", err)
			}
			for _, is := range le.Issues {
				if is.File == "" || is.Line < 1 || is.Field == "" || is.Message == "" {
					t.Fatalf("incomplete issue %+v", is)
				}
			}
			return
		}
		for _, d := range r.Detectors() {
			_ = d.MatchString(string(data))
		}
	})
}
