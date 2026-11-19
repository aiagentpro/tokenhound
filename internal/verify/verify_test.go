package verify

import (
	"context"
	"testing"

	"github.com/aiagentpro/tokenhound/internal/candidate"
	"github.com/aiagentpro/tokenhound/internal/ownership"
	"github.com/aiagentpro/tokenhound/internal/secret"
	"github.com/aiagentpro/tokenhound/pkg/model"
)

func TestOff(t *testing.T) {
	f, ok := Lookup(Off)
	if !ok {
		t.Fatal("off verifier not registered")
	}
	v, err := f(Options{})
	if err != nil {
		t.Fatal(err)
	}
	// Reason precedence: suppressed > unpaired > verification_off.
	for _, c := range []struct {
		suppressed, unpaired bool
		want                 string
	}{
		{false, false, ReasonVerificationOff},
		{true, false, ReasonSuppressed},
		{false, true, ReasonUnpaired},
		{true, true, ReasonSuppressed},
	} {
		suppressed := c.suppressed
		before := ownership.Full()
		before.Suppressed = suppressed
		before.VerifyEvidence = nil
		got := v.Verify(context.Background(), candidate.Candidate{Finding: before, Key: secret.New("sk-not-a-real-key-0000"), Unpaired: c.unpaired})
		if got.Status != model.StatusNotVerified || got.Verified || got.StatusReason != c.want || got.VerifyEvidence != nil {
			t.Errorf("suppressed=%v unpaired=%v: status %s verified %v reason %q", suppressed, c.unpaired, got.Status, got.Verified, got.StatusReason)
		}
		if changed := ownership.Changed(before, got, ownership.Verify); len(changed) != 0 {
			t.Errorf("verify changed fields it does not own: %v", changed)
		}
	}
}
