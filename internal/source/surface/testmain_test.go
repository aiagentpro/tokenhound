package surface_test

import (
	"os"
	"testing"

	"github.com/aiagentpro/tokenhound/internal/source"
	"github.com/aiagentpro/tokenhound/internal/source/surface"
)

// TestMain clears CLAUDE_CONFIG_DIR, which would move the Claude Code files out of
// the temp home a test sets up. Tests pass an explicit Getenv as well.
func TestMain(m *testing.M) {
	_ = os.Unsetenv("CLAUDE_CONFIG_DIR")
	os.Exit(m.Run())
}

// newSurface is surface.New with an empty environment when spec sets no Getenv, so
// no test reads the process environment.
func newSurface(spec source.Spec) (source.Source, error) {
	if spec.Getenv == nil {
		spec.Getenv = func(string) string { return "" }
	}
	return surface.New(spec)
}
