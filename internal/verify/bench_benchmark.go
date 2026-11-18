//go:build benchmark

package verify

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"

	"github.com/aiagentpro/tokenhound/internal/benchtruth"
	"github.com/aiagentpro/tokenhound/internal/netx"
	"github.com/aiagentpro/tokenhound/internal/registry"
)

// This file exists only in a benchmark build (go build -tags benchmark). It builds
// the in-process answers to verify requests from the registry: the request is matched
// to the verify block it was built from, the credential is read back from the request
// the way its auth scheme applied it, and the answer satisfies that block's matchers,
// so the normal response handling of live.go classifies it.

// benchHook makes the benchmark responder answer the verify requests of c. When no
// ground truth is set (a library caller; the CLI loads it at startup) it loads the file
// named by TOKENHOUND_BENCH_TRUTH with the same checks as the CLI, and a failure is a
// setup error with fixed text, never an empty truth.
func benchHook(c *netx.Client, reg *registry.Registry) error {
	if netx.CurrentBenchTruth() == nil {
		truth, err := benchtruth.LoadEnv(os.LookupEnv, reg)
		if err != nil {
			return err
		}
		netx.SetBenchTruth(truth)
	}
	r := newBenchResponder(reg)
	if !c.SetBenchResponder(r.respond) {
		return netx.NewBenchTruthError("the verify client cannot take the benchmark responder")
	}
	return nil
}

// benchSpec is one verify block and its provider.
type benchSpec struct {
	provider string
	v        registry.Verify
}

// benchResponder answers from the ground truth for the verify blocks of a registry.
type benchResponder struct {
	reg   *registry.Registry
	specs []benchSpec
}

func newBenchResponder(reg *registry.Registry) *benchResponder {
	b := &benchResponder{reg: reg}
	for _, p := range reg.Providers() {
		for _, pt := range p.Patterns {
			if pt.Verify != nil {
				b.specs = append(b.specs, benchSpec{provider: p.ID, v: *pt.Verify})
			}
		}
		if p.Verify != nil {
			b.specs = append(b.specs, benchSpec{provider: p.ID, v: *p.Verify})
		}
	}
	return b
}

// respond returns the answer for req, or nil when no verify block matches it or its
// credential is not in the ground truth (the finding then stays unknown with reason
// not_in_ground_truth).
func (b *benchResponder) respond(req *http.Request) *http.Response {
	for _, s := range b.specs {
		if !specMatches(s.v, req) {
			continue
		}
		cred := presented(req, s.v.Auth)
		if cred == "" {
			continue
		}
		ans, ok := netx.BenchLookup(cred)
		if !ok {
			continue
		}
		p, ok := b.reg.Provider(ans.Provider)
		if !ok || p.ID != s.provider {
			continue
		}
		return benchResponse(req, s.v, ans)
	}
	return nil
}

// specMatches reports whether req is the request v builds: same method, host and
// path. A templated host is expanded with the request's own first label.
func specMatches(v registry.Verify, req *http.Request) bool {
	if !strings.EqualFold(v.Method, req.Method) {
		return false
	}
	host := strings.ToLower(req.URL.Hostname())
	values := map[string]string{}
	if ph := v.Placeholders(); len(ph) > 0 {
		label, _, _ := strings.Cut(host, ".")
		for _, name := range ph {
			values[name] = label
		}
	}
	target, ok := v.Expand(values)
	if !ok {
		return false
	}
	u, err := url.Parse(target)
	if err != nil {
		return false
	}
	return strings.ToLower(u.Hostname()) == host && cleanPath(u.EscapedPath()) == cleanPath(req.URL.EscapedPath())
}

func cleanPath(p string) string {
	if p == "" {
		return "/"
	}
	return p
}

// presented reads the credential back from req as scheme a applied it: the bearer
// token, the named header or query parameter, the basic password (else the user), the
// azure-key or gcp-key header, or the SigV4 access key id. It returns "" when absent.
func presented(req *http.Request, a registry.Auth) string {
	switch a.Scheme {
	case schemeBearer:
		tok, ok := strings.CutPrefix(req.Header.Get("Authorization"), "Bearer ")
		if !ok {
			return ""
		}
		return tok
	case schemeHeader:
		if a.Name == "" {
			return ""
		}
		return req.Header.Get(a.Name)
	case schemeQuery:
		if a.Name == "" {
			return ""
		}
		return req.URL.Query().Get(a.Name)
	case schemeBasic:
		user, pass, ok := req.BasicAuth()
		if !ok {
			return ""
		}
		if pass != "" {
			return pass
		}
		return user
	case schemeAzureKey:
		return req.Header.Get(azureKeyHeader)
	case schemeGCPKey:
		return req.Header.Get(gcpKeyHeader)
	case schemeSigV4:
		_, rest, ok := strings.Cut(req.Header.Get("Authorization"), "Credential=")
		if !ok {
			return ""
		}
		id, _, _ := strings.Cut(rest, "/")
		return id
	}
	return ""
}

// benchResponse builds the synthetic answer: the first live_when status with the
// evidence placed where verify.extract reads it, the first dead_when status, or 429.
func benchResponse(req *http.Request, v registry.Verify, ans netx.BenchAnswer) *http.Response {
	h := http.Header{}
	h.Set("Content-Type", "application/json")
	body := []byte("{}")
	code := http.StatusTooManyRequests
	switch ans.Status {
	case netx.BenchLive:
		code = firstStatus(v.LiveWhen, http.StatusOK)
		if v.Extract != nil {
			body = evidenceBody(v.Extract, ans.Evidence, h)
		}
	case netx.BenchDead:
		code = firstStatus(v.DeadWhen, http.StatusUnauthorized)
	default:
		h.Set("Retry-After", "0")
	}
	if req.Method == http.MethodHead {
		body = nil
	}
	return &http.Response{
		Status:        strconv.Itoa(code) + " " + http.StatusText(code),
		StatusCode:    code,
		Proto:         "HTTP/1.1",
		ProtoMajor:    1,
		ProtoMinor:    1,
		Header:        h,
		Body:          io.NopCloser(bytes.NewReader(body)),
		ContentLength: int64(len(body)),
		Request:       req,
	}
}

func firstStatus(m registry.Matcher, fallback int) int {
	if len(m.Status) > 0 {
		return m.Status[0]
	}
	return fallback
}

// evidenceBody returns the JSON body holding each evidence field at its extractor's
// JSON path, and sets the header extractors on h.
func evidenceBody(ex *registry.Extract, ev netx.BenchEvidence, h http.Header) []byte {
	var doc any = map[string]any{}
	put := func(e *registry.Extractor, val any, header string) {
		switch {
		case e == nil || val == nil:
		case e.Header != "":
			if header != "" {
				h.Set(e.Header, header)
			}
		case e.JSONPath != "":
			doc = setPath(doc, splitPath(e.JSONPath), val)
		}
	}
	str := func(s string) any {
		if s == "" {
			return nil
		}
		return s
	}
	put(ex.Tier, str(ev.Tier), ev.Tier)
	put(ex.Org, str(ev.Org), ev.Org)
	put(ex.Project, str(ev.Project), ev.Project)
	if len(ev.Scopes) > 0 {
		scopes := make([]any, len(ev.Scopes))
		for i, s := range ev.Scopes {
			scopes[i] = s
		}
		put(ex.Scopes, scopes, strings.Join(ev.Scopes, ","))
	}
	if len(ev.Limits) > 0 {
		limits := make(map[string]any, len(ev.Limits))
		for k, v := range ev.Limits {
			limits[k] = v
		}
		put(ex.Limits, limits, headerLimit(ex.Limits, ev.Limits))
	}
	out, err := json.Marshal(doc)
	if err != nil {
		return []byte("{}")
	}
	return out
}

// headerLimit is the one limit a header extractor can carry: the one named like the
// header, else the first by name.
func headerLimit(e *registry.Extractor, limits map[string]any) string {
	if e == nil || e.Header == "" {
		return ""
	}
	keys := make([]string, 0, len(limits))
	for k := range limits {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	pick := keys[0]
	for _, k := range keys {
		if strings.EqualFold(k, e.Header) {
			pick = k
		}
	}
	s, _ := scalar(limits[pick])
	return s
}

// setPath returns cur with val stored at segs, creating objects and arrays on the way.
func setPath(cur any, segs []pathSeg, val any) any {
	if len(segs) == 0 {
		return val
	}
	s := segs[0]
	if s.name != "" {
		m, ok := cur.(map[string]any)
		if !ok {
			m = map[string]any{}
		}
		m[s.name] = setPath(m[s.name], segs[1:], val)
		return m
	}
	if s.index < 0 || s.index > 1024 {
		return cur
	}
	a, _ := cur.([]any)
	for len(a) <= s.index {
		a = append(a, nil)
	}
	a[s.index] = setPath(a[s.index], segs[1:], val)
	return a
}
