package suppress

import (
	"github.com/aiagentpro/tokenhound/internal/candidate"
	"github.com/aiagentpro/tokenhound/internal/stagereg"
)

// Suppressor is the suppress stage interface. Suppress decides, from the predicates
// detect precomputed, whether the candidate is suppressed, and sets only the Finding's
// Suppressed and SuppressionReason fields.
type Suppressor interface {
	Suppress(c *candidate.Candidate)
}

// Options configures a suppressor.
type Options struct {
	// IncludeTestKeys keeps findings from generated test keys unsuppressed.
	IncludeTestKeys bool
}

// Factory builds a Suppressor.
type Factory func(Options) (Suppressor, error)

var adapters stagereg.Registry[Factory]

// Register adds a suppress adapter. Adapters call it from init().
func Register(name string, f Factory) { adapters.Register(name, f) }

// Lookup returns the suppress adapter registered under name.
func Lookup(name string) (Factory, bool) { return adapters.Lookup(name) }

// Default is the name of the default suppressor.
const Default = "default"

// ReasonTestKey is the suppression reason for generated test keys (AD-16).
const ReasonTestKey = "test_key"

func init() {
	Register(Default, func(o Options) (Suppressor, error) { return testKeys{include: o.IncludeTestKeys}, nil })
}

// testKeys suppresses keys carrying the test marker unless test keys are included.
type testKeys struct{ include bool }

// Suppress marks a test key suppressed with reason test_key.
func (s testKeys) Suppress(c *candidate.Candidate) {
	if c.Ctx.TestMarker && !s.include {
		c.Finding.Suppressed = true
		c.Finding.SuppressionReason = ReasonTestKey
	}
}
