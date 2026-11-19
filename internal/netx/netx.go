package netx

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"time"

	"github.com/aiagentpro/tokenhound/internal/secret"
)

const (
	defaultTimeout   = 30 * time.Second
	dialTimeout      = 10 * time.Second
	handshakeTimeout = 10 * time.Second
	maxHeaderBytes   = 1 << 20
	maxRedirects     = 5
)

// Config holds the transport settings. It mirrors the transport fields of
// tokenhound.NetworkOptions plus a timeout and a test hook.
type Config struct {
	// HTTPSProxy is the proxy URL (http or https scheme; a bare host:port means
	// http). Userinfo becomes Basic proxy credentials held as a secret.Secret.
	HTTPSProxy string
	// NoProxy is a comma list of hosts that bypass the proxy: "*", a host, a domain
	// with or without a leading dot (matching its subdomains too), each optionally
	// with ":port". IP and CIDR entries never match, since hosts are never IPs.
	NoProxy string
	// CABundle is PEM data appended to the system certificate pool.
	CABundle []byte
	// FromEnv reads HTTPS_PROXY/https_proxy and NO_PROXY/no_proxy for the fields
	// above that are empty. HTTP_PROXY and ALL_PROXY are never read.
	FromEnv bool
	// Timeout bounds a whole request, response headers included; 0 means 30s.
	Timeout time.Duration
	// DialAddrs maps a dial address "host:port" to the address actually dialled.
	// It is a test hook: every value must be "ip:port" with a loopback IP literal,
	// else New fails with code config. TLS still verifies the requested host name.
	DialAddrs map[string]string

	// dial replaces the dialer in internal tests.
	dial func(ctx context.Context, network, addr string) (net.Conn, error)
}

// dials counts every dial attempt by every netx client in the process.
var dials atomic.Uint64

// Dials returns the number of dial attempts made by netx clients in this process.
// Tests use it to prove that a run made no network calls.
func Dials() uint64 { return dials.Load() }

// Client is an HTTP client bound to one purpose and one allowlist.
type Client struct {
	purpose Purpose
	hc      *http.Client
	rt      *checker
}

// New returns a client for purpose p that reaches only hosts in allow. It fails
// with code purpose for an unknown purpose and code config for a nil allowlist, a
// bad proxy URL, a CA bundle without certificates, a negative timeout or a DialAddrs
// value that is not a loopback ip:port.
func New(p Purpose, cfg Config, allow *Allowlist) (*Client, error) {
	if !p.Valid() {
		return nil, newError(CodePurpose, "", "")
	}
	if allow == nil || cfg.Timeout < 0 || !loopbackAddrs(cfg.DialAddrs) {
		return nil, newError(CodeConfig, p, "")
	}
	pool, err := x509.SystemCertPool()
	if err != nil || pool == nil {
		pool = x509.NewCertPool()
	}
	if len(cfg.CABundle) > 0 && !pool.AppendCertsFromPEM(cfg.CABundle) {
		return nil, newError(CodeConfig, p, "")
	}
	px, err := newProxy(p, cfg)
	if err != nil {
		return nil, err
	}
	timeout := cfg.Timeout
	if timeout == 0 {
		timeout = defaultTimeout
	}
	tr := &http.Transport{
		Proxy:                  px.forRequest,
		GetProxyConnectHeader:  px.connectHeader,
		DialContext:            countingDial(cfg),
		TLSClientConfig:        &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: pool},
		ForceAttemptHTTP2:      true,
		TLSHandshakeTimeout:    handshakeTimeout,
		ResponseHeaderTimeout:  timeout,
		MaxResponseHeaderBytes: maxHeaderBytes,
		IdleConnTimeout:        90 * time.Second,
		MaxIdleConns:           16,
	}
	rt := &checker{purpose: p, allow: allow, next: transportFor(p, tr)}
	hc := &http.Client{Transport: rt, Timeout: timeout, CheckRedirect: redirectPolicy(p)}
	return &Client{purpose: p, hc: hc, rt: rt}, nil
}

// loopbackAddrs reports whether every value of m is "ip:port" with a loopback IP
// literal and a port.
func loopbackAddrs(m map[string]string) bool {
	for _, v := range m {
		h, port, err := net.SplitHostPort(v)
		if err != nil || port == "" {
			return false
		}
		if ip := net.ParseIP(h); ip == nil || !ip.IsLoopback() {
			return false
		}
	}
	return true
}

// countingDial returns the transport dial func: it counts the attempt, applies
// DialAddrs and dials.
func countingDial(cfg Config) func(ctx context.Context, network, addr string) (net.Conn, error) {
	addrs := make(map[string]string, len(cfg.DialAddrs))
	for k, v := range cfg.DialAddrs {
		addrs[strings.ToLower(k)] = v
	}
	dial := cfg.dial
	if dial == nil {
		d := &net.Dialer{Timeout: dialTimeout, KeepAlive: 30 * time.Second}
		dial = d.DialContext
	}
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		dials.Add(1)
		if a, ok := addrs[strings.ToLower(addr)]; ok {
			addr = a
		}
		return dial(ctx, network, addr)
	}
}

// redirectPolicy never follows a redirect for verify (Do turns the 3xx into code
// redirect) and follows at most maxRedirects hops otherwise, each checked again by
// the checking RoundTripper.
func redirectPolicy(p Purpose) func(*http.Request, []*http.Request) error {
	return func(req *http.Request, via []*http.Request) error {
		if p == PurposeVerify {
			return http.ErrUseLastResponse
		}
		if len(via) > maxRedirects {
			return newError(CodeRedirect, p, strings.ToLower(req.URL.Hostname()))
		}
		return nil
	}
}

// Do sends req. Every error is a *Error, including errors from reading or closing
// the response body; the original error, which may hold the full URL, is discarded.
// For purpose verify a 3xx response with a Location is closed and returned as code
// redirect.
func (c *Client) Do(req *http.Request) (*http.Response, error) {
	if req == nil || req.URL == nil {
		return nil, newError(CodeConfig, c.purpose, "")
	}
	host := strings.ToLower(req.URL.Hostname())
	resp, err := c.hc.Do(req)
	if err != nil {
		return nil, classify(c.purpose, host, err, false)
	}
	// The checking RoundTripper already refused a verify redirect.
	resp.Body = &body{rc: resp.Body, purpose: c.purpose, host: host}
	return resp, nil
}

// body turns every response body error except io.EOF into a *Error.
type body struct {
	rc      io.ReadCloser
	purpose Purpose
	host    string
}

func (b *body) Read(p []byte) (int, error) {
	n, err := b.rc.Read(p)
	if err != nil && err != io.EOF {
		return n, classify(b.purpose, b.host, err, false)
	}
	return n, err
}

func (b *body) Close() error {
	if err := b.rc.Close(); err != nil {
		return classify(b.purpose, b.host, err, false)
	}
	return nil
}

// isRedirect reports whether resp is a 3xx with a Location header.
func isRedirect(resp *http.Response) bool {
	return resp.StatusCode >= 300 && resp.StatusCode < 400 && resp.Header.Get("Location") != ""
}

// Transport returns the checking RoundTripper for libraries that take one. It
// enforces the scheme, host and allowlist checks before any dial on every hop, like
// Do. For purpose verify it closes any 3xx response with a Location and returns code
// redirect, so no client can follow it. Other purposes leave redirect limits to the
// caller's client. Only response headers are bounded (by Config.Timeout): callers own
// the overall request and body deadline (a context deadline or a client timeout).
func (c *Client) Transport() http.RoundTripper { return c.rt }

// CloseIdleConnections closes idle keep-alive connections.
func (c *Client) CloseIdleConnections() { c.rt.next.CloseIdleConnections() }

// roundTripCloser is what a checker sends through: the real *http.Transport, or in a
// benchmark build (-tags benchmark) the in-process transport of transport_benchmark.go.
type roundTripCloser interface {
	http.RoundTripper
	CloseIdleConnections()
}

// checker is the RoundTripper that refuses a request before any dial unless its URL
// is https, carries no userinfo, targets port 443 and an allowed host.
type checker struct {
	purpose Purpose
	allow   *Allowlist
	next    roundTripCloser
}

// RoundTrip checks req and sends a copy with the host lowercased.
func (c *checker) RoundTrip(req *http.Request) (*http.Response, error) {
	host, e := c.check(req)
	if e != nil {
		if req != nil && req.Body != nil {
			_ = req.Body.Close()
		}
		return nil, e
	}
	var tlsFailed atomic.Bool
	trace := &httptrace.ClientTrace{TLSHandshakeDone: func(_ tls.ConnectionState, err error) {
		if err != nil {
			tlsFailed.Store(true)
		}
	}}
	out := req.Clone(httptrace.WithClientTrace(req.Context(), trace))
	out.URL.Host = host
	if port := req.URL.Port(); port != "" {
		out.URL.Host = host + ":" + port
	}
	out.Host = ""
	resp, err := c.next.RoundTrip(out)
	if err != nil {
		return nil, classify(c.purpose, host, err, tlsFailed.Load())
	}
	if c.purpose == PurposeVerify && isRedirect(resp) {
		_ = resp.Body.Close()
		return nil, newError(CodeRedirect, c.purpose, host)
	}
	resp.Request = req
	resp.Body = &body{rc: resp.Body, purpose: c.purpose, host: host}
	return resp, nil
}

// check returns the lowercased host name of an acceptable request, or the reason
// it is refused.
func (c *checker) check(req *http.Request) (string, *Error) {
	if req == nil || req.URL == nil {
		return "", newError(CodeConfig, c.purpose, "")
	}
	u := req.URL
	host := strings.ToLower(u.Hostname())
	switch {
	case u.Scheme != "https":
		return "", newError(CodeHTTPScheme, c.purpose, host)
	case u.User != nil,
		req.Host != "" && req.Host != u.Host,
		u.Port() != "" && u.Port() != "443",
		!c.allow.Allowed(host):
		return "", newError(CodeHostNotAllowed, c.purpose, host)
	}
	return host, nil
}

// proxy is the parsed proxy setting: a credential-free URL, the credentials and
// the no_proxy list.
type proxy struct {
	url     *url.URL
	creds   secret.Secret
	noProxy noProxy
}

// newProxy resolves the proxy from cfg, reading the environment only with FromEnv.
func newProxy(p Purpose, cfg Config) (*proxy, error) {
	raw, noRaw := cfg.HTTPSProxy, cfg.NoProxy
	if cfg.FromEnv {
		if raw == "" {
			raw = env("HTTPS_PROXY", "https_proxy")
		}
		if noRaw == "" {
			noRaw = env("NO_PROXY", "no_proxy")
		}
	}
	px := &proxy{noProxy: parseNoProxy(noRaw)}
	if raw == "" {
		return px, nil
	}
	if !strings.Contains(raw, "://") {
		raw = "http://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return nil, newError(CodeConfig, p, "")
	}
	if u.User != nil {
		pw, _ := u.User.Password()
		px.creds = secret.New(u.User.Username() + ":" + pw)
	}
	px.url = &url.URL{Scheme: u.Scheme, Host: u.Host}
	return px, nil
}

// env returns the first non-empty variable among names.
func env(names ...string) string {
	for _, n := range names {
		if v, ok := os.LookupEnv(n); ok && v != "" {
			return v
		}
	}
	return ""
}

// forRequest is the Transport.Proxy func.
func (px *proxy) forRequest(r *http.Request) (*url.URL, error) {
	if px.url == nil || px.noProxy.match(strings.ToLower(r.URL.Hostname()), r.URL.Port()) {
		return nil, nil
	}
	return px.url, nil
}

// connectHeader adds Basic proxy credentials to the CONNECT request.
func (px *proxy) connectHeader(_ context.Context, _ *url.URL, _ string) (http.Header, error) {
	if px.creds.IsZero() {
		return nil, nil
	}
	h := http.Header{}
	h.Set("Proxy-Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(px.creds.Reveal())))
	return h, nil
}

// noProxy is a parsed no_proxy list.
type noProxy struct {
	all     bool
	entries []noProxyEntry
}

type noProxyEntry struct {
	domain, port string
}

// parseNoProxy parses a comma list. Entries are trimmed and lowercased; "*" matches
// everything (also "*:port"); a leading "." or "*." and one trailing "." are
// dropped; IP and CIDR entries are skipped.
func parseNoProxy(s string) noProxy {
	var n noProxy
	for _, f := range strings.Split(s, ",") {
		f = strings.ToLower(strings.TrimSpace(f))
		if f == "" {
			continue
		}
		if f == "*" {
			n.all = true
			continue
		}
		h, port := f, ""
		if hh, pp, err := net.SplitHostPort(f); err == nil {
			h, port = hh, pp
		}
		if h == "*" {
			n.all = true
			continue
		}
		h = strings.TrimSuffix(h, ".")
		h = strings.TrimPrefix(strings.TrimPrefix(h, "*."), ".")
		if h == "" || strings.Contains(h, "/") || net.ParseIP(h) != nil {
			continue
		}
		n.entries = append(n.entries, noProxyEntry{domain: h, port: port})
	}
	return n
}

// match reports whether host (lowercased, no port) on port ("" means 443) bypasses
// the proxy.
func (n noProxy) match(host, port string) bool {
	if n.all {
		return true
	}
	if port == "" {
		port = "443"
	}
	for _, e := range n.entries {
		if e.port != "" && e.port != port {
			continue
		}
		if host == e.domain || strings.HasSuffix(host, "."+e.domain) {
			return true
		}
	}
	return false
}
