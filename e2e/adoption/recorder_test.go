//go:build e2e

package adoption_test

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/aiagentpro/tokenhound/internal/netx"
	"github.com/aiagentpro/tokenhound/internal/netx/netxtest"
)

// request is one HTTP request that reached the stand-in verify server.
type request struct {
	Host, Method, Path string
	BodyBytes          int
}

// recorder is the egress recorder: a strict CONNECT proxy on loopback that records
// every host a process asks it for, and tunnels only the registry's verify hosts to
// one local TLS server (a test CA signs its certificate for all of them). Any other
// host is recorded and refused. The binary reaches it through
// TOKENHOUND_NETWORK_HTTPS_PROXY and HTTPS_PROXY, and trusts the test CA through
// TOKENHOUND_NETWORK_CA_BUNDLE.
type recorder struct {
	t      *testing.T
	proxy  *netxtest.Proxy
	caFile string

	mu       sync.Mutex
	requests []request
}

// answer decides the stand-in server's response to one verify request.
type answer func(r *http.Request) (status int, header http.Header)

// liveOpenAIOnly answers 200 (with an organization header) for api.openai.com and 401
// everywhere else: OpenAI keys are live, every other key is dead.
func liveOpenAIOnly(r *http.Request) (int, http.Header) {
	if strings.EqualFold(hostOnly(r.Host), "api.openai.com") {
		return http.StatusOK, http.Header{"Openai-Organization": {"org-e2e"}}
	}
	return http.StatusUnauthorized, nil
}

func newRecorder(t *testing.T, respond answer) *recorder {
	t.Helper()
	rec := &recorder{t: t}
	ca := netxtest.NewCA(t)
	hs := verifyHosts(t)
	srv := netxtest.NewTLSServer(t, ca, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n, _ := io.Copy(io.Discard, r.Body)
		rec.mu.Lock()
		rec.requests = append(rec.requests, request{Host: hostOnly(r.Host), Method: r.Method, Path: r.URL.Path, BodyBytes: int(n)})
		rec.mu.Unlock()
		status, header := respond(r)
		for k, v := range header {
			w.Header()[k] = v
		}
		w.WriteHeader(status)
	}), hs...)
	dial := map[string]string{}
	for _, h := range hs {
		dial[h+":443"] = srv.Listener.Addr().String()
	}
	rec.proxy = netxtest.NewStrictProxy(t, dial, "")
	rec.caFile = filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(rec.caFile, ca.PEM(), 0o600); err != nil {
		t.Fatal(err)
	}
	return rec
}

// vars is the environment that routes every HTTPS request of the binary through the
// recorder.
func (rec *recorder) vars() []string {
	u := rec.proxy.URL("", "")
	return []string{
		"TOKENHOUND_NETWORK_HTTPS_PROXY=" + u,
		"TOKENHOUND_NETWORK_CA_BUNDLE=" + rec.caFile,
		"HTTPS_PROXY=" + u, "https_proxy=" + u,
	}
}

// hosts returns the distinct hosts asked for so far, sorted, without ports.
func (rec *recorder) hosts() []string {
	var out []string
	for _, c := range rec.proxy.Connects() {
		if h := hostOnly(c); !slices.Contains(out, h) {
			out = append(out, h)
		}
	}
	slices.Sort(out)
	return out
}

// connects returns how many CONNECT requests the recorder has seen.
func (rec *recorder) connects() int { return len(rec.proxy.Connects()) }

// seen returns a copy of the requests that reached the stand-in server.
func (rec *recorder) seen() []request {
	rec.mu.Lock()
	defer rec.mu.Unlock()
	return slices.Clone(rec.requests)
}

// hostOnly drops a :port suffix and lowercases the host.
func hostOnly(hostport string) string {
	h := hostport
	if i := strings.LastIndex(h, ":"); i > 0 && !strings.Contains(h[i:], "]") {
		h = h[:i]
	}
	return strings.ToLower(h)
}

// decoyHost is a host no registry verify block declares.
const decoyHost = "decoy.example.invalid"

// probeDecoy is the recorder's negative control: a request to a host that is not a
// verify host, sent through the same proxy settings the binary gets, must be logged
// by the recorder and refused (never tunnelled to the stand-in server). It goes through
// internal/netx, the only HTTP client the binary has.
func (rec *recorder) probeDecoy(t *testing.T) {
	t.Helper()
	allow, err := netx.NewAllowlist(decoyHost)
	if err != nil {
		t.Fatal(err)
	}
	c, err := netx.New(netx.PurposeVerify, netx.Config{HTTPSProxy: rec.proxy.URL("", ""), CABundle: mustRead(t, rec.caFile)}, allow)
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseIdleConnections()
	req, err := http.NewRequest(http.MethodGet, "https://"+decoyHost+"/v1/models", nil)
	if err != nil {
		t.Fatal(err)
	}
	before := len(rec.seen())
	if resp, err := c.Do(req); err == nil {
		_ = resp.Body.Close()
		t.Fatalf("the recorder tunnelled a request to %s (status %d), want it refused", decoyHost, resp.StatusCode)
	}
	if !slices.Contains(rec.hosts(), decoyHost) {
		t.Fatalf("the recorder did not log the CONNECT to %s (hosts %v): it would not see a stray host", decoyHost, rec.hosts())
	}
	if len(rec.seen()) != before {
		t.Fatalf("a request to %s reached the stand-in verify server", decoyHost)
	}
}
