package engine

import (
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aiagentpro/tokenhound/internal/netx"
	"github.com/aiagentpro/tokenhound/internal/netx/netxtest"
	"github.com/aiagentpro/tokenhound/pkg/model"
)

// TestProviderEnvVar: providers carry the registry's first env_vars entry.
func TestProviderEnvVar(t *testing.T) {
	dir := writeTree(t, map[string]string{"a.env": "K=" + genKey(t, "openai", 3) + "\n"})
	rep, _ := run(t, Config{IncludeTestKeys: true, Deterministic: true, Sources: []SourceSpec{{Adapter: SourceFS, Path: dir}}})
	validate(t, rep)
	if got := rep.Providers["openai"].EnvVar; got != "OPENAI_API_KEY" {
		t.Errorf("openai env_var = %q", got)
	}
}

// TestStreamTargetIDAndNoInlineAllow: a stream source with a TargetID reports that
// target, and NoInlineAllow keeps an inline-allowed key unsuppressed.
func TestStreamTargetIDAndNoInlineAllow(t *testing.T) {
	content := "export K=" + genKey(t, "openai", 3) + " # tokenhound:allow\n"
	for _, noInline := range []bool{false, true} {
		rep, _ := run(t, Config{
			IncludeTestKeys: true, Deterministic: true, NoInlineAllow: noInline,
			Sources: []SourceSpec{{Adapter: SourceStdin, Name: "hook", TargetID: "hook:claude-code", Reader: strings.NewReader(content)}},
		})
		validate(t, rep)
		if len(rep.Findings) != 1 {
			t.Fatalf("noInline=%v: %d findings", noInline, len(rep.Findings))
		}
		f := rep.Findings[0]
		if f.Suppressed == noInline {
			t.Errorf("noInline=%v: suppressed=%v (%s)", noInline, f.Suppressed, f.SuppressionReason)
		}
		if tg := f.Locations[0].Target; tg.Kind != model.TargetStdin || tg.ID != "hook:claude-code" {
			t.Errorf("target %+v", tg)
		}
	}
}

// TestVerifyDeadline: a verify endpoint that never answers gives unknown / deadline
// at the deadline, and the scan returns soon after it.
func TestVerifyDeadline(t *testing.T) {
	needsRealTransport(t)
	release := make(chan struct{})
	defer close(release)
	var calls atomic.Int32
	ca := netxtest.NewCA(t)
	srv := netxtest.NewTLSServer(t, ca, http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}), "api.openai.com")
	cfg := Config{
		IncludeTestKeys: true, Deterministic: true, VerifyEnabled: true,
		VerifyDeadline: 400 * time.Millisecond, VerifyTimeout: 30 * time.Second,
		Network: netx.Config{CABundle: ca.PEM(), DialAddrs: map[string]string{"api.openai.com:443": srv.Listener.Addr().String()}},
		Sources: []SourceSpec{{Adapter: SourceStdin, Reader: strings.NewReader("K=" + genKey(t, "openai", 3) + "\n")}},
	}
	start := time.Now()
	rep, _ := run(t, cfg)
	if el := time.Since(start); el > 3*time.Second {
		t.Errorf("scan took %v", el)
	}
	if len(rep.Findings) != 1 {
		t.Fatalf("%d findings", len(rep.Findings))
	}
	if f := rep.Findings[0]; f.Status != model.StatusUnknown || f.StatusReason != "deadline" {
		t.Errorf("finding %s %q, want unknown deadline", f.Status, f.StatusReason)
	}
	for _, w := range rep.Warnings {
		if w.Code == model.CodeTimeout {
			t.Errorf("deadline produced a timeout warning: %+v", w)
		}
	}
}
