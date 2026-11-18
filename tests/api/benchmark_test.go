//go:build benchmark

package api_test

import (
	"os"
	"path/filepath"
	"testing"
)

// TestMain points TOKENHOUND_BENCH_TRUTH at an empty ground truth file: a benchmark
// build's live verifier refuses to start without one (library callers load it from
// the environment, docs/benchmark.md), and these tests scan with verification on.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "tokenhound-bench-truth")
	if err != nil {
		panic("temp dir")
	}
	path := filepath.Join(dir, "truth.json")
	if err := os.WriteFile(path, []byte(`{"schema_version":1,"credentials":[]}`), 0o600); err != nil {
		panic("write ground truth")
	}
	if err := os.Setenv("TOKENHOUND_BENCH_TRUTH", path); err != nil {
		panic("setenv")
	}
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

// needsRealTransport skips a test of the real verify transport: a benchmark build
// answers verify requests in process, so no TLS test server is ever reached.
func needsRealTransport(t testing.TB) {
	t.Helper()
	t.Skip("benchmark build: verify requests are answered from ground truth, not a test server")
}
