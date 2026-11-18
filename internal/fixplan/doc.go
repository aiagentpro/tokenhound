// Package fixplan runs once after the engine barrier and the location sort: it sets
// the fix plan of every finding (live, dead, unverified and suppressed alike). Build
// is the single plan implementation; the default stage adapter and the public
// tokenhound.FixPlan both call it. A plan is ordered revoke, replace, purge (only
// with a commit or image location), check usage and ScopeKeeper (always last). It
// holds links and commands only, makes no network call and never reads key material:
// the purge pattern comes from the redacted form, the length and the registry pattern.
package fixplan
