//go:build !benchmark

package netx

import (
	"net/http"
	"testing"
)

// TestDefaultBuildUsesRealTransport: a default build sends every purpose through the
// real transport; the benchmark transport does not exist in it.
func TestDefaultBuildUsesRealTransport(t *testing.T) {
	for _, p := range Purposes() {
		c := mustClient(t, p, Config{}, "api.example.com")
		if _, ok := c.rt.next.(*http.Transport); !ok {
			t.Errorf("%s: transport is %T, want *http.Transport", p, c.rt.next)
		}
	}
}
