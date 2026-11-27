//go:build !benchmark

// A benchmark build (-tags benchmark) has no real verify transport, so these tests
// of it run in default builds only.

package verify

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aiagentpro/tokenhound/internal/candidate"
	"github.com/aiagentpro/tokenhound/internal/netx"
	"github.com/aiagentpro/tokenhound/internal/netx/netxtest"
	"github.com/aiagentpro/tokenhound/internal/registry"
	"github.com/aiagentpro/tokenhound/internal/secret"
	"github.com/aiagentpro/tokenhound/pkg/model"
)

func openaiCand(t *testing.T, reg *registry.Registry) candidate.Candidate {
	t.Helper()
	return candidateFor(t, reg, "openai.project-key", 1)
}

func TestLiveOpenAIMatrix(t *testing.T) {
	reg := embeddedReg(t)
	type row struct {
		name     string
		handler  http.HandlerFunc
		mod      func(*Options)
		status   model.Status
		reason   string
		verified bool
	}
	rows := []row{
		{"live", status(200, "openai-organization", "org-x"), nil, model.StatusLive, "", true},
		{"dead", status(401), nil, model.StatusDead, "", true},
		{"unexpected", status(500), nil, model.StatusUnknown, ReasonUnexpectedResponse, false},
		{"forbidden is not in dead_when", status(403), nil, model.StatusUnknown, ReasonUnexpectedResponse, false},
		{"redirect", status(302, "Location", "https://evil.example.com/"), nil, model.StatusUnknown, ReasonRedirect, false},
		{"timeout", func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-r.Context().Done():
			case <-time.After(5 * time.Second):
			}
		}, func(o *Options) { o.Timeout = 150 * time.Millisecond }, model.StatusUnknown, ReasonTimeout, false},
	}
	for _, tc := range rows {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t, reg, tc.handler, tc.mod, openaiHost)
			c := openaiCand(t, reg)
			got := h.v.Verify(context.Background(), c)
			if got.Status != tc.status || got.StatusReason != tc.reason || got.Verified != tc.verified {
				t.Fatalf("status %s reason %q verified %v", got.Status, got.StatusReason, got.Verified)
			}
			verifyOwned(t, c.Finding, got)
			reqs := h.rec.Requests()
			if len(reqs) != 1 {
				t.Fatalf("%d requests", len(reqs))
			}
			r := reqs[0]
			if r.Method != http.MethodGet || r.URL.Path != "/v1/models" || r.ContentLength > 0 {
				t.Errorf("request %s %s len %d", r.Method, r.URL.Path, r.ContentLength)
			}
			if !hasKey(r, c.Key.Reveal()) || r.Header.Get("Authorization") != "Bearer "+c.Key.Reveal() {
				t.Error("request does not carry the bearer key")
			}
		})
	}
}

func TestLiveEvidenceFromHeader(t *testing.T) {
	reg := embeddedReg(t)
	h := newHarness(t, reg, status(200, "openai-organization", "org-x"), nil, openaiHost)
	got := h.v.Verify(context.Background(), openaiCand(t, reg))
	if got.VerifyEvidence == nil || got.VerifyEvidence.Org != "org-x" {
		t.Fatalf("evidence = %+v", got.VerifyEvidence)
	}
	// A dead key never carries evidence.
	h = newHarness(t, reg, status(401, "openai-organization", "org-x"), nil, openaiHost)
	if got := h.v.Verify(context.Background(), openaiCand(t, reg)); got.VerifyEvidence != nil {
		t.Errorf("dead evidence = %+v", got.VerifyEvidence)
	}
}

func TestLiveNetworkErrors(t *testing.T) {
	reg := embeddedReg(t)
	t.Run("closed port", func(t *testing.T) {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		addr := ln.Addr().String()
		_ = ln.Close()
		v, err := newLive(Options{Registry: reg, Network: netx.Config{DialAddrs: map[string]string{openaiHost + ":443": addr}}})
		if err != nil {
			t.Fatal(err)
		}
		got := v.Verify(context.Background(), openaiCand(t, reg))
		if got.Status != model.StatusUnknown || got.StatusReason != ReasonNetworkError || got.Verified {
			t.Errorf("got %s %q %v", got.Status, got.StatusReason, got.Verified)
		}
	})
	t.Run("untrusted certificate", func(t *testing.T) {
		ca := netxtest.NewCA(t)
		srv := netxtest.NewTLSServer(t, ca, status(200), openaiHost)
		// The client does not trust the server CA.
		v, err := newLive(Options{Registry: reg, Network: netx.Config{DialAddrs: map[string]string{openaiHost + ":443": srv.Listener.Addr().String()}}})
		if err != nil {
			t.Fatal(err)
		}
		got := v.Verify(context.Background(), openaiCand(t, reg))
		if got.Status != model.StatusUnknown || got.StatusReason != ReasonNetworkError {
			t.Errorf("got %s %q", got.Status, got.StatusReason)
		}
	})
}

func TestLive429ThenOK(t *testing.T) {
	reg := embeddedReg(t)
	var n atomic.Int32
	h := newHarness(t, reg, func(w http.ResponseWriter, r *http.Request) {
		switch n.Add(1) {
		case 1:
			w.Header().Set("Retry-After", "2")
			w.WriteHeader(429)
		case 2:
			w.Header().Set("Retry-After", "120")
			w.WriteHeader(429)
		default:
			w.WriteHeader(200)
		}
	}, nil, openaiHost)
	got := h.v.Verify(context.Background(), openaiCand(t, reg))
	if got.Status != model.StatusLive || !got.Verified {
		t.Fatalf("got %s %q", got.Status, got.StatusReason)
	}
	want := []time.Duration{2 * time.Second, 30 * time.Second}
	if s := h.time.Sleeps(); len(s) != 2 || s[0] != want[0] || s[1] != want[1] {
		t.Errorf("sleeps = %v, want %v (Retry-After honoured, capped at 30s)", s, want)
	}
}

func TestLive429Exponential(t *testing.T) {
	reg := embeddedReg(t)
	var n atomic.Int32
	h := newHarness(t, reg, func(w http.ResponseWriter, r *http.Request) {
		if n.Add(1) <= 3 {
			w.WriteHeader(429)
			return
		}
		w.WriteHeader(401)
	}, nil, openaiHost)
	got := h.v.Verify(context.Background(), openaiCand(t, reg))
	if got.Status != model.StatusDead {
		t.Fatalf("got %s %q", got.Status, got.StatusReason)
	}
	want := []time.Duration{500 * time.Millisecond, time.Second, 2 * time.Second}
	s := h.time.Sleeps()
	if len(s) != len(want) {
		t.Fatalf("sleeps = %v", s)
	}
	for i := range want {
		if s[i] != want[i] {
			t.Errorf("sleep %d = %v, want %v", i, s[i], want[i])
		}
	}
}

func TestLive429Forever(t *testing.T) {
	reg := embeddedReg(t)
	h := newHarness(t, reg, status(429), nil, openaiHost)
	c := openaiCand(t, reg)
	got := h.v.Verify(context.Background(), c)
	if got.Status != model.StatusRateLimited || got.StatusReason != ReasonRateLimited || got.Verified {
		t.Fatalf("got %s %q %v", got.Status, got.StatusReason, got.Verified)
	}
	if n := len(h.rec.Requests()); n != 4 {
		t.Errorf("%d requests, want exactly 4 (1 + 3 retries)", n)
	}
	verifyOwned(t, c.Finding, got)
}

func TestLiveBackoffContextAware(t *testing.T) {
	reg := embeddedReg(t)
	ctx, cancel := context.WithCancel(context.Background())
	h := newHarness(t, reg, status(429), func(o *Options) {
		o.Sleeper = func(ctx context.Context, _ time.Duration) error {
			cancel()
			return ctx.Err()
		}
	}, openaiHost)
	got := h.v.Verify(ctx, openaiCand(t, reg))
	if got.Status != model.StatusUnknown || got.Verified {
		t.Errorf("got %s %q", got.Status, got.StatusReason)
	}
	if n := len(h.rec.Requests()); n != 1 {
		t.Errorf("%d requests after cancel", n)
	}
}

func TestLiveSkips(t *testing.T) {
	reg := embeddedReg(t)
	h := newHarness(t, reg, status(200), nil, openaiHost, "api.cerebras.ai")
	before := netx.Dials()
	check := func(name string, c candidate.Candidate, reason string) {
		t.Helper()
		got := h.v.Verify(context.Background(), c)
		if got.Status != model.StatusNotVerified || got.StatusReason != reason || got.Verified || got.VerifyEvidence != nil {
			t.Errorf("%s: got %s %q verified %v", name, got.Status, got.StatusReason, got.Verified)
		}
		verifyOwned(t, c.Finding, got)
	}
	// Detect-only provider: no verify block.
	cer := candidateFor(t, reg, "cerebras.api-key", 1)
	check("no spec", cer, ReasonNoVerifySpec)
	// The generic detector has no registry entry at all.
	gen := cer
	gen.Finding.Provider, gen.Finding.Detector = model.ProviderGeneric, model.DetectorGenericHighEntropy
	check("generic", gen, ReasonNoVerifySpec)
	// Suppressed beats unpaired beats no spec.
	sup := cer
	sup.Finding.Suppressed, sup.Unpaired = true, true
	check("suppressed", sup, ReasonSuppressed)
	unp := cer
	unp.Unpaired = true
	check("unpaired", unp, ReasonUnpaired)
	oai := openaiCand(t, reg)
	oai.Finding.Suppressed = true
	check("suppressed live provider", oai, ReasonSuppressed)
	oai.Finding.Suppressed, oai.Unpaired = false, true
	check("unpaired live provider", oai, ReasonUnpaired)
	if n := len(h.rec.Requests()); n != 0 {
		t.Errorf("skips made %d requests", n)
	}
	if got := netx.Dials(); got != before {
		t.Errorf("skips dialled %d times", got-before)
	}
}

func TestLiveCacheAndSingleflight(t *testing.T) {
	reg := embeddedReg(t)
	gate := make(chan struct{})
	h := newHarness(t, reg, func(w http.ResponseWriter, r *http.Request) {
		<-gate
		w.WriteHeader(200)
	}, nil, openaiHost)
	c := openaiCand(t, reg)
	var wg sync.WaitGroup
	res := make([]model.Finding, 5)
	for i := range res {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res[i] = h.v.Verify(context.Background(), c)
		}()
	}
	time.Sleep(100 * time.Millisecond)
	close(gate)
	wg.Wait()
	for i, f := range res {
		if f.Status != model.StatusLive || !f.Verified {
			t.Errorf("result %d = %s", i, f.Status)
		}
	}
	// A later call is served from the cache.
	if f := h.v.Verify(context.Background(), c); f.Status != model.StatusLive {
		t.Errorf("cached = %s", f.Status)
	}
	if n := len(h.rec.Requests()); n != 1 {
		t.Errorf("%d requests for one finding id, want 1", n)
	}
	// A different id is a different call.
	other := candidateFor(t, reg, "openai.project-key", 2)
	other.Finding.ID = "th_ffffffffffffffff"
	h.v.Verify(context.Background(), other)
	if n := len(h.rec.Requests()); n != 2 {
		t.Errorf("%d requests after a second id, want 2", n)
	}
}

func TestLiveConcurrencyCap(t *testing.T) {
	reg := embeddedReg(t)
	var cur, peak atomic.Int32
	h := newHarness(t, reg, func(w http.ResponseWriter, r *http.Request) {
		n := cur.Add(1)
		for {
			p := peak.Load()
			if n <= p || peak.CompareAndSwap(p, n) {
				break
			}
		}
		time.Sleep(40 * time.Millisecond)
		cur.Add(-1)
		w.WriteHeader(200)
	}, func(o *Options) { o.MaxConcurrency = 2 }, openaiHost)
	var wg sync.WaitGroup
	for i := range 8 {
		c := candidateFor(t, reg, "openai.project-key", uint64(i+1))
		c.Finding.ID = "th_00000000000000" + string(rune('a'+i)) + "0"
		wg.Add(1)
		go func() {
			defer wg.Done()
			h.v.Verify(context.Background(), c)
		}()
	}
	wg.Wait()
	if p := peak.Load(); p > 2 || p < 1 {
		t.Errorf("peak concurrency %d, want at most 2", p)
	}
	if n := len(h.rec.Requests()); n != 8 {
		t.Errorf("%d requests", n)
	}
}

func TestLivePerProviderRateLimit(t *testing.T) {
	reg := embeddedReg(t)
	h := newHarness(t, reg, status(200), nil, openaiHost)
	start := h.time.Now()
	for i := range 4 {
		c := candidateFor(t, reg, "openai.project-key", uint64(i+1))
		c.Finding.ID = "th_00000000000000" + string(rune('a'+i)) + "0"
		h.v.Verify(context.Background(), c)
	}
	// Burst 2 at 2 per second: calls 3 and 4 each wait half a second.
	s := h.time.Sleeps()
	if len(s) != 2 || s[0] != 500*time.Millisecond || s[1] != 500*time.Millisecond {
		t.Errorf("sleeps = %v", s)
	}
	if el := h.time.Now().Sub(start); el != time.Second {
		t.Errorf("elapsed %v", el)
	}
}

func TestLiveAzureTemplatedHost(t *testing.T) {
	reg := embeddedReg(t)
	h := newHarness(t, reg, status(200), nil, "*.openai.azure.com")
	c := candidateFor(t, reg, "azure-openai.api-key", 1)
	c.Parts[1].Key = secret.New("res")
	got := h.v.Verify(context.Background(), c)
	if got.Status != model.StatusLive || !got.Verified {
		t.Fatalf("got %s %q", got.Status, got.StatusReason)
	}
	reqs := h.rec.Requests()
	if len(reqs) != 1 || reqs[0].Host != "res.openai.azure.com" || reqs[0].URL.Path != "/openai/models" ||
		reqs[0].URL.Query().Get("api-version") == "" || reqs[0].Header.Get("Api-Key") != c.Parts[0].Key.Reveal() {
		t.Errorf("requests = %+v", reqs)
	}
	// A value that is not a label is refused before any call.
	for i, bad := range []string{"RES", "a.b", "res/../x", "", strings.Repeat("a", 64), "res?x=1"} {
		bc := c
		bc.Finding.ID = "th_" + strings.Repeat(string(rune('1'+i)), 16)
		bc.Parts = []candidate.Part{c.Parts[0], {Name: "resource", Key: secret.New(bad)}}
		before := len(h.rec.Requests())
		got := h.v.Verify(context.Background(), bc)
		if got.Status != model.StatusUnknown || got.StatusReason != ReasonUnexpectedResponse || got.Verified {
			t.Errorf("label %q: got %s %q", bad, got.Status, got.StatusReason)
		}
		if len(h.rec.Requests()) != before {
			t.Errorf("label %q made a call", bad)
		}
	}
}

func TestLiveSigV4Request(t *testing.T) {
	reg := embeddedReg(t)
	h := newHarness(t, reg, status(200), nil, "bedrock.us-east-1.amazonaws.com")
	c := candidateFor(t, reg, "aws.access-key-id", 1)
	got := h.v.Verify(context.Background(), c)
	if got.Status != model.StatusLive {
		t.Fatalf("got %s %q", got.Status, got.StatusReason)
	}
	r := h.rec.Requests()[0]
	auth := r.Header.Get("Authorization")
	if !strings.HasPrefix(auth, "AWS4-HMAC-SHA256 Credential="+c.Parts[0].Key.Reveal()+"/20261113/us-east-1/bedrock/aws4_request") ||
		strings.Contains(auth, c.Parts[1].Key.Reveal()) || r.Header.Get("X-Amz-Date") != "20261113T120000Z" {
		t.Errorf("Authorization = %q", auth)
	}
}

func TestLiveBedrockAPIKeyUsesPatternBlock(t *testing.T) {
	reg := embeddedReg(t)
	h := newHarness(t, reg, status(200), nil, "bedrock.us-east-1.amazonaws.com")
	c := candidateFor(t, reg, "aws.bedrock-api-key", 1)
	got := h.v.Verify(context.Background(), c)
	if got.Status != model.StatusLive {
		t.Fatalf("got %s %q", got.Status, got.StatusReason)
	}
	if a := h.rec.Requests()[0].Header.Get("Authorization"); a != "Bearer "+c.Key.Reveal() {
		t.Errorf("Authorization is not the bearer key: %q", a)
	}
}

func TestLiveAnthropicAdminPatternBlock(t *testing.T) {
	reg := embeddedReg(t)
	h := newHarness(t, reg, status(200), nil, "api.anthropic.com")
	c := candidateFor(t, reg, "anthropic.admin-key", 1)
	if got := h.v.Verify(context.Background(), c); got.Status != model.StatusLive {
		t.Fatalf("got %s %q", got.Status, got.StatusReason)
	}
	r := h.rec.Requests()[0]
	if r.URL.Path != "/v1/organizations/me" || r.Header.Get("X-Api-Key") != c.Key.Reveal() || r.Header.Get("Anthropic-Version") == "" {
		t.Errorf("request %s %v", r.URL.Path, r.Header)
	}
	h = newHarness(t, reg, status(200), nil, "api.anthropic.com")
	api := candidateFor(t, reg, "anthropic.api-key", 1)
	h.v.Verify(context.Background(), api)
	if p := h.rec.Requests()[0].URL.Path; p != "/v1/models" {
		t.Errorf("api key path = %s", p)
	}
}

func TestLiveRefusals(t *testing.T) {
	reg := embeddedReg(t)
	h := newHarness(t, reg, status(200), nil, openaiHost)
	l := h.v.(*live)
	c := openaiCand(t, reg)
	base := registry.Verify{
		Method: "GET", URL: "https://api.openai.com/v1/models", Auth: registry.Auth{Scheme: "bearer"},
		LiveWhen: registry.Matcher{Status: []int{200}},
	}
	for name, mod := range map[string]func(v *registry.Verify){
		"unknown scheme":   func(v *registry.Verify) { v.Auth.Scheme = "oauth" },
		"post not allowed": func(v *registry.Verify) { v.Method = "POST" },
		"delete":           func(v *registry.Verify) { v.Method = "DELETE" },
		"http url":         func(v *registry.Verify) { v.URL = "http://api.openai.com/v1/models" },
		"unexpanded":       func(v *registry.Verify) { v.URL = "https://<x>.openai.com/v1" },
	} {
		v := base
		mod(&v)
		res := l.check(context.Background(), "openai", &v, c)
		if res.status != model.StatusUnknown || res.reason != ReasonUnexpectedResponse {
			t.Errorf("%s: %s %q", name, res.status, res.reason)
		}
	}
	if n := len(h.rec.Requests()); n != 0 {
		t.Errorf("refusals made %d requests", n)
	}
	// A POST marked read_only is sent, still without a body.
	v := base
	v.Method, v.ReadOnly = "POST", true
	if res := l.check(context.Background(), "openai", &v, c); res.status != model.StatusLive {
		t.Fatalf("read-only POST: %s %q", res.status, res.reason)
	}
	if r := h.rec.Requests()[0]; r.Method != "POST" || r.ContentLength > 0 {
		t.Errorf("POST request %s len %d", r.Method, r.ContentLength)
	}
}

func TestLiveHostNotInAllowlist(t *testing.T) {
	// A verify host outside every registry block is refused by netx before any dial.
	reg := embeddedReg(t)
	h := newHarness(t, reg, status(200), nil, openaiHost)
	l := h.v.(*live)
	v := registry.Verify{Method: "GET", URL: "https://evil.example.com/", Auth: registry.Auth{Scheme: "bearer"}, LiveWhen: registry.Matcher{Status: []int{200}}}
	before := netx.Dials()
	res := l.check(context.Background(), "openai", &v, openaiCand(t, reg))
	if res.status != model.StatusUnknown || res.reason != ReasonNetworkError {
		t.Errorf("got %s %q", res.status, res.reason)
	}
	if netx.Dials() != before {
		t.Error("a refused host was dialled")
	}
}

func TestAllowPatterns(t *testing.T) {
	reg := embeddedReg(t)
	got := allowPatterns(reg, []string{"extra.example.com", "bad host", "*.*.example.com", "127.0.0.1", "API.OPENAI.COM", ""})
	has := func(s string) bool {
		for _, g := range got {
			if g == s {
				return true
			}
		}
		return false
	}
	for _, want := range []string{"api.openai.com", "*.openai.azure.com", "bedrock.us-east-1.amazonaws.com", "api.anthropic.com", "extra.example.com"} {
		if !has(want) {
			t.Errorf("allowlist lacks %s: %v", want, got)
		}
	}
	for _, bad := range []string{"bad host", "*.*.example.com", "127.0.0.1", ""} {
		if has(bad) {
			t.Errorf("allowlist holds invalid pattern %q", bad)
		}
	}
	seen := map[string]bool{}
	for _, g := range got {
		if seen[g] {
			t.Errorf("duplicate %s", g)
		}
		seen[g] = true
	}
	// Every pattern is accepted by netx.
	if _, err := netx.NewAllowlist(got...); err != nil {
		t.Errorf("netx rejects the allowlist: %v", err)
	}
}

func TestLiveDefaults(t *testing.T) {
	v, err := newLive(Options{Registry: embeddedReg(t)})
	if err != nil {
		t.Fatal(err)
	}
	l := v.(*live)
	if l.timeout != 10*time.Second || cap(l.sem) != 8 || l.clock == nil || l.sleep == nil {
		t.Errorf("defaults: timeout %v sem %d", l.timeout, cap(l.sem))
	}
	if _, err := newLive(Options{Registry: embeddedReg(t), Network: netx.Config{CABundle: []byte("not pem")}}); err == nil {
		t.Error("bad CA bundle accepted")
	}
	if _, ok := Lookup(Live); !ok {
		t.Error("live adapter not registered")
	}
}

func TestLiveCacheHoldsNoKey(t *testing.T) {
	reg := embeddedReg(t)
	h := newHarness(t, reg, status(200, "openai-organization", "org-x"), nil, openaiHost)
	c := openaiCand(t, reg)
	h.v.Verify(context.Background(), c)
	l := h.v.(*live)
	dump := strings.Join([]string{formatAny(l.cache), formatAny(l.buckets)}, " ")
	if strings.Contains(dump, c.Key.Reveal()) {
		t.Error("cache holds the key")
	}
}

func formatAny(v any) string { return fmt.Sprintf("%+v", v) }

// TestLiveStory425Patterns: an OpenAI sk-None- key is verified like every other OpenAI
// key, and the detect_only Anthropic OAuth token and session key are never sent
// anywhere, although the Anthropic provider has a verify block.
func TestLiveStory425Patterns(t *testing.T) {
	reg := embeddedReg(t)
	h := newHarness(t, reg, status(200, "openai-organization", "org-x"), nil, openaiHost)
	c := candidateFor(t, reg, "openai.none-key", 1)
	got := h.v.Verify(context.Background(), c)
	if got.Status != model.StatusLive || !got.Verified {
		t.Fatalf("sk-None key: got %s %q verified %v", got.Status, got.StatusReason, got.Verified)
	}
	if reqs := h.rec.Requests(); len(reqs) != 1 || reqs[0].URL.Path != "/v1/models" ||
		reqs[0].Header.Get("Authorization") != "Bearer "+c.Key.Reveal() {
		t.Errorf("sk-None key: %d requests", len(reqs))
	}

	h = newHarness(t, reg, status(200), nil, "api.anthropic.com")
	before := netx.Dials()
	for _, id := range []string{"anthropic.oauth-token", "anthropic.session-key"} {
		c := candidateFor(t, reg, id, 1)
		got := h.v.Verify(context.Background(), c)
		if got.Status != model.StatusNotVerified || got.StatusReason != ReasonNoVerifySpec || got.Verified {
			t.Errorf("%s: got %s %q verified %v", id, got.Status, got.StatusReason, got.Verified)
		}
		verifyOwned(t, c.Finding, got)
	}
	if n := len(h.rec.Requests()); n != 0 {
		t.Errorf("detect_only patterns made %d requests", n)
	}
	if got := netx.Dials(); got != before {
		t.Errorf("detect_only patterns dialled %d times", got-before)
	}
}
