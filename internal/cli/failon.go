package cli

import (
	"slices"

	tokenhound "github.com/aiagentpro/tokenhound"
)

// exitCode is ExitFindings when any unsuppressed finding of r has a status in
// p.Statuses and dollars at risk per day (missing counts as 0) of at least
// p.MinDollarsAtRisk, or when any Report warning code is in p.Warnings; else ExitOK.
// Suppressed findings never fail a run.
func exitCode(r *tokenhound.Report, p tokenhound.FailOn) int {
	if r == nil {
		return ExitOK
	}
	for _, f := range r.Findings {
		if f.Suppressed || !slices.Contains(p.Statuses, f.Status) {
			continue
		}
		dollars := 0.0
		if f.DollarsAtRiskPerDay != nil {
			dollars = float64(*f.DollarsAtRiskPerDay)
		}
		if dollars >= p.MinDollarsAtRisk {
			return ExitFindings
		}
	}
	for _, w := range r.Warnings {
		if slices.Contains(p.Warnings, w.Code) {
			return ExitFindings
		}
	}
	return ExitOK
}
