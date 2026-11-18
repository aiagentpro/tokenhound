package cli

import (
	"slices"

	tokenhound "github.com/aiagentpro/tokenhound/pkg/tokenhound"
)

// exitCode is ExitFindings when any unsuppressed finding of r has a status in
// p.Statuses and dollars at risk per day (missing counts as 0) of at least
// p.MinDollarsAtRisk, or when any Report warning code is in p.Warnings; else ExitOK.
// Suppressed findings never fail a run, and under p.NewOnly neither do baselined
// ones (NewVsBaseline explicitly false); a finding without the field still counts.
func exitCode(r *tokenhound.Report, p tokenhound.FailOn) int {
	if r == nil {
		return ExitOK
	}
	for _, f := range r.Findings {
		if f.Suppressed || !slices.Contains(p.Statuses, f.Status) {
			continue
		}
		if p.NewOnly && baselined(f) {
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

// baselined reports whether f is in the loaded baseline.
func baselined(f tokenhound.Finding) bool {
	return f.NewVsBaseline != nil && !*f.NewVsBaseline
}
