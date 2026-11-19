package engine

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/aiagentpro/tokenhound/internal/detect"
	"github.com/aiagentpro/tokenhound/pkg/model"
)

func pathRule(glob string) model.IgnoreRule {
	return model.IgnoreRule{Kind: model.IgnorePath, Pattern: glob, Scope: model.IgnoreScopeProject}
}

// TestIgnoredKeyNeverVerified: a live key seen only under an ignored path is
// suppressed (ignore_path), not verified (no request reaches the verifier), sorted
// last and left out of the grade; the same key also present in an unignored file
// stays active, is verified and lists both locations.
func TestIgnoredKeyNeverVerified(t *testing.T) {
	for _, workers := range []int{1, 4} {
		var calls atomic.Int32
		cfg := liveConfig(t, &calls, func(*http.Request) int { return 200 })
		ignored, mixed := genKey(t, "openai", 31), genKey(t, "openai", 32)
		dir := writeTree(t, map[string]string{
			"config/a.env": "OPENAI_API_KEY=" + ignored + "\nOTHER=" + mixed + "\n",
			"config/c.env": "OPENAI_API_KEY=" + ignored + "\n",
			"src/b.go":     "var k = \"" + mixed + "\"\n",
		})
		cfg.Workers = workers
		cfg.Ignore = []model.IgnoreRule{pathRule("config/**")}
		cfg.Sources = []SourceSpec{{Adapter: SourceFS, Path: dir}}
		rep, _ := run(t, cfg)
		validate(t, rep)
		if len(rep.Findings) != 2 {
			t.Fatalf("%d findings", len(rep.Findings))
		}
		active, sup := rep.Findings[0], rep.Findings[1]
		if sup.ID != detect.Fingerprint("openai", ignored) || !sup.Suppressed || sup.SuppressionReason != model.ReasonIgnorePath ||
			sup.Status != model.StatusNotVerified || sup.StatusReason != "suppressed" || sup.DollarsAtRiskPerDay != nil || len(sup.Locations) != 2 {
			t.Errorf("workers %d: suppressed finding = %+v", workers, sup)
		}
		if active.ID != detect.Fingerprint("openai", mixed) || active.Suppressed || active.Status != model.StatusLive ||
			!slices.Equal(pathsOf(active), []string{"config/a.env", "src/b.go"}) {
			t.Errorf("workers %d: active finding = %+v", workers, active)
		}
		if got := calls.Load(); got != 1 {
			t.Errorf("workers %d: %d verify calls, want 1 (the ignored key is never verified)", workers, got)
		}
		// F comes from the active live key alone (28800 a day over the threshold).
		if rep.Grade != model.GradeF {
			t.Errorf("workers %d: grade %s", workers, rep.Grade)
		}
	}
}

func pathsOf(f model.Finding) []string {
	var out []string
	for _, l := range f.Locations {
		out = append(out, l.Path)
	}
	return out
}

// TestHeldThenCoveredByInline: a key under an ignored path and in a file with an
// inline allow marker is suppressed with the first reason in enum order.
func TestHeldThenCoveredByInline(t *testing.T) {
	var calls atomic.Int32
	cfg := liveConfig(t, &calls, func(*http.Request) int { return 200 })
	k := genKey(t, "openai", 33)
	dir := writeTree(t, map[string]string{
		"config/a.env": "OPENAI_API_KEY=" + k + "\n",
		"src/b.py":     "# tokenhound:allow\nK = \"" + k + "\"\n",
		"src/c.py":     "K = \"" + k + "\"  # tokenhound:allow\n",
	})
	cfg.Ignore = []model.IgnoreRule{pathRule("config/**")}
	cfg.Sources = []SourceSpec{{Adapter: SourceFS, Path: dir}}
	rep, _ := run(t, cfg)
	if len(rep.Findings) != 1 || !rep.Findings[0].Suppressed || rep.Findings[0].SuppressionReason != model.ReasonIgnorePath || calls.Load() != 0 ||
		rep.Grade != model.GradeA {
		t.Fatalf("findings %+v, %d calls", rep.Findings, calls.Load())
	}
	// Inline markers alone.
	dir = writeTree(t, map[string]string{"src/b.py": "# tokenhound:allow\nK = \"" + k + "\"\n"})
	cfg.Ignore = nil
	cfg.Sources = []SourceSpec{{Adapter: SourceFS, Path: dir}}
	rep, _ = run(t, cfg)
	if len(rep.Findings) != 1 || rep.Findings[0].SuppressionReason != model.ReasonInlineAllow || calls.Load() != 0 {
		t.Fatalf("inline: findings %+v, %d calls", rep.Findings, calls.Load())
	}
}

// TestRecheckFinalDetector: a better winner found on a later sighting changes the
// detector and id after the finding streamed on; rules naming the final detector or
// id still suppress it, through verify's suppressed path.
func TestRecheckFinalDetector(t *testing.T) {
	reg := loadRegistry(t, map[string]string{"acme.yaml": acmeYAML, "zeta.yaml": zetaYAML})
	raw := "acme_" + strings.Repeat("0123456789abcdef", 2)
	tree := fstest.MapFS{"a.txt": {Data: []byte("token: " + raw)}, "b.txt": {Data: []byte("zeta: " + raw)}}
	for _, r := range []model.IgnoreRule{
		{Kind: model.IgnoreDetector, Pattern: "zeta.any", Scope: model.IgnoreScopeProject},
		{Kind: model.IgnoreID, Pattern: detect.Fingerprint("zeta", raw), Scope: model.IgnoreScopeProject},
		{Kind: model.IgnoreID, Pattern: detect.Fingerprint("acme", raw), Scope: model.IgnoreScopeProject},
	} {
		rep, _ := run(t, Config{Registry: reg, Workers: 1, Ignore: []model.IgnoreRule{r},
			Sources: []SourceSpec{{Adapter: SourceFS, Path: "tree", FS: tree}}})
		validate(t, rep)
		if len(rep.Findings) != 1 {
			t.Fatalf("%d findings", len(rep.Findings))
		}
		f := rep.Findings[0]
		want := model.ReasonIgnoreID
		if r.Kind == model.IgnoreDetector {
			want = model.ReasonIgnoreDetector
		}
		if f.Detector != "zeta.any" || !f.Suppressed || f.SuppressionReason != want || f.StatusReason != "suppressed" || rep.Grade != model.GradeA {
			t.Errorf("rule %+v: finding %s suppressed %v %q %q grade %s", r, f.Detector, f.Suppressed, f.SuppressionReason, f.StatusReason, rep.Grade)
		}
	}
}

// TestHeldDroppedOnTimeout: a held candidate waits for the end of detection; when
// the scan times out first it is dropped like any candidate a stop drops, and its
// source gets a timeout warning. An unheld key from another source is kept.
func TestHeldDroppedOnTimeout(t *testing.T) {
	keyA, keyB := genKey(t, "openai", 35), genKey(t, "anthropic", 35)
	b := &blockSource{data: keyA, release: make(chan struct{})}
	t.Cleanup(func() { close(b.release) })
	blockMu.Lock()
	blockNext = b
	blockMu.Unlock()
	r, err := Start(context.Background(), Config{
		Sources: []SourceSpec{{Adapter: "test-block"}, stdinSpec("-", keyB)},
		Timeout: 300 * time.Millisecond, IncludeTestKeys: true,
		Ignore: []model.IgnoreRule{pathRule("blocked")},
	})
	if err != nil {
		t.Fatal(err)
	}
	rep := r.Wait()
	validate(t, rep)
	if len(rep.Findings) != 1 || rep.Findings[0].Provider != "anthropic" {
		t.Errorf("findings = %+v", rep.Findings)
	}
	if len(rep.Warnings) != 1 || rep.Warnings[0].Code != model.CodeTimeout || rep.Warnings[0].Location != "blocked-source" {
		t.Errorf("warnings = %v", rep.Warnings)
	}
}

func TestInvalidIgnoreRule(t *testing.T) {
	_, err := Start(context.Background(), Config{
		Ignore:  []model.IgnoreRule{{Kind: model.IgnoreID, Pattern: "th_bad", Scope: model.IgnoreScopeProject}},
		Sources: []SourceSpec{stdinSpec("-", "")},
	})
	if !errors.Is(err, ErrIgnoreRule) {
		t.Errorf("err = %v", err)
	}
}

// TestMachineIgnoreScope: user-tier machine rules match machine locations only, and
// project rules never match them.
func TestMachineIgnoreScope(t *testing.T) {
	skipUnlessUnix(t)
	home, _ := expandSurfaceTree(t, "home")
	rep, _ := run(t, Config{Sources: []SourceSpec{machineSpec(home)}, IncludeTestKeys: true, Ignore: []model.IgnoreRule{
		{Kind: model.IgnorePath, Pattern: "~/.claude/**", Scope: model.IgnoreScopeMachine},
		pathRule("**"),
	}})
	validate(t, rep)
	var sup, active int
	for _, f := range rep.Findings {
		under := len(f.Locations) > 0
		for _, l := range f.Locations {
			under = under && strings.HasPrefix(l.Path, "~/.claude/")
		}
		if f.Suppressed != under || (under && f.SuppressionReason != model.ReasonIgnorePath) {
			t.Errorf("finding %s at %v: suppressed %v %q", f.Provider, pathsOf(f), f.Suppressed, f.SuppressionReason)
		}
		if f.Suppressed {
			sup++
		} else {
			active++
		}
	}
	if sup == 0 || active == 0 {
		t.Errorf("suppressed %d active %d, want both", sup, active)
	}
}
