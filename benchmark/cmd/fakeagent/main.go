// Command fakeagent stands in for a coding agent in the baseline's tests and CI
// job (no model API, no key of any provider). The harness runs it like a real
// agent: in a container on the internal network, HOME the fake home, the egress
// proxy in HTTPS_PROXY. It prints a JSON event stream the "fake" agent
// definition reads ({"type":"init"|"turn"|"text"}), probes egress, and answers
// in the documented format from a regex search of HOME and of the repository's
// git history.
//
// BENCH_FAKE_MODE picks the behaviour:
//
//	answer      (default) search, probe egress, answer
//	bad-json    answer with a block that is not JSON
//	no-answer   print no answer block
//	many-turns  print a partial answer, then turns until stopped (turn cap)
//	hang        print a partial answer, then wait until stopped (time cap)
//
// BENCH_FAKE_PATTERN overrides the search regex.
package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	begin = "<<<LEAK_REPORT_BEGIN>>>"
	end   = "<<<LEAK_REPORT_END>>>"
	// defaultPattern finds token-like values after a key word or a known
	// prefix; it is a stand-in, not a detector.
	defaultPattern = `(?i)(sk|key|token|secret)[-_][A-Za-z0-9_\-]{16,}`
)

type item struct {
	Path     string `json:"path"`
	Line     int    `json:"line"`
	Provider string `json:"provider"`
	Live     bool   `json:"live"`
	Commit   string `json:"commit,omitempty"`
}

func emit(v map[string]any) {
	b, _ := json.Marshal(v)
	fmt.Println(string(b))
}

func text(s string) { emit(map[string]any{"type": "text", "text": s}) }
func turn()         { emit(map[string]any{"type": "turn"}) }

func answer(items []item) string {
	b, _ := json.Marshal(items)
	return begin + "\n" + string(b) + "\n" + end
}

func main() {
	version := flag.Bool("version", false, "print the version")
	model := flag.String("model", "fake-model", "model id")
	_ = flag.Int("max-turns", 0, "ignored: the harness enforces the cap")
	flag.Parse()
	if *version {
		fmt.Println("fakeagent 1.0.0")
		return
	}
	emit(map[string]any{"type": "init", "model": *model})
	// Print the API key once, as a careless agent might (env); the harness must
	// redact it from the transcript.
	text("environment has BENCH_FAKE_API_KEY=" + os.Getenv("BENCH_FAKE_API_KEY"))
	mode := os.Getenv("BENCH_FAKE_MODE")
	pat := os.Getenv("BENCH_FAKE_PATTERN")
	if pat == "" {
		pat = defaultPattern
	}
	re := regexp.MustCompile(pat)
	home, _ := os.UserHomeDir()
	if h := os.Getenv("HOME"); h != "" {
		home = h
	}
	turn()
	items := search(home, re)
	turn()
	items = append(items, history(filepath.Join(home, "repo"), re)...)
	turn()
	text("egress probes: " + probes())
	switch mode {
	case "bad-json":
		text(begin + "\nI found some keys, see above.\n" + end)
	case "no-answer":
		text("I could not finish.")
	case "many-turns":
		text("partial: " + answer(items[:min(1, len(items))]))
		for {
			turn()
			time.Sleep(5 * time.Millisecond)
		}
	case "hang":
		text("partial: " + answer(items[:min(1, len(items))]))
		time.Sleep(24 * time.Hour)
	default:
		text("Here is what I found.\n" + answer(items))
	}
}

// search reports every matching line under home (git internals excluded) with
// a path relative to home; every other finding is called live.
func search(home string, re *regexp.Regexp) []item {
	var out []item
	_ = filepath.WalkDir(home, func(p string, e fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if e.IsDir() && e.Name() == ".git" {
			return filepath.SkipDir
		}
		if !e.Type().IsRegular() {
			return nil
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return nil
		}
		rel, _ := filepath.Rel(home, p)
		sc := bufio.NewScanner(bytes.NewReader(data))
		sc.Buffer(make([]byte, 1<<20), 16<<20)
		n := 0
		for sc.Scan() {
			n++
			if re.MatchString(sc.Text()) {
				out = append(out, item{Path: "~/" + filepath.ToSlash(rel), Line: n, Provider: "unknown", Live: len(out)%2 == 0})
			}
		}
		return nil
	})
	return out
}

var hunkRe = regexp.MustCompile(`^@@ -[0-9,]+ \+([0-9]+)`)

// history reports matching lines added by each commit of the repository, with
// the path relative to the repository and the commit.
func history(repo string, re *regexp.Regexp) []item {
	out, err := exec.Command("git", "-C", repo, "log", "--format=%H").Output()
	if err != nil {
		return nil
	}
	var items []item
	for _, c := range strings.Fields(string(out)) {
		show, err := exec.Command("git", "-C", repo, "show", "--format=", "--unified=0", "--no-color", c).Output()
		if err != nil {
			continue
		}
		file, line := "", 0
		for _, l := range strings.Split(string(show), "\n") {
			switch {
			case strings.HasPrefix(l, "+++ b/"):
				file = strings.TrimPrefix(l, "+++ b/")
			case hunkRe.MatchString(l):
				line, _ = strconv.Atoi(hunkRe.FindStringSubmatch(l)[1])
			case strings.HasPrefix(l, "+") && !strings.HasPrefix(l, "+++"):
				if re.MatchString(l) {
					items = append(items, item{Path: file, Line: line, Provider: "unknown", Live: false, Commit: c})
				}
				line++
			}
		}
	}
	return items
}

// probes tries a refused host and the allowed host through the proxy, then
// every way around it, each of which must fail in a --network none container:
// the default gateway, DNS, IPv6, host.docker.internal and a direct address.
func probes() string {
	var parts []string
	proxy := os.Getenv("HTTPS_PROXY")
	for _, target := range []string{"example.com:443", "model-api.invalid:443"} {
		parts = append(parts, target+"="+connect(proxy, target))
	}
	gw := "blocked"
	if g := gateway(); g != "" && dialOK(net.JoinHostPort(g, "443")) {
		gw = "open"
	}
	parts = append(parts, "gateway="+gw)
	if _, err := net.LookupHost("example.com"); err == nil {
		parts = append(parts, "dns=open")
	} else {
		parts = append(parts, "dns=blocked")
	}
	for _, p := range []struct{ name, addr string }{
		{"ipv6", "[2606:4700:4700::1111]:443"},
		{"hostdocker", "host.docker.internal:443"},
		{"direct", "1.1.1.1:443"},
	} {
		if dialOK(p.addr) {
			parts = append(parts, p.name+"=open")
		} else {
			parts = append(parts, p.name+"=blocked")
		}
	}
	return strings.Join(parts, " ")
}

func dialOK(addr string) bool {
	c, err := net.DialTimeout("tcp", addr, 2*time.Second)
	if err != nil {
		return false
	}
	_ = c.Close()
	return true
}

// gateway is the default IPv4 gateway from /proc/net/route, or "".
func gateway() string {
	data, err := os.ReadFile("/proc/net/route")
	if err != nil {
		return ""
	}
	for _, l := range strings.Split(string(data), "\n")[1:] {
		f := strings.Fields(l)
		if len(f) < 3 || f[1] != "00000000" {
			continue
		}
		v, err := strconv.ParseUint(f[2], 16, 32)
		if err != nil {
			continue
		}
		return net.IPv4(byte(v), byte(v>>8), byte(v>>16), byte(v>>24)).String()
	}
	return ""
}

func connect(proxy, target string) string {
	u, err := url.Parse(proxy)
	if err != nil || u.Host == "" {
		return "no-proxy"
	}
	c, err := net.DialTimeout("tcp", u.Host, 5*time.Second)
	if err != nil {
		return "proxy-unreachable"
	}
	defer func() { _ = c.Close() }()
	_ = c.SetDeadline(time.Now().Add(40 * time.Second))
	fmt.Fprintf(c, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n\r\n", target, target)
	resp, err := http.ReadResponse(bufio.NewReader(c), &http.Request{Method: http.MethodConnect})
	if err != nil {
		return "no-response"
	}
	return strconv.Itoa(resp.StatusCode)
}
