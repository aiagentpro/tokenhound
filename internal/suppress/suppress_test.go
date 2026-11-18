package suppress

import (
	"errors"
	"testing"

	"github.com/aiagentpro/tokenhound/internal/candidate"
	"github.com/aiagentpro/tokenhound/internal/ownership"
	"github.com/aiagentpro/tokenhound/pkg/model"
)

func build(t *testing.T, include bool) Suppressor {
	t.Helper()
	f, ok := Lookup(Default)
	if !ok {
		t.Fatal("default suppressor not registered")
	}
	s, err := f(Options{IncludeTestKeys: include})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestTestKeys(t *testing.T) {
	for _, tc := range []struct {
		name            string
		marker, include bool
		want            bool
	}{
		{"test key suppressed by default", true, false, true},
		{"test key kept with IncludeTestKeys", true, true, false},
		{"real key never suppressed", false, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := ownership.Full()
			before.SuppressionReason = ""
			c := candidate.Candidate{Finding: before, Ctx: candidate.SuppressCtx{TestMarker: tc.marker}}
			build(t, tc.include).Suppress(&c)
			f := c.Finding
			if f.Suppressed != tc.want {
				t.Errorf("Suppressed = %v, want %v", f.Suppressed, tc.want)
			}
			if tc.want && f.SuppressionReason != model.ReasonTestMarker || !tc.want && f.SuppressionReason != "" {
				t.Errorf("SuppressionReason = %q", f.SuppressionReason)
			}
			if changed := ownership.Changed(before, f, ownership.Suppress); len(changed) != 0 {
				t.Errorf("suppress changed fields it does not own: %v", changed)
			}
		})
	}
}

var (
	repoT    = model.Target{Kind: model.TargetRepo, ID: "r", Visibility: model.VisibilityPrivate}
	machineT = model.Target{Kind: model.TargetMachine, ID: "m", Visibility: model.VisibilityPrivate}
)

const (
	idA = "th_aaaaaaaaaaaaaaaa"
	idB = "th_bbbbbbbbbbbbbbbb"
)

func loc(path string, line int) model.Location {
	return model.Location{Target: repoT, Kind: model.LocationFile, Path: path, Line: line}
}

func newRules(t *testing.T, include bool, rules ...model.IgnoreRule) Suppressor {
	t.Helper()
	s, err := New(Options{IncludeTestKeys: include, Rules: rules})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func rule(kind model.IgnoreKind, pattern string) model.IgnoreRule {
	return model.IgnoreRule{Kind: kind, Pattern: pattern, Scope: model.IgnoreScopeProject}
}

func cand(locs ...model.Location) candidate.Candidate {
	return candidate.Candidate{Finding: model.Finding{ID: idA, Provider: "openai", Detector: "openai.project-key", Locations: locs}}
}

func TestRuleKinds(t *testing.T) {
	cfgA, srcB := loc("config/a.env", 3), loc("src/b.go", 12)
	bare := func(l model.Location) candidate.LocationAllow {
		return candidate.LocationAllow{Location: l, Bare: true}
	}
	for _, tc := range []struct {
		name   string
		rules  []model.IgnoreRule
		c      candidate.Candidate
		marker bool
		want   string
	}{
		{"path", []model.IgnoreRule{rule(model.IgnorePath, "config/**")}, cand(cfgA), false, model.ReasonIgnorePath},
		{"mixed locations stay active", []model.IgnoreRule{rule(model.IgnorePath, "config/**")}, cand(cfgA, srcB), false, ""},
		{"path plus inline cover", []model.IgnoreRule{rule(model.IgnorePath, "config/**")},
			withAllows(cand(cfgA, srcB), bare(srcB)), false, model.ReasonIgnorePath},
		{"id", []model.IgnoreRule{rule(model.IgnoreID, idA)}, cand(cfgA, srcB), false, model.ReasonIgnoreID},
		{"id matches first-sight id", []model.IgnoreRule{rule(model.IgnoreID, idB)}, withFirst(cand(srcB), idB), false, model.ReasonIgnoreID},
		{"detector", []model.IgnoreRule{rule(model.IgnoreDetector, "openai.project-key")}, cand(srcB), false, model.ReasonIgnoreDetector},
		{"detector ignores also_matched_by", []model.IgnoreRule{rule(model.IgnoreDetector, "generic.high-entropy")}, alsoGeneric(cand(srcB)), false, ""},
		{"loc", []model.IgnoreRule{{Kind: model.IgnoreLoc, Pattern: "src/b.go", Line: 12, Scope: model.IgnoreScopeProject}}, cand(srcB), false, model.ReasonIgnoreLoc},
		{"loc other line", []model.IgnoreRule{{Kind: model.IgnoreLoc, Pattern: "src/b.go", Line: 13, Scope: model.IgnoreScopeProject}}, cand(srcB), false, ""},
		{"inline bare", nil, withAllows(cand(srcB), bare(srcB)), false, model.ReasonInlineAllow},
		{"inline id form other id", nil, withAllows(cand(srcB), candidate.LocationAllow{Location: srcB, IDs: []string{idB}}), false, ""},
		{"inline id form own id", nil, withAllows(cand(srcB), candidate.LocationAllow{Location: srcB, IDs: []string{idA}}), false, model.ReasonInlineAllow},
		{"inline id form first-sight id", nil, withFirst(withAllows(cand(srcB), candidate.LocationAllow{Location: srcB, IDs: []string{idB}}), idB), false, model.ReasonInlineAllow},
		{"precedence path before test marker", []model.IgnoreRule{rule(model.IgnorePath, "config/**")}, cand(cfgA), true, model.ReasonIgnorePath},
		{"test marker when not covered", []model.IgnoreRule{rule(model.IgnorePath, "config/**")}, cand(cfgA, srcB), true, model.ReasonTestMarker},
		{"precedence id before everything", []model.IgnoreRule{rule(model.IgnorePath, "**"), rule(model.IgnoreID, idA), rule(model.IgnoreDetector, "openai.project-key")}, cand(cfgA), true, model.ReasonIgnoreID},
		{"precedence detector before path", []model.IgnoreRule{rule(model.IgnorePath, "**"), rule(model.IgnoreDetector, "openai.project-key")}, cand(cfgA), false, model.ReasonIgnoreDetector},
		{"precedence path before loc and inline", []model.IgnoreRule{rule(model.IgnorePath, "config/**"), {Kind: model.IgnoreLoc, Pattern: "src/b.go", Line: 12, Scope: model.IgnoreScopeProject}},
			withAllows(cand(cfgA, srcB), bare(srcB)), false, model.ReasonIgnorePath},
		{"loc before inline", []model.IgnoreRule{{Kind: model.IgnoreLoc, Pattern: "src/b.go", Line: 12, Scope: model.IgnoreScopeProject}},
			withAllows(cand(cfgA, srcB), bare(cfgA)), false, model.ReasonIgnoreLoc},
		{"project rule never matches machine", []model.IgnoreRule{rule(model.IgnorePath, "**")}, cand(machineLoc("~/.cursor/mcp.json")), false, ""},
		{"machine rule matches machine", []model.IgnoreRule{{Kind: model.IgnorePath, Pattern: "~/.cursor/**", Scope: model.IgnoreScopeMachine}}, cand(machineLoc("~/.cursor/mcp.json")), false, model.ReasonIgnorePath},
		{"machine rule never matches repo", []model.IgnoreRule{{Kind: model.IgnorePath, Pattern: "~/**", Scope: model.IgnoreScopeMachine}}, cand(loc("~/x", 1)), false, ""},
		{"no locations", []model.IgnoreRule{rule(model.IgnorePath, "**")}, cand(), false, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := tc.c
			c.Ctx.TestMarker = tc.marker
			before := c.Finding
			newRules(t, false, tc.rules...).Suppress(&c)
			if c.Finding.Suppressed != (tc.want != "") || c.Finding.SuppressionReason != tc.want {
				t.Errorf("suppressed %v reason %q, want %q", c.Finding.Suppressed, c.Finding.SuppressionReason, tc.want)
			}
			if changed := ownership.Changed(before, c.Finding, ownership.Suppress); len(changed) != 0 {
				t.Errorf("changed fields it does not own: %v", changed)
			}
		})
	}
}

func withAllows(c candidate.Candidate, a ...candidate.LocationAllow) candidate.Candidate {
	c.Ctx.Allows = a
	return c
}

func withFirst(c candidate.Candidate, id string) candidate.Candidate {
	c.Ctx.FirstID = id
	return c
}

func alsoGeneric(c candidate.Candidate) candidate.Candidate {
	c.Finding.AlsoMatchedBy = []string{"generic.high-entropy"}
	return c
}

func machineLoc(p string) model.Location {
	return model.Location{Target: machineT, Kind: model.LocationSurface, Path: p, SurfaceID: "cursor"}
}

func TestHold(t *testing.T) {
	s := newRules(t, false, rule(model.IgnorePath, "config/**"))
	if !s.Hold(cand(loc("config/a.env", 1), loc("src/b.go", 1))) {
		t.Error("covered first location not held")
	}
	if s.Hold(cand(loc("src/b.go", 1), loc("config/a.env", 1))) {
		t.Error("uncovered first location held")
	}
	if s.Hold(cand()) {
		t.Error("no locations held")
	}
	if !s.Hold(withAllows(cand(loc("src/b.go", 1)), candidate.LocationAllow{Location: loc("src/b.go", 1), Bare: true})) {
		t.Error("inline-allowed first location not held")
	}
	// An id-form marker on the first location may name the final id (unknown yet):
	// hold, even though it does not cover the first-sight id.
	idForm := withAllows(cand(loc("src/b.go", 1), loc("src/c.go", 1)), candidate.LocationAllow{Location: loc("src/b.go", 1), IDs: []string{idB}})
	if !s.Hold(idForm) {
		t.Error("id-form marker on the first location not held")
	}
	s.Suppress(&idForm)
	if idForm.Finding.Suppressed {
		t.Error("id-form marker naming another id suppressed the finding")
	}
	idFormElsewhere := withAllows(cand(loc("src/b.go", 1)), candidate.LocationAllow{Location: loc("src/c.go", 1), IDs: []string{idB}})
	if s.Hold(idFormElsewhere) {
		t.Error("id-form marker on another location held")
	}
	s = newRules(t, false, rule(model.IgnorePath, "config/**"), rule(model.IgnoreID, idA))
	if s.Hold(cand(loc("config/a.env", 1))) {
		t.Error("id rule decides at once, must not hold")
	}
}

func TestInvalidRules(t *testing.T) {
	for _, r := range []model.IgnoreRule{
		{Kind: "nope", Pattern: "x", Scope: model.IgnoreScopeProject},
		{Kind: model.IgnoreID, Pattern: "th_xyz", Scope: model.IgnoreScopeProject},
		{Kind: model.IgnorePath, Pattern: "a/[", Scope: model.IgnoreScopeProject},
		{Kind: model.IgnorePath, Pattern: "x", Scope: ""},
		{Kind: model.IgnoreLoc, Pattern: "x", Scope: model.IgnoreScopeProject},
	} {
		if _, err := New(Options{Rules: []model.IgnoreRule{rule(model.IgnoreID, idA), r}}); !errors.Is(err, ErrInvalidRule) {
			t.Errorf("New(%+v) err = %v", r, err)
		}
	}
}

func TestCompare(t *testing.T) {
	base := &model.Baseline{SchemaVersion: 1, Findings: []model.BaselineFinding{{ID: idA}}}
	for _, tc := range []struct {
		name       string
		baseline   *model.Baseline
		id         string
		suppressed bool
		want       *bool
	}{
		{"baselined", base, idA, false, ptr(false)},
		{"new", base, idB, false, ptr(true)},
		{"suppressed stays absent", base, idA, true, nil},
		{"no baseline", nil, idA, false, nil},
		{"empty baseline", &model.Baseline{SchemaVersion: 1}, idA, false, ptr(true)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, err := New(Options{Baseline: tc.baseline})
			if err != nil {
				t.Fatal(err)
			}
			before := ownership.Full()
			before.ID, before.Suppressed, before.NewVsBaseline = tc.id, tc.suppressed, nil
			f := before
			s.Compare(&f)
			if (f.NewVsBaseline == nil) != (tc.want == nil) || (tc.want != nil && *f.NewVsBaseline != *tc.want) {
				t.Errorf("NewVsBaseline = %v, want %v", f.NewVsBaseline, tc.want)
			}
			if changed := ownership.Changed(before, f, ownership.Baseline); len(changed) != 0 {
				t.Errorf("Compare changed fields it does not own: %v", changed)
			}
			// The decision is never changed by the baseline.
			c := cand(loc("src/b.go", 1))
			c.Finding.ID = tc.id
			s.Suppress(&c)
			if c.Finding.Suppressed {
				t.Error("a baseline suppressed a finding")
			}
		})
	}
}

func TestInvalidBaseline(t *testing.T) {
	for _, b := range []*model.Baseline{
		{SchemaVersion: 2},
		{SchemaVersion: 1, Findings: []model.BaselineFinding{{ID: idA}, {ID: "th_0123"}}},
	} {
		if _, err := New(Options{Baseline: b}); !errors.Is(err, ErrInvalidBaseline) {
			t.Errorf("err = %v", err)
		}
	}
}

func ptr[T any](v T) *T { return &v }

// TestNoInlineAllow: with NoInlineAllow, inline markers (bare or id form) neither
// suppress nor hold a finding, while ignore rules and the test marker still apply.
func TestNoInlineAllow(t *testing.T) {
	srcB := loc("src/b.go", 1)
	s, err := New(Options{NoInlineAllow: true, Rules: []model.IgnoreRule{rule(model.IgnorePath, "config/**")}})
	if err != nil {
		t.Fatal(err)
	}
	bare := withAllows(cand(srcB), candidate.LocationAllow{Location: srcB, Bare: true})
	idForm := withAllows(cand(srcB), candidate.LocationAllow{Location: srcB, IDs: []string{idA}})
	for name, c := range map[string]candidate.Candidate{"bare": bare, "id form": idForm} {
		if s.Hold(c) {
			t.Errorf("%s: held", name)
		}
		s.Suppress(&c)
		if c.Finding.Suppressed {
			t.Errorf("%s: suppressed (%s)", name, c.Finding.SuppressionReason)
		}
	}
	path := cand(loc("config/a.env", 1))
	s.Suppress(&path)
	if path.Finding.SuppressionReason != model.ReasonIgnorePath {
		t.Errorf("path rule reason %q", path.Finding.SuppressionReason)
	}
	marked := cand(srcB)
	marked.Ctx.TestMarker = true
	s.Suppress(&marked)
	if marked.Finding.SuppressionReason != model.ReasonTestMarker {
		t.Errorf("test marker reason %q", marked.Finding.SuppressionReason)
	}
}
