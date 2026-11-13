package verify

import (
	"context"
	"testing"

	"github.com/aiagentpro/tokenhound/internal/candidate"
	"github.com/aiagentpro/tokenhound/internal/ownership"
	"github.com/aiagentpro/tokenhound/internal/secret"
	"github.com/aiagentpro/tokenhound/model"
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
	for _, suppressed := range []bool{false, true} {
		before := ownership.Full()
		before.Suppressed = suppressed
		before.VerifyEvidence = nil
		got := v.Verify(context.Background(), candidate.Candidate{Finding: before, Key: secret.New("sk-not-a-real-key-0000")})
		want := ReasonVerificationOff
		if suppressed {
			want = ReasonSuppressed
		}
		if got.Status != model.StatusNotVerified || got.Verified || got.StatusReason != want || got.VerifyEvidence != nil {
			t.Errorf("suppressed=%v: status %s verified %v reason %q", suppressed, got.Status, got.Verified, got.StatusReason)
		}
		if changed := ownership.Changed(before, got, ownership.Verify); len(changed) != 0 {
			t.Errorf("verify changed fields it does not own: %v", changed)
		}
	}
}
