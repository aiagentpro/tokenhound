//go:build !benchmark

package cli

import (
	"os"
	"testing"
)

// TestMain clears the host variables of unsetHostEnv before any test runs (the
// benchmark build has its own TestMain, which does the same).
func TestMain(m *testing.M) {
	unsetHostEnv()
	os.Exit(m.Run())
}
