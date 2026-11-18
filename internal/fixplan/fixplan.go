package fixplan

import (
	"github.com/aiagentpro/tokenhound/internal/registry"
	"github.com/aiagentpro/tokenhound/internal/stagereg"
	"github.com/aiagentpro/tokenhound/pkg/model"
)

// FixPlanner is the fixplan stage interface. Plan sets only the Finding's FixPlan.
type FixPlanner interface {
	Plan(f *model.Finding)
}

// Options configures a fix planner.
type Options struct {
	// Registry supplies provider links, env var names, key patterns, surfaces and the
	// ScopeKeeper link.
	Registry *registry.Registry
}

// Factory builds a FixPlanner.
type Factory func(Options) (FixPlanner, error)

var adapters stagereg.Registry[Factory]

// Register adds a fixplan adapter. Adapters call it from init().
func Register(name string, f Factory) { adapters.Register(name, f) }

// Lookup returns the fixplan adapter registered under name.
func Lookup(name string) (Factory, bool) { return adapters.Lookup(name) }

// Adapter names.
const (
	// Noop is the name of the adapter that plans nothing.
	Noop = "noop"
	// Default is the name of the adapter that sets every finding's plan with Build.
	Default = "default"
)

func init() {
	Register(Noop, func(Options) (FixPlanner, error) { return noop{}, nil })
	Register(Default, func(o Options) (FixPlanner, error) { return planner{reg: o.Registry}, nil })
}

type noop struct{}

// Plan changes nothing.
func (noop) Plan(*model.Finding) {}

// planner is the default adapter.
type planner struct{ reg *registry.Registry }

// Plan sets f.FixPlan to Build(*f, registry).
func (p planner) Plan(f *model.Finding) { f.FixPlan = Build(*f, p.reg) }
