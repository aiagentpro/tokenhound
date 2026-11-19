package fuzzcheck

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/aiagentpro/tokenhound/pkg/model"
)

// recorder is a testing.TB that records Fatal instead of stopping the test.
type recorder struct {
	testing.TB
	failed bool
}

func (r *recorder) Helper() {}
func (r *recorder) Fatalf(string, ...any) {
	r.failed = true
	panic(r)
}

func fails(fn func(tb testing.TB)) (failed bool) {
	r := &recorder{}
	defer func() {
		if p := recover(); p != nil && p != any(r) {
			panic(p)
		}
		failed = r.failed
	}()
	fn(r)
	return false
}

func TestLeak(t *testing.T) {
	in := []byte("prefix-UNIQUEVALUE123-suffix")
	tests := []struct {
		name, text string
		fixed      []string
		want       string
	}{
		{"short input text", "abc", nil, ""},
		{"no overlap", "warning text only", nil, ""},
		{"eight bytes repeated", "x UNIQUEVA y", nil, "UNIQUEVA"},
		{"seven bytes are fine", "x UNIQUEV y", nil, ""},
		{"fixed vocabulary is cut out", "at prefix-UNIQUEVALUE123-suffix", []string{"prefix-UNIQUEVALUE123-suffix"}, ""},
		{"a window never spans a cut", "prefix-UNIQUEVALUE123 x", []string{"UNIQUEVALUE"}, ""},
		{"rest still checked", "VALUE123-suffix and fixed vocabulary", []string{"fixed vocabulary"}, "VALUE123"},
		{"empty fixed ignored", "UNIQUEVALUE", []string{""}, "UNIQUEVA"},
		{"short fixed strings do not split a value", "VALUE123", []string{"VA", "LUE", "123"}, "VALUE123"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Leak(in, tt.text, tt.fixed...); got != tt.want {
				t.Errorf("Leak = %q, want %q", got, tt.want)
			}
		})
	}
	if Leak([]byte("short"), "short and more text") != "" {
		t.Error("input shorter than MinLeak leaked")
	}
	// Review regression: config vocabulary such as "on" or "10s" must not hide a value
	// repeated from the input.
	cfg := []byte("verify: {timeout: sk1x2y3onz4w5v6}\n")
	if Leak(cfg, "verify.timeout: bad duration sk1x2y3onz4w5v6", "on", "10s", "path", "$id", "id", "verify", "timeout") == "" {
		t.Error("short vocabulary hid a repeated value")
	}
}

func TestNoInputAndWarnings(t *testing.T) {
	in := []byte("data with a LONGSECRETVALUE inside")
	if !fails(func(tb testing.TB) { NoInput(tb, in, "f", "x LONGSECRETVALUE") }) {
		t.Error("NoInput passed a leak")
	}
	if fails(func(tb testing.TB) { NoInput(tb, in, "f", "fixed text") }) {
		t.Error("NoInput failed clean text")
	}
	ok := []model.Warning{{Code: model.CodeDecodeDepthLimit, Location: "file.txt", DetailCode: "max_depth"}}
	if fails(func(tb testing.TB) { Warnings(tb, in, ok) }) {
		t.Error("Warnings failed a clean warning")
	}
	for name, w := range map[string]model.Warning{
		"undocumented code": {Code: "made_up"},
		"bad detail":        {Code: model.CodeDecodeDepthLimit, DetailCode: "Bad Detail"},
		"leaky location":    {Code: model.CodeDecodeDepthLimit, Location: "a/LONGSECRETVALUE"},
		"leaky detail":      {Code: model.CodeDecodeDepthLimit, DetailCode: "longsecretvalue"},
	} {
		in := in
		if name == "leaky detail" {
			in = []byte("x longsecretvalue y")
		}
		if !fails(func(tb testing.TB) { Warnings(tb, in, []model.Warning{w}) }) {
			t.Errorf("%s: Warnings passed", name)
		}
	}
	// The location the test chose is fixed vocabulary.
	w := []model.Warning{{Code: model.CodeDecodeDepthLimit, Location: "a/LONGSECRETVALUE"}}
	if fails(func(tb testing.TB) { Warnings(tb, in, w, "a/LONGSECRETVALUE") }) {
		t.Error("fixed location reported")
	}
	// The documented code is vocabulary even when the input holds it.
	code := []byte("input naming " + model.CodeDecodeDepthLimit)
	if fails(func(tb testing.TB) {
		Warnings(tb, code, []model.Warning{{Code: model.CodeDecodeDepthLimit, Location: model.CodeDecodeDepthLimit}})
	}) {
		t.Error("documented code reported")
	}
}

func TestWithin(t *testing.T) {
	if fails(func(tb testing.TB) { Within(tb, "n", 3, 3) }) {
		t.Error("at the limit failed")
	}
	if !fails(func(tb testing.TB) { Within(tb, "n", 4, 3) }) {
		t.Error("over the limit passed")
	}
}

// TestFuzzInventory is the fuzz-inventory test for every entry: each v1.0 parser and
// decoder has a target that exists, and each Epic 5 parser is pending on its story.
// The registry-tied halves run in internal/decode and internal/source/surface/parse.
func TestFuzzInventory(t *testing.T) {
	root := RepoRoot(t)
	for _, p := range EntryProblems(Inventory, "", SourceTargets(root)) {
		t.Error(p)
	}
	seen := map[string]bool{}
	for _, e := range Inventory {
		key := e.Kind + "/" + e.Name
		if seen[key] {
			t.Errorf("duplicate inventory entry %s", key)
		}
		seen[key] = true
	}
	pending := Pending(Inventory)
	if len(pending) == 0 {
		t.Error("no pending Epic 5 entries")
	}
	for _, e := range pending {
		t.Logf("pending: %s (%s)", e.Name, e.Pending)
	}
}

// TestProblems proves the inventory fails when a registered name loses its target.
func TestProblems(t *testing.T) {
	inv := []Entry{
		{Kind: KindDecoder, Name: "a", Dir: "d", Target: "FuzzA"},
		{Kind: KindDecoder, Name: "b", Dir: "d", Target: "FuzzB"},
		{Kind: KindParser, Name: "p", Dir: "d", Target: "FuzzP"},
		{Kind: KindParser, Name: "later", Pending: "Story 5.9"},
	}
	all := func(_, _ string) bool { return true }
	if p := Problems(inv, KindDecoder, []string{"a", "b"}, all); len(p) != 0 {
		t.Errorf("clean inventory: %v", p)
	}
	tests := []struct {
		name       string
		registered []string
		has        HasTarget
		want       string
	}{
		{"new decoder without a target", []string{"a", "b", "c"}, all, "decoder c: registered without a fuzz target"},
		{"target deleted", []string{"a", "b"}, func(_, target string) bool { return target != "FuzzB" }, "fuzz target FuzzB not found in d"},
		{"stale entry", []string{"a"}, all, "decoder b: listed in the fuzz inventory but not registered"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := Problems(inv, KindDecoder, tt.registered, tt.has)
			if !slices.ContainsFunc(p, func(s string) bool { return strings.Contains(s, tt.want) }) {
				t.Errorf("problems %v, want %q", p, tt.want)
			}
		})
	}
	bad := []Entry{
		{Kind: KindParser, Name: "no target", Dir: "d"},
		{Kind: KindParser, Name: "bad pending", Pending: "soon"},
		{Kind: KindParser, Name: "pending with target", Pending: "Story 5.1", Target: "FuzzX"},
	}
	if p := EntryProblems(bad, "", all); len(p) != 3 {
		t.Errorf("EntryProblems = %v", p)
	}
	if got := Pending(inv); len(got) != 1 || got[0].Name != "later" {
		t.Errorf("Pending = %v", got)
	}
}

func TestTargets(t *testing.T) {
	dir := t.TempDir()
	src := "package x\n\nfunc FuzzOne(f *testing.F) {}\nfunc FuzzTwo(f *testing.F) { fuzz(f) }\n// func FuzzNot(\nfunc helper() {}\n"
	if err := os.WriteFile(filepath.Join(dir, "a_test.go"), []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "b.go"), []byte("package x\nfunc FuzzNotATest(f *testing.F) {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := Targets(dir)
	if err != nil || !slices.Equal(got, []string{"FuzzOne", "FuzzTwo"}) {
		t.Errorf("Targets = %v, %v", got, err)
	}
	has := SourceTargets(filepath.Dir(dir))
	if !has(filepath.Base(dir), "FuzzOne") || has(filepath.Base(dir), "FuzzNot") || has("missing", "FuzzOne") {
		t.Error("SourceTargets")
	}
}

func TestSchemaVocab(t *testing.T) {
	got := SchemaVocab([]byte(`{"$id": "https://x/s.json", "description": "free text", "properties": {` +
		`"fail_on": {"enum": ["live", "dead", 1], "description": "d"}, "mode": {"const": "block"},` +
		`"items": {"type": "array", "items": {"properties": {"nested": {"pattern": "^a$"}}}}}, "type": "object"}`))
	want := []string{"block", "dead", "fail_on", "items", "live", "mode", "nested"}
	if !slices.Equal(got, want) {
		t.Errorf("SchemaVocab = %v", got)
	}
	if SchemaVocab([]byte("{")) != nil {
		t.Error("invalid JSON gave a vocabulary")
	}
}
