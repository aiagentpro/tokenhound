package api_test

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/aiagentpro/tokenhound/internal/registry"
	"github.com/aiagentpro/tokenhound/pkg/tokenhound"
	"github.com/aiagentpro/tokenhound/tools/testkeys/keygen"
)

// TestFixPlanMatchesScan takes findings from a Scan report, whose fix plans the
// scan set, and checks tokenhound.FixPlan returns the same plan with the plan set and
// with it cleared (rebuilt from the embedded registry).
func TestFixPlanMatchesScan(t *testing.T) {
	reg, _, err := registry.Default()
	if err != nil {
		t.Fatal(err)
	}
	text, err := keygen.Expand(reg, "OPENAI_API_KEY={{key \"openai\"}}\n"+
		"AWS_ACCESS_KEY_ID={{keypart \"aws\" \"access_key_id\"}}\nAWS_SECRET_ACCESS_KEY={{keypart \"aws\" \"secret_access_key\"}}\n", 3)
	if err != nil {
		t.Fatal(err)
	}
	res, err := tokenhound.Scan(context.Background(), tokenhound.Options{
		Sources:       []tokenhound.Source{tokenhound.Reader("-", strings.NewReader(text))},
		Verify:        tokenhound.VerifyOptions{Disabled: true},
		Deterministic: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	rep := res.Wait()
	if len(rep.Findings) != 2 {
		t.Fatalf("findings = %d, want 2", len(rep.Findings))
	}
	for _, f := range rep.Findings {
		if f.FixPlan == nil {
			t.Fatalf("%s has no fix plan", f.ID)
		}
		set := tokenhound.FixPlan(f)
		bare := f
		bare.FixPlan = nil
		rebuilt := tokenhound.FixPlan(bare)
		if !reflect.DeepEqual(set, *f.FixPlan) || !reflect.DeepEqual(rebuilt, set) {
			t.Errorf("%s: FixPlan with the plan set and cleared differ:\n%+v\n%+v", f.ID, set, rebuilt)
		}
		steps := set.Steps
		if len(steps) == 0 || steps[0].Kind != tokenhound.FixRevoke || steps[len(steps)-1].Kind != tokenhound.FixScopeKeeper {
			t.Errorf("%s: steps = %+v", f.ID, steps)
		}
	}
	// A preset plan is returned unchanged, whatever it holds.
	f := rep.Findings[0]
	f.FixPlan = &tokenhound.FixPlanResult{Steps: []tokenhound.FixStep{{N: 1, Kind: tokenhound.FixRevoke, Title: "custom"}}}
	if got := tokenhound.FixPlan(f); !reflect.DeepEqual(got, *f.FixPlan) {
		t.Errorf("preset plan = %+v", got)
	}
}
