package cli

import (
	"slices"

	tokenhound "github.com/aiagentpro/tokenhound"
)

// failOn is the policy that turns a Report into exit code 1. Story 1.7 fills it from
// config; until then scan uses defaultFailOn.
type failOn struct {
	// Statuses fail the run when an unsuppressed finding has one of them.
	Statuses []tokenhound.Status
}

// defaultFailOn fails on live keys only.
func defaultFailOn() failOn {
	return failOn{Statuses: []tokenhound.Status{tokenhound.StatusLive}}
}

// exitCode is ExitFindings when any unsuppressed finding of r matches p, else ExitOK.
// Suppressed findings never fail a run.
func exitCode(r *tokenhound.Report, p failOn) int {
	if r == nil {
		return ExitOK
	}
	for _, f := range r.Findings {
		if !f.Suppressed && slices.Contains(p.Statuses, f.Status) {
			return ExitFindings
		}
	}
	return ExitOK
}
