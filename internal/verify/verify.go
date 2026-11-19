package verify

import (
	"context"
	"time"

	"github.com/aiagentpro/tokenhound/internal/candidate"
	"github.com/aiagentpro/tokenhound/internal/netx"
	"github.com/aiagentpro/tokenhound/internal/registry"
	"github.com/aiagentpro/tokenhound/internal/stagereg"
	"github.com/aiagentpro/tokenhound/pkg/model"
)

// Verifier is the verify stage interface. Verify turns a Candidate into a Finding: it
// drops the key and sets only the status fields (Status, StatusReason, Verified and
// VerifyEvidence). Suppressed candidates are never verified (AD-8).
type Verifier interface {
	Verify(ctx context.Context, c candidate.Candidate) model.Finding
}

// Options configures a verifier. The zero value is valid for the off adapter; the live
// adapter needs only Registry (nil means the embedded snapshot).
type Options struct {
	// Registry supplies the verify blocks (nil: the embedded registry).
	Registry *registry.Registry
	// Network configures the netx client of purpose verify (proxy, CA bundle and the
	// DialAddrs test hook). Its Timeout is replaced by Timeout.
	Network netx.Config
	// AllowHosts are extra allowlist entries; entries that are not valid netx host
	// patterns are skipped. Requests are still built only from the registry.
	AllowHosts []string
	// Timeout bounds one verify call (default 10s).
	Timeout time.Duration
	// MaxConcurrency caps concurrent verify calls (default 8).
	MaxConcurrency int
	// Deadline ends all verification at this wall-clock time; the zero value means
	// none. A finding not verified by then is unknown with ReasonDeadline.
	Deadline time.Time
	// Clock replaces time.Now for rate limiting and SigV4 signing (tests).
	Clock func() time.Time
	// Sleeper replaces the context-aware sleep used by backoff and rate limiting
	// (tests). It returns the context error when ctx ends first.
	Sleeper func(ctx context.Context, d time.Duration) error
}

// Factory builds a Verifier.
type Factory func(Options) (Verifier, error)

var adapters stagereg.Registry[Factory]

// Register adds a verify adapter. Adapters call it from init().
func Register(name string, f Factory) { adapters.Register(name, f) }

// Lookup returns the verify adapter registered under name.
func Lookup(name string) (Factory, bool) { return adapters.Lookup(name) }

// Off is the name of the adapter used while verification is off.
const Off = "off"

// Live is the name of the adapter that verifies keys with read-only calls.
const Live = "live"

// Status reasons set by the verify adapters.
const (
	// ReasonSuppressed: the finding is suppressed, so it is not verified.
	ReasonSuppressed = "suppressed"
	// ReasonVerificationOff: verification is not available or turned off.
	ReasonVerificationOff = "verification_off"
	// ReasonUnpaired: the primary part of a multi-part credential was found without
	// its partners, so it cannot be verified.
	ReasonUnpaired = "unpaired"
	// ReasonNoVerifySpec: the provider or pattern has no verify block.
	ReasonNoVerifySpec = "no_verify_spec"
	// ReasonUnexpectedResponse: the response status matched neither live_when nor
	// dead_when, or the request could not be built from the registry block.
	ReasonUnexpectedResponse = "unexpected_response"
	// ReasonRedirect: the provider answered with a redirect, which is never followed.
	ReasonRedirect = "redirect"
	// ReasonTimeout: the call did not finish within the verify timeout.
	ReasonTimeout = "timeout"
	// ReasonNetworkError: any other transport failure.
	ReasonNetworkError = "network_error"
	// ReasonRateLimited: the provider kept answering 429 after every retry.
	ReasonRateLimited = "rate_limited"
	// ReasonDeadline: verification had not finished at the run's verify deadline
	// (Options.Deadline), so the call was cut short or never made.
	ReasonDeadline = "deadline"
	// ReasonNotInGroundTruth: a benchmark build (-tags benchmark) found no ground truth
	// answer for the credential, so no call was made. Default builds never set it.
	ReasonNotInGroundTruth = model.ReasonNotInGroundTruth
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
