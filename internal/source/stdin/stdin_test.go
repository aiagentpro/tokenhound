package stdin

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"github.com/aiagentpro/tokenhound/internal/candidate"
	"github.com/aiagentpro/tokenhound/internal/source"
	"github.com/aiagentpro/tokenhound/model"
)

func newStdin(t *testing.T, spec source.Spec) source.Source {
	t.Helper()
	f, ok := source.Lookup(Name)
	if !ok {
		t.Fatal("stdin adapter not registered")
	}
	s, err := f(spec)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestReadsWholeStream(t *testing.T) {
	s := newStdin(t, source.Spec{Reader: strings.NewReader("line one\nline two")})
	if s.Name() != "-" || s.Target() != Target {
		t.Errorf("name %q target %+v", s.Name(), s.Target())
	}
	var got []candidate.Chunk
	err := s.Scan(context.Background(), func(c candidate.Chunk) bool { got = append(got, c); return true }, func(w model.Warning) {
		t.Errorf("unexpected warning %v", w)
	})
	if err != nil {
		t.Fatal(err)
	}
	want := model.Location{Target: model.Target{Kind: model.TargetStdin, ID: "stdin", Visibility: model.VisibilityUnknown}, Kind: model.LocationStdin, Path: "-"}
	if len(got) != 1 || got[0].Location != want || string(got[0].Data) != "line one\nline two" {
		t.Errorf("chunks = %v", got)
	}

	named := newStdin(t, source.Spec{Name: "pasted", Reader: strings.NewReader("x")})
	if named.Name() != "pasted" {
		t.Errorf("name = %q", named.Name())
	}
}

func TestReadError(t *testing.T) {
	s := newStdin(t, source.Spec{Reader: iotest.ErrReader(io.ErrUnexpectedEOF)})
	var warns []model.Warning
	err := s.Scan(context.Background(), func(candidate.Chunk) bool {
		t.Error("emitted after a read error")
		return true
	}, func(w model.Warning) { warns = append(warns, w) })
	if err != nil {
		t.Fatal(err)
	}
	if len(warns) != 1 || warns[0].Code != model.CodeReadFailed || warns[0].Location != "-" || warns[0].DetailCode == "" {
		t.Errorf("warnings = %v", warns)
	}
}

func TestBlockingReaderStopsAtDeadline(t *testing.T) {
	pr, pw := io.Pipe()
	defer func() { _ = pw.Close() }()
	s := newStdin(t, source.Spec{Reader: pr})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	start := time.Now()
	err := s.Scan(ctx, func(candidate.Chunk) bool { return true }, func(model.Warning) {})
	if !errors.Is(err, context.DeadlineExceeded) || time.Since(start) > 5*time.Second {
		t.Errorf("err %v after %v", err, time.Since(start))
	}
}

func TestEmitFalse(t *testing.T) {
	s := newStdin(t, source.Spec{Reader: strings.NewReader("x")})
	if err := s.Scan(context.Background(), func(candidate.Chunk) bool { return false }, func(model.Warning) {}); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v", err)
	}
}

func TestNoReader(t *testing.T) {
	if _, err := New(source.Spec{}); !errors.Is(err, ErrNoReader) {
		t.Errorf("New(no reader) = %v", err)
	}
}
