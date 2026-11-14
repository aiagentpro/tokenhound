package fixplan

import (
	"github.com/aiagentpro/tokenhound/internal/stagereg"
	"github.com/aiagentpro/tokenhound/model"
)

// FixPlanner is the fixplan stage interface. Plan sets only the Finding's FixPlan.
type FixPlanner interface {
	Plan(f *model.Finding)
}

// Options configures a fix planner. It is empty until fix plans exist (Epic 2).
type Options struct{}

// Factory builds a FixPlanner.
type Factory func(Options) (FixPlanner, error)

var adapters stagereg.Registry[Factory]

// Register adds a fixplan adapter. Adapters call it from init().
func Register(name string, f Factory) { adapters.Register(name, f) }

// Lookup returns the fixplan adapter registered under name.
func Lookup(name string) (Factory, bool) { return adapters.Lookup(name) }

// Noop is the name of the adapter that plans nothing.
const Noop = "noop"

func init() {
	Register(Noop, func(Options) (FixPlanner, error) { return noop{}, nil })
}

type noop struct{}

// Plan changes nothing.
func (noop) Plan(*model.Finding) {}
