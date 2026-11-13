package netx

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/aiagentpro/tokenhound/internal/netx/netxtest"
)

// The tests in this package never call t.Parallel: several assert that the
// process-wide dial counter did not move.

const apiHost = "api.example.test"

// testHosts are the DNS names on the test server's leaf certificate.
var testHosts = []string{apiHost, "res-1.openai.azure.com", "bedrock.us-east-1.amazonaws.com", "other.example.test"}

// testAllow is the allowlist most tests use.
var testAllow = []string{apiHost, "*.openai.azure.com", "bedrock.*.amazonaws.com"}

type fixture struct {
	ca    *netxtest.CA
	srv   *httptest.Server
	addrs map[string]string
}

// newFixture starts a TLS server for handler (200 "ok" when nil) and maps every
// test host to it.
func newFixture(t *testing.T, handler http.Handler) *fixture {
	t.Helper()
	if handler == nil {
		handler = okHandler()
	}
	ca := netxtest.NewCA(t)
	srv := netxtest.NewTLSServer(t, ca, handler, testHosts...)
	return &fixture{ca: ca, srv: srv, addrs: hostAddrs(srv.Listener.Addr().String())}
}

func hostAddrs(addr string) map[string]string {
	m := map[string]string{}
	for _, h := range testHosts {
		m[h+":443"] = addr
	}
	return m
}

func okHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "ok") })
}

// config returns a Config trusting the fixture CA and dialling the fixture server.
func (f *fixture) config() Config {
	return Config{CABundle: f.ca.PEM(), DialAddrs: f.addrs}
}

func mustAllow(t *testing.T, patterns ...string) *Allowlist {
	t.Helper()
	a, err := NewAllowlist(patterns...)
	if err != nil {
		t.Fatalf("NewAllowlist(%q): %v", patterns, err)
	}
	return a
}

func mustClient(t *testing.T, p Purpose, cfg Config, patterns ...string) *Client {
	t.Helper()
	if patterns == nil {
		patterns = testAllow
	}
	c, err := New(p, cfg, mustAllow(t, patterns...))
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(c.CloseIdleConnections)
	return c
}

func get(t *testing.T, ctx context.Context, raw string) *http.Request {
	t.Helper()
	if ctx == nil {
		ctx = context.Background()
	}
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("parse %q: %v", raw, err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://placeholder.invalid/", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.URL = u
	req.Host = ""
	return req
}

// doOK sends req and requires a 200 with body "ok".
func doOK(t *testing.T, c *Client, req *http.Request) {
	t.Helper()
	resp, err := c.Do(req)
	if err != nil {
		t.Fatalf("Do(%s): %v", req.URL.Hostname(), err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK || string(b) != "ok" {
		t.Fatalf("status %d body %q", resp.StatusCode, b)
	}
}

// wantCode requires err to be a *Error with code.
func wantCode(t *testing.T, err error, code Code) {
	t.Helper()
	_ = netxErr(t, err, code)
}

// netxErr requires err to be a *Error with code and returns it.
func netxErr(t *testing.T, err error, code Code) *Error {
	t.Helper()
	var ne *Error
	if !errors.As(err, &ne) {
		t.Fatalf("error %T %v is not a *netx.Error", err, err)
	}
	if ne.Code != code {
		t.Fatalf("code = %q, want %q (%v)", ne.Code, code, err)
	}
	return ne
}
