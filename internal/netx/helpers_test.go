package netx

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"testing"
)

// The tests in this package never call t.Parallel: several assert that the
// process-wide dial counter did not move.

const apiHost = "api.example.test"

// testAllow is the allowlist most tests use.
var testAllow = []string{apiHost, "*.openai.azure.com", "bedrock.*.amazonaws.com"}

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
