package ownership

import (
	"reflect"
	"slices"
	"testing"

	"github.com/aiagentpro/tokenhound/pkg/model"
)

func TestEveryFieldOwnedOnce(t *testing.T) {
	all := slices.Concat(Detect, Suppress, Verify, Enrich, FixPlan, Baseline)
	tp := reflect.TypeFor[model.Finding]()
	if len(all) != tp.NumField() {
		t.Errorf("%d owned fields, Finding has %d", len(all), tp.NumField())
	}
	for i := range tp.NumField() {
		name := tp.Field(i).Name
		if n := len(slices.DeleteFunc(slices.Clone(all), func(s string) bool { return s != name })); n != 1 {
			t.Errorf("field %s owned %d times", name, n)
		}
	}
	v := reflect.ValueOf(Full())
	for i := range v.NumField() {
		if v.Field(i).IsZero() && tp.Field(i).Name != "Suppressed" {
			t.Errorf("Full leaves %s zero", tp.Field(i).Name)
		}
	}
}

func TestChanged(t *testing.T) {
	a, b := Full(), Full()
	b.Tier, b.ID = "other", "th_x"
	if got := Changed(a, b, Detect); !slices.Equal(got, []string{"Tier"}) {
		t.Errorf("Changed = %v", got)
	}
}
