//go:build !benchmark

// A benchmark build (-tags benchmark) has no real verify transport, so these tests
// of it run in default builds only.

package engine

import (
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/aiagentpro/tokenhound/internal/netx"
	"github.com/aiagentpro/tokenhound/internal/netx/netxtest"
	"github.com/aiagentpro/tokenhound/pkg/model"
)

// liveConfig returns a Config that verifies through a TLS server answering for
// api.openai.com and api.anthropic.com with the given status per path.
func liveConfig(t *testing.T, calls *atomic.Int32, statusFor func(r *http.Request) int) Config {
	t.Helper()
	ca := netxtest.NewCA(t)
	srv := netxtest.NewTLSServer(t, ca, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("openai-organization", "org-x")
		w.WriteHeader(statusFor(r))
	}), "api.openai.com", "api.anthropic.com")
	addr := srv.Listener.Addr().String()
	return Config{
		IncludeTestKeys: true, Deterministic: true, VerifyEnabled: true,
		Network: netx.Config{CABundle: ca.PEM(), DialAddrs: map[string]string{
			"api.openai.com:443": addr, "api.anthropic.com:443": addr,
		}},
	}
}

func TestLiveVerifyThroughEngine(t *testing.T) {
	var calls atomic.Int32
	// openai (bearer) is live, anthropic (x-api-key) is dead.
	cfg := liveConfig(t, &calls, func(r *http.Request) int {
		if r.Header.Get("X-Api-Key") != "" {
			return 401
		}
		return 200
	})
	oai, ant := genKey(t, "openai", 1), genKey(t, "anthropic", 1)
	dir := writeTree(t, map[string]string{
		"a.env": "OPENAI_API_KEY=" + oai + "\n",
		"b.env": "ANTHROPIC_API_KEY=" + ant + "\n",
		"c.env": "CEREBRAS=" + genKey(t, "cerebras", 1) + "\n",
	})
	cfg.Sources = []SourceSpec{{Adapter: SourceFS, Path: dir}}
	rep, events := run(t, cfg)
	validate(t, rep)
	byProvider := map[string]model.Finding{}
	for _, f := range rep.Findings {
		byProvider[f.Provider] = f
	}
	if f := byProvider["openai"]; f.Status != model.StatusLive || !f.Verified {
		t.Errorf("openai: %s %q", f.Status, f.StatusReason)
	}
	if f := byProvider["anthropic"]; f.Status != model.StatusDead || !f.Verified {
		t.Errorf("anthropic: %s %q", f.Status, f.StatusReason)
	}
	if f := byProvider["cerebras"]; f.Status != model.StatusNotVerified || f.StatusReason != "no_verify_spec" {
		t.Errorf("cerebras: %s %q", f.Status, f.StatusReason)
	}
	if got := calls.Load(); got != 2 {
		t.Errorf("%d verify calls, want 2 (cerebras has no spec)", got)
	}
	// Enrich prices each class: live from the default tier (assumed), dead at 0,
	// unverified as potential only.
	if f := byProvider["openai"]; f.DollarsAtRiskPerDay == nil || *f.DollarsAtRiskPerDay != 28800 ||
		f.PotentialDollarsAtRiskPerDay != nil || f.DollarsMethod == nil || !f.DollarsMethod.Assumed || f.Org != "org-x" {
		t.Errorf("openai dollars = %v method = %+v", f.DollarsAtRiskPerDay, f.DollarsMethod)
	}
	if f := byProvider["anthropic"]; f.DollarsAtRiskPerDay == nil || *f.DollarsAtRiskPerDay != 0 || f.PotentialDollarsAtRiskPerDay != nil {
		t.Errorf("anthropic dollars = %v potential = %v", f.DollarsAtRiskPerDay, f.PotentialDollarsAtRiskPerDay)
	}
	if f := byProvider["cerebras"]; f.DollarsAtRiskPerDay != nil || f.PotentialDollarsAtRiskPerDay == nil {
		t.Errorf("cerebras dollars = %v potential = %v", f.DollarsAtRiskPerDay, f.PotentialDollarsAtRiskPerDay)
	}
	// status-updated is emitted once per verified finding, never for a skip, and
	// carries the redacted key only.
	updated := map[string]model.Event{}
	for _, e := range events {
		if e.Kind == model.EventStatusUpdated {
			updated[e.Provider] = e
		}
	}
	if len(updated) != 2 || updated["cerebras"].ID != "" {
		t.Errorf("status-updated events = %+v", updated)
	}
	for _, e := range updated {
		if e.Redacted == "" || strings.Contains(e.Redacted, oai) || strings.Contains(e.Redacted, ant) || e.Location != nil {
			t.Errorf("event %+v", e)
		}
	}
	// Providers carry the verify method for those with a verify block only.
	p := rep.Providers["openai"]
	if p.VerifyHost != "api.openai.com" || p.VerifyNote != "read-only GET call to api.openai.com (models)" {
		t.Errorf("openai provider info = %+v", p)
	}
	if c := rep.Providers["cerebras"]; c.VerifyHost != "" || c.VerifyNote != "" {
		t.Errorf("cerebras provider info = %+v", c)
	}
}

func TestVerifyOffMakesNoDials(t *testing.T) {
	var calls atomic.Int32
	cfg := liveConfig(t, &calls, func(*http.Request) int { return 200 })
	cfg.VerifyEnabled = false
	dir := writeTree(t, map[string]string{"a.env": "OPENAI_API_KEY=" + genKey(t, "openai", 2) + "\n"})
	cfg.Sources = []SourceSpec{{Adapter: SourceFS, Path: dir}}
	before := netx.Dials()
	rep, events := run(t, cfg)
	if len(rep.Findings) != 1 {
		t.Fatalf("%d findings", len(rep.Findings))
	}
	if f := rep.Findings[0]; f.Status != model.StatusNotVerified || f.StatusReason != "verification_off" {
		t.Errorf("finding %s %q", f.Status, f.StatusReason)
	}
	if netx.Dials() != before || calls.Load() != 0 {
		t.Errorf("verification off dialled %d times, %d calls", netx.Dials()-before, calls.Load())
	}
	for _, e := range events {
		if e.Kind == model.EventStatusUpdated {
			t.Errorf("unexpected %+v", e)
		}
	}
}

func TestSuppressedFindingNotVerified(t *testing.T) {
	var calls atomic.Int32
	cfg := liveConfig(t, &calls, func(*http.Request) int { return 200 })
	cfg.IncludeTestKeys = false // test keys are suppressed
	dir := writeTree(t, map[string]string{"a.env": "OPENAI_API_KEY=" + genKey(t, "openai", 3) + "\n"})
	cfg.Sources = []SourceSpec{{Adapter: SourceFS, Path: dir}}
	rep, _ := run(t, cfg)
	if len(rep.Findings) != 1 || rep.Findings[0].StatusReason != "suppressed" || calls.Load() != 0 {
		t.Errorf("findings %+v calls %d", rep.Findings, calls.Load())
	}
}

func TestVerifyAdapterDefaults(t *testing.T) {
	r := &Run{cfg: Config{}}
	if r.verifyDefault() != "off" {
		t.Errorf("zero config selects %q", r.verifyDefault())
	}
	r.cfg.VerifyEnabled = true
	if r.verifyDefault() != "live" {
		t.Errorf("enabled selects %q", r.verifyDefault())
	}
}

func TestGradeThresholdAndMeta(t *testing.T) {
	var calls atomic.Int32
	live := func(thr float64) *model.Report {
		cfg := liveConfig(t, &calls, func(*http.Request) int { return 200 })
		dir := writeTree(t, map[string]string{"a.env": "OPENAI_API_KEY=" + genKey(t, "openai", 1) + "\n"})
		cfg.Sources = []SourceSpec{{Adapter: SourceFS, Path: dir}}
		cfg.GradeFThresholdUSDPerDay = thr
		rep, _ := run(t, cfg)
		validate(t, rep)
		return rep
	}
	high := live(1e9)
	if high.Grade != model.GradeD || len(high.Grades) != 1 || !strings.HasPrefix(high.Grades[0].Reasons[0], "live_key: ") {
		t.Errorf("threshold 1e9: grade %s, grades %+v", high.Grade, high.Grades)
	}
	low := live(0.01)
	if low.Grade != model.GradeF || !strings.HasPrefix(low.GradeReasons[0], "live_over_threshold: ") {
		t.Errorf("threshold 0.01: grade %s, reasons %q", low.Grade, low.GradeReasons)
	}
	if m := low.Meta; m.Verification != model.VerificationOn || m.HistoryScanned || m.CommitsScanned != 0 {
		t.Errorf("meta = %+v", m)
	}

	off, _ := run(t, Config{
		Deterministic: true, IncludeTestKeys: true,
		Sources: []SourceSpec{stdinSpec("-", "OPENAI_API_KEY="+genKey(t, "openai", 2)+"\n")},
	})
	if off.Meta.Verification != model.VerificationOff || off.Meta.HistoryScanned || off.Meta.CommitsScanned != 0 {
		t.Errorf("offline meta = %+v", off.Meta)
	}
	if off.Grade != model.GradeC && off.Grade != model.GradeB {
		t.Errorf("offline grade = %s", off.Grade)
	}
}

func TestProgress(t *testing.T) {
	r, err := Start(t.Context(), Config{Deterministic: true, Sources: []SourceSpec{stdinSpec("-", "x")}})
	if err != nil {
		t.Fatal(err)
	}
	r.Wait()
	if files, commits := r.Progress(); files != 1 || commits != 0 {
		t.Errorf("Progress = %d, %d", files, commits)
	}
}
