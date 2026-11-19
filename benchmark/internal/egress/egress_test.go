package egress

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuf) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuf) Bytes() []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]byte{}, s.b.Bytes()...)
}

// echoServer accepts one connection and echoes what it reads.
func echoServer(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() { _, _ = io.Copy(c, c); _ = c.Close() }()
		}
	}()
	return ln.Addr().String()
}

func startProxy(t *testing.T, allow ...string) (string, *syncBuf) {
	t.Helper()
	log := &syncBuf{}
	p, err := New(allow, log)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: p, ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	return ln.Addr().String(), log
}

func connect(t *testing.T, proxy, target string) (net.Conn, *bufio.Reader, int) {
	t.Helper()
	c, err := net.Dial("tcp", proxy)
	if err != nil {
		t.Fatal(err)
	}
	_ = c.SetDeadline(time.Now().Add(10 * time.Second))
	fmt.Fprintf(c, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n\r\n", target, target)
	br := bufio.NewReader(c)
	resp, err := http.ReadResponse(br, &http.Request{Method: http.MethodConnect})
	if err != nil {
		t.Fatal(err)
	}
	return c, br, resp.StatusCode
}

// TestProxyAllowsOnlyTheModelHost: a tunnel opens to the allowlisted host:port
// and carries bytes both ways; any other host, another port of the allowed host
// and plain HTTP are refused with 403, and every decision is logged and counted.
func TestProxyAllowsOnlyTheModelHost(t *testing.T) {
	up := echoServer(t)
	proxy, log := startProxy(t, up)
	c, br, code := connect(t, proxy, up)
	if code != http.StatusOK {
		t.Fatalf("allowed host: %d", code)
	}
	fmt.Fprint(c, "ping\n")
	if line, _ := br.ReadString('\n'); line != "ping\n" {
		t.Fatalf("tunnel echoed %q", line)
	}
	_ = c.Close()

	host, _, _ := net.SplitHostPort(up)
	for _, target := range []string{"example.com:443", host + ":1"} {
		c, _, code := connect(t, proxy, target)
		_ = c.Close()
		if code != http.StatusForbidden {
			t.Errorf("%s: %d, want 403", target, code)
		}
	}
	resp, err := (&http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(mustURL("http://" + proxy))}, Timeout: 10 * time.Second}).Get("http://plain.example.com/x")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("plain HTTP: %d", resp.StatusCode)
	}

	s, err := Parse(append([]byte("egress: listening\n"), log.Bytes()...), []string{up})
	if err != nil {
		t.Fatal(err)
	}
	if s.Allowed != 1 || s.Refused != 3 || len(s.RefusedHosts) != 3 {
		t.Fatalf("summary %+v\nlog:\n%s", s, log.Bytes())
	}
	if s.RefusedHosts[0].Host != "127.0.0.1" || s.RefusedHosts[1] != (HostCount{"example.com", 443, 1}) || s.RefusedHosts[2] != (HostCount{"plain.example.com", 80, 1}) {
		t.Errorf("refused hosts %+v", s.RefusedHosts)
	}
	if strings.Contains(string(log.Bytes()), "/x") {
		t.Error("the log holds a request path")
	}
}

// TestUnreachableAllowedHost: an allowed host that does not answer gets 502 and
// is still counted as allowed.
func TestUnreachableAllowedHost(t *testing.T) {
	proxy, log := startProxy(t, "127.0.0.1:1")
	c, _, code := connect(t, proxy, "127.0.0.1:1")
	_ = c.Close()
	if code != http.StatusBadGateway {
		t.Fatalf("code %d", code)
	}
	s, _ := Parse(log.Bytes(), nil)
	if s.Allowed != 1 || s.Refused != 0 {
		t.Fatalf("summary %+v", s)
	}
}

func TestNewRejectsBadAllowEntries(t *testing.T) {
	for _, a := range []string{"api.anthropic.com", ":443", "h:port"} {
		if _, err := New([]string{a}, io.Discard); err == nil {
			t.Errorf("%q accepted", a)
		}
	}
	if _, err := Parse([]byte("{not json\n"), nil); err == nil {
		t.Error("a bad log line parsed")
	}
}

func mustURL(s string) *url.URL {
	u, err := url.Parse(s)
	if err != nil {
		panic(err)
	}
	return u
}
