//go:build benchmark

package verify

import (
	"os"
	"testing"

	"github.com/aiagentpro/tokenhound/internal/netx"
)

// TestMain gives the package's tests an empty ground truth: in a benchmark build the
// live verifier refuses to start without one. Tests that need answers set their own
// with useTruth.
func TestMain(m *testing.M) {
	tr, err := netx.ParseBenchTruth([]byte(`{"schema_version":1,"credentials":[]}`))
	if err != nil {
		panic("empty ground truth does not parse")
	}
	netx.SetBenchTruth(tr)
	os.Exit(m.Run())
}

// needsRealTransport skips a test of the real verify transport: a benchmark build
// answers verify requests in process, so no TLS test server is ever reached.
func needsRealTransport(t testing.TB) {
	t.Helper()
	t.Skip("benchmark build: verify requests are answered from ground truth, not a test server")
}
