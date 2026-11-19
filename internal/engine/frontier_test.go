package engine

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/aiagentpro/tokenhound/internal/candidate"
	"github.com/aiagentpro/tokenhound/internal/verify"
	"github.com/aiagentpro/tokenhound/pkg/model"
	"github.com/aiagentpro/tokenhound/tools/testkeys/keygen"
)

// frontierSeed is the keygen seed of the frontier fixtures; the golden depends on it.
const frontierSeed = 10

// partsVerify wraps the off verifier and records how many credential parts each
// candidate carried, by finding id.
type partsVerify struct{ inner verify.Verifier }

var (
	partsMu    sync.Mutex
	partsByID  = map[string]int{}
	partsNames = map[string]string{}
)

func (p partsVerify) Verify(ctx context.Context, c candidate.Candidate) model.Finding {
	partsMu.Lock()
	n := len(c.Parts)
	if n == 0 {
		n = 1
	}
	partsByID[c.Finding.ID] = n
	var names []string
	for _, pt := range c.Parts {
		names = append(names, pt.Name)
	}
	partsNames[c.Finding.ID] = strings.Join(names, ",")
	partsMu.Unlock()
	return p.inner.Verify(ctx, c)
}

func init() {
	verify.Register("test-parts", func(o verify.Options) (verify.Verifier, error) {
		f, _ := verify.Lookup(verify.Off)
		inner, err := f(o)
		return partsVerify{inner}, err
	})
}

// expandFrontier expands every testdata/frontier template into a new directory and
// returns it with the raw keys the templates reference.
func expandFrontier(t *testing.T) (dir string, keys []string) {
	t.Helper()
	reg := defaultRegistry(t)
	paths, err := filepath.Glob(filepath.Join("testdata", "frontier", "*.tmpl"))
	if err != nil || len(paths) == 0 {
		t.Fatalf("no frontier fixtures: %v", err)
	}
	files := map[string]string{}
	keyCall := regexp.MustCompile(`(key|keypart) "[^"]+"( "[^"]+")?( [0-9]+)?`)
	for _, p := range paths {
		tmpl, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		text, err := keygen.Expand(reg, string(tmpl), frontierSeed)
		if err != nil {
			t.Fatalf("%s: %v", p, err)
		}
		files[strings.TrimSuffix(filepath.Base(p), ".tmpl")] = text
		for _, call := range keyCall.FindAllString(string(tmpl), -1) {
			k, err := keygen.Expand(reg, "{{"+call+"}}", frontierSeed)
			if err != nil {
				t.Fatal(err)
			}
			keys = append(keys, k)
		}
	}
	return writeTree(t, files), keys
}

// TestFrontierGolden scans the frontier fixtures and pins, per finding, the provider,
// detector, confidence, also_matched_by, locations, status reason and parts. It also
// checks that every frontier detector and credential part is exercised.
func TestFrontierGolden(t *testing.T) {
	dir, keys := expandFrontier(t)
	rep, _ := run(t, Config{
		Sources: []SourceSpec{{Adapter: SourceFS, Path: dir}}, IncludeTestKeys: true, Deterministic: true,
		Adapters: Adapters{Verify: "test-parts"},
	})
	validate(t, rep)
	var b strings.Builder
	seen := map[string]bool{}
	partsMu.Lock()
	for _, f := range rep.Findings {
		fmt.Fprintf(&b, "finding %s provider=%s confidence=%s also=%s reason=%s parts=%d %s\n",
			f.Detector, f.Provider, f.Confidence, strings.Join(f.AlsoMatchedBy, ","), f.StatusReason,
			partsByID[f.ID], partsNames[f.ID])
		for _, l := range f.Locations {
			fmt.Fprintf(&b, "  at %s:%d:%d\n", l.Path, l.Line, l.Column)
		}
		seen[f.Detector] = true
		for _, a := range f.AlsoMatchedBy {
			seen[a] = true
		}
		if partsByID[f.ID] == 2 {
			// The partner detector of a pair is exercised through the pair.
			p, _ := defaultRegistry(t).Provider(f.Provider)
			for _, part := range p.Credential.Parts {
				seen[f.Provider+"."+part.Pattern] = true
			}
		}
	}
	partsMu.Unlock()
	for _, d := range defaultRegistry(t).Detectors() {
		if d.Provider == "openai" || d.Provider == "anthropic" {
			continue
		}
		if !seen[d.ID] {
			t.Errorf("detector %s is not exercised by the frontier fixtures", d.ID)
		}
	}
	got := b.String()
	if w, ok := leaked(got, keys); ok {
		t.Fatalf("golden would hold key substring %q", w)
	}
	path := filepath.Join("testdata", "frontier.golden")
	if *updateGolden {
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("missing golden %s; run go test ./internal/engine/ -run TestFrontierGolden -update", path)
	}
	if got != strings.ReplaceAll(string(want), "\r\n", "\n") {
		t.Errorf("%s mismatch:\ngot:\n%s\nwant:\n%s", path, got, want)
	}
}

// TestFrontierDeterministic scans the fixtures twice with different worker counts
// and requires byte-identical findings.
func TestFrontierDeterministic(t *testing.T) {
	dir, _ := expandFrontier(t)
	var outs []string
	for _, workers := range []int{1, 8} {
		rep, _ := run(t, Config{Sources: []SourceSpec{{Adapter: SourceFS, Path: dir}}, IncludeTestKeys: true, Deterministic: true, Workers: workers})
		outs = append(outs, string(validate(t, rep)))
	}
	if outs[0] != outs[1] {
		t.Error("frontier report differs between runs")
	}
}
