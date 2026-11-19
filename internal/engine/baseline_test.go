package engine

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"

	"github.com/aiagentpro/tokenhound/internal/detect"
	"github.com/aiagentpro/tokenhound/pkg/model"
)

func baselineOf(ids ...string) *model.Baseline {
	b := &model.Baseline{SchemaVersion: model.BaselineSchemaVersion, Findings: []model.BaselineFinding{}}
	for _, id := range ids {
		b.Findings = append(b.Findings, model.BaselineFinding{ID: id, Provider: "p", Detector: "d", Redacted: "r"})
	}
	return b
}

// TestBaselineCompare: with a baseline, unsuppressed findings get new_vs_baseline
// (false for a baselined id, true otherwise) and are still verified and graded;
// suppressed ones and runs without a baseline leave it absent.
func TestBaselineCompare(t *testing.T) {
	var calls atomic.Int32
	old, fresh, ignored := genKey(t, "openai", 80), genKey(t, "openai", 81), genKey(t, "openai", 82)
	dir := writeTree(t, map[string]string{
		"a.env":        "OPENAI_API_KEY=" + old + "\n",
		"b.env":        "OPENAI_API_KEY=" + fresh + "\n",
		"config/c.env": "OPENAI_API_KEY=" + ignored + "\n",
	})
	oldID, freshID, ignoredID := detect.Fingerprint("openai", old), detect.Fingerprint("openai", fresh), detect.Fingerprint("openai", ignored)
	for _, withBaseline := range []bool{true, false} {
		cfg := liveConfig(t, &calls, func(*http.Request) int { return 200 })
		cfg.Sources = []SourceSpec{{Adapter: SourceFS, Path: dir}}
		cfg.Ignore = []model.IgnoreRule{pathRule("config/**")}
		if withBaseline {
			cfg.Baseline = baselineOf(oldID, ignoredID)
		}
		rep, _ := run(t, cfg)
		validate(t, rep)
		got := map[string]*bool{}
		for _, f := range rep.Findings {
			got[f.ID] = f.NewVsBaseline
			if !f.Suppressed && (f.Status != model.StatusLive || !f.Verified) {
				t.Errorf("baseline %v: %s not verified: %s", withBaseline, f.ID, f.Status)
			}
		}
		if rep.Grade != model.GradeF {
			t.Errorf("baseline %v: grade %s, baselined keys must still be graded", withBaseline, rep.Grade)
		}
		if got[ignoredID] != nil {
			t.Errorf("baseline %v: suppressed finding has new_vs_baseline", withBaseline)
		}
		if !withBaseline {
			if got[oldID] != nil || got[freshID] != nil {
				t.Error("new_vs_baseline set without a baseline")
			}
			continue
		}
		if got[oldID] == nil || *got[oldID] || got[freshID] == nil || !*got[freshID] {
			t.Errorf("old %v fresh %v", got[oldID], got[freshID])
		}
	}
}

// TestBaselineFinalID: the comparison uses the final id after the winner overlay,
// not the first-sight id, so it matches the ids the baseline verb writes.
func TestBaselineFinalID(t *testing.T) {
	reg := loadRegistry(t, map[string]string{"acme.yaml": acmeYAML, "zeta.yaml": zetaYAML})
	raw := "acme_" + strings.Repeat("0123456789abcdef", 2)
	tree := fstest.MapFS{"a.txt": {Data: []byte("token: " + raw)}, "b.txt": {Data: []byte("zeta: " + raw)}}
	final, first := detect.Fingerprint("zeta", raw), detect.Fingerprint("acme", raw)
	for id, wantNew := range map[string]bool{final: false, first: true} {
		rep, _ := run(t, Config{Registry: reg, Workers: 1, Baseline: baselineOf(id),
			Sources: []SourceSpec{{Adapter: SourceFS, Path: "tree", FS: tree}}})
		validate(t, rep)
		f := rep.Findings[0]
		if f.ID != final || f.NewVsBaseline == nil || *f.NewVsBaseline != wantNew {
			t.Errorf("baseline %s: finding %s new_vs_baseline %v, want %v", id, f.ID, f.NewVsBaseline, wantNew)
		}
	}
}

func TestInvalidBaseline(t *testing.T) {
	for _, b := range []*model.Baseline{
		{SchemaVersion: 2},
		baselineOf("th_bad"),
	} {
		_, err := Start(context.Background(), Config{Baseline: b, Sources: []SourceSpec{stdinSpec("-", "")}})
		if !errors.Is(err, ErrBaseline) {
			t.Errorf("err = %v", err)
		}
	}
}
