package source

import (
	"context"
	"errors"
	"testing"

	"github.com/aiagentpro/tokenhound/internal/candidate"
	"github.com/aiagentpro/tokenhound/model"
)

type nop struct{}

func (nop) Scan(context.Context, func(candidate.Chunk) bool, func(model.Warning)) error { return nil }
func (nop) Name() string                                                                { return "nop" }
func (nop) Target() model.Target                                                        { return model.Target{} }

func init() { Register("source-test-nop", func(Spec) (Source, error) { return nop{}, nil }) }

func TestRegistry(t *testing.T) {
	f, ok := Lookup("source-test-nop")
	if !ok {
		t.Fatal("not registered")
	}
	s, err := f(Spec{})
	if err != nil || s.Name() != "nop" {
		t.Errorf("factory = %v, %v", s, err)
	}
	if _, ok := Lookup("source-test-missing"); ok {
		t.Error("found an unregistered adapter")
	}
}

func TestStopped(t *testing.T) {
	if err := Stopped(context.Background()); !errors.Is(err, context.Canceled) {
		t.Errorf("Stopped(live ctx) = %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 0)
	defer cancel()
	<-ctx.Done()
	if err := Stopped(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("Stopped(expired ctx) = %v", err)
	}
}
