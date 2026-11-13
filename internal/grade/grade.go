package grade

import (
	"github.com/aiagentpro/tokenhound/internal/stagereg"
	"github.com/aiagentpro/tokenhound/model"
)

// Grader is the grade stage interface. Grade returns the grade of each target, in the
// order given, and the overall grade with its reasons. Suppressed findings are never
// graded.
type Grader interface {
	Grade(findings []model.Finding, targets []model.Target) ([]model.TargetGrade, model.Grade, []string)
}

// Options configures a grader. It is empty until the full grade exists (Story 1.15).
type Options struct{}

// Factory builds a Grader.
type Factory func(Options) (Grader, error)

var adapters stagereg.Registry[Factory]

// Register adds a grade adapter. Adapters call it from init().
func Register(name string, f Factory) { adapters.Register(name, f) }

// Lookup returns the grade adapter registered under name.
func Lookup(name string) (Factory, bool) { return adapters.Lookup(name) }

// Minimal is the name of the minimal AD-15 grader: F for a live key in a public
// target, D for any live key, C for an unverified high-confidence key, B for any other
// finding and A for none. It writes no reasons yet (Story 1.15 adds reasons and the
// dollar threshold).
const Minimal = "minimal"

func init() {
	Register(Minimal, func(Options) (Grader, error) { return minimal{}, nil })
}

type minimal struct{}

// order ranks grades from best to worst.
var order = map[model.Grade]int{model.GradeA: 0, model.GradeB: 1, model.GradeC: 2, model.GradeD: 3, model.GradeF: 4}

func worse(a, b model.Grade) model.Grade {
	if order[b] > order[a] {
		return b
	}
	return a
}

// Grade grades every target over its non-suppressed findings; overall is the worst.
func (minimal) Grade(findings []model.Finding, targets []model.Target) ([]model.TargetGrade, model.Grade, []string) {
	out := make([]model.TargetGrade, 0, len(targets))
	overall := model.GradeA
	for _, t := range targets {
		g := model.GradeA
		for _, f := range findings {
			if f.Suppressed || !inTarget(f, t) {
				continue
			}
			g = worse(g, findingGrade(f, t))
		}
		out = append(out, model.TargetGrade{Target: t, Grade: g, Reasons: []string{}})
		overall = worse(overall, g)
	}
	return out, overall, []string{}
}

func findingGrade(f model.Finding, t model.Target) model.Grade {
	switch class := f.Status.Class(); {
	case class == model.ClassLive && t.Visibility == model.VisibilityPublic:
		return model.GradeF
	case class == model.ClassLive:
		return model.GradeD
	case class == model.ClassUnverified && f.Confidence == model.ConfidenceHigh:
		return model.GradeC
	}
	return model.GradeB
}

func inTarget(f model.Finding, t model.Target) bool {
	for _, l := range f.Locations {
		if l.Target == t {
			return true
		}
	}
	return false
}
