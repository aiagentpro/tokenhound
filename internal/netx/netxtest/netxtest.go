// Package netxtest holds loopback test wiring for code that talks through
// internal/netx: a throwaway certificate authority, TLS test servers whose leaf
// certificates name any host, and a CONNECT-only proxy. It imports only the standard
// library and never reaches the real network.
package netxtest

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/pem"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

// CA is a test certificate authority with an ECDSA P-256 key.
type CA struct {
	t    testing.TB
	cert *x509.Certificate
	key  *ecdsa.PrivateKey
	pem  []byte
}

// NewCA returns a fresh test CA valid for one day.
func NewCA(t testing.TB) *CA {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("netxtest: generate CA key: %v", err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "netxtest CA"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("netxtest: create CA: %v", err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatalf("netxtest: parse CA: %v", err)
	}
	return &CA{t: t, cert: cert, key: key, pem: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})}
}

// PEM returns the CA certificate in PEM form, for netx.Config.CABundle.
func (ca *CA) PEM() []byte { return append([]byte(nil), ca.pem...) }

// TLSConfig returns a server config holding a leaf certificate signed by ca for
// hosts (DNS names, or IP addresses as IP SANs). Failures fail the test that made ca.
func (ca *CA) TLSConfig(hosts ...string) *tls.Config {
	t := ca.t
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("netxtest: generate leaf key: %v", err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano()),
		Subject:      pkix.Name{CommonName: "netxtest leaf"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	for _, h := range hosts {
		if ip := net.ParseIP(h); ip != nil {
			tmpl.IPAddresses = append(tmpl.IPAddresses, ip)
		} else {
			tmpl.DNSNames = append(tmpl.DNSNames, h)
		}
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, ca.cert, &key.PublicKey, ca.key)
	if err != nil {
		t.Fatalf("netxtest: create leaf: %v", err)
	}
	return &tls.Config{
		MinVersion:   tls.VersionTLS10,
		Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}},
	}
}

// NewTLSServer starts a TLS server for handler with a leaf for hosts signed by ca.
// The server is closed when the test ends.
func NewTLSServer(t testing.TB, ca *CA, handler http.Handler, hosts ...string) *httptest.Server {
	t.Helper()
	return NewTLSServerConfig(t, ca, handler, nil, hosts...)
}

// NewTLSServerConfig is NewTLSServer with tweak applied to the server TLS config
// before start (for example to set MaxVersion). A nil tweak changes nothing.
func NewTLSServerConfig(t testing.TB, ca *CA, handler http.Handler, tweak func(*tls.Config), hosts ...string) *httptest.Server {
	t.Helper()
	s := httptest.NewUnstartedServer(handler)
	s.Config.ErrorLog = log.New(io.Discard, "", 0)
	s.TLS = ca.TLSConfig(hosts...)
	if tweak != nil {
		tweak(s.TLS)
	}
	s.StartTLS()
	t.Cleanup(s.Close)
	return s
}

// Hang returns a handler that never answers: it blocks until release is closed (a
// nil release never is) or the client goes away, then aborts the connection without
// writing a response.
//
// A blocking test handler must not simply return when its request context ends.
// Returning sends an empty 200, and when a client times out, its TLS close_notify
// reaches the server before the socket closes: the server cancels the handler and
// writes that 200, the client's read loop can still receive it, and net/http prefers
// a response that raced the close. A request that should have timed out then
// succeeds (issue #79).
func Hang(release <-chan struct{}) http.HandlerFunc {
	return func(_ http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
		panic(http.ErrAbortHandler)
	}
}

// BasicAuth returns the Proxy-Authorization value for user and password.
func BasicAuth(user, password string) string {
	return "Basic " + base64.StdEncoding.EncodeToString([]byte(user+":"+password))
}

// Proxy is a CONNECT-only test proxy. It records every CONNECT target and every
// Proxy-Authorization value it receives, answers 407 when wantAuth is set and does
// not match, and tunnels to the target (mapped through dialAddrs) otherwise. A strict
// proxy (NewStrictProxy) answers 502 for a target dialAddrs does not map.
type Proxy struct {
	srv       *httptest.Server
	dialAddrs map[string]string
	wantAuth  string
	strict    bool

	mu       sync.Mutex
	connects []string
	auths    []string
	conns    []net.Conn
}

// NewProxy starts a CONNECT proxy on loopback, closed when the test ends.
// dialAddrs maps a CONNECT target "host:port" to the loopback address to dial;
// wantAuth is the exact Proxy-Authorization value required ("" accepts any).
func NewProxy(t testing.TB, dialAddrs map[string]string, wantAuth string) *Proxy {
	t.Helper()
	return newProxy(t, &Proxy{dialAddrs: dialAddrs, wantAuth: wantAuth})
}

// NewStrictProxy is NewProxy that never dials a target missing from dialAddrs: it
// answers 502 Bad Gateway instead, so a test whose code may reach any host (every
// verify host of the registry) stays on loopback.
func NewStrictProxy(t testing.TB, dialAddrs map[string]string, wantAuth string) *Proxy {
	t.Helper()
	return newProxy(t, &Proxy{dialAddrs: dialAddrs, wantAuth: wantAuth, strict: true})
}

func newProxy(t testing.TB, p *Proxy) *Proxy {
	t.Helper()
	p.srv = httptest.NewUnstartedServer(http.HandlerFunc(p.serve))
	p.srv.Config.ErrorLog = log.New(io.Discard, "", 0)
	p.srv.Start()
	t.Cleanup(func() {
		p.srv.Close()
		p.mu.Lock()
		defer p.mu.Unlock()
		for _, c := range p.conns {
			_ = c.Close()
		}
	})
	return p
}

// Addr returns the proxy listen address "127.0.0.1:port".
func (p *Proxy) Addr() string { return p.srv.Listener.Addr().String() }

// URL returns the proxy URL, with userinfo when user is not empty.
func (p *Proxy) URL(user, password string) string {
	if user == "" {
		return "http://" + p.Addr()
	}
	return "http://" + user + ":" + password + "@" + p.Addr()
}

// Connects returns every CONNECT target received, in order.
func (p *Proxy) Connects() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.connects...)
}

// Auth returns every Proxy-Authorization value received, in order.
func (p *Proxy) Auth() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.auths...)
}

func (p *Proxy) serve(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodConnect {
		http.Error(w, "CONNECT only", http.StatusMethodNotAllowed)
		return
	}
	auth := r.Header.Get("Proxy-Authorization")
	p.mu.Lock()
	p.connects = append(p.connects, r.Host)
	p.auths = append(p.auths, auth)
	p.mu.Unlock()
	if p.wantAuth != "" && auth != p.wantAuth {
		w.WriteHeader(http.StatusProxyAuthRequired)
		return
	}
	addr := r.Host
	if a, ok := p.dialAddrs[addr]; ok {
		addr = a
	} else if p.strict {
		w.WriteHeader(http.StatusBadGateway)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	var d net.Dialer
	target, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		w.WriteHeader(http.StatusBadGateway)
		return
	}
	hj, ok := w.(http.Hijacker)
	if !ok {
		_ = target.Close()
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	client, buf, err := hj.Hijack()
	if err != nil {
		_ = target.Close()
		return
	}
	p.mu.Lock()
	p.conns = append(p.conns, client, target)
	p.mu.Unlock()
	if _, err := io.WriteString(client, "HTTP/1.1 200 Connection Established\r\n\r\n"); err != nil {
		_ = client.Close()
		_ = target.Close()
		return
	}
	go tunnel(target, buf.Reader, client)
	go tunnel(client, target, target)
}

// tunnel copies src to dst, then closes both ends of the tunnel.
func tunnel(dst io.Writer, src io.Reader, other net.Conn) {
	_, _ = io.Copy(dst, src)
	if c, ok := dst.(net.Conn); ok {
		_ = c.Close()
	}
	_ = other.Close()
}
