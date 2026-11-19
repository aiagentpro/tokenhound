//go:build !benchmark

// A benchmark build (-tags benchmark) has no real verify transport, so these tests
// of it run in default builds only.

package api_test

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/aiagentpro/tokenhound/internal/netx"
	"github.com/aiagentpro/tokenhound/internal/netx/netxtest"
	"github.com/aiagentpro/tokenhound/internal/registry"
	"github.com/aiagentpro/tokenhound/pkg/tokenhound"
	"github.com/aiagentpro/tokenhound/tools/testkeys/keygen"
)

// verifyScan scans a dir holding one OpenAI test key through a TLS server posing as
// api.openai.com, reached via the netxtest proxy (public Options only).
func verifyScan(t *testing.T, handler http.HandlerFunc, mod func(*tokenhound.Options)) (*tokenhound.Report, uint64) {
	t.Helper()
	reg, _, err := registry.Default()
	if err != nil {
		t.Fatal(err)
	}
	key, err := keygen.Key(reg, "openai", 21)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte("OPENAI_API_KEY="+key+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	ca := netxtest.NewCA(t)
	srv := netxtest.NewTLSServer(t, ca, handler, "api.openai.com")
	proxy := netxtest.NewProxy(t, map[string]string{"api.openai.com:443": srv.Listener.Addr().String()}, "")
	opts := tokenhound.Options{
		Sources:         []tokenhound.Source{tokenhound.Path(dir)},
		IncludeTestKeys: true, Deterministic: true,
		Network: tokenhound.NetworkOptions{HTTPSProxy: proxy.URL("", ""), CABundle: ca.PEM()},
	}
	if mod != nil {
		mod(&opts)
	}
	before := netx.Dials()
	res, err := tokenhound.Scan(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	return res.Wait(), netx.Dials() - before
}

func TestScanVerifiesLive(t *testing.T) {
	rep, dials := verifyScan(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("openai-organization", "org-pub")
	}, nil)
	if len(rep.Findings) != 1 {
		t.Fatalf("%d findings", len(rep.Findings))
	}
	f := rep.Findings[0]
	if f.Status != tokenhound.StatusLive || !f.Verified || f.VerifyEvidence == nil || f.VerifyEvidence.Org != "org-pub" {
		t.Errorf("finding %s %q %+v", f.Status, f.StatusReason, f.VerifyEvidence)
	}
	if dials == 0 {
		t.Error("no dial")
	}
	if p := rep.Providers["openai"]; p.VerifyHost != "api.openai.com" || p.VerifyNote == "" {
		t.Errorf("provider info %+v", p)
	}
}

func TestScanVerifyOptionsAreConsumed(t *testing.T) {
	rep, _ := verifyScan(t, func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
		}
	}, func(o *tokenhound.Options) {
		o.Verify.Timeout = 150 * time.Millisecond
		o.Verify.MaxConcurrency = 1
		o.Network.AllowHosts = []string{"extra.example.com", "not a host"}
	})
	if f := rep.Findings[0]; f.Status != tokenhound.StatusUnknown || f.StatusReason != "timeout" {
		t.Errorf("finding %s %q", f.Status, f.StatusReason)
	}
}

func TestScanVerifyDisabledMakesZeroDials(t *testing.T) {
	rep, dials := verifyScan(t, func(http.ResponseWriter, *http.Request) {
		t.Error("server called with verification disabled")
	}, func(o *tokenhound.Options) { o.Verify.Disabled = true })
	if f := rep.Findings[0]; f.Status != tokenhound.StatusNotVerified || f.StatusReason != "verification_off" {
		t.Errorf("finding %s %q", f.Status, f.StatusReason)
	}
	if dials != 0 {
		t.Errorf("%d dials", dials)
	}
}
