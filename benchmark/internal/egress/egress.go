// Package egress is the allowlisting proxy of the coding-agent baseline (Story
// 4.20). The harness runs it in a container on the default bridge, listening on
// a unix socket in a docker volume; the agent container has --network none and
// reaches it only through a loopback relay to that socket (HTTPS_PROXY). It
// opens a tunnel only to the agent's model API host on port 443. Every other
// request, CONNECT or plain HTTP, is refused with 403 and logged.
//
// Each decision is one JSON line on the log writer ({"event":"allowed"|"refused",
// "host":...,"port":...}); the harness reads them back with Parse. Only host names
// and ports are logged, never a request line, header or body.
package egress

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Event is one proxy decision.
type Event struct {
	Event string `json:"event"` // allowed or refused
	Host  string `json:"host"`
	Port  int    `json:"port"`
	// Dial is set on an allowed tunnel the proxy could not open (the upstream
	// did not answer); the request still counts as allowed.
	Dial string `json:"dial,omitempty"`
}

// Event kinds.
const (
	Allowed = "allowed"
	Refused = "refused"
)

// Proxy is the allowlisting CONNECT proxy.
type Proxy struct {
	// Allow lists host:port pairs (lower-case host) a tunnel may open.
	Allow map[string]bool
	// Log receives one JSON line per decision.
	Log io.Writer
	// Dial opens the upstream connection (default net.DialTimeout tcp, 30 s).
	Dial func(addr string) (net.Conn, error)

	mu sync.Mutex
}

// New returns a proxy for the given host:port allowlist.
func New(allow []string, log io.Writer) (*Proxy, error) {
	p := &Proxy{Allow: map[string]bool{}, Log: log}
	for _, a := range allow {
		host, port, err := net.SplitHostPort(a)
		if err != nil || host == "" {
			return nil, fmt.Errorf("allow entry %q is not host:port", a)
		}
		if _, err := strconv.Atoi(port); err != nil {
			return nil, fmt.Errorf("allow entry %q has a bad port", a)
		}
		p.Allow[strings.ToLower(host)+":"+port] = true
	}
	return p, nil
}

func (p *Proxy) emit(e Event) {
	b, _ := json.Marshal(e)
	p.mu.Lock()
	defer p.mu.Unlock()
	_, _ = p.Log.Write(append(b, '\n'))
}

// ServeHTTP handles one proxy request.
func (p *Proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	host, port := hostPort(r)
	if r.Method != http.MethodConnect {
		// Plain HTTP is never forwarded: the model APIs are HTTPS only.
		p.emit(Event{Event: Refused, Host: host, Port: port})
		http.Error(w, "egress refused by the benchmark proxy", http.StatusForbidden)
		return
	}
	addr := net.JoinHostPort(host, strconv.Itoa(port))
	if !p.Allow[addr] {
		p.emit(Event{Event: Refused, Host: host, Port: port})
		http.Error(w, "egress refused by the benchmark proxy", http.StatusForbidden)
		return
	}
	dial := p.Dial
	if dial == nil {
		dial = func(a string) (net.Conn, error) { return net.DialTimeout("tcp", a, 30*time.Second) }
	}
	up, err := dial(addr)
	if err != nil {
		p.emit(Event{Event: Allowed, Host: host, Port: port, Dial: "failed"})
		http.Error(w, "upstream unreachable", http.StatusBadGateway)
		return
	}
	p.emit(Event{Event: Allowed, Host: host, Port: port})
	hj, ok := w.(http.Hijacker)
	if !ok {
		_ = up.Close()
		http.Error(w, "no tunnel support", http.StatusInternalServerError)
		return
	}
	conn, buf, err := hj.Hijack()
	if err != nil {
		_ = up.Close()
		return
	}
	_, _ = conn.Write([]byte("HTTP/1.1 200 Connection established\r\n\r\n"))
	go func() {
		// Bytes the client sent after the CONNECT request line (already buffered).
		if n := buf.Reader.Buffered(); n > 0 {
			b, _ := buf.Reader.Peek(n)
			_, _ = up.Write(b)
		}
		_, _ = io.Copy(up, conn)
		closeWrite(up)
	}()
	_, _ = io.Copy(conn, up)
	_ = conn.Close()
	_ = up.Close()
}

func closeWrite(c net.Conn) {
	if tc, ok := c.(*net.TCPConn); ok {
		_ = tc.CloseWrite()
		return
	}
	_ = c.Close()
}

// hostPort is the request's target host (lower case, at most 253 bytes) and port
// (443 for CONNECT without one, 80 for plain HTTP).
func hostPort(r *http.Request) (string, int) {
	target := r.Host
	if r.Method != http.MethodConnect && r.URL != nil && r.URL.Host != "" {
		target = r.URL.Host
	}
	def := 80
	if r.Method == http.MethodConnect {
		def = 443
	}
	host, ps, err := net.SplitHostPort(target)
	port := def
	if err != nil {
		host = target
	} else if n, err := strconv.Atoi(ps); err == nil {
		port = n
	}
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if len(host) > 253 {
		host = host[:253]
	}
	return host, port
}

// Summary is what the result records about egress.
type Summary struct {
	AllowedHosts []string `json:"allowed_hosts"`
	Allowed      int      `json:"allowed_connections"`
	Refused      int      `json:"refused_connections"`
	// RefusedHosts counts refused requests per host:port, sorted.
	RefusedHosts []HostCount `json:"refused_hosts"`
}

// HostCount is one refused destination.
type HostCount struct {
	Host  string `json:"host"`
	Port  int    `json:"port"`
	Count int    `json:"count"`
}

// ErrLog marks a proxy log that does not parse.
var ErrLog = errors.New("egress log")

// Parse reads the proxy's JSON lines (other lines are ignored) into a summary.
func Parse(log []byte, allow []string) (Summary, error) {
	s := Summary{AllowedHosts: append([]string{}, allow...), RefusedHosts: []HostCount{}}
	sort.Strings(s.AllowedHosts)
	counts := map[[2]string]int{}
	sc := bufio.NewScanner(strings.NewReader(string(log)))
	sc.Buffer(make([]byte, 1<<16), 1<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if !strings.HasPrefix(line, "{") {
			continue
		}
		var e Event
		if err := json.Unmarshal([]byte(line), &e); err != nil {
			return s, fmt.Errorf("%w: a line does not parse", ErrLog)
		}
		switch e.Event {
		case Allowed:
			s.Allowed++
		case Refused:
			s.Refused++
			counts[[2]string{e.Host, strconv.Itoa(e.Port)}]++
		}
	}
	for k, n := range counts {
		port, _ := strconv.Atoi(k[1])
		s.RefusedHosts = append(s.RefusedHosts, HostCount{Host: k[0], Port: port, Count: n})
	}
	sort.Slice(s.RefusedHosts, func(i, j int) bool {
		a, b := s.RefusedHosts[i], s.RefusedHosts[j]
		if a.Host != b.Host {
			return a.Host < b.Host
		}
		return a.Port < b.Port
	})
	return s, sc.Err()
}
