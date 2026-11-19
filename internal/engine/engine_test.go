package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	iofs "io/fs"
	"math/rand/v2"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/aiagentpro/tokenhound/internal/candidate"
	"github.com/aiagentpro/tokenhound/internal/enrich"
	"github.com/aiagentpro/tokenhound/internal/fixplan"
	"github.com/aiagentpro/tokenhound/internal/ownership"
	"github.com/aiagentpro/tokenhound/internal/registry"
	"github.com/aiagentpro/tokenhound/internal/source"
	"github.com/aiagentpro/tokenhound/internal/suppress"
	"github.com/aiagentpro/tokenhound/internal/verify"
	"github.com/aiagentpro/tokenhound/internal/warnx"
	"github.com/aiagentpro/tokenhound/pkg/model"
	regdata "github.com/aiagentpro/tokenhound/registry"
	"github.com/aiagentpro/tokenhound/tools/testkeys/keygen"
)

func defaultRegistry(t *testing.T) *registry.Registry {
	t.Helper()
	r, _, err := registry.Default()
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func genKey(t *testing.T, id string, seed uint64) string {
	t.Helper()
	k, err := keygen.Key(defaultRegistry(t), id, seed)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

// writeTree writes files (slash path -> content) under a new temp dir.
func writeTree(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for rel, content := range files {
		p := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func run(t *testing.T, cfg Config) (*model.Report, []model.Event) {
	t.Helper()
	r, err := Start(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	var events []model.Event
	for e := range r.Events() {
		events = append(events, e)
	}
	return r.Wait(), events
}

func stdinSpec(name, content string) SourceSpec {
	return SourceSpec{Adapter: SourceStdin, Name: name, Reader: strings.NewReader(content)}
}

func locStrings(f model.Finding) []string {
	var out []string
	for _, l := range f.Locations {
		out = append(out, fmt.Sprintf("%s:%s:%s:%s:%d:%d", l.Target.Kind, l.Target.ID, l.Kind, l.Path, l.Line, l.Column))
	}
	return out
}

func compileSchema(t *testing.T) *jsonschema.Schema {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "docs", "schema", "report.v1.json"))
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

func validate(t *testing.T, rep *model.Report) []byte {
	t.Helper()
	data, err := json.Marshal(rep)
	if err != nil {
		t.Fatal(err)
	}
	inst, err := jsonschema.UnmarshalJSON(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if err := compileSchema(t).Validate(inst); err != nil {
		t.Errorf("report does not validate: %v\n%s", err, data)
	}
	return data
}

func TestDedupeThreeFilesAndStdin(t *testing.T) {
	key := genKey(t, "openai", 11)
	dir := writeTree(t, map[string]string{
		"a.env":    "OPENAI_API_KEY=" + key + "\n",
		"b/c.txt":  "first line\n  " + key + "\n",
		"d.json":   `{"key": "` + key + `"}`,
		"e.txt":    "nothing here",
		".git/key": key,
	})
	rep, events := run(t, Config{
		Sources:       []SourceSpec{{Adapter: SourceFS, Path: dir}, stdinSpec("", "pasted: "+key)},
		Deterministic: true,
	})
	validate(t, rep)
	if len(rep.Findings) != 1 {
		t.Fatalf("got %d findings, want 1", len(rep.Findings))
	}
	f := rep.Findings[0]
	base := filepath.Base(dir)
	want := []string{
		"repo:" + base + ":file:a.env:1:16",
		"repo:" + base + ":file:b/c.txt:2:3",
		"repo:" + base + ":file:d.json:1:10",
		"stdin:stdin:stdin:-:1:9",
	}
	if got := locStrings(f); !slices.Equal(got, want) {
		t.Errorf("locations = %v\nwant %v", got, want)
	}
	if !f.Suppressed || f.SuppressionReason != model.ReasonTestMarker || f.Status != model.StatusNotVerified ||
		f.StatusReason != verify.ReasonSuppressed || f.Verified {
		t.Errorf("suppression/status = %+v", f)
	}
	if f.Provider != "openai" || f.Detector != "openai.project-key" || f.Confidence != model.ConfidenceHigh {
		t.Errorf("detect fields = %+v", f)
	}
	wantTargets := []model.Target{
		{Kind: model.TargetRepo, ID: base, Visibility: model.VisibilityUnknown},
		{Kind: model.TargetStdin, ID: "stdin", Visibility: model.VisibilityUnknown},
	}
	if !slices.Equal(rep.Targets, wantTargets) {
		t.Errorf("targets = %v", rep.Targets)
	}
	if rep.Providers["openai"].Name != "OpenAI" || rep.Providers[model.ProviderGeneric].Name != "Generic" || len(rep.Providers) != 2 {
		t.Errorf("providers = %v", rep.Providers)
	}
	// OPENAI_API_KEY=<key> also matches the generic detector, listed as a loser.
	if rep.Detectors["openai.project-key"] != (model.DetectorInfo{Provider: "openai", Name: "project-key"}) || len(rep.Detectors) != 2 ||
		!slices.Equal(f.AlsoMatchedBy, []string{model.DetectorGenericHighEntropy}) {
		t.Errorf("detectors = %v", rep.Detectors)
	}
	if rep.Grade != model.GradeA || len(rep.Grades) != 2 {
		t.Errorf("grades = %v %s", rep.Grades, rep.Grade)
	}
	if rep.Meta.ToolVersion != DefaultToolVersion || rep.Meta.DurationMS != 0 || !rep.Meta.GeneratedAt.Time().Equal(time.Unix(0, 0)) ||
		rep.Meta.SchemaVersion != model.SchemaVersion || rep.Meta.RegistrySnapshot == "" {
		t.Errorf("meta = %+v", rep.Meta)
	}
	if len(rep.Warnings) != 0 {
		t.Errorf("warnings = %v", rep.Warnings)
	}
	kinds := map[model.EventKind]int{}
	for _, e := range events {
		kinds[e.Kind]++
	}
	if kinds[model.EventFindingDetected] != 1 || kinds[model.EventLocationAdded] != 3 {
		t.Errorf("event kinds = %v", kinds)
	}
}

func TestTwoKeysOrderAndIncludeTestKeys(t *testing.T) {
	reg := defaultRegistry(t)
	text, err := keygen.Expand(reg, `a={{key "openai"}}`+"\n"+`b={{key "anthropic"}}`, 3)
	if err != nil {
		t.Fatal(err)
	}
	for _, include := range []bool{false, true} {
		rep, _ := run(t, Config{Sources: []SourceSpec{stdinSpec("-", text)}, IncludeTestKeys: include})
		validate(t, rep)
		if len(rep.Findings) != 2 {
			t.Fatalf("include=%v: findings = %v", include, rep.Findings)
		}
		// Suppressed findings are not priced, so they order by id; priced ones order by
		// potential dollars descending (openai's default tier exposes more than
		// anthropic's) before id.
		if include {
			a, b := rep.Findings[0], rep.Findings[1]
			if a.PotentialDollarsAtRiskPerDay == nil || b.PotentialDollarsAtRiskPerDay == nil ||
				*a.PotentialDollarsAtRiskPerDay < *b.PotentialDollarsAtRiskPerDay {
				t.Fatalf("include=%v: findings not ordered by potential dollars: %v", include, rep.Findings)
			}
		} else if rep.Findings[0].ID >= rep.Findings[1].ID {
			t.Fatalf("include=%v: findings not ordered by id: %v", include, rep.Findings)
		}
		for _, f := range rep.Findings {
			wantReason := verify.ReasonSuppressed
			if include {
				wantReason = verify.ReasonVerificationOff
			}
			if f.Suppressed == include || f.StatusReason != wantReason || f.Verified || f.Status != model.StatusNotVerified {
				t.Errorf("include=%v: finding %+v", include, f)
			}
		}
		if len(rep.Providers) != 2 || len(rep.Detectors) != 2 {
			t.Errorf("providers %v detectors %v", rep.Providers, rep.Detectors)
		}
		wantGrade := model.GradeA
		if include {
			wantGrade = model.GradeC // unverified high-confidence keys
		}
		if rep.Grade != wantGrade {
			t.Errorf("include=%v: grade %s, want %s", include, rep.Grade, wantGrade)
		}
	}
}

// TestShuffledDeterminism scans one corpus repeatedly with varied source order and
// worker counts and requires byte-identical Report JSON.
func TestShuffledDeterminism(t *testing.T) {
	reg := defaultRegistry(t)
	expand := func(tmpl string) string {
		s, err := keygen.Expand(reg, tmpl, 42)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	files := map[string]string{}
	for i := range 12 {
		files[fmt.Sprintf("d%d/f%02d.txt", i%3, i)] = expand(fmt.Sprintf(`x {{key "openai" %d}} y {{key "anthropic" %d}}`, i%4, i%5))
	}
	dir := writeTree(t, files)
	streams := map[string]string{}
	for i := range 6 {
		streams[fmt.Sprintf("s%d", i)] = expand(fmt.Sprintf(`{{key "openai.admin-key" %d}} {{key "anthropic" %d}}`, i%2, i%3))
	}
	var first []byte
	rng := rand.New(rand.NewPCG(1, 2))
	for iter := range 8 {
		specs := []SourceSpec{{Adapter: SourceFS, Path: dir}}
		for name, content := range streams {
			specs = append(specs, stdinSpec(name, content))
		}
		rng.Shuffle(len(specs), func(i, j int) { specs[i], specs[j] = specs[j], specs[i] })
		rep, _ := run(t, Config{Sources: specs, Deterministic: true, Workers: 1 + iter%4, IncludeTestKeys: iter%2 == 0})
		if iter%2 != 0 {
			continue
		}
		got := validate(t, rep)
		if first == nil {
			first = got
			if len(rep.Findings) < 8 {
				t.Fatalf("corpus too small: %d findings", len(rep.Findings))
			}
			continue
		}
		if !bytes.Equal(first, got) {
			t.Fatalf("run %d differs:\n%s\nvs\n%s", iter, first, got)
		}
	}
}

// blockSource emits one chunk, then blocks until released, ignoring ctx: a stuck read.
type blockSource struct {
	data    string
	release chan struct{}
}

func (b *blockSource) Scan(_ context.Context, emit func(candidate.Chunk) bool, _ func(model.Warning)) error {
	emit(candidate.Chunk{Location: model.Location{Target: b.Target(), Kind: model.LocationStdin, Path: "blocked"}, Data: []byte(b.data)})
	<-b.release
	return nil
}
func (b *blockSource) Name() string { return "blocked-source" }
func (b *blockSource) Target() model.Target {
	return model.Target{Kind: model.TargetStdin, ID: "stdin", Visibility: model.VisibilityUnknown}
}

var (
	blockMu   sync.Mutex
	blockNext *blockSource
)

func init() {
	source.Register("test-block", func(source.Spec) (source.Source, error) {
		blockMu.Lock()
		defer blockMu.Unlock()
		return blockNext, nil
	})
	source.Register("test-fail", func(source.Spec) (source.Source, error) { return failSource{}, nil })
	suppress.Register("test-spy", func(o suppress.Options) (suppress.Suppressor, error) {
		f, _ := suppress.Lookup(suppress.Default)
		inner, err := f(o)
		return spySuppress{inner}, err
	})
	verify.Register("test-spy", func(o verify.Options) (verify.Verifier, error) {
		f, _ := verify.Lookup(verify.Off)
		inner, err := f(o)
		return spyVerify{inner}, err
	})
	enrich.Register("test-spy", func(o enrich.Options) (enrich.Enricher, error) {
		f, _ := enrich.Lookup(enrich.Noop)
		inner, err := f(o)
		return spyEnrich{inner}, err
	})
	fixplan.Register("test-spy", func(o fixplan.Options) (fixplan.FixPlanner, error) {
		f, _ := fixplan.Lookup(fixplan.Default)
		inner, err := f(o)
		return spyPlan{inner}, err
	})
	fixplan.Register("test-broken", func(fixplan.Options) (fixplan.FixPlanner, error) { return nil, errBroken })
}

var errBroken = errors.New("broken adapter")

func TestTimeoutPartialResults(t *testing.T) {
	keyA := genKey(t, "openai", 21)
	keyB := genKey(t, "anthropic", 22)
	b := &blockSource{data: keyA, release: make(chan struct{})}
	t.Cleanup(func() { close(b.release) })
	blockMu.Lock()
	blockNext = b
	blockMu.Unlock()

	const timeout = 300 * time.Millisecond
	start := time.Now()
	r, err := Start(context.Background(), Config{
		Sources: []SourceSpec{{Adapter: "test-block"}, stdinSpec("-", keyB)},
		Timeout: timeout,
	})
	if err != nil {
		t.Fatal(err)
	}
	rep := r.Wait()
	if elapsed := time.Since(start); elapsed > timeout+3*time.Second {
		t.Fatalf("Wait took %v", elapsed)
	}
	validate(t, rep)
	if len(rep.Findings) != 2 {
		t.Errorf("partial report has %d findings, want 2", len(rep.Findings))
	}
	want := []model.Warning{{Code: model.CodeTimeout, Location: "blocked-source", DetailCode: warnx.DetailDeadlineExceeded}}
	if !slices.Equal(rep.Warnings, want) {
		t.Errorf("warnings = %v, want %v", rep.Warnings, want)
	}
	// Events still drain and close after the scan ended.
	for range r.Events() {
	}
	if r.Wait() != rep {
		t.Error("Wait returned a different report")
	}
}

func TestCallerCancel(t *testing.T) {
	b := &blockSource{data: "nothing", release: make(chan struct{})}
	t.Cleanup(func() { close(b.release) })
	blockMu.Lock()
	blockNext = b
	blockMu.Unlock()
	ctx, cancel := context.WithCancel(context.Background())
	r, err := Start(ctx, Config{Sources: []SourceSpec{{Adapter: "test-block"}}})
	if err != nil {
		t.Fatal(err)
	}
	time.AfterFunc(50*time.Millisecond, cancel)
	rep := r.Wait()
	want := []model.Warning{{Code: model.CodeTimeout, Location: "blocked-source", DetailCode: warnx.DetailCanceled}}
	if !slices.Equal(rep.Warnings, want) {
		t.Errorf("warnings = %v, want %v", rep.Warnings, want)
	}
}

// TestTimeoutDropsQueuedWork stops a scan whose sources have more than the workers
// can take, so chunks and candidates are dropped and every source is reported.
func TestTimeoutDropsQueuedWork(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var specs []SourceSpec
	for i := range 4 {
		specs = append(specs, stdinSpec(fmt.Sprintf("s%d", i), genKey(t, "openai", uint64(i))))
	}
	r, err := Start(ctx, Config{Sources: specs, Workers: 1})
	if err != nil {
		t.Fatal(err)
	}
	rep := r.Wait()
	if len(rep.Findings) != 0 {
		t.Errorf("findings after cancel before start: %d", len(rep.Findings))
	}
	if len(rep.Warnings) != 4 {
		t.Errorf("warnings = %v, want one timeout per source", rep.Warnings)
	}
}

type failSource struct{}

func (failSource) Scan(context.Context, func(candidate.Chunk) bool, func(model.Warning)) error {
	return warnx.New(model.CodeReadFailed, "fail-source", os.ErrPermission)
}
func (failSource) Name() string { return "fail-source" }
func (failSource) Target() model.Target {
	return model.Target{Kind: model.TargetMachine, ID: "m", Visibility: model.VisibilityPrivate}
}

func TestSourceErrorBecomesWarning(t *testing.T) {
	rep, _ := run(t, Config{
		Sources:          []SourceSpec{{Adapter: "test-fail"}, stdinSpec("-", "x")},
		Registry:         defaultRegistry(t),
		RegistryWarnings: []model.Warning{{Code: model.CodeRegistryEntrySkipped, Location: "registry/providers/x.yaml", DetailCode: "unknown_auth_scheme"}},
		ToolVersion:      "1.2.3",
	})
	validate(t, rep)
	want := []model.Warning{
		{Code: model.CodeReadFailed, Location: "fail-source", DetailCode: warnx.DetailPermissionDenied},
		{Code: model.CodeRegistryEntrySkipped, Location: "registry/providers/x.yaml", DetailCode: "unknown_auth_scheme"},
	}
	if !slices.Equal(rep.Warnings, want) {
		t.Errorf("warnings = %v", rep.Warnings)
	}
	if rep.Meta.ToolVersion != "1.2.3" || rep.Meta.GeneratedAt.Time().Before(time.Now().Add(-time.Hour)) {
		t.Errorf("meta = %+v", rep.Meta)
	}
	// Targets are sorted per AD-9: machine before stdin.
	if len(rep.Targets) != 2 || rep.Targets[0].Kind != model.TargetMachine || rep.Targets[1].Kind != model.TargetStdin {
		t.Errorf("targets = %v", rep.Targets)
	}
}

func TestUnreadableFileWarning(t *testing.T) {
	key := genKey(t, "openai", 31)
	m := fstest.MapFS{"ok.txt": {Data: []byte(key)}, "sub/locked": {Mode: 0o755 | os.ModeDir}}
	rep, _ := run(t, Config{Sources: []SourceSpec{{Adapter: SourceFS, Path: "tree", FS: lockedFS{m}}}})
	validate(t, rep)
	want := []model.Warning{{Code: model.CodeFileUnreadable, Location: "sub/locked", DetailCode: warnx.DetailPermissionDenied}}
	if !slices.Equal(rep.Warnings, want) || len(rep.Findings) != 1 {
		t.Errorf("warnings = %v, findings = %d", rep.Warnings, len(rep.Findings))
	}
}

// lockedFS hides MapFS.ReadDir so every read goes through Open.
type lockedFS struct{ m fstest.MapFS }

func (l lockedFS) Open(name string) (iofs.File, error) {
	if name == "sub/locked" {
		return nil, &os.PathError{Op: "open", Path: name, Err: os.ErrPermission}
	}
	return l.m.Open(name)
}

// TestNoKeyLeak asserts no substring of a generated key longer than the redacted form
// shows (10 characters) appears in the Report JSON or in any event.
func TestNoKeyLeak(t *testing.T) {
	reg := defaultRegistry(t)
	var keys []string
	var content strings.Builder
	for i, id := range []string{"openai.project-key", "openai.service-account-key", "openai.admin-key", "openai.user-key", "anthropic.api-key", "anthropic.admin-key"} {
		k, err := keygen.Key(reg, id, uint64(100+i))
		if err != nil {
			t.Fatal(err)
		}
		keys = append(keys, k)
		content.WriteString("k" + fmt.Sprint(i) + "=" + k + "\n")
	}
	dir := writeTree(t, map[string]string{"one.env": content.String(), "two.env": content.String()})
	for _, include := range []bool{false, true} {
		rep, events := run(t, Config{Sources: []SourceSpec{{Adapter: SourceFS, Path: dir}, stdinSpec("-", content.String())}, IncludeTestKeys: include})
		if len(rep.Findings) != len(keys) {
			t.Fatalf("got %d findings, want %d", len(rep.Findings), len(keys))
		}
		out, err := json.Marshal(rep)
		if err != nil {
			t.Fatal(err)
		}
		evs, err := json.Marshal(events)
		if err != nil {
			t.Fatal(err)
		}
		all := string(out) + string(evs) + fmt.Sprintf("%v %+v", rep, events)
		for _, k := range keys {
			for i := 0; i+11 <= len(k); i++ {
				if strings.Contains(all, k[i:i+11]) {
					t.Fatalf("output contains an 11-character key substring at offset %d", i)
				}
			}
		}
	}
}

type spySuppress struct{ inner suppress.Suppressor }
type spyVerify struct{ inner verify.Verifier }
type spyEnrich struct{ inner enrich.Enricher }
type spyPlan struct{ inner fixplan.FixPlanner }

var (
	spyMu         sync.Mutex
	spyViolations []string
	spyCalls      = map[string]int{}
)

func spyCheck(stage string, before, after model.Finding, owned []string) {
	spyMu.Lock()
	defer spyMu.Unlock()
	spyCalls[stage]++
	for _, f := range ownership.Changed(before, after, owned) {
		spyViolations = append(spyViolations, stage+" changed "+f)
	}
}

func (s spySuppress) Suppress(c *candidate.Candidate) {
	before := c.Finding
	s.inner.Suppress(c)
	spyCheck("suppress", before, c.Finding, ownership.Suppress)
}

func (s spySuppress) Hold(c candidate.Candidate) bool { return s.inner.Hold(c) }

func (s spySuppress) Compare(f *model.Finding) {
	before := *f
	s.inner.Compare(f)
	spyCheck("compare", before, *f, ownership.Baseline)
}

func (s spyVerify) Verify(ctx context.Context, c candidate.Candidate) model.Finding {
	f := s.inner.Verify(ctx, c)
	spyCheck("verify", c.Finding, f, ownership.Verify)
	return f
}

func (s spyEnrich) Enrich(ctx context.Context, f *model.Finding) {
	before := *f
	s.inner.Enrich(ctx, f)
	spyCheck("enrich", before, *f, ownership.Enrich)
}

func (s spyPlan) Plan(f *model.Finding) {
	before := *f
	s.inner.Plan(f)
	spyCheck("fixplan", before, *f, ownership.FixPlan)
}

// TestFieldOwnershipEndToEnd runs the pipeline with spies around each stage adapter and
// asserts no stage changed a field it does not own (AD-2).
func TestFieldOwnershipEndToEnd(t *testing.T) {
	reg := defaultRegistry(t)
	text, err := keygen.Expand(reg, `{{key "openai"}} {{key "anthropic"}} {{key "openai" 1}}`, 8)
	if err != nil {
		t.Fatal(err)
	}
	spyMu.Lock()
	spyViolations, spyCalls = nil, map[string]int{}
	spyMu.Unlock()
	spy := "test-spy"
	for _, include := range []bool{false, true} {
		rep, _ := run(t, Config{
			Sources:         []SourceSpec{stdinSpec("a", text), stdinSpec("b", text)},
			IncludeTestKeys: include,
			Adapters:        Adapters{Suppress: spy, Verify: spy, Enrich: spy, FixPlan: spy},
		})
		if len(rep.Findings) != 3 {
			t.Fatalf("got %d findings", len(rep.Findings))
		}
	}
	spyMu.Lock()
	defer spyMu.Unlock()
	if len(spyViolations) != 0 {
		t.Errorf("ownership violations: %v", spyViolations)
	}
	for _, stage := range []string{"suppress", "verify", "enrich", "fixplan"} {
		if spyCalls[stage] != 6 {
			t.Errorf("%s ran %d times, want 6", stage, spyCalls[stage])
		}
	}
}

const acmeYAML = `id: acme
name: Acme AI
docs_url: https://acme.example.com/docs
revoke_url: https://acme.example.com/keys
rotate_doc: https://acme.example.com/rotate
usage_url: https://acme.example.com/usage
patterns:
  - name: alpha
    regex: '\bacme_[a-f0-9]{32}\b'
    confidence: low
    keywords: [token]
  - name: beta
    regex: '\bacme_[a-f0-9]{32}\b'
    confidence: high
`

const zetaYAML = `id: zeta
name: Zeta AI
docs_url: https://zeta.example.com/docs
revoke_url: https://zeta.example.com/keys
rotate_doc: https://zeta.example.com/rotate
usage_url: https://zeta.example.com/usage
patterns:
  - name: any
    regex: '\bacme_[a-f0-9]{32}\b'
    confidence: high
    keywords: [zeta]
`

func loadRegistry(t *testing.T, providers map[string]string) *registry.Registry {
	t.Helper()
	m := fstest.MapFS{}
	for name, content := range providers {
		m["providers/"+name] = &fstest.MapFile{Data: []byte(content)}
	}
	for _, name := range []string{"snapshot.yaml", "schema/provider.json"} {
		data, err := regdata.FS.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		m[name] = &fstest.MapFile{Data: data}
	}
	reg, _, err := registry.Load(m)
	if err != nil {
		t.Fatal(err)
	}
	return reg
}

// orderedScan scans one fs source holding a.txt then b.txt with one worker, so the
// chunks reach detect in that order and the first sighting is always a.txt's.
func orderedScan(t *testing.T, reg *registry.Registry, a, b string) *model.Report {
	t.Helper()
	tree := fstest.MapFS{"a.txt": {Data: []byte(a)}, "b.txt": {Data: []byte(b)}}
	rep, _ := run(t, Config{Registry: reg, Workers: 1, Sources: []SourceSpec{{Adapter: SourceFS, Path: "tree", FS: tree}}})
	validate(t, rep)
	return rep
}

// TestTwoDetectorsOneSecret runs the weaker sighting first and then second, so the
// winner overlay after the barrier is exercised in both orders.
func TestTwoDetectorsOneSecret(t *testing.T) {
	reg := loadRegistry(t, map[string]string{"acme.yaml": acmeYAML})
	raw := "acme_" + strings.Repeat("0123456789abcdef", 2)
	weak, strong := "x="+raw, "token: "+raw
	for _, order := range [][2]string{{weak, strong}, {strong, weak}} {
		rep := orderedScan(t, reg, order[0], order[1])
		if len(rep.Findings) != 1 {
			t.Fatalf("got %d findings", len(rep.Findings))
		}
		f := rep.Findings[0]
		// "token: <raw>" also matches the generic detector, which loses to every
		// provider detector.
		if f.Detector != "acme.alpha" || !slices.Equal(f.AlsoMatchedBy, []string{"acme.beta", model.DetectorGenericHighEntropy}) || f.Confidence != model.ConfidenceMedium {
			t.Errorf("order %q: winner = %s also %v conf %s", order, f.Detector, f.AlsoMatchedBy, f.Confidence)
		}
		if len(rep.Detectors) != 3 || rep.Detectors["acme.beta"].Name != "beta" ||
			rep.Detectors[model.DetectorGenericHighEntropy] != (model.DetectorInfo{Provider: model.ProviderGeneric, Name: "high-entropy"}) {
			t.Errorf("detectors = %v", rep.Detectors)
		}
		if f.Suppressed || rep.Grades[0].Grade != model.GradeB || len(f.Locations) != 2 {
			t.Errorf("finding %+v grades %v", f, rep.Grades)
		}
	}
}

// TestTwoProvidersOneSecret: detectors of two providers match one raw secret and a
// different provider wins in each file. Both orders give one finding with the same id,
// provider and detector.
func TestTwoProvidersOneSecret(t *testing.T) {
	reg := loadRegistry(t, map[string]string{"acme.yaml": acmeYAML, "zeta.yaml": zetaYAML})
	raw := "acme_" + strings.Repeat("0123456789abcdef", 2)
	acmeWins, zetaWins := "token: "+raw, "zeta: "+raw
	var got []model.Finding
	for _, order := range [][2]string{{acmeWins, zetaWins}, {zetaWins, acmeWins}} {
		rep := orderedScan(t, reg, order[0], order[1])
		if len(rep.Findings) != 1 {
			t.Fatalf("order %q: got %d findings, want 1", order, len(rep.Findings))
		}
		f := rep.Findings[0]
		if f.Provider != "zeta" || f.Detector != "zeta.any" || !slices.Equal(f.AlsoMatchedBy, []string{"acme.alpha", "acme.beta", model.DetectorGenericHighEntropy}) {
			t.Errorf("order %q: finding %s %s also %v", order, f.Provider, f.Detector, f.AlsoMatchedBy)
		}
		if len(rep.Providers) != 3 || rep.Providers["zeta"].Name != "Zeta AI" || rep.Providers["acme"].Name != "Acme AI" ||
			rep.Providers[model.ProviderGeneric].Name != "Generic" || len(rep.Detectors) != 4 {
			t.Errorf("order %q: providers %v detectors %v", order, rep.Providers, rep.Detectors)
		}
		got = append(got, f)
	}
	if got[0].ID != got[1].ID || got[0].Provider != got[1].Provider || got[0].Detector != got[1].Detector {
		t.Errorf("orders disagree: %s/%s/%s vs %s/%s/%s", got[0].ID, got[0].Provider, got[0].Detector, got[1].ID, got[1].Provider, got[1].Detector)
	}
}

func TestStartErrors(t *testing.T) {
	ctx := context.Background()
	if _, err := Start(ctx, Config{}); !errors.Is(err, ErrNoSources) {
		t.Errorf("no sources: %v", err)
	}
	if _, err := Start(ctx, Config{Sources: []SourceSpec{{Adapter: "nope"}}}); !errors.Is(err, ErrSource) || !errors.Is(err, ErrUnknownAdapter) {
		t.Errorf("unknown source adapter: %v", err)
	}
	if _, err := Start(ctx, Config{Sources: []SourceSpec{{Adapter: SourceFS, Path: filepath.Join(t.TempDir(), "missing")}}}); !errors.Is(err, ErrSource) || !errors.Is(err, os.ErrNotExist) {
		t.Errorf("missing path: %v", err)
	}
	ok := []SourceSpec{stdinSpec("-", "")}
	for _, a := range []Adapters{{Decode: "x"}, {Detect: "x"}, {Suppress: "x"}, {Verify: "x"}, {Enrich: "x"}, {Grade: "x"}, {FixPlan: "x"}} {
		if _, err := Start(ctx, Config{Sources: ok, Adapters: a}); !errors.Is(err, ErrUnknownAdapter) {
			t.Errorf("adapters %+v: %v", a, err)
		}
	}
	if _, err := Start(ctx, Config{Sources: ok, Adapters: Adapters{FixPlan: "test-broken"}}); !errors.Is(err, errBroken) {
		t.Errorf("broken adapter: %v", err)
	}
}

func TestEventsIgnoredNeverBlock(t *testing.T) {
	var b strings.Builder
	for i := range 200 {
		b.WriteString(genKey(t, "openai", uint64(1000+i)) + "\n")
	}
	r, err := Start(context.Background(), Config{Sources: []SourceSpec{stdinSpec("a", b.String()), stdinSpec("b", b.String())}})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan *model.Report)
	go func() { done <- r.Wait() }()
	select {
	case rep := <-done:
		if len(rep.Findings) != 200 {
			t.Errorf("got %d findings", len(rep.Findings))
		}
	case <-time.After(30 * time.Second):
		t.Fatal("scan blocked on unread events")
	}
	// Reading events later still gets all of them.
	n := 0
	for range r.Events() {
		n++
	}
	if n != 400 {
		t.Errorf("got %d events, want 400", n)
	}
}

func TestFilesScanned(t *testing.T) {
	dir := writeTree(t, map[string]string{"a.txt": "a\n", "b/c.txt": "c\n", "d.json": "{}"})
	rep, _ := run(t, Config{Sources: []SourceSpec{{Adapter: SourceFS, Path: dir}}, Deterministic: true})
	if rep.Meta.FilesScanned != 3 {
		t.Errorf("dir: files_scanned = %d, want 3", rep.Meta.FilesScanned)
	}
	rep, _ = run(t, Config{Sources: []SourceSpec{stdinSpec("-", "x")}})
	if rep.Meta.FilesScanned != 1 {
		t.Errorf("stdin: files_scanned = %d, want 1", rep.Meta.FilesScanned)
	}
	validate(t, rep)
}

func TestRegistryLoadFailure(t *testing.T) {
	old := loadDefaultRegistry
	t.Cleanup(func() { loadDefaultRegistry = old })
	ok := []SourceSpec{stdinSpec("-", "")}

	loadDefaultRegistry = func() (*registry.Registry, []model.Warning, error) {
		return nil, nil, errors.New("broken snapshot")
	}
	if _, err := Start(context.Background(), Config{Sources: ok}); !errors.Is(err, ErrRegistry) {
		t.Errorf("load error: %v", err)
	}
	loadDefaultRegistry = func() (*registry.Registry, []model.Warning, error) { return nil, nil, nil }
	if _, err := Start(context.Background(), Config{Sources: ok}); !errors.Is(err, ErrRegistry) {
		t.Errorf("nil registry: %v", err)
	}
	if p, err := BuildFixPlan(model.Finding{}); !errors.Is(err, ErrRegistry) || p != nil {
		t.Errorf("BuildFixPlan with a nil registry = %v, %v", p, err)
	}
	loadDefaultRegistry = func() (*registry.Registry, []model.Warning, error) {
		return nil, nil, errors.New("broken snapshot")
	}
	if p, err := BuildFixPlan(model.Finding{}); !errors.Is(err, ErrRegistry) || p != nil {
		t.Errorf("BuildFixPlan with a broken registry = %v, %v", p, err)
	}
}

// TestEveryFindingHasFixPlan runs the default pipeline over live-shaped, suppressed
// and multi-part findings: every finding gets a plan from the default fixplan stage,
// equal to BuildFixPlan of the same finding, with ScopeKeeper last.
func TestEveryFindingHasFixPlan(t *testing.T) {
	reg := defaultRegistry(t)
	text, err := keygen.Expand(reg, "{{key \"openai\"}}\n{{key \"anthropic\"}}\n"+
		"AWS_ACCESS_KEY_ID={{keypart \"aws\" \"access_key_id\"}}\nAWS_SECRET_ACCESS_KEY={{keypart \"aws\" \"secret_access_key\"}}\n", 9)
	if err != nil {
		t.Fatal(err)
	}
	for _, include := range []bool{false, true} {
		rep, _ := run(t, Config{Sources: []SourceSpec{stdinSpec("a", text)}, IncludeTestKeys: include})
		if len(rep.Findings) != 3 {
			t.Fatalf("got %d findings", len(rep.Findings))
		}
		for _, f := range rep.Findings {
			if f.Suppressed == include {
				t.Errorf("%s suppressed = %v with include_test_keys %v", f.ID, f.Suppressed, include)
			}
			if f.FixPlan == nil || len(f.FixPlan.Steps) == 0 {
				t.Fatalf("%s has no fix plan", f.ID)
			}
			steps := f.FixPlan.Steps
			for i, s := range steps {
				if s.N != i+1 || !s.Kind.Valid() {
					t.Errorf("%s step %d = %+v", f.ID, i, s)
				}
			}
			if steps[0].Kind != model.FixRevoke || steps[len(steps)-1].Kind != model.FixScopeKeeper {
				t.Errorf("%s plan order = %+v", f.ID, steps)
			}
			bare := f
			bare.FixPlan = nil
			want, err := BuildFixPlan(bare)
			if err != nil || !reflect.DeepEqual(want, f.FixPlan) {
				t.Errorf("%s: BuildFixPlan differs from the stage plan (%v)", f.ID, err)
			}
			if f.Provider == "aws" && len(f.CredentialParts) != 2 {
				t.Errorf("aws credential parts = %+v", f.CredentialParts)
			}
		}
	}
}
