//go:build !benchmark

package mcpserver

import "testing"

// needsRealTransport marks a test of the real verify transport (a TLS test server);
// it runs in a default build. A benchmark build skips it.
func needsRealTransport(testing.TB) {}
