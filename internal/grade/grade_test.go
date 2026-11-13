package grade

import (
	"reflect"
	"testing"

	"github.com/aiagentpro/tokenhound/model"
)

func TestMinimal(t *testing.T) {
	f, ok := Lookup(Minimal)
	if !ok {
		t.Fatal("minimal grader not registered")
	}
	g, err := f(Options{})
	if err != nil {
		t.Fatal(err)
	}
	pub := model.Target{Kind: model.TargetRepo, ID: "pub", Visibility: model.VisibilityPublic}
	priv := model.Target{Kind: model.TargetRepo, ID: "priv", Visibility: model.VisibilityPrivate}
	in := func(t model.Target) []model.Location {
		return []model.Location{{Target: t, Kind: model.LocationFile, Path: "f"}}
	}
	finding := func(s model.Status, c model.Confidence, sup bool, t model.Target) model.Finding {
		return model.Finding{Status: s, Confidence: c, Suppressed: sup, Locations: in(t)}
	}
	cases := []struct {
		name     string
		findings []model.Finding
		target   model.Target
		want     model.Grade
	}{
		{"none", nil, priv, model.GradeA},
		{"suppressed only", []model.Finding{finding(model.StatusLive, model.ConfidenceHigh, true, pub)}, pub, model.GradeA},
		{"other target only", []model.Finding{finding(model.StatusLive, model.ConfidenceHigh, false, pub)}, priv, model.GradeA},
		{"dead", []model.Finding{finding(model.StatusDead, model.ConfidenceHigh, false, priv)}, priv, model.GradeB},
		{"unverified low", []model.Finding{finding(model.StatusNotVerified, model.ConfidenceLow, false, priv)}, priv, model.GradeB},
		{"unverified high", []model.Finding{finding(model.StatusNotVerified, model.ConfidenceHigh, false, priv)}, priv, model.GradeC},
		{"live private", []model.Finding{finding(model.StatusLive, model.ConfidenceLow, false, priv)}, priv, model.GradeD},
		{"live public", []model.Finding{
			finding(model.StatusDead, model.ConfidenceHigh, false, pub),
			finding(model.StatusLive, model.ConfidenceLow, false, pub),
		}, pub, model.GradeF},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			grades, overall, reasons := g.Grade(tc.findings, []model.Target{tc.target})
			want := []model.TargetGrade{{Target: tc.target, Grade: tc.want, Reasons: []string{}}}
			if !reflect.DeepEqual(grades, want) || overall != tc.want || reasons == nil || len(reasons) != 0 {
				t.Errorf("Grade = %v, %s, %v", grades, overall, reasons)
			}
		})
	}
	all := []model.Finding{
		finding(model.StatusLive, model.ConfidenceLow, false, pub),
		finding(model.StatusNotVerified, model.ConfidenceHigh, false, priv),
	}
	grades, overall, _ := g.Grade(all, []model.Target{priv, pub})
	if len(grades) != 2 || grades[0].Grade != model.GradeC || grades[1].Grade != model.GradeF || overall != model.GradeF {
		t.Errorf("multi-target = %v, overall %s", grades, overall)
	}
	if _, overall, _ := g.Grade(nil, nil); overall != model.GradeA {
		t.Errorf("no targets overall = %s", overall)
	}
}
