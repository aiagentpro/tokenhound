package verify

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/aiagentpro/tokenhound/internal/candidate"
	"github.com/aiagentpro/tokenhound/internal/registry"
	"github.com/aiagentpro/tokenhound/internal/secret"
	"github.com/aiagentpro/tokenhound/pkg/model"
)

// verifyTarget is one detector whose keys are verified, with its verify block.
type verifyTarget struct {
	provider string
	detector string
	v        *registry.Verify
}

// verifyTargets lists, from the registry alone, every detector that can reach a verify
// call: for a multi-part credential only the primary pattern, for others every pattern
// with a pattern or provider verify block.
func verifyTargets(reg *registry.Registry) (targets []verifyTarget, detectOnly []string) {
	for _, p := range reg.Providers() {
		found := false
		for _, pt := range p.Patterns {
			if p.Credential != nil && len(p.Credential.Parts) > 1 && pt.Name != p.Credential.Parts[0].Pattern {
				continue
			}
			if v := p.VerifyFor(pt.Name); v != nil {
				targets = append(targets, verifyTarget{p.ID, p.ID + "." + pt.Name, v})
				found = true
			}
		}
		if !found {
			detectOnly = append(detectOnly, p.ID)
		}
	}
	return targets, detectOnly
}

var placeholderRE = regexp.MustCompile(`<[^<>]*>`)

// serverHost is the host pattern the test server certificate covers.
func serverHost(v *registry.Verify) string { return v.HostPatterns()[0] }

// providerCandidate builds a candidate; a templated resource part gets the label "res".
func providerCandidate(t *testing.T, reg *registry.Registry, tg verifyTarget) candidate.Candidate {
	t.Helper()
	c := candidateFor(t, reg, tg.detector, 5)
	for i, p := range c.Parts {
		for _, ph := range tg.v.Placeholders() {
			if p.Name == ph {
				c.Parts[i].Key = secret.New("res")
			}
		}
	}
	return c
}

func TestEveryProviderGolden(t *testing.T) {
	needsRealTransport(t)
	reg := embeddedReg(t)
	targets, _ := verifyTargets(reg)
	if len(targets) < 14 {
		t.Fatalf("only %d verifiable detectors", len(targets))
	}
	for _, tg := range targets {
		t.Run(tg.detector, func(t *testing.T) {
			wantPath := placeholderRE.ReplaceAllString(tg.v.URL, "res")
			wu, err := url.Parse(wantPath)
			if err != nil {
				t.Fatal(err)
			}
			live, dead := tg.v.LiveWhen.Status[0], tg.v.DeadWhen.Status
			run := func(code int) (model.Finding, *harness, candidate.Candidate) {
				h := newHarness(t, reg, func(w http.ResponseWriter, r *http.Request) {
					w.WriteHeader(code)
				}, nil, serverHost(tg.v))
				c := providerCandidate(t, reg, tg)
				return h.v.Verify(context.Background(), c), h, c
			}

			got, h, c := run(live)
			if got.Status != model.StatusLive || !got.Verified || got.StatusReason != "" {
				t.Fatalf("live: %s %q verified %v", got.Status, got.StatusReason, got.Verified)
			}
			verifyOwned(t, c.Finding, got)
			reqs := h.rec.Requests()
			if len(reqs) != 1 {
				t.Fatalf("live: %d requests", len(reqs))
			}
			r := reqs[0]
			if r.Method != strings.ToUpper(tg.v.Method) || r.URL.Path != wu.Path || r.ContentLength > 0 {
				t.Errorf("request %s %s len %d, want %s %s", r.Method, r.URL.Path, r.ContentLength, tg.v.Method, wu.Path)
			}
			for k := range wu.Query() {
				if r.URL.Query().Get(k) != wu.Query().Get(k) {
					t.Errorf("static query %s lost", k)
				}
			}
			for k, v := range tg.v.Headers {
				if r.Header.Get(k) != v {
					t.Errorf("static header %s = %q, want %q", k, r.Header.Get(k), v)
				}
			}
			if !hasKey(r, c.Key.Reveal()) {
				t.Errorf("request does not carry the key (scheme %s)", tg.v.Auth.Scheme)
			}

			for _, code := range dead {
				got, _, _ := run(code)
				if got.Status != model.StatusDead || !got.Verified || got.StatusReason != "" {
					t.Errorf("dead %d: %s %q verified %v", code, got.Status, got.StatusReason, got.Verified)
				}
			}

			got, h, _ = run(429)
			if got.Status != model.StatusRateLimited || got.StatusReason != ReasonRateLimited || got.Verified {
				t.Errorf("429: %s %q verified %v", got.Status, got.StatusReason, got.Verified)
			}
			if n := len(h.rec.Requests()); n != 4 {
				t.Errorf("429: %d requests, want 4", n)
			}

			got, _, _ = run(418)
			if got.Status != model.StatusUnknown || got.StatusReason != ReasonUnexpectedResponse || got.Verified {
				t.Errorf("unexpected: %s %q verified %v", got.Status, got.StatusReason, got.Verified)
			}
		})
	}
}

func TestDetectOnlyProvidersHaveNoVerifySpec(t *testing.T) {
	reg := embeddedReg(t)
	_, detectOnly := verifyTargets(reg)
	if len(detectOnly) != 12 {
		t.Errorf("detect-only providers = %v, want the twelve of Story 1.11", detectOnly)
	}
	h := newHarness(t, reg, status(200), nil, openaiHost)
	for _, id := range detectOnly {
		p, _ := reg.Provider(id)
		c := candidateFor(t, reg, id+"."+p.Patterns[0].Name, 3)
		got := h.v.Verify(context.Background(), c)
		if got.Status != model.StatusNotVerified || got.StatusReason != ReasonNoVerifySpec || got.Verified {
			t.Errorf("%s: %s %q", id, got.Status, got.StatusReason)
		}
	}
	if n := len(h.rec.Requests()); n != 0 {
		t.Errorf("detect-only providers made %d requests", n)
	}
}

// TestVerifyBlocksAreReadOnly pins the safety rules over the whole registry.
func TestVerifyBlocksAreReadOnly(t *testing.T) {
	reg := embeddedReg(t)
	targets, _ := verifyTargets(reg)
	for _, tg := range targets {
		v := tg.v
		if !readOnly(v) {
			t.Errorf("%s: method %s is not read-only", tg.detector, v.Method)
		}
		if !supportedScheme(v.Auth) {
			t.Errorf("%s: unsupported auth scheme %q", tg.detector, v.Auth.Scheme)
		}
		if !strings.HasPrefix(v.URL, "https://") {
			t.Errorf("%s: url %s is not https", tg.detector, v.URL)
		}
		for _, bad := range []string{"completions", "generate", "messages", "chat", "revoke", "delete", "embeddings"} {
			if strings.Contains(strings.ToLower(v.URL), bad) {
				t.Errorf("%s: url %s looks like a generation or destructive endpoint", tg.detector, v.URL)
			}
		}
	}
}
