package verify

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/aiagentpro/tokenhound/docs/schema"
)

// TestStatusReasonsInSchema: every status reason verify sets is in the report schema's
// status_reason enum, and the enum lists nothing else but deadline (set by the agent
// hook, AD-18).
func TestStatusReasonsInSchema(t *testing.T) {
	var s struct {
		Defs map[string]struct {
			Properties map[string]struct {
				Enum []string `json:"enum"`
			} `json:"properties"`
		} `json:"$defs"`
	}
	if err := json.Unmarshal(schema.ReportV1, &s); err != nil {
		t.Fatal(err)
	}
	var enum []string
	for _, d := range s.Defs {
		if p, ok := d.Properties["status_reason"]; ok {
			enum = p.Enum
		}
	}
	reasons := []string{ReasonSuppressed, ReasonVerificationOff, ReasonUnpaired, ReasonNoVerifySpec,
		ReasonUnexpectedResponse, ReasonRedirect, ReasonTimeout, ReasonNetworkError, ReasonRateLimited,
		ReasonNotInGroundTruth, "deadline"}
	slices.Sort(reasons)
	got := slices.Clone(enum)
	slices.Sort(got)
	if !slices.Equal(got, reasons) {
		t.Errorf("schema status_reason enum = %v, want %v", got, reasons)
	}
}
