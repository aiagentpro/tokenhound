// Package ownership is a test helper for AD-2 field ownership: each Finding field is
// set only by its owning stage. Stage tests run a stage on a fully populated Finding
// and assert every field the stage does not own is unchanged.
package ownership

import (
	"reflect"
	"slices"

	"github.com/aiagentpro/tokenhound/pkg/model"
)

// Fields owned by each stage (AD-2).
var (
	Detect   = []string{"ID", "Provider", "Detector", "AlsoMatchedBy", "Confidence", "Redacted", "CredentialParts", "Locations"}
	Suppress = []string{"Suppressed", "SuppressionReason"}
	Verify   = []string{"Status", "StatusReason", "Verified", "VerifyEvidence"}
	Enrich   = []string{"Tier", "Scopes", "Org", "FirstSeen", "AgeDays", "DollarsAtRiskPerDay", "PotentialDollarsAtRiskPerDay", "DollarsMethod"}
	FixPlan  = []string{"FixPlan"}
	// Baseline is set by the suppress stage's baseline comparison (Suppressor.Compare),
	// which runs after the merge on the final id. Suppress owns both sets.
	Baseline = []string{"NewVsBaseline"}
)

func ptr[T any](v T) *T { return &v }

// Full returns a Finding with every field set.
func Full() model.Finding {
	repo := model.Target{Kind: model.TargetRepo, ID: "example", Visibility: model.VisibilityPrivate}
	return model.Finding{
		ID:                           "th_0123456789abcdef",
		Provider:                     "openai",
		Detector:                     "openai.project-key",
		AlsoMatchedBy:                []string{"openai.user-key"},
		Confidence:                   model.ConfidenceHigh,
		Redacted:                     "sk-pro...a1b2 (51)",
		CredentialParts:              []model.CredentialPart{{Name: "key", Redacted: "sk-pro...a1b2 (51)"}},
		Locations:                    []model.Location{{Target: repo, Kind: model.LocationFile, Path: "a.env", Line: 1, Column: 2}},
		Suppressed:                   false,
		SuppressionReason:            "previous",
		NewVsBaseline:                ptr(true),
		Status:                       model.StatusUnknown,
		StatusReason:                 "previous",
		Verified:                     true,
		VerifyEvidence:               &model.VerifyEvidence{Tier: "t"},
		Tier:                         "tier-1",
		Scopes:                       []string{"s"},
		Org:                          "org",
		FirstSeen:                    &model.FirstSeen{Commit: "c", Author: "a"},
		AgeDays:                      ptr(3),
		DollarsAtRiskPerDay:          ptr(model.USD(1)),
		PotentialDollarsAtRiskPerDay: ptr(model.USD(2)),
		DollarsMethod:                &model.DollarsMethod{Tier: "tier-1"},
		FixPlan:                      &model.FixPlan{Steps: []model.FixStep{{N: 1, Kind: model.FixRevoke, Title: "Revoke"}}},
	}
}

// Changed returns the names of the fields that differ between before and after and
// are not in owned, in declaration order.
func Changed(before, after model.Finding, owned []string) []string {
	var out []string
	b, a := reflect.ValueOf(before), reflect.ValueOf(after)
	for i := range b.NumField() {
		name := b.Type().Field(i).Name
		if slices.Contains(owned, name) {
			continue
		}
		if !reflect.DeepEqual(b.Field(i).Interface(), a.Field(i).Interface()) {
			out = append(out, name)
		}
	}
	return out
}
