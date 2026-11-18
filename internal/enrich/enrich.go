package enrich

import (
	"context"

	"github.com/aiagentpro/tokenhound/internal/registry"
	"github.com/aiagentpro/tokenhound/internal/stagereg"
	"github.com/aiagentpro/tokenhound/pkg/model"
)

// Enricher is the enrich stage interface. Enrich sets only the enrichment fields
// (Tier, Scopes, Org, FirstSeen, AgeDays and the dollar fields).
type Enricher interface {
	Enrich(ctx context.Context, f *model.Finding)
}

// Options configures an enricher.
type Options struct {
	// Registry supplies the spend registry for the spend adapter.
	Registry *registry.Registry
}

// Factory builds an Enricher.
type Factory func(Options) (Enricher, error)

var adapters stagereg.Registry[Factory]

// Register adds an enrich adapter. Adapters call it from init().
func Register(name string, f Factory) { adapters.Register(name, f) }

// Lookup returns the enrich adapter registered under name.
func Lookup(name string) (Factory, bool) { return adapters.Lookup(name) }

// Noop is the name of the adapter that changes nothing.
const Noop = "noop"

func init() {
	Register(Noop, func(Options) (Enricher, error) { return noop{}, nil })
}

type noop struct{}

// Enrich changes nothing.
func (noop) Enrich(context.Context, *model.Finding) {}
