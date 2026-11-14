package fixplan

import (
	"testing"

	"github.com/aiagentpro/tokenhound/internal/ownership"
)

func TestNoop(t *testing.T) {
	f, ok := Lookup(Noop)
	if !ok {
		t.Fatal("noop planner not registered")
	}
	p, err := f(Options{})
	if err != nil {
		t.Fatal(err)
	}
	before := ownership.Full()
	got := ownership.Full()
	p.Plan(&got)
	if changed := ownership.Changed(before, got, ownership.FixPlan); len(changed) != 0 {
		t.Errorf("fixplan changed fields it does not own: %v", changed)
	}
}
