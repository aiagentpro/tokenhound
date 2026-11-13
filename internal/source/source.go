package source

import (
	"context"
	"io"
	"io/fs"

	"github.com/aiagentpro/tokenhound/internal/candidate"
	"github.com/aiagentpro/tokenhound/internal/stagereg"
	"github.com/aiagentpro/tokenhound/model"
)

// Source is the source stage interface. Scan reads its target and calls emit once per
// chunk of content. emit returns false when the scan is stopping; Scan then returns
// ctx.Err() (the engine marks the source incomplete). Per-item failures go to warn and
// the scan continues; Scan returns a non-nil error only when it stopped early.
//
// Name is the display name used in warnings about the whole source (for example a
// timeout), and Target is the target every emitted Location carries.
type Source interface {
	Scan(ctx context.Context, emit func(candidate.Chunk) bool, warn func(model.Warning)) error
	Name() string
	Target() model.Target
}

// Spec says what a source adapter reads.
type Spec struct {
	// Path is a directory or file (fs adapter).
	Path string
	// Name is the display name and Location path of a stream (stdin adapter).
	Name string
	// Reader is the stream to read (stdin adapter).
	Reader io.Reader
	// FS replaces the operating system file system rooted at Path (tests only).
	FS fs.FS
}

// Factory builds a Source from a Spec. It returns an error when the spec cannot be
// scanned at all (for example a path that does not exist).
type Factory func(Spec) (Source, error)

var adapters stagereg.Registry[Factory]

// Register adds a source adapter. Adapters call it from init().
func Register(name string, f Factory) { adapters.Register(name, f) }

// Lookup returns the source adapter registered under name.
func Lookup(name string) (Factory, bool) { return adapters.Lookup(name) }

// Stopped returns the error a Source returns when emit reported that the scan is
// stopping: ctx.Err(), or context.Canceled if ctx is not done yet.
func Stopped(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return context.Canceled
}
