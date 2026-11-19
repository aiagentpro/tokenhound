package verify

import (
	"context"
	"encoding/base64"
	"io/fs"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/aiagentpro/tokenhound/internal/candidate"
	"github.com/aiagentpro/tokenhound/internal/netx"
	"github.com/aiagentpro/tokenhound/internal/netx/netxtest"
	"github.com/aiagentpro/tokenhound/internal/ownership"
	"github.com/aiagentpro/tokenhound/internal/registry"
	"github.com/aiagentpro/tokenhound/internal/secret"
	"github.com/aiagentpro/tokenhound/pkg/model"
	regdata "github.com/aiagentpro/tokenhound/registry"
	"github.com/aiagentpro/tokenhound/tools/testkeys/keygen"
)

// openaiHost is the verify host of the openai provider.
const openaiHost = "api.openai.com"

func embeddedReg(t testing.TB) *registry.Registry {
	t.Helper()
	r, _, err := registry.Default()
	if err != nil {
		t.Fatalf("embedded registry: %v", err)
	}
	return r
}

// customReg loads a registry holding the given provider files (name -> YAML).
func customReg(t testing.TB, files map[string]string) *registry.Registry {
	t.Helper()
	m := fstest.MapFS{}
	for _, name := range []string{"snapshot.yaml", "schema/provider.json"} {
		data, err := fs.ReadFile(regdata.FS, name)
		if err != nil {
			t.Fatal(err)
		}
		m[name] = &fstest.MapFile{Data: data}
	}
	for name, y := range files {
		m["providers/"+name+".yaml"] = &fstest.MapFile{Data: []byte(y)}
	}
	r, _, err := registry.Load(m)
	if err != nil {
		t.Fatalf("custom registry: %v", err)
	}
	return r
}

// fakeTime is an injectable clock and sleeper: Sleep advances the clock instantly and
// records the duration.
type fakeTime struct {
	mu     sync.Mutex
	now    time.Time
	sleeps []time.Duration
}

func newFakeTime() *fakeTime {
	return &fakeTime{now: time.Date(2026, 11, 13, 12, 0, 0, 0, time.UTC)}
}

func (f *fakeTime) Now() time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.now
}

func (f *fakeTime) Sleep(ctx context.Context, d time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sleeps = append(f.sleeps, d)
	f.now = f.now.Add(d)
	return nil
}

func (f *fakeTime) Sleeps() []time.Duration {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]time.Duration(nil), f.sleeps...)
}

// recorder wraps a handler and records every request.
type recorder struct {
	mu   sync.Mutex
	reqs []*http.Request
	h    http.HandlerFunc
}

func (r *recorder) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	r.mu.Lock()
	r.reqs = append(r.reqs, req.Clone(context.Background()))
	r.mu.Unlock()
	r.h(w, req)
}

func (r *recorder) Requests() []*http.Request {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]*http.Request(nil), r.reqs...)
}

// harness is a live verifier whose every host is served by one TLS test server.
type harness struct {
	v    Verifier
	rec  *recorder
	time *fakeTime
}

// newHarness serves handler for hosts and returns a live verifier on reg whose dials
// for those hosts reach the server.
func newHarness(t *testing.T, reg *registry.Registry, handler http.HandlerFunc, mod func(*Options), hosts ...string) *harness {
	t.Helper()
	ca := netxtest.NewCA(t)
	rec := &recorder{h: handler}
	srv := netxtest.NewTLSServer(t, ca, rec, hosts...)
	dial := map[string]string{}
	for _, h := range hosts {
		dial[strings.TrimPrefix(h, "*.")+":443"] = srv.Listener.Addr().String()
		if strings.HasPrefix(h, "*.") {
			dial["res."+strings.TrimPrefix(h, "*.")+":443"] = srv.Listener.Addr().String()
		}
	}
	ft := newFakeTime()
	o := Options{
		Registry: reg,
		Network:  netx.Config{CABundle: ca.PEM(), DialAddrs: dial},
		Clock:    ft.Now,
		Sleeper:  ft.Sleep,
	}
	if mod != nil {
		mod(&o)
	}
	v, err := newLive(o)
	if err != nil {
		t.Fatal(err)
	}
	return &harness{v: v, rec: rec, time: ft}
}

// candidateFor builds the candidate detect would hand on for the primary detector of
// provider (or the named detector).
func candidateFor(t testing.TB, reg *registry.Registry, detector string, seed uint64) candidate.Candidate {
	t.Helper()
	d, ok := reg.Detector(detector)
	if !ok {
		t.Fatalf("unknown detector %s", detector)
	}
	p, _ := reg.Provider(d.Provider)
	c := candidate.Candidate{Finding: model.Finding{
		ID: "th_" + strings.Repeat("0", 15) + string(rune('a'+seed%26)), Provider: p.ID, Detector: d.ID,
		Confidence: model.ConfidenceHigh, Redacted: "x...y (1)", Locations: []model.Location{},
	}}
	key := secretOf(t, reg, p.ID, d.ID, mustKey(t, reg, d.ID, seed))
	c.Key = secret.New(key)
	if p.Credential != nil && len(p.Credential.Parts) > 1 {
		for _, part := range p.Credential.Parts {
			raw, err := keygen.KeyPart(reg, p.ID, part.Name, seed)
			if err != nil {
				t.Fatal(err)
			}
			raw = secretOf(t, reg, p.ID, p.ID+"."+part.Pattern, raw)
			c.Parts = append(c.Parts, candidate.Part{Name: part.Name, Key: secret.New(raw)})
		}
		c.Key = c.Parts[0].Key
	}
	return c
}

func mustKey(t testing.TB, reg *registry.Registry, id string, seed uint64) string {
	t.Helper()
	k, err := keygen.Key(reg, id, seed)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

// secretOf narrows a generated key to the secret group of its detector, if any.
func secretOf(t testing.TB, reg *registry.Registry, _ string, detector, raw string) string {
	t.Helper()
	d, ok := reg.Detector(detector)
	if !ok {
		t.Fatalf("unknown detector %s", detector)
	}
	sg := d.Pattern.SecretGroup
	if sg == 0 {
		return raw
	}
	m := d.FindAllSubmatchIndex([]byte(raw), 1)
	if len(m) != 1 || m[0][2*sg] < 0 {
		t.Fatalf("detector %s does not match its own key", detector)
	}
	return raw[m[0][2*sg]:m[0][2*sg+1]]
}

// hasKey reports whether the request carries the key material in a header, the query
// or basic auth. For SigV4 the access key id appears in the Authorization credential.
func hasKey(r *http.Request, parts ...string) bool {
	for _, p := range parts {
		if p == "" {
			continue
		}
		for _, vs := range r.Header {
			for _, v := range vs {
				if strings.Contains(v, p) {
					return true
				}
				if b, ok := strings.CutPrefix(v, "Basic "); ok {
					if dec, err := base64.StdEncoding.DecodeString(b); err == nil && strings.Contains(string(dec), p) {
						return true
					}
				}
			}
		}
		if qv, err := url.ParseQuery(r.URL.RawQuery); err == nil {
			for _, vs := range qv {
				for _, v := range vs {
					if strings.Contains(v, p) {
						return true
					}
				}
			}
		}
	}
	return false
}

func status(code int, hdr ...string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		for i := 0; i+1 < len(hdr); i += 2 {
			w.Header().Set(hdr[i], hdr[i+1])
		}
		w.WriteHeader(code)
	}
}

// verifyOwned asserts the verify stage changed no field it does not own.
func verifyOwned(t *testing.T, before, after model.Finding) {
	t.Helper()
	if changed := ownership.Changed(before, after, ownership.Verify); len(changed) != 0 {
		t.Errorf("verify changed fields it does not own: %v", changed)
	}
}
