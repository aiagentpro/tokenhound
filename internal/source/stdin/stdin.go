// Package stdin is the stream source adapter ("stdin"): it reads one stream, such as
// standard input, whole and emits it as one chunk with Location kind stdin and target
// {stdin, stdin, unknown}.
package stdin

import (
	"context"
	"errors"
	"io"

	"github.com/aiagentpro/tokenhound/internal/candidate"
	"github.com/aiagentpro/tokenhound/internal/source"
	"github.com/aiagentpro/tokenhound/internal/warnx"
	"github.com/aiagentpro/tokenhound/pkg/model"
)

// Name is the adapter name.
const Name = "stdin"

// DisplayName is the display name and Location path of standard input.
const DisplayName = "-"

func init() { source.Register(Name, New) }

// ErrNoReader is returned for a spec without a reader.
var ErrNoReader = errors.New("stdin source: no reader")

// Target is the target of a stream without a TargetID.
var Target = model.Target{Kind: model.TargetStdin, ID: "stdin", Visibility: model.VisibilityUnknown}

// Source reads one stream.
type Source struct {
	r      io.Reader
	name   string
	limit  int64
	target model.Target
}

// New returns the stream source for spec.Reader, named spec.Name ("-" when empty).
func New(spec source.Spec) (source.Source, error) {
	if spec.Reader == nil {
		return nil, ErrNoReader
	}
	name := spec.Name
	if name == "" {
		name = DisplayName
	}
	target := Target
	if spec.TargetID != "" {
		target.ID = spec.TargetID
	}
	return &Source{r: spec.Reader, name: name, limit: spec.Limit(), target: target}, nil
}

// Name returns the display name.
func (s *Source) Name() string { return s.name }

// Target returns the stdin target, with the spec's TargetID when set.
func (s *Source) Target() model.Target { return s.target }

type result struct {
	data     []byte
	tooLarge bool
	err      error
}

// Scan reads the whole stream and emits it as one chunk. A read error becomes a
// read_failed warning; a stream over the size limit emits nothing and becomes a
// file_too_large warning, and the rest of the stream is read and discarded. A read that blocks past ctx is abandoned: Scan returns
// ctx.Err() and the reading goroutine ends when the stream does.
func (s *Source) Scan(ctx context.Context, emit func(candidate.Chunk) bool, warn func(model.Warning)) error {
	done := make(chan result, 1)
	go func() {
		data, tooLarge, err := source.ReadLimited(s.r, s.limit)
		if tooLarge {
			// Drain the rest so the writer (for example `git diff | tokenhound scan -`)
			// does not fail with a broken pipe. Still abandoned when ctx ends.
			_, _ = io.Copy(io.Discard, s.r)
		}
		done <- result{data, tooLarge, err}
	}()
	var res result
	select {
	case res = <-done:
	case <-ctx.Done():
		return ctx.Err()
	}
	if res.err != nil {
		warn(warnx.From(warnx.New(model.CodeReadFailed, s.name, res.err)))
		return nil
	}
	if res.tooLarge {
		warn(warnx.From(warnx.WithDetail(model.CodeFileTooLarge, s.name, source.DetailSizeLimit, nil)))
		return nil
	}
	ok := emit(candidate.Chunk{
		Location: model.Location{Target: s.target, Kind: model.LocationStdin, Path: s.name},
		Data:     res.data,
	})
	if !ok {
		return source.Stopped(ctx)
	}
	return nil
}
