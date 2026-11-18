package source

import (
	"context"
	"errors"
	"math"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/aiagentpro/tokenhound/internal/candidate"
	"github.com/aiagentpro/tokenhound/pkg/model"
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

func TestReadLimited(t *testing.T) {
	for _, tc := range []struct {
		in       string
		tooLarge bool
	}{{"abc", false}, {"abcd", true}, {"", false}} {
		data, tooLarge, err := ReadLimited(strings.NewReader(tc.in), 3)
		if err != nil || tooLarge != tc.tooLarge || (!tooLarge && string(data) != tc.in) || (tooLarge && data != nil) {
			t.Errorf("%q: data=%q tooLarge=%v err=%v", tc.in, data, tooLarge, err)
		}
	}
	if _, _, err := ReadLimited(iotest.ErrReader(errors.New("boom")), 3); err == nil {
		t.Error("read error lost")
	}
	if (Spec{}).Limit() != DefaultMaxBytes || (Spec{MaxBytes: 5}).Limit() != 5 {
		t.Error("Limit")
	}
}

func TestReadLimitedMaxInt64(t *testing.T) {
	data, tooLarge, err := ReadLimited(strings.NewReader("abc"), math.MaxInt64)
	if err != nil || tooLarge || string(data) != "abc" {
		t.Fatalf("MaxInt64 limit: data=%q tooLarge=%v err=%v", data, tooLarge, err)
	}
}
