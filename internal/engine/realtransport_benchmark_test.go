//go:build benchmark

package engine

import (
	"net/http"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/aiagentpro/tokenhound/internal/netx"
)

// TestMain points TOKENHOUND_BENCH_TRUTH at an empty ground truth file: a benchmark
// build's live verifier refuses to start without one, and these tests scan with
// verification on. Tests that need answers set their own.
func TestMain(m *testing.M) {
	unsetHostEnv()
	dir, err := os.MkdirTemp("", "tokenhound-bench-truth")
	if err != nil {
		panic("temp dir")
	}
	path := filepath.Join(dir, "truth.json")
	if err := os.WriteFile(path, []byte(`{"schema_version":1,"credentials":[]}`), 0o600); err != nil {
		panic("write ground truth")
	}
	if err := os.Setenv(netx.BenchTruthEnv, path); err != nil {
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

// liveConfig skips the test like needsRealTransport: the TLS test server of the
// default build's liveConfig (verify_test.go) is never reached.
func liveConfig(t *testing.T, _ *atomic.Int32, _ func(r *http.Request) int) Config {
	t.Helper()
	needsRealTransport(t)
	return Config{}
}
