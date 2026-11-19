package fairness

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/aiagentpro/agent-leak-benchmark/internal/corpus"
	"github.com/aiagentpro/agent-leak-benchmark/internal/lock"
	"github.com/aiagentpro/agent-leak-benchmark/internal/normalize"
	"github.com/aiagentpro/agent-leak-benchmark/internal/thmod"
	"github.com/aiagentpro/agent-leak-benchmark/internal/truth"
)

func TestCommittedRulesMatchLock(t *testing.T) {
	r, err := LoadRules(filepath.Join("..", "..", "fairness", "rules.json"))
	if err != nil {
		t.Fatal(err)
	}
	l, err := lock.Load(filepath.Join("..", "..", "tools.lock"))
	if err != nil {
		t.Fatal(err)
	}
	if err := r.CheckVersions(l); err != nil {
		t.Fatal(err)
	}
	if got := r.ProviderOf(lock.Gitleaks, "gcp-api-key"); got != "google-gemini,google-vertex" {
		t.Errorf("gcp-api-key covers %q", got)
	}
	if got := r.ProviderOf(lock.Gitleaks, "generic-api-key"); got != "" {
		t.Errorf("generic rule mapped to %q", got)
	}
	l.Gitleaks.Version = "v9.0.0"
	if err := r.CheckVersions(l); err == nil {
		t.Fatal("rules for another version accepted")
	}
}

func TestLoadRulesRejects(t *testing.T) {
	dir := t.TempDir()
	write := func(s string) string {
		p := filepath.Join(dir, "r.json")
		_ = os.WriteFile(p, []byte(s), 0o644)
		return p
	}
	tool := func(rules, gaps string) string {
		return `{"version":"1","rules":` + rules + `,"gaps":` + gaps + `}`
	}
	bad := []string{
		`{"schema_version":1,"tools":{"gitleaks":` + tool(`{}`, `{}`) + `}}`,
		`{"schema_version":1,"tools":{"gitleaks":` + tool(`{"a.b":[]}`, `{}`) + `,"trufflehog":` + tool(`{}`, `{}`) + `}}`,
		`{"schema_version":1,"tools":{"gitleaks":` + tool(`{"a.b":["r"]}`, `{"a.b":{"rules":["r"],"reason":"x"}}`) + `,"trufflehog":` + tool(`{}`, `{}`) + `}}`,
		`{"schema_version":1,"tools":{"gitleaks":` + tool(`{}`, `{"a.b":{"rules":["r"],"reason":""}}`) + `,"trufflehog":` + tool(`{}`, `{}`) + `}}`,
		`{"schema_version":2,"tools":{}}`,
	}
	for _, doc := range bad {
		if _, err := LoadRules(write(doc)); err == nil {
			t.Errorf("accepted %s", doc)
		}
	}
}

type fakeKeys struct{}

func (fakeKeys) Keys(_ context.Context, seed uint64, reqs []corpus.KeyReq) ([]string, error) {
	out := make([]string, len(reqs))
	for i, r := range reqs {
		out[i] = fmt.Sprintf("zz%016d%s", (seed*1000+uint64(i)*7+uint64(r.Variant)*131+uint64(len(r.Detector)))%10000000000000000, corpus.Marker)
	}
	return out, nil
}

func registry(t *testing.T) *thmod.Registry {
	t.Helper()
	tpls, err := corpus.LoadTemplates(filepath.Join("..", "..", "templates"))
	if err != nil {
		t.Fatal(err)
	}
	reg := &thmod.Registry{}
	for _, tp := range tpls {
		if tp.Category == truth.CatAgentSurface {
			reg.Surfaces = append(reg.Surfaces, tp.Group)
		}
	}
	re := regexp.MustCompile(`\bzz[A-Z0-9]{30}\b`)
	reg.Providers = []thmod.Provider{
		{ID: "alpha", Patterns: []thmod.Pattern{{Name: "key", Regex: re}}},
		{ID: "beta", Patterns: []thmod.Pattern{{Name: "key", Regex: re}}},
		{ID: "gamma", Patterns: []thmod.Pattern{{Name: "key", Regex: re}}},
	}
	return reg
}

// TestRunFlagsProviderRuleMisses drives Run with a fake scanner: gitleaks
// detects alpha with its rule and misses beta (a documented gap); TruffleHog misses
// alpha although it maps a rule to it, which fails the run naming provider and tool.
func TestRunFlagsProviderRuleMisses(t *testing.T) {
	ctx := context.Background()
	build := t.TempDir()
	reg := registry(t)
	if _, err := corpus.Generate(ctx, corpus.GenerateOptions{Seed: 3, Scale: corpus.ScaleSmall, BuildDir: build,
		TemplatesDir: "../../templates", LockPath: "../../tools.lock", Keys: fakeKeys{}, Registry: reg}); err != nil {
		t.Fatal(err)
	}
	l, _ := lock.Load("../../tools.lock")
	rules := fmt.Sprintf(`{"schema_version":1,"tools":{
	 "gitleaks":{"version":%q,"rules":{"alpha.key":["alpha-rule"]},"gaps":{"beta.key":{"rules":["beta-rule"],"reason":"format"}},"no_rule":["gamma.key"]},
	 "trufflehog":{"version":%q,"rules":{"alpha.key":["Alpha"]},"gaps":{},"no_rule":["beta.key","gamma.key"]}}}`, l.Gitleaks.Version, l.TruffleHog.Version)
	rp := filepath.Join(t.TempDir(), "rules.json")
	_ = os.WriteFile(rp, []byte(rules), 0o644)

	scan := func(_ context.Context, tool, fixDir string) ([]normalize.Record, []normalize.Record, error) {
		var recs []normalize.Record
		entries, _ := os.ReadDir(filepath.Join(fixDir, truth.TargetTree))
		for _, e := range entries {
			data, _ := os.ReadFile(filepath.Join(fixDir, truth.TargetTree, e.Name()))
			if corpus.HasMarker(string(data)) {
				t.Errorf("fixture %s carries the marker", e.Name())
			}
			if tool == lock.Gitleaks && bytes.Contains(data, []byte("provider: alpha")) {
				recs = append(recs, normalize.Record{Tool: tool, Target: truth.TargetTree, Path: e.Name(), Line: 2, Rule: "alpha-rule"})
			}
		}
		return recs, nil, nil
	}
	var log bytes.Buffer
	err := Run(ctx, Options{BuildDir: build, TemplatesDir: "../../templates", Lock: l, LockPath: "../../tools.lock",
		RulesPath: rp, Log: &log, Registry: reg, Keys: fakeKeys{}, Scan: scan})
	if err == nil || !strings.Contains(err.Error(), "trufflehog: provider alpha") || strings.Contains(err.Error(), "gitleaks") {
		t.Fatalf("Run error = %v", err)
	}
	data, err := os.ReadFile(filepath.Join(build, ResultFile))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"pass": false`, `"detector": "beta.key"`, `"reason": "format"`, `"no_rule_providers": [`, `"gamma"`} {
		if !bytes.Contains(data, []byte(want)) {
			t.Errorf("fairness.json lacks %s:\n%s", want, data)
		}
	}
	if corpus.HasMarker(string(data)) || bytes.Contains(data, []byte("zz0")) {
		t.Error("fairness.json holds a key")
	}
}

// TestRunReportsDefaultFilterDrops: a key TruffleHog's rule matches but its
// default filter drops is reported under that cause and does not fail the run.
func TestRunReportsDefaultFilterDrops(t *testing.T) {
	ctx := context.Background()
	build := t.TempDir()
	reg := registry(t)
	if _, err := corpus.Generate(ctx, corpus.GenerateOptions{Seed: 3, Scale: corpus.ScaleSmall, BuildDir: build,
		TemplatesDir: "../../templates", LockPath: "../../tools.lock", Keys: fakeKeys{}, Registry: reg}); err != nil {
		t.Fatal(err)
	}
	l, _ := lock.Load("../../tools.lock")
	rules := fmt.Sprintf(`{"schema_version":1,"tools":{
	 "gitleaks":{"version":%q,"rules":{"alpha.key":["alpha-rule"]},"gaps":{"beta.key":{"rules":["beta-rule"],"reason":"format"}},"no_rule":["gamma.key"]},
	 "trufflehog":{"version":%q,"rules":{"alpha.key":["Alpha"]},"gaps":{},"no_rule":["beta.key","gamma.key"]}}}`, l.Gitleaks.Version, l.TruffleHog.Version)
	rp := filepath.Join(t.TempDir(), "rules.json")
	_ = os.WriteFile(rp, []byte(rules), 0o644)

	scan := func(_ context.Context, tool, fixDir string) ([]normalize.Record, []normalize.Record, error) {
		var recs, filtered []normalize.Record
		entries, _ := os.ReadDir(filepath.Join(fixDir, truth.TargetTree))
		for i, e := range entries {
			data, _ := os.ReadFile(filepath.Join(fixDir, truth.TargetTree, e.Name()))
			if !bytes.Contains(data, []byte("provider: alpha")) {
				continue
			}
			rule := map[string]string{lock.Gitleaks: "alpha-rule", lock.TruffleHog: "Alpha"}[tool]
			r := normalize.Record{Tool: tool, Target: truth.TargetTree, Path: e.Name(), Line: 2, Rule: rule}
			if tool == lock.TruffleHog && i%2 == 0 {
				filtered = append(filtered, r)
				continue
			}
			recs = append(recs, r)
		}
		return recs, filtered, nil
	}
	err := Run(ctx, Options{BuildDir: build, TemplatesDir: "../../templates", Lock: l, LockPath: "../../tools.lock",
		RulesPath: rp, Log: io.Discard, Registry: reg, Keys: fakeKeys{}, Scan: scan})
	if err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(filepath.Join(build, ResultFile))
	for _, want := range []string{`"pass": true`, `"default_filter_drops": [`, `"detector": "alpha.key"`} {
		if !bytes.Contains(data, []byte(want)) {
			t.Errorf("fairness.json lacks %s:\n%s", want, data)
		}
	}
}

func TestCheckDetectors(t *testing.T) {
	r, err := LoadRules(filepath.Join("..", "..", "fairness", "rules.json"))
	if err != nil {
		t.Fatal(err)
	}
	var all []string
	for _, tool := range lock.Competitors {
		tr := r.Tools[tool]
		for d := range tr.Rules {
			all = append(all, d)
		}
		for d := range tr.Gaps {
			all = append(all, d)
		}
		all = append(all, tr.NoRule...)
		break
	}
	if err := r.CheckDetectors(all); err != nil {
		t.Fatal(err)
	}
	if err := r.CheckDetectors(append(all, "newprov.key")); err == nil || !strings.Contains(err.Error(), "newprov.key") {
		t.Fatalf("unlisted detector: %v", err)
	}
	if err := r.CheckDetectors(all[1:]); err == nil || !strings.Contains(err.Error(), "names no registry detector") {
		t.Fatalf("unknown id: %v", err)
	}
}

func TestLoadRulesNullTool(t *testing.T) {
	p := filepath.Join(t.TempDir(), "r.json")
	_ = os.WriteFile(p, []byte(`{"schema_version":1,"tools":{"gitleaks":null,"trufflehog":{}}}`), 0o644)
	if _, err := LoadRules(p); !errors.Is(err, ErrRules) {
		t.Fatalf("null tool entry: %v", err)
	}
	_ = os.WriteFile(p, []byte(`{"schema_version":1,"tools":{"gitleaks":{"version":"1","rules":{"a.b":["r"]},"gaps":{},"no_rule":["a.b"]},"trufflehog":{"version":"1"}}}`), 0o644)
	if _, err := LoadRules(p); !errors.Is(err, ErrRules) {
		t.Fatalf("detector in rules and no_rule: %v", err)
	}
}
