//go:build !benchmark

package verify

import "testing"

// needsRealTransport marks a test of the real verify transport (a TLS test server);
// a default build runs it. See realtransport_benchmark_test.go.
func needsRealTransport(testing.TB) {}
