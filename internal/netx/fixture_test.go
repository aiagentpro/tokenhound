//go:build !benchmark

package netx

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/aiagentpro/tokenhound/internal/netx/netxtest"
)

// The TLS test server fixture. A benchmark build (-tags benchmark) never dials, so its
// tests of the real transport, and this fixture, exist in default builds only.

// testHosts are the DNS names on the test server's leaf certificate.
var testHosts = []string{apiHost, "res-1.openai.azure.com", "bedrock.us-east-1.amazonaws.com", "other.example.test"}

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
