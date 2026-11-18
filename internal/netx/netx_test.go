//go:build !benchmark

// A benchmark build (-tags benchmark) has no real verify transport, so these tests
// of it run in default builds only.

package netx

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aiagentpro/tokenhound/internal/netx/netxtest"
)

func TestHappyVerify(t *testing.T) {
	f := newFixture(t, nil)
	c := mustClient(t, PurposeVerify, f.config(), apiHost)
	before := Dials()
	doOK(t, c, get(t, nil, "https://"+apiHost+"/v1/models"))
	if d := Dials() - before; d != 1 {
		t.Errorf("dials = %d, want 1", d)
	}
}

func TestTemplatedHosts(t *testing.T) {
	f := newFixture(t, nil)
	c := mustClient(t, PurposeVerify, f.config())
	for _, h := range []string{"res-1.openai.azure.com", "bedrock.us-east-1.amazonaws.com", "API.EXAMPLE.TEST", "api.example.test:443"} {
		doOK(t, c, get(t, nil, "https://"+h+"/v1/models"))
	}
}

func TestHTTPSchemeRefused(t *testing.T) {
	c := mustClient(t, PurposeVerify, Config{})
	for _, raw := range []string{"http://" + apiHost + "/", "ftp://" + apiHost + "/", "HTTP://" + apiHost + "/"} {
		before := Dials()
		_, err := c.Do(get(t, nil, raw))
		wantCode(t, err, CodeHTTPScheme)
		if Dials() != before {
			t.Errorf("%s dialled", raw)
		}
	}
}

func TestSSRFRefusedBeforeDial(t *testing.T) {
	f := newFixture(t, nil)
	c := mustClient(t, PurposeVerify, f.config())
	type row struct {
		name string
		url  string
		host string // req.Host override
		raw  *url.URL
	}
	rows := []row{
		{name: "not listed", url: "https://other.example.test/"},
		{name: "suffix attack", url: "https://x.openai.azure.com.evil.example/"},
		{name: "fragment attack", url: "https://evil.example#.openai.azure.com/"},
		{name: "ipv4", url: "https://127.0.0.1/"},
		{name: "ipv6", url: "https://[::1]/"},
		{name: "hex ip", url: "https://0x7f.1/"},
		{name: "decimal ip", url: "https://2130706433/"},
		{name: "userinfo", url: "https://user:pw@api.example.test/"},
		{name: "userinfo no password", url: "https://user@api.example.test/"},
		{name: "punycode", url: "https://xn--pi-7ma.example.test/"},
		{name: "non-ascii", raw: &url.URL{Scheme: "https", Host: "\u00e4pi.example.test", Path: "/"}},
		{name: "percent", raw: &url.URL{Scheme: "https", Host: "api%2eexample.test", Path: "/"}},
		{name: "trailing dot", url: "https://api.example.test./"},
		{name: "empty label", raw: &url.URL{Scheme: "https", Host: "api..example.test", Path: "/"}},
		{name: "port 8443", url: "https://api.example.test:8443/"},
		{name: "port 0443", url: "https://api.example.test:0443/"},
		{name: "req.Host differs", url: "https://api.example.test/", host: "evil.example"},
		{name: "template underscore", url: "https://res_1.openai.azure.com/"},
		{name: "template 64 chars", url: "https://" + strings.Repeat("a", 64) + ".openai.azure.com/"},
		{name: "template two labels", url: "https://a.b.openai.azure.com/"},
		{name: "template empty label", raw: &url.URL{Scheme: "https", Host: ".openai.azure.com", Path: "/"}},
		{name: "no host", raw: &url.URL{Scheme: "https", Path: "/"}},
	}
	for _, r := range rows {
		t.Run(r.name, func(t *testing.T) {
			var req *http.Request
			if r.raw != nil {
				req = get(t, nil, "https://placeholder.invalid/")
				req.URL = r.raw
			} else {
				req = get(t, nil, r.url)
			}
			req.Host = r.host
			before := Dials()
			resp, err := c.Do(req)
			if resp != nil {
				_ = resp.Body.Close()
			}
			wantCode(t, err, CodeHostNotAllowed)
			if Dials() != before {
				t.Errorf("dialled %d times", Dials()-before)
			}
			// The bare RoundTripper refuses the same request before any dial.
			_, err = c.Transport().RoundTrip(req)
			wantCode(t, err, CodeHostNotAllowed)
			if Dials() != before {
				t.Errorf("Transport dialled %d times", Dials()-before)
			}
		})
	}
	// The one allowed row: an uppercase listed host lowercases to the listed host.
	doOK(t, c, get(t, nil, "https://API.EXAMPLE.TEST/"))
}

func TestTransportRoundTripper(t *testing.T) {
	f := newFixture(t, nil)
	c := mustClient(t, PurposeImage, f.config(), apiHost)
	req := get(t, nil, "https://"+apiHost+"/v2/")
	resp, err := c.Transport().RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.Request != req {
		t.Errorf("status %d, request preserved %v", resp.StatusCode, resp.Request == req)
	}
	// A refused request has its body closed.
	body := &closeTracker{Reader: strings.NewReader("x")}
	req = get(t, nil, "http://"+apiHost+"/")
	req.Body = body
	_, err = c.Transport().RoundTrip(req)
	wantCode(t, err, CodeHTTPScheme)
	if !body.closed {
		t.Error("refused request body not closed")
	}
	_, err = c.Transport().RoundTrip(nil)
	wantCode(t, err, CodeConfig)
	_, err = c.Do(nil)
	wantCode(t, err, CodeConfig)
}

type closeTracker struct {
	io.Reader
	closed bool
}

func (c *closeTracker) Close() error { c.closed = true; return nil }

func redirectHandler(target string, hits *atomic.Int32) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		switch r.URL.Path {
		case "/ok":
			_, _ = io.WriteString(w, "ok")
		case "/loop":
			http.Redirect(w, r, "/loop", http.StatusFound)
		default:
			http.Redirect(w, r, target, http.StatusFound)
		}
	})
}

func TestRedirectVerifyNotFollowed(t *testing.T) {
	var hits atomic.Int32
	f := newFixture(t, redirectHandler("https://"+apiHost+"/ok", &hits))
	c := mustClient(t, PurposeVerify, f.config())
	resp, err := c.Do(get(t, nil, "https://"+apiHost+"/start"))
	if resp != nil {
		t.Error("response returned with a redirect error")
	}
	e := netxErr(t, err, CodeRedirect)
	if e.Host != apiHost || e.Purpose != PurposeVerify {
		t.Errorf("error = %#v", e)
	}
	if hits.Load() != 1 {
		t.Errorf("server hits = %d, want 1 (redirect followed)", hits.Load())
	}
}

func TestRedirectOtherPurpose(t *testing.T) {
	var hits atomic.Int32
	f := newFixture(t, redirectHandler("https://other.example.test/ok", &hits))
	c := mustClient(t, PurposeRegistry, f.config())
	before := Dials()
	_, err := c.Do(get(t, nil, "https://"+apiHost+"/start"))
	wantCode(t, err, CodeHostNotAllowed)
	if d := Dials() - before; d != 1 {
		t.Errorf("dials = %d, want 1 (the off-list hop must not dial)", d)
	}
	// Too many hops.
	_, err = c.Do(get(t, nil, "https://"+apiHost+"/loop"))
	wantCode(t, err, CodeRedirect)
}

func TestRedirectVerifyTransportPlainClient(t *testing.T) {
	var hits atomic.Int32
	f := newFixture(t, redirectHandler("https://"+apiHost+"/ok", &hits))
	c := mustClient(t, PurposeVerify, f.config())
	hc := &http.Client{Transport: c.Transport()}
	resp, err := hc.Do(get(t, nil, "https://"+apiHost+"/start"))
	if resp != nil {
		_ = resp.Body.Close()
	}
	wantCode(t, err, CodeRedirect)
	if hits.Load() != 1 {
		t.Errorf("server hits = %d, want 1 (redirect followed)", hits.Load())
	}
}

func TestRedirectHopLimit(t *testing.T) {
	f := newFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// /hop/N/K redirects K-N more times, then answers ok.
		var n, k int
		if _, err := fmt.Sscanf(r.URL.Path, "/hop/%d/%d", &n, &k); err != nil || n >= k {
			_, _ = io.WriteString(w, "ok")
			return
		}
		http.Redirect(w, r, fmt.Sprintf("/hop/%d/%d", n+1, k), http.StatusFound)
	}))
	c := mustClient(t, PurposeRegistry, f.config())
	doOK(t, c, get(t, nil, "https://"+apiHost+"/hop/0/5"))
	_, err := c.Do(get(t, nil, "https://"+apiHost+"/hop/0/6"))
	wantCode(t, err, CodeRedirect)
}

func TestDialAddrsLoopbackOnly(t *testing.T) {
	for addr, ok := range map[string]bool{
		"127.0.0.1:443": true, "[::1]:8443": true, "127.0.0.2:1": true,
		"10.0.0.1:443": false, "example.test:443": false, "localhost:443": false,
		"127.0.0.1": false, "127.0.0.1:": false, "": false, "[::1]": false,
	} {
		_, err := New(PurposeVerify, Config{DialAddrs: map[string]string{apiHost + ":443": addr}}, mustAllow(t, apiHost))
		if ok && err != nil {
			t.Errorf("%q refused: %v", addr, err)
		}
		if !ok {
			wantCode(t, err, CodeConfig)
		}
	}
}

func TestBodyReadErrorTyped(t *testing.T) {
	done := make(chan struct{})
	t.Cleanup(func() { close(done) })
	f := newFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "partial")
		w.(http.Flusher).Flush()
		select {
		case <-r.Context().Done():
			// Abort the connection instead of ending the body cleanly, so the client
			// can never read a complete body and the test cannot race to nil.
			panic(http.ErrAbortHandler)
		case <-done:
		}
	}))
	cfg := f.config()
	cfg.Timeout = 100 * time.Millisecond
	for _, via := range []string{"Do", "Transport"} {
		t.Run(via, func(t *testing.T) {
			c := mustClient(t, PurposeVerify, cfg)
			var (
				resp *http.Response
				err  error
			)
			if via == "Do" {
				resp, err = c.Do(get(t, nil, "https://"+apiHost+"/"))
			} else {
				ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
				defer cancel()
				resp, err = c.Transport().RoundTrip(get(t, ctx, "https://"+apiHost+"/"))
			}
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = resp.Body.Close() }()
			_, err = io.ReadAll(resp.Body)
			wantCode(t, err, CodeTimeout)
		})
	}
}

func TestRedirectAllowedHopFollowed(t *testing.T) {
	var hits atomic.Int32
	f := newFixture(t, redirectHandler("https://res-1.openai.azure.com/ok", &hits))
	c := mustClient(t, PurposeForge, f.config())
	doOK(t, c, get(t, nil, "https://"+apiHost+"/start"))
	if hits.Load() != 2 {
		t.Errorf("hits = %d, want 2", hits.Load())
	}
}

func TestProxyConnectWithCredentials(t *testing.T) {
	f := newFixture(t, nil)
	const pw = "s3cret-proxy-pw"
	px := netxtest.NewProxy(t, f.addrs, netxtest.BasicAuth("u", pw))
	cfg := f.config()
	cfg.HTTPSProxy = px.URL("u", pw)
	c := mustClient(t, PurposeVerify, cfg)
	before := Dials()
	doOK(t, c, get(t, nil, "https://"+apiHost+"/v1/models"))
	if got := px.Connects(); len(got) != 1 || got[0] != apiHost+":443" {
		t.Errorf("connects = %q", got)
	}
	if got := px.Auth(); len(got) != 1 || got[0] != netxtest.BasicAuth("u", pw) {
		t.Errorf("auth = %q", got)
	}
	if d := Dials() - before; d != 1 {
		t.Errorf("dials = %d, want 1", d)
	}
}

func TestProxyWithoutCredentials(t *testing.T) {
	f := newFixture(t, nil)
	px := netxtest.NewProxy(t, f.addrs, "")
	cfg := f.config()
	cfg.HTTPSProxy = px.URL("", "")
	c := mustClient(t, PurposeVerify, cfg)
	doOK(t, c, get(t, nil, "https://"+apiHost+"/"))
	if got := px.Auth(); len(got) != 1 || got[0] != "" {
		t.Errorf("auth = %q, want one empty", got)
	}
}

func TestProxyWrongCredentials(t *testing.T) {
	f := newFixture(t, nil)
	px := netxtest.NewProxy(t, f.addrs, netxtest.BasicAuth("u", "right"))
	cfg := f.config()
	cfg.HTTPSProxy = px.URL("u", "wrong")
	c := mustClient(t, PurposeVerify, cfg)
	_, err := c.Do(get(t, nil, "https://"+apiHost+"/"))
	wantCode(t, err, CodeNetwork)
}

func TestNoProxyBypass(t *testing.T) {
	for _, np := range []string{apiHost, ".example.test", "example.test", "*", apiHost + ":443", " 10.0.0.0/8 , API.EXAMPLE.TEST ", "*.example.test"} {
		t.Run(np, func(t *testing.T) {
			f := newFixture(t, nil)
			px := netxtest.NewProxy(t, f.addrs, "")
			cfg := f.config()
			cfg.HTTPSProxy = px.URL("", "")
			cfg.NoProxy = np
			c := mustClient(t, PurposeVerify, cfg)
			doOK(t, c, get(t, nil, "https://"+apiHost+"/"))
			if got := px.Connects(); len(got) != 0 {
				t.Errorf("proxy saw %q", got)
			}
		})
	}
	for _, np := range []string{apiHost + ":8443", "127.0.0.1", "::1", "other.example.test", "test.example", "[::1]:443"} {
		t.Run("proxied/"+np, func(t *testing.T) {
			f := newFixture(t, nil)
			px := netxtest.NewProxy(t, f.addrs, "")
			cfg := f.config()
			cfg.HTTPSProxy = px.URL("", "")
			cfg.NoProxy = np
			c := mustClient(t, PurposeVerify, cfg)
			doOK(t, c, get(t, nil, "https://"+apiHost+"/"))
			if got := px.Connects(); len(got) != 1 {
				t.Errorf("proxy saw %q, want one CONNECT", got)
			}
		})
	}
}

func TestNoProxyMatch(t *testing.T) {
	n := parseNoProxy("example.test:8443, .corp.test, , 192.168.0.0/16, fe80::/10, [::1]:443, dot.test.")
	if n.all || len(n.entries) != 3 {
		t.Fatalf("parsed %+v", n)
	}
	if !parseNoProxy("*:443").all || !parseNoProxy("x.test, *:443").match("anything.test", "") {
		t.Error("*:443 does not match everything")
	}
	for _, tc := range []struct {
		host, port string
		want       bool
	}{
		{"example.test", "8443", true},
		{"a.example.test", "8443", true},
		{"example.test", "", false},
		{"corp.test", "", true},
		{"x.corp.test", "443", true},
		{"xcorp.test", "", false},
		{"dot.test", "", true},
		{"a.dot.test", "443", true},
	} {
		if got := n.match(tc.host, tc.port); got != tc.want {
			t.Errorf("match(%q, %q) = %v, want %v", tc.host, tc.port, got, tc.want)
		}
	}
}

func TestProxyEnv(t *testing.T) {
	f := newFixture(t, nil)
	px := netxtest.NewProxy(t, f.addrs, "")

	t.Run("FromEnv false ignores env", func(t *testing.T) {
		t.Setenv("HTTPS_PROXY", px.URL("", ""))
		t.Setenv("https_proxy", px.URL("", ""))
		c := mustClient(t, PurposeVerify, f.config())
		doOK(t, c, get(t, nil, "https://"+apiHost+"/"))
		if len(px.Connects()) != 0 {
			t.Fatal("env proxy used with FromEnv false")
		}
	})
	t.Run("HTTP_PROXY and ALL_PROXY never read", func(t *testing.T) {
		t.Setenv("HTTPS_PROXY", "")
		t.Setenv("https_proxy", "")
		t.Setenv("HTTP_PROXY", px.URL("", ""))
		t.Setenv("ALL_PROXY", px.URL("", ""))
		cfg := f.config()
		cfg.FromEnv = true
		c := mustClient(t, PurposeVerify, cfg)
		doOK(t, c, get(t, nil, "https://"+apiHost+"/"))
		if len(px.Connects()) != 0 {
			t.Fatal("HTTP_PROXY or ALL_PROXY used")
		}
	})
	for _, name := range []string{"HTTPS_PROXY", "https_proxy"} {
		t.Run("FromEnv true "+name, func(t *testing.T) {
			t.Setenv("HTTPS_PROXY", "")
			t.Setenv("https_proxy", "")
			t.Setenv("NO_PROXY", "")
			t.Setenv("no_proxy", "")
			t.Setenv(name, px.URL("", ""))
			n := len(px.Connects())
			cfg := f.config()
			cfg.FromEnv = true
			c := mustClient(t, PurposeVerify, cfg)
			doOK(t, c, get(t, nil, "https://"+apiHost+"/"))
			if len(px.Connects()) != n+1 {
				t.Fatal("env proxy not used with FromEnv true")
			}
		})
	}
	for _, name := range []string{"NO_PROXY", "no_proxy"} {
		t.Run("FromEnv "+name, func(t *testing.T) {
			t.Setenv("HTTPS_PROXY", px.URL("", ""))
			t.Setenv("NO_PROXY", "")
			t.Setenv("no_proxy", "")
			t.Setenv(name, apiHost)
			n := len(px.Connects())
			cfg := f.config()
			cfg.FromEnv = true
			c := mustClient(t, PurposeVerify, cfg)
			doOK(t, c, get(t, nil, "https://"+apiHost+"/"))
			if len(px.Connects()) != n {
				t.Fatal("env no_proxy not honoured")
			}
		})
	}
	t.Run("Config wins over env", func(t *testing.T) {
		t.Setenv("HTTPS_PROXY", "socks5://ignored")
		t.Setenv("NO_PROXY", "*")
		n := len(px.Connects())
		cfg := f.config()
		cfg.FromEnv = true
		cfg.HTTPSProxy = px.URL("", "")
		cfg.NoProxy = "unrelated.test"
		c := mustClient(t, PurposeVerify, cfg)
		doOK(t, c, get(t, nil, "https://"+apiHost+"/"))
		if len(px.Connects()) != n+1 {
			t.Fatal("Config proxy not used")
		}
	})
}

func TestBadProxy(t *testing.T) {
	const pw = "hunter2-proxy-password"
	for _, raw := range []string{
		"ftp://u:" + pw + "@x", "socks5://u:" + pw + "@x", "http://u:" + pw + "@[::1",
		"http://u:" + pw + "@", "http://u:" + pw + "@:8080", "http://%zz:" + pw + "@x",
	} {
		_, err := New(PurposeVerify, Config{HTTPSProxy: raw}, mustAllow(t, apiHost))
		wantCode(t, err, CodeConfig)
		if strings.Contains(err.Error(), pw) {
			t.Errorf("%q: error text holds the password", raw)
		}
	}
}

func TestProxyParse(t *testing.T) {
	px, err := newProxy(PurposeVerify, Config{HTTPSProxy: "proxy.corp.test:3128"})
	if err != nil || px.url.String() != "http://proxy.corp.test:3128" || !px.creds.IsZero() {
		t.Fatalf("bare host:port: %v %v", px, err)
	}
	px, err = newProxy(PurposeVerify, Config{HTTPSProxy: "https://u:p@proxy.corp.test/path?q=1"})
	if err != nil || px.url.String() != "https://proxy.corp.test" || px.creds.Reveal() != "u:p" {
		t.Fatalf("https proxy: %v %v", px.url, err)
	}
	px, err = newProxy(PurposeVerify, Config{HTTPSProxy: "http://onlyuser@proxy.corp.test"})
	if err != nil || px.creds.Reveal() != "onlyuser:" {
		t.Fatalf("user only: %v", err)
	}
	h, err := px.connectHeader(context.Background(), px.url, "x:443")
	if err != nil || h.Get("Proxy-Authorization") != netxtest.BasicAuth("onlyuser", "") {
		t.Fatalf("connect header %v %v", h, err)
	}
}

func TestCABundle(t *testing.T) {
	f := newFixture(t, nil)
	cfg := f.config()
	cfg.CABundle = nil
	c := mustClient(t, PurposeVerify, cfg)
	_, err := c.Do(get(t, nil, "https://"+apiHost+"/"))
	wantCode(t, err, CodeTLS)

	cfg.CABundle = []byte("not a certificate")
	_, err = New(PurposeVerify, cfg, mustAllow(t, apiHost))
	wantCode(t, err, CodeConfig)

	doOK(t, mustClient(t, PurposeVerify, f.config()), get(t, nil, "https://"+apiHost+"/"))
}

func TestTLSBelow12Refused(t *testing.T) {
	ca := netxtest.NewCA(t)
	srv := netxtest.NewTLSServerConfig(t, ca, okHandler(), func(c *tls.Config) { c.MaxVersion = tls.VersionTLS11 }, testHosts...)
	c := mustClient(t, PurposeVerify, Config{CABundle: ca.PEM(), DialAddrs: hostAddrs(srv.Listener.Addr().String())})
	_, err := c.Do(get(t, nil, "https://"+apiHost+"/"))
	wantCode(t, err, CodeTLS)
}

func TestWrongHostCertificate(t *testing.T) {
	ca := netxtest.NewCA(t)
	srv := netxtest.NewTLSServer(t, ca, okHandler(), "unrelated.example.test")
	c := mustClient(t, PurposeVerify, Config{CABundle: ca.PEM(), DialAddrs: hostAddrs(srv.Listener.Addr().String())})
	_, err := c.Do(get(t, nil, "https://"+apiHost+"/"))
	wantCode(t, err, CodeTLS)
}

// blockingHandler blocks until the request is done or the test ends.
func blockingHandler(t *testing.T) http.Handler {
	done := make(chan struct{})
	t.Cleanup(func() { close(done) })
	return http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-done:
		}
	})
}

func TestTimeout(t *testing.T) {
	f := newFixture(t, blockingHandler(t))
	cfg := f.config()
	cfg.Timeout = 50 * time.Millisecond
	c := mustClient(t, PurposeVerify, cfg)
	start := time.Now()
	_, err := c.Do(get(t, nil, "https://"+apiHost+"/"))
	e := netxErr(t, err, CodeTimeout)
	if !e.Timeout() || !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("timeout error: Timeout()=%v Is(DeadlineExceeded)=%v", e.Timeout(), errors.Is(err, context.DeadlineExceeded))
	}
	if time.Since(start) > 5*time.Second {
		t.Error("timeout not enforced")
	}
}

func TestContextDeadline(t *testing.T) {
	f := newFixture(t, blockingHandler(t))
	c := mustClient(t, PurposeVerify, f.config())
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	_, err := c.Do(get(t, ctx, "https://"+apiHost+"/"))
	wantCode(t, err, CodeTimeout)
}

func TestCanceled(t *testing.T) {
	f := newFixture(t, blockingHandler(t))
	c := mustClient(t, PurposeVerify, f.config())
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := c.Do(get(t, ctx, "https://"+apiHost+"/"))
	wantCode(t, err, CodeCanceled)
	if !errors.Is(err, context.Canceled) {
		t.Error("canceled error does not match context.Canceled")
	}

	ctx, cancel = context.WithCancel(context.Background())
	time.AfterFunc(50*time.Millisecond, cancel)
	_, err = c.Do(get(t, ctx, "https://"+apiHost+"/"))
	wantCode(t, err, CodeCanceled)
}

// closedAddr returns a loopback address nothing listens on.
func closedAddr(t *testing.T) string {
	t.Helper()
	var lc net.ListenConfig
	l, err := lc.Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	_ = l.Close()
	return addr
}

func TestRefused(t *testing.T) {
	c := mustClient(t, PurposeVerify, Config{DialAddrs: map[string]string{apiHost + ":443": closedAddr(t)}})
	before := Dials()
	_, err := c.Do(get(t, nil, "https://"+apiHost+"/"))
	e := netxErr(t, err, CodeRefused)
	if e.Host != apiHost {
		t.Errorf("host = %q", e.Host)
	}
	if Dials() == before {
		t.Error("dial not counted")
	}
}

func TestDNSSeam(t *testing.T) {
	cfg := Config{dial: func(context.Context, string, string) (net.Conn, error) {
		return nil, &net.DNSError{Err: "no such host", Name: apiHost, IsNotFound: true}
	}}
	c := mustClient(t, PurposeVerify, cfg)
	_, err := c.Do(get(t, nil, "https://"+apiHost+"/"))
	wantCode(t, err, CodeDNS)
}

func TestNegativeTimeout(t *testing.T) {
	_, err := New(PurposeVerify, Config{Timeout: -1}, mustAllow(t, apiHost))
	wantCode(t, err, CodeConfig)
}
