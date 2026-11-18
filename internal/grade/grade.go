package grade

import (
	"math"
	"strconv"
	"strings"

	"github.com/aiagentpro/tokenhound/internal/stagereg"
	"github.com/aiagentpro/tokenhound/pkg/model"
)

// Grader is the grade stage interface. Grade returns the grade of each target, in the
// order given, and the overall grade with its reasons. Suppressed findings are never
// graded. Every reason has the form "code: ASCII sentence".
type Grader interface {
	Grade(findings []model.Finding, targets []model.Target) ([]model.TargetGrade, model.Grade, []string)
}

// DefaultFThresholdUSDPerDay is the live dollars at risk per day at which a target
// gets grade F when Options.FThresholdUSDPerDay is 0 or unset.
const DefaultFThresholdUSDPerDay = 500

// Options configures a grader.
type Options struct {
	// FThresholdUSDPerDay is the summed live dollars at risk per day at which a target
	// gets grade F (grade.f_threshold_usd_per_day). 0 or less means
	// DefaultFThresholdUSDPerDay.
	FThresholdUSDPerDay float64
}

// Factory builds a Grader.
type Factory func(Options) (Grader, error)

var adapters stagereg.Registry[Factory]

// Register adds a grade adapter. Adapters call it from init().
func Register(name string, f Factory) { adapters.Register(name, f) }

// Lookup returns the grade adapter registered under name.
func Lookup(name string) (Factory, bool) { return adapters.Lookup(name) }

// Default is the name of the AD-15 grader. Per target, first match wins: F for a live
// key when the summed live dollars at risk per day reach the threshold or the target
// is public, D for any live key, C for an unverified high-confidence key, B for any
// other finding and A for none.
const Default = "default"

// Reason codes. Each reason string starts with its code and ": ".
const (
	CodeLiveOverThreshold        = "live_over_threshold"
	CodeLivePublic               = "live_public"
	CodeLiveKey                  = "live_key"
	CodeUnverifiedHighConfidence = "unverified_high_confidence"
	CodeOtherFinding             = "other_finding"
	CodeClean                    = "clean"
)

func init() {
	Register(Default, func(o Options) (Grader, error) {
		thr := o.FThresholdUSDPerDay
		if thr <= 0 || math.IsNaN(thr) || math.IsInf(thr, 0) {
			thr = DefaultFThresholdUSDPerDay
		}
		return grader{thresholdCents: max(cents(thr), 1)}, nil
	})
}

type grader struct {
	thresholdCents int64
}

// order ranks grades from best to worst.
var order = map[model.Grade]int{model.GradeA: 0, model.GradeB: 1, model.GradeC: 2, model.GradeD: 3, model.GradeF: 4}

func worse(a, b model.Grade) model.Grade {
	if order[b] > order[a] {
		return b
	}
	return a
}

// cents converts dollars to integer cents, rounding half away from zero.
// Non-finite and negative amounts count as 0, and amounts past int64 saturate.
func cents(usd float64) int64 {
	if math.IsNaN(usd) || math.IsInf(usd, 0) || usd <= 0 {
		return 0
	}
	c := math.Round(usd * 100)
	if c >= math.MaxInt64 {
		return math.MaxInt64
	}
	return int64(c)
}

// addCents adds a and b (both >= 0), saturating at the int64 maximum.
func addCents(a, b int64) int64 {
	if a > math.MaxInt64-b {
		return math.MaxInt64
	}
	return a + b
}

// verdict is the grade of one target with its reason code and sentence parts.
type verdict struct {
	grade model.Grade
	code  string
	// text is the sentence without a target prefix, starting in lower case.
	text string
}

// Grade grades every target over its non-suppressed findings; overall is the worst.
func (g grader) Grade(findings []model.Finding, targets []model.Target) ([]model.TargetGrade, model.Grade, []string) {
	out := make([]model.TargetGrade, 0, len(targets))
	verdicts := make([]verdict, 0, len(targets))
	overall := model.GradeA
	for _, t := range targets {
		v := g.target(findings, t)
		out = append(out, model.TargetGrade{Target: t, Grade: v.grade, Reasons: []string{v.reason(false, t)}})
		verdicts = append(verdicts, v)
		overall = worse(overall, v.grade)
	}
	reasons := []string{}
	for i, v := range verdicts {
		if v.grade == overall {
			reasons = append(reasons, v.reason(true, targets[i]))
		}
	}
	if len(reasons) == 0 { // no targets
		reasons = append(reasons, CodeClean+": No targets were scanned.")
	}
	return out, overall, reasons
}

// target applies the first-match-wins rules to one target.
func (g grader) target(findings []model.Finding, t model.Target) verdict {
	var live, unverHigh, other int
	var liveCents int64
	for _, f := range findings {
		if f.Suppressed || !inTarget(f, t) {
			continue
		}
		switch class := f.Status.Class(); {
		case class == model.ClassLive:
			live++
			if f.DollarsAtRiskPerDay != nil {
				liveCents = addCents(liveCents, cents(float64(*f.DollarsAtRiskPerDay)))
			}
		case class == model.ClassUnverified && f.Confidence == model.ConfidenceHigh:
			unverHigh++
		default:
			other++
		}
	}
	switch {
	case live > 0 && liveCents >= g.thresholdCents:
		return verdict{model.GradeF, CodeLiveOverThreshold,
			count(live, "live key") + ", " + usd(liveCents) + " a day at risk, at or over the " + usd(g.thresholdCents) + " threshold."}
	case live > 0 && t.Visibility == model.VisibilityPublic:
		return verdict{model.GradeF, CodeLivePublic,
			count(live, "live key") + " in a public target, " + usd(liveCents) + " a day at risk."}
	case live > 0:
		return verdict{model.GradeD, CodeLiveKey,
			count(live, "live key") + ", " + usd(liveCents) + " a day at risk, under the " + usd(g.thresholdCents) + " threshold."}
	case unverHigh > 0:
		return verdict{model.GradeC, CodeUnverifiedHighConfidence,
			count(unverHigh, "high-confidence key") + " not verified live or dead."}
	case other > 0:
		return verdict{model.GradeB, CodeOtherFinding,
			count(other, "finding") + ", none live and none unverified with high confidence."}
	}
	return verdict{model.GradeA, CodeClean, "No findings."}
}

// reason renders "code: Sentence."; scoped adds the target as a prefix.
func (v verdict) reason(scoped bool, t model.Target) string {
	text := v.text
	if scoped {
		text = "In " + string(t.Kind) + " " + asciiOnly(t.ID) + ": " + lowerFirstWord(text)
	}
	return v.code + ": " + upperFirst(text)
}

func count(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return strconv.Itoa(n) + " " + noun + "s"
}

// usd formats cents as $1,234.56 with two decimals.
func usd(c int64) string {
	whole := strconv.FormatInt(c/100, 10)
	var b strings.Builder
	for i, ch := range whole {
		if i > 0 && (len(whole)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(ch)
	}
	frac := strconv.FormatInt(c%100, 10)
	if len(frac) == 1 {
		frac = "0" + frac
	}
	return "$" + b.String() + "." + frac
}

func upperFirst(s string) string {
	if s == "" || s[0] < 'a' || s[0] > 'z' {
		return s
	}
	return string(s[0]-'a'+'A') + s[1:]
}

// lowerFirstWord lowers the first letter, except for a sentence that starts with a
// number or "No".
func lowerFirstWord(s string) string {
	if strings.HasPrefix(s, "No ") || s == "" || s[0] < 'A' || s[0] > 'Z' {
		return s
	}
	return string(s[0]-'A'+'a') + s[1:]
}

// asciiOnly replaces every rune outside printable ASCII with '?'.
func asciiOnly(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r >= 0x20 && r < 0x7f {
			b.WriteRune(r)
		} else {
			b.WriteByte('?')
		}
	}
	return b.String()
}

func inTarget(f model.Finding, t model.Target) bool {
	for _, l := range f.Locations {
		if l.Target == t {
			return true
		}
	}
	return false
}
