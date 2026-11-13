package decode

import (
	"context"

	"github.com/aiagentpro/tokenhound/internal/candidate"
	"github.com/aiagentpro/tokenhound/internal/stagereg"
)

// Decoder is the decode stage interface. Decode emits the chunk itself and every chunk
// decoded from it; emit returns false when the scan is stopping, and Decode then
// returns early.
type Decoder interface {
	Decode(ctx context.Context, c candidate.Chunk, emit func(candidate.Chunk) bool)
}

// Options configures a decoder. It is empty until decoding exists (Story 1.8).
type Options struct{}

// Factory builds a Decoder.
type Factory func(Options) (Decoder, error)

var adapters stagereg.Registry[Factory]

// Register adds a decode adapter. Adapters call it from init().
func Register(name string, f Factory) { adapters.Register(name, f) }

// Lookup returns the decode adapter registered under name.
func Lookup(name string) (Factory, bool) { return adapters.Lookup(name) }

// PassThrough is the name of the adapter that emits each chunk unchanged.
const PassThrough = "passthrough"

func init() {
	Register(PassThrough, func(Options) (Decoder, error) { return passThrough{}, nil })
}

type passThrough struct{}

// Decode emits c unchanged.
func (passThrough) Decode(_ context.Context, c candidate.Chunk, emit func(candidate.Chunk) bool) {
	emit(c)
}
