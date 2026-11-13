package candidate

import (
	"github.com/aiagentpro/tokenhound"
	"github.com/aiagentpro/tokenhound/internal/secret"
)

// Candidate is what detect hands on toward verify: the Finding detect owns so far,
// the key material sealed in a secret.Secret, and the raw-key predicates that only
// detect can compute but only suppress decides on. It is internal and never part of
// the public API; verify drops Key when it turns a Candidate into a Finding.
type Candidate struct {
	Finding tokenhound.Finding `json:"finding"`
	Key     secret.Secret      `json:"key"`
	Ctx     SuppressCtx        `json:"ctx"`
}

// SuppressCtx holds the suppression predicates detect precomputes from the raw key
// and its surroundings.
type SuppressCtx struct {
	// TestMarker is true when the key carries the TOKENHOUNDTEST marker.
	TestMarker bool `json:"test_marker"`
	// InlineAllow is true when an inline allow comment covers the match.
	InlineAllow bool `json:"inline_allow"`
	// AllowlistHits lists the allowlist entries the key matched.
	AllowlistHits []string `json:"allowlist_hits"`
}
