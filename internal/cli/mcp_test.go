package cli

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestMCPCleanEOF(t *testing.T) {
	for _, args := range [][]string{{"mcp"}, {"mcp", "--format", "json"}, {"mcp", "--no-verify", "-v"}} {
		d := scanDeps(t)
		d.stdin = strings.NewReader("")
		r := runWith(t, d, args...)
		if r.code != ExitOK || r.stdout != "" {
			t.Errorf("%q: code=%d stdout=%q stderr=%q", args, r.code, r.stdout, r.stderr)
		}
	}
	// A format the verb does not implement is a usage error.
	d := scanDeps(t)
	d.stdin = strings.NewReader("")
	if r := runWith(t, d, "mcp", "--format", "sarif"); r.code != ExitUsage {
		t.Errorf("--format sarif: code=%d", r.code)
	}
}

func TestMCPInvalidUserConfig(t *testing.T) {
	userDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(userDir, "tokenhound"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(userDir, "tokenhound", "config.yaml"), []byte("version: 1\nfail_on:\n  status: [nope]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	d := scanDeps(t)
	d.stdin = strings.NewReader("")
	d.userConfigDir = func() (string, error) { return userDir, nil }
	r := runWith(t, d, "mcp")
	if r.code != ExitUsage || r.stdout != "" || !strings.HasPrefix(r.stderr, "Error: ") || !strings.Contains(r.stderr, "fail_on.status[0]") {
		t.Errorf("code=%d stdout=%q stderr=%q", r.code, r.stdout, r.stderr)
	}
}

// lockedBuffer is a goroutine-safe stdout.
type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func TestMCPStdoutIsProtocolOnly(t *testing.T) {
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	d := scanDeps(t)
	d.stdin = inR
	var stderr lockedBuffer
	code := make(chan int, 1)
	go func() {
		code <- run([]string{"mcp", "-v"}, outW, &stderr, d)
		_ = outW.Close()
	}()
	go func() {
		for _, l := range []string{
			`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"0"}}}`,
			`{"jsonrpc":"2.0","method":"notifications/initialized","params":{}}`,
			`{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}`,
			`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"report","arguments":{"format":"json"}}}`,
		} {
			_, _ = io.WriteString(inW, l+"\n")
		}
	}()
	seen := map[float64]bool{}
	sc := bufio.NewScanner(outR)
	sc.Buffer(nil, 1<<20)
	for !(seen[1] && seen[2] && seen[3]) && sc.Scan() {
		var msg struct {
			JSONRPC string  `json:"jsonrpc"`
			ID      float64 `json:"id"`
		}
		if err := json.Unmarshal(sc.Bytes(), &msg); err != nil || msg.JSONRPC != "2.0" {
			t.Fatalf("stdout line is not JSON-RPC: %q", sc.Text())
		}
		seen[msg.ID] = true
		if msg.ID == 2 && !strings.Contains(sc.Text(), `"name":"verify_status"`) {
			t.Errorf("tools/list: %q", sc.Text())
		}
		if msg.ID == 3 && !strings.Contains(sc.Text(), "No scan in this session. Call scan first.") {
			t.Errorf("report before scan: %q", sc.Text())
		}
	}
	_ = inW.Close()
	go func() { _, _ = io.Copy(io.Discard, outR) }()
	if c := <-code; c != ExitOK {
		t.Errorf("exit code %d, stderr %q", c, stderr.String())
	}
	if !strings.Contains(stderr.String(), "mcp server started") {
		t.Errorf("debug log not on stderr: %q", stderr.String())
	}
}

func TestMCPNoVerifyIsACeiling(t *testing.T) {
	dir := t.TempDir()
	a := newApp(io.Discard, io.Discard, scanDeps(t))
	on, off := true, false
	for _, tc := range []struct {
		noVerify bool
		verify   *bool
		disabled bool
	}{
		{false, nil, false},
		{false, &off, true},
		{true, nil, true},
		{true, &on, true},
	} {
		a.flags.noVerify = tc.noVerify
		opts, err := a.mcpLoadOptions(dir, tc.verify, nil)
		if err != nil {
			t.Fatal(err)
		}
		if opts.Verify.Disabled != tc.disabled {
			t.Errorf("--no-verify=%v verify=%v: disabled=%v", tc.noVerify, tc.verify, opts.Verify.Disabled)
		}
	}
	// new_only reaches the fail_on policy (and the baseline_missing warning).
	opts, err := a.mcpLoadOptions(dir, nil, &on)
	if err != nil {
		t.Fatal(err)
	}
	if !opts.FailOn.NewOnly {
		t.Error("new_only not applied")
	}
}
