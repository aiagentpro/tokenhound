//go:build benchmark

package verify

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/aiagentpro/tokenhound/internal/candidate"
	"github.com/aiagentpro/tokenhound/internal/netx"
	"github.com/aiagentpro/tokenhound/internal/registry"
	"github.com/aiagentpro/tokenhound/internal/secret"
	"github.com/aiagentpro/tokenhound/pkg/model"
	regdata "github.com/aiagentpro/tokenhound/registry"
)

var updateBench = flag.Bool("update", false, "rewrite golden files under testdata")

// benchBasicProvider is a test provider whose verify block uses the basic scheme.
const benchBasicProvider = `id: demo-basic
name: Demo Basic
docs_url: https://basic.example.com/docs
revoke_url: https://basic.example.com/keys
rotate_doc: https://basic.example.com/rotate
usage_url: https://basic.example.com/usage
patterns:
  - name: api-key
    regex: '\bdemob_[A-Za-z0-9]{40}\b'
    confidence: high
    prefix: demob_
    keywords: [demob]
    test_marker: {position: end, encoding: plain}
    negative_examples:
      - "DEMOB_API_KEY=demob_your-key"
verify:
  method: GET
  url: https://api.basic.example.com/v1/me
  auth: {scheme: basic}
  live_when: {status: [204]}
  dead_when: {status: [403]}
  extract:
    tier: {header: x-plan}
`

// benchScheme is one auth scheme and the detector whose verify block uses it.
type benchScheme struct {
	scheme   string
	detector string
	evidence string // the evidence JSON a live answer carries
}

var benchSchemes = []benchScheme{
	{"bearer", "openai.project-key", `{"org":"org-bench"}`},
	{"header", "anthropic.api-key", ``},
	{"query", "demo.api-key", `{"org":"acme","tier":"pro","scopes":["models.read","files.read"],"limits":{"rpm":100,"tpm":"9000"}}`},
	{"basic", "demo-basic.api-key", `{"tier":"team"}`},
	{"aws-sigv4", "aws.access-key-id", ``},
	{"azure-key", "azure-openai.api-key", ``},
	{"gcp-key", "google-gemini.api-key", ``},
}

// benchReg loads the embedded providers of benchSchemes plus the query and basic test
// providers.
func benchReg(t *testing.T) *registry.Registry {
	t.Helper()
	files := map[string]string{"demo": evidenceProvider, "demo-basic": benchBasicProvider}
	for _, id := range []string{"openai", "anthropic", "aws", "azure-openai", "google-gemini"} {
		data, err := fs.ReadFile(regdata.FS, "providers/"+id+".yaml")
		if err != nil {
			t.Fatal(err)
		}
		files[id] = string(data)
	}
	return customReg(t, files)
}

// benchCandidate is the candidate for detector; a templated resource part gets the
// label "res".
func benchCandidate(t *testing.T, reg *registry.Registry, detector string, seed uint64) candidate.Candidate {
	t.Helper()
	c := candidateFor(t, reg, detector, seed)
	d, _ := reg.Detector(detector)
	p, _ := reg.Provider(d.Provider)
	v := p.VerifyFor(d.Pattern.Name)
	for i, part := range c.Parts {
		for _, ph := range v.Placeholders() {
			if part.Name == ph {
				c.Parts[i].Key = secret.New("res")
			}
		}
	}
	return c
}

func sha(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// benchCase is one cell of the matrix.
type benchCase struct {
	scheme benchScheme
	status string // live, dead, rate-limited or unknown (not in the truth)
	cand   candidate.Candidate
}

// TestBenchResponderMatrix is the golden test of the benchmark responder: live, dead,
// rate-limited and unknown for every auth scheme, with generated (AD-16) keys. It
// checks the AD-8 status classes, that no request dialed, and that neither the
// results nor the debug log hold a key.
func TestBenchResponderMatrix(t *testing.T) {
	reg := benchReg(t)
	statuses := []string{netx.BenchLive, netx.BenchDead, netx.BenchRateLimited, "unknown"}
	var cases []benchCase
	type entry struct {
		SHA256   string          `json:"credential_sha256"`
		Provider string          `json:"provider"`
		Status   string          `json:"status"`
		Evidence json.RawMessage `json:"evidence,omitempty"`
	}
	var entries []entry
	var keys []string
	for i, s := range benchSchemes {
		for j, st := range statuses {
			c := benchCandidate(t, reg, s.detector, uint64(100+10*i+j))
			c.Finding.ID = fmt.Sprintf("th_%016x", 10*i+j)
			cases = append(cases, benchCase{scheme: s, status: st, cand: c})
			keys = append(keys, c.Key.Reveal())
			for _, p := range c.Parts {
				if p.Key.Reveal() != "res" {
					keys = append(keys, p.Key.Reveal())
				}
			}
			if st == "unknown" {
				continue
			}
			e := entry{SHA256: sha(c.Key.Reveal()), Provider: c.Finding.Provider, Status: st}
			if st == netx.BenchLive && s.evidence != "" {
				e.Evidence = json.RawMessage(s.evidence)
			}
			entries = append(entries, e)
		}
	}
	doc, err := json.Marshal(map[string]any{"schema_version": 1, "credentials": entries})
	if err != nil {
		t.Fatal(err)
	}
	truth, err := netx.ParseBenchTruth(doc)
	if err != nil {
		t.Fatal(err)
	}
	useTruth(t, truth)

	var logs bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(old) })

	before := netx.Dials()
	var out strings.Builder
	for _, tc := range cases {
		ft := newFakeTime()
		v, err := newLive(Options{Registry: reg, Clock: ft.Now, Sleeper: ft.Sleep})
		if err != nil {
			t.Fatal(err)
		}
		got := v.Verify(context.Background(), tc.cand)
		verifyOwned(t, tc.cand.Finding, got)
		want := map[string]model.StatusClass{
			netx.BenchLive: model.ClassLive, netx.BenchDead: model.ClassDead,
			netx.BenchRateLimited: model.ClassUnverified, "unknown": model.ClassUnverified,
		}[tc.status]
		if got.Status.Class() != want {
			t.Errorf("%s %s: status %s is class %s, want %s", tc.scheme.scheme, tc.status, got.Status, got.Status.Class(), want)
		}
		if got.Verified != (want != model.ClassUnverified) {
			t.Errorf("%s %s: verified = %v", tc.scheme.scheme, tc.status, got.Verified)
		}
		ev, _ := json.Marshal(got.VerifyEvidence)
		fmt.Fprintf(&out, "%-9s %-12s -> status=%s reason=%s verified=%v sleeps=%d evidence=%s\n",
			tc.scheme.scheme, tc.status, got.Status, got.StatusReason, got.Verified, len(ft.Sleeps()), ev)
	}
	if n := netx.Dials() - before; n != 0 {
		t.Errorf("benchmark verify dialed %d times", n)
	}
	for _, k := range keys {
		for name, s := range map[string]string{"results": out.String(), "log": logs.String()} {
			if holdsSecret(s, k) {
				t.Errorf("%s hold a key or an 11-character fragment of one", name)
			}
		}
	}
	golden(t, filepath.Join("testdata", "benchmark", "matrix.golden"), out.String())
}

func golden(t *testing.T, path, got string) {
	t.Helper()
	if *updateBench {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (run go test -tags benchmark -update)", err)
	}
	if string(want) != got {
		t.Errorf("%s differs (go test -tags benchmark -update):\n got:\n%s\nwant:\n%s", path, got, want)
	}
}

// TestBenchPresentedPerScheme reads the credential back the way each scheme applied
// it: the basic password before the user, and the SigV4 access key id.
func TestBenchPresentedPerScheme(t *testing.T) {
	req := func() *http.Request {
		r, _ := http.NewRequest(http.MethodGet, "https://api.example.com/v1?k=q", nil)
		return r
	}
	cases := map[string]struct {
		auth registry.Auth
		set  func(*http.Request)
		want string
	}{
		"bearer":        {registry.Auth{Scheme: schemeBearer}, func(r *http.Request) { r.Header.Set("Authorization", "Bearer tok") }, "tok"},
		"bearer absent": {registry.Auth{Scheme: schemeBearer}, func(r *http.Request) { r.Header.Set("Authorization", "Basic x") }, ""},
		"header":        {registry.Auth{Scheme: schemeHeader, Name: "x-api-key"}, func(r *http.Request) { r.Header.Set("X-Api-Key", "hk") }, "hk"},
		"header noname": {registry.Auth{Scheme: schemeHeader}, func(r *http.Request) { r.Header.Set("X-Api-Key", "hk") }, ""},
		"query":         {registry.Auth{Scheme: schemeQuery, Name: "k"}, func(*http.Request) {}, "q"},
		"query noname":  {registry.Auth{Scheme: schemeQuery}, func(*http.Request) {}, ""},
		"basic user":    {registry.Auth{Scheme: schemeBasic}, func(r *http.Request) { r.SetBasicAuth("user", "") }, "user"},
		"basic pass":    {registry.Auth{Scheme: schemeBasic}, func(r *http.Request) { r.SetBasicAuth("user", "pass") }, "pass"},
		"basic absent":  {registry.Auth{Scheme: schemeBasic}, func(*http.Request) {}, ""},
		"azure":         {registry.Auth{Scheme: schemeAzureKey}, func(r *http.Request) { r.Header.Set("api-key", "az") }, "az"},
		"gcp":           {registry.Auth{Scheme: schemeGCPKey}, func(r *http.Request) { r.Header.Set("x-goog-api-key", "g") }, "g"},
		"sigv4": {registry.Auth{Scheme: schemeSigV4}, func(r *http.Request) {
			r.Header.Set("Authorization", "AWS4-HMAC-SHA256 Credential=AKIDEXAMPLE/20261113/us-east-1/bedrock/aws4_request, SignedHeaders=host;x-amz-date, Signature=abc")
		}, "AKIDEXAMPLE"},
		"sigv4 absent": {registry.Auth{Scheme: schemeSigV4}, func(*http.Request) {}, ""},
		"unknown":      {registry.Auth{Scheme: "oauth"}, func(r *http.Request) { r.Header.Set("Authorization", "Bearer tok") }, ""},
	}
	names := make([]string, 0, len(cases))
	for n := range cases {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		tc := cases[n]
		r := req()
		tc.set(r)
		if got := presented(r, tc.auth); got != tc.want {
			t.Errorf("%s: presented = %q, want %q", n, got, tc.want)
		}
	}
}

// TestBenchResponderNoMatch: a request no verify block builds, or whose provider
// differs from the ground truth's, gets no answer.
func TestBenchResponderNoMatch(t *testing.T) {
	reg := benchReg(t)
	key := "sk-proj-bench"
	tr, err := netx.ParseBenchTruth([]byte(`{"schema_version":1,"credentials":[{"credential_sha256":"` + sha(key) + `","provider":"anthropic","status":"live"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	useTruth(t, tr)
	b := newBenchResponder(reg)
	for name, raw := range map[string]string{
		"other path":      "https://api.openai.com/v1/files",
		"other host":      "https://api.mistral.ai/v1/models",
		"provider differ": "https://api.openai.com/v1/models",
	} {
		r, _ := http.NewRequest(http.MethodGet, raw, nil)
		r.Header.Set("Authorization", "Bearer "+key)
		if resp := b.respond(r); resp != nil {
			t.Errorf("%s: got an answer %d", name, resp.StatusCode)
		}
	}
	r, _ := http.NewRequest(http.MethodPost, "https://api.openai.com/v1/models", nil)
	r.Header.Set("Authorization", "Bearer "+key)
	if b.respond(r) != nil {
		t.Error("method mismatch answered")
	}
}

// TestBenchEvidenceBody places evidence at nested JSON paths and array indexes.
func TestBenchEvidenceBody(t *testing.T) {
	ex := &registry.Extract{
		Tier:    &registry.Extractor{JSONPath: "$.data.items[1].plan"},
		Org:     &registry.Extractor{Header: "x-org"},
		Project: &registry.Extractor{JSONPath: "project.name"},
		Scopes:  &registry.Extractor{Header: "x-scopes"},
		Limits:  &registry.Extractor{Header: "x-ratelimit-limit-requests"},
	}
	ev := netx.BenchEvidence{Tier: "pro", Org: "acme", Project: "p1", Scopes: []string{"a", "b"},
		Limits: map[string]any{"x-ratelimit-limit-requests": float64(60), "a": "1"}}
	h := http.Header{}
	body := evidenceBody(ex, ev, h)
	got := extractEvidence(ex, h, body, nil)
	if got == nil || got.Tier != "pro" || got.Org != "acme" || got.Project != "p1" ||
		strings.Join(got.Scopes, ",") != "a,b" || got.Limits["x-ratelimit-limit-requests"] != "60" {
		t.Errorf("round trip = %+v (body %s, headers %v)", got, body, h)
	}
	if b := evidenceBody(&registry.Extract{}, netx.BenchEvidence{}, http.Header{}); string(b) != "{}" {
		t.Errorf("empty body = %s", b)
	}
}

// useTruth makes tr the ground truth for the test and restores the previous one.
func useTruth(t *testing.T, tr *netx.BenchTruth) {
	t.Helper()
	prev := netx.CurrentBenchTruth()
	netx.SetBenchTruth(tr)
	t.Cleanup(func() { netx.SetBenchTruth(prev) })
}

// TestBenchSetupLoadsTruth is the library path: without a ground truth set by the CLI,
// verify setup loads TOKENHOUND_BENCH_TRUTH with the CLI's checks, and a missing or bad
// file is a setup error with fixed text, never an empty truth.
func TestBenchSetupLoadsTruth(t *testing.T) {
	reg := benchReg(t)
	useTruth(t, nil)
	t.Setenv(netx.BenchTruthEnv, "")
	_, err := newLive(Options{Registry: reg})
	var te *netx.BenchTruthError
	if !errors.As(err, &te) || !strings.Contains(te.Reason(), "set TOKENHOUND_BENCH_TRUTH") || netx.CurrentBenchTruth() != nil {
		t.Fatalf("unset: err = %v", err)
	}
	bad := filepath.Join(t.TempDir(), "bad.json")
	if err := os.WriteFile(bad, []byte(`{"schema_version":1,"credentials":[{"credential_sha256":"`+sha("k")+`","provider":"no-such","status":"live"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(netx.BenchTruthEnv, bad)
	if _, err := newLive(Options{Registry: reg}); !errors.As(err, &te) || !strings.Contains(te.Reason(), "credentials[0]: provider is not in the registry") || netx.CurrentBenchTruth() != nil {
		t.Fatalf("bad provider: err = %v", err)
	}
	good := filepath.Join(t.TempDir(), "good.json")
	if err := os.WriteFile(good, []byte(`{"schema_version":1,"credentials":[{"credential_sha256":"`+sha("k")+`","provider":"openai","status":"live"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(netx.BenchTruthEnv, good)
	if _, err := newLive(Options{Registry: reg}); err != nil {
		t.Fatalf("good: %v", err)
	}
	if a, ok := netx.BenchLookup("k"); !ok || a.Status != netx.BenchLive {
		t.Errorf("loaded truth lookup = %+v %v", a, ok)
	}
}
