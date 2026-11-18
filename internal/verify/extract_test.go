package verify

import (
	"context"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/aiagentpro/tokenhound/internal/registry"
	"github.com/aiagentpro/tokenhound/pkg/model"
)

func ex(f func(e *registry.Extract)) *registry.Extract {
	e := &registry.Extract{}
	f(e)
	return e
}

func TestExtractEvidence(t *testing.T) {
	body := []byte(`{"data":{"tier":"tier-3","org":{"id":"org-9"},"scopes":["read","write"],"items":[{"name":"first"},{"name":"second"}],
		"rpm":5000,"nested":{"a":"1","b":2,"c":true,"d":{"x":1}}},"flag":true}`)
	hdr := http.Header{}
	hdr.Set("X-Org", "org-h")
	hdr.Set("X-Scope", "a, b  c")
	hdr.Set("X-Ratelimit-Limit-Requests", "10000")
	cases := []struct {
		name string
		ex   *registry.Extract
		want *model.VerifyEvidence
	}{
		{"nil", nil, nil},
		{"tier by path", ex(func(e *registry.Extract) { e.Tier = &registry.Extractor{JSONPath: "$.data.tier"} }), &model.VerifyEvidence{Tier: "tier-3"}},
		{"path without dollar", ex(func(e *registry.Extract) { e.Tier = &registry.Extractor{JSONPath: "data.tier"} }), &model.VerifyEvidence{Tier: "tier-3"}},
		{"array index", ex(func(e *registry.Extract) { e.Project = &registry.Extractor{JSONPath: "data.items[1].name"} }), &model.VerifyEvidence{Project: "second"}},
		{"numeric segment", ex(func(e *registry.Extract) { e.Project = &registry.Extractor{JSONPath: "data.items.0.name"} }), &model.VerifyEvidence{Project: "first"}},
		{"org header", ex(func(e *registry.Extract) { e.Org = &registry.Extractor{Header: "x-org"} }), &model.VerifyEvidence{Org: "org-h"}},
		{"org is an object, not a string", ex(func(e *registry.Extract) { e.Org = &registry.Extractor{JSONPath: "data.org"} }), nil},
		{"number is not a string for tier", ex(func(e *registry.Extract) { e.Tier = &registry.Extractor{JSONPath: "data.rpm"} }), nil},
		{"scopes array", ex(func(e *registry.Extract) { e.Scopes = &registry.Extractor{JSONPath: "data.scopes"} }), &model.VerifyEvidence{Scopes: []string{"read", "write"}}},
		{"scopes header split", ex(func(e *registry.Extract) { e.Scopes = &registry.Extractor{Header: "x-scope"} }), &model.VerifyEvidence{Scopes: []string{"a", "b", "c"}}},
		{"limit number stringified", ex(func(e *registry.Extract) { e.Limits = &registry.Extractor{JSONPath: "data.rpm"} }), &model.VerifyEvidence{Limits: map[string]string{"rpm": "5000"}}},
		{"limit header keyed by name", ex(func(e *registry.Extract) { e.Limits = &registry.Extractor{Header: "x-ratelimit-limit-requests"} }), &model.VerifyEvidence{Limits: map[string]string{"x-ratelimit-limit-requests": "10000"}}},
		{"limit object of scalars", ex(func(e *registry.Extract) { e.Limits = &registry.Extractor{JSONPath: "data.nested"} }), &model.VerifyEvidence{Limits: map[string]string{"a": "1", "b": "2", "c": "true"}}},
		{"missing path", ex(func(e *registry.Extract) { e.Tier = &registry.Extractor{JSONPath: "data.nope.deeper"} }), nil},
		{"index out of range", ex(func(e *registry.Extract) { e.Tier = &registry.Extractor{JSONPath: "data.items[9].name"} }), nil},
		{"bad index", ex(func(e *registry.Extract) { e.Tier = &registry.Extractor{JSONPath: "data.items[x]"} }), nil},
		{"missing header", ex(func(e *registry.Extract) { e.Org = &registry.Extractor{Header: "x-none"} }), nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := extractEvidence(tc.ex, hdr, body, nil)
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("got %+v, want %+v", got, tc.want)
			}
		})
	}
	// A body that is not JSON still yields header evidence.
	got := extractEvidence(ex(func(e *registry.Extract) {
		e.Org = &registry.Extractor{Header: "x-org"}
		e.Tier = &registry.Extractor{JSONPath: "a"}
	}), hdr, []byte("<html>"), nil)
	if got == nil || got.Org != "org-h" || got.Tier != "" {
		t.Errorf("non-JSON body: %+v", got)
	}
}

func TestEvidenceDropsKeyParts(t *testing.T) {
	const part = "TOKENHOUNDPART"
	hdr := http.Header{}
	hdr.Set("X-Org", "org-"+part+"-x")
	hdr.Set("X-Tier", "tier-1")
	hdr.Set("X-Short", "ab-cd-tier")
	e := ex(func(e *registry.Extract) {
		e.Org = &registry.Extractor{Header: "x-org"}
		e.Tier = &registry.Extractor{Header: "x-tier"}
		e.Project = &registry.Extractor{Header: "x-short"}
		e.Scopes = &registry.Extractor{Header: "x-org"}
	})
	// Every part counts; parts shorter than 4 characters are ignored.
	got := extractEvidence(e, hdr, nil, []string{"zz", part, "ab-"})
	if got == nil || got.Org != "" || len(got.Scopes) != 0 || got.Tier != "tier-1" || got.Project != "ab-cd-tier" {
		t.Errorf("got %+v", got)
	}
	if got := extractEvidence(e, hdr, nil, []string{"tier"}); got == nil || got.Tier != "" || got.Project != "" {
		t.Errorf("part tier: %+v", got)
	}
}

func TestEvidenceCapsRunes(t *testing.T) {
	long := strings.Repeat("é", 300)
	hdr := http.Header{}
	hdr.Set("X-Org", long)
	got := extractEvidence(ex(func(e *registry.Extract) { e.Org = &registry.Extractor{Header: "x-org"} }), hdr, nil, nil)
	if got == nil || utf8.RuneCountInString(got.Org) != 128 || !utf8.ValidString(got.Org) {
		t.Fatalf("org runes = %d valid %v", utf8.RuneCountInString(got.Org), utf8.ValidString(got.Org))
	}
}

const evidenceProvider = `id: demo
name: Demo
docs_url: https://demo.example.com/docs
revoke_url: https://demo.example.com/keys
rotate_doc: https://demo.example.com/rotate
usage_url: https://demo.example.com/usage
patterns:
  - name: api-key
    regex: '\bdemo_[A-Za-z0-9]{40}\b'
    confidence: high
    prefix: demo_
    keywords: [demo]
    test_marker: {position: end, encoding: plain}
    negative_examples:
      - "DEMO_API_KEY=demo_your-key"
verify:
  method: GET
  url: https://api.demo.example.com/v1/me
  auth: {scheme: query, name: api_key}
  live_when: {status: [200]}
  dead_when: {status: [401]}
  extract:
    org: {json_path: "$.org.name"}
    tier: {json_path: "$.plan"}
    scopes: {json_path: "$.scopes"}
    limits: {json_path: "$.limits"}
`

func TestLiveEvidenceEndToEnd(t *testing.T) {
	needsRealTransport(t)
	reg := customReg(t, map[string]string{"demo": evidenceProvider})
	c := candidateFor(t, reg, "demo.api-key", 1)
	key := c.Key.Reveal()
	long := strings.Repeat("x", 200)
	body := `{"org":{"name":"` + long + `"},"plan":"pro-` + key[:12] + `","scopes":["a","b-` + key[5:20] + `"],"limits":{"rpm":100,"tpm":"9000"}}`
	h := newHarness(t, reg, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(body))
	}, nil, "api.demo.example.com")
	got := h.v.Verify(context.Background(), c)
	if got.Status != model.StatusLive || got.VerifyEvidence == nil {
		t.Fatalf("got %s %+v", got.Status, got.VerifyEvidence)
	}
	ev := got.VerifyEvidence
	if utf8.RuneCountInString(ev.Org) != 128 {
		t.Errorf("org length %d, want truncated to 128", utf8.RuneCountInString(ev.Org))
	}
	if ev.Tier != "" {
		t.Errorf("tier holding a key part kept: %q", ev.Tier)
	}
	if !reflect.DeepEqual(ev.Scopes, []string{"a"}) {
		t.Errorf("scopes = %v, want the value holding a key part dropped", ev.Scopes)
	}
	if !reflect.DeepEqual(ev.Limits, map[string]string{"rpm": "100", "tpm": "9000"}) {
		t.Errorf("limits = %v", ev.Limits)
	}
	// The query scheme sent the key as a parameter.
	if r := h.rec.Requests()[0]; r.URL.Query().Get("api_key") != key {
		t.Errorf("query = %q", r.URL.RawQuery)
	}
}

func TestBodyIsBounded(t *testing.T) {
	needsRealTransport(t)
	reg := customReg(t, map[string]string{"demo": evidenceProvider})
	c := candidateFor(t, reg, "demo.api-key", 1)
	// A 1 MiB body: only 64 KiB is read, so the JSON is cut and yields no evidence.
	h := newHarness(t, reg, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"plan":"ok","pad":"` + strings.Repeat("a", 1<<20) + `"}`))
	}, nil, "api.demo.example.com")
	got := h.v.Verify(context.Background(), c)
	if got.Status != model.StatusLive || got.VerifyEvidence != nil {
		t.Errorf("got %s %+v", got.Status, got.VerifyEvidence)
	}
}
