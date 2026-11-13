package verify

import (
	"context"

	"github.com/aiagentpro/tokenhound/internal/candidate"
	"github.com/aiagentpro/tokenhound/internal/stagereg"
	"github.com/aiagentpro/tokenhound/model"
)

// Verifier is the verify stage interface. Verify turns a Candidate into a Finding: it
// drops the key and sets only the status fields (Status, StatusReason, Verified and
// VerifyEvidence). Suppressed candidates are never verified (AD-8).
type Verifier interface {
	Verify(ctx context.Context, c candidate.Candidate) model.Finding
}

// Options configures a verifier. It is empty until verification exists (Story 1.13).
type Options struct{}

// Factory builds a Verifier.
type Factory func(Options) (Verifier, error)

var adapters stagereg.Registry[Factory]

// Register adds a verify adapter. Adapters call it from init().
func Register(name string, f Factory) { adapters.Register(name, f) }

// Lookup returns the verify adapter registered under name.
func Lookup(name string) (Factory, bool) { return adapters.Lookup(name) }

// Off is the name of the adapter used while verification is off.
const Off = "off"

// Status reasons set by the off adapter.
const (
	// ReasonSuppressed: the finding is suppressed, so it is not verified.
	ReasonSuppressed = "suppressed"
	// ReasonVerificationOff: verification is not available or turned off.
	ReasonVerificationOff = "verification_off"
	// ReasonUnpaired: the primary part of a multi-part credential was found without
	// its partners, so it cannot be verified.
	ReasonUnpaired = "unpaired"
)

func init() {
	Register(Off, func(Options) (Verifier, error) { return off{}, nil })
}

type off struct{}

// Verify marks every finding not-verified without any network call. The reason is,
// in order of precedence: suppressed, unpaired (c.Unpaired), verification_off.
func (off) Verify(_ context.Context, c candidate.Candidate) model.Finding {
	f := c.Finding
	f.Status = model.StatusNotVerified
	f.Verified = false
	switch {
	case f.Suppressed:
		f.StatusReason = ReasonSuppressed
	case c.Unpaired:
		f.StatusReason = ReasonUnpaired
	default:
		f.StatusReason = ReasonVerificationOff
	}
	return f
}
