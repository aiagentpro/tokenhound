package enrich

import (
	"context"
	"testing"

	"github.com/aiagentpro/tokenhound/internal/ownership"
)

func TestNoop(t *testing.T) {
	f, ok := Lookup(Noop)
	if !ok {
		t.Fatal("noop enricher not registered")
	}
	e, err := f(Options{})
	if err != nil {
		t.Fatal(err)
	}
	before := ownership.Full()
	got := ownership.Full()
	e.Enrich(context.Background(), &got)
	if changed := ownership.Changed(before, got, ownership.Enrich); len(changed) != 0 {
		t.Errorf("enrich changed fields it does not own: %v", changed)
	}
}
