package grade

import (
	"math"
	"strings"
	"testing"

	"github.com/aiagentpro/tokenhound/pkg/model"
)

var (
	pub     = model.Target{Kind: model.TargetRepo, ID: "pub", Visibility: model.VisibilityPublic}
	priv    = model.Target{Kind: model.TargetRepo, ID: "priv", Visibility: model.VisibilityPrivate}
	unknown = model.Target{Kind: model.TargetMachine, ID: "local", Visibility: model.VisibilityUnknown}
)

func newGrader(t *testing.T, o Options) Grader {
	t.Helper()
	f, ok := Lookup(Default)
	if !ok {
		t.Fatal("default grader not registered")
	}
	g, err := f(o)
	if err != nil {
		t.Fatal(err)
	}
	return g
}

func finding(s model.Status, c model.Confidence, sup bool, usd float64, tg model.Target) model.Finding {
	d := model.USD(usd)
	return model.Finding{
		Status: s, Confidence: c, Suppressed: sup, DollarsAtRiskPerDay: &d,
		Locations: []model.Location{{Target: tg, Kind: model.LocationFile, Path: "f"}},
	}
}

func TestBoundaries(t *testing.T) {
	live := func(usd float64, tg model.Target) model.Finding {
		return finding(model.StatusLive, model.ConfidenceHigh, false, usd, tg)
	}
	cases := []struct {
		name     string
		findings []model.Finding
		target   model.Target
		want     model.Grade
		code     string
	}{
		{"none", nil, priv, model.GradeA, CodeClean},
		{"exactly 500.00 private", []model.Finding{live(500, priv)}, priv, model.GradeF, CodeLiveOverThreshold},
		{"499.99 private", []model.Finding{live(499.99, priv)}, priv, model.GradeD, CodeLiveKey},
		{"sum of two reaches 500.00", []model.Finding{live(250, priv), live(250, priv)}, priv, model.GradeF, CodeLiveOverThreshold},
		{"sum of two under 500.00", []model.Finding{live(250, priv), live(249.99, priv)}, priv, model.GradeD, CodeLiveKey},
		{"dead dollars are not summed", []model.Finding{
			live(300, priv), finding(model.StatusDead, model.ConfidenceHigh, false, 400, priv),
		}, priv, model.GradeD, CodeLiveKey},
		{"public with 0 dollars", []model.Finding{live(0, pub)}, pub, model.GradeF, CodeLivePublic},
		{"public over threshold", []model.Finding{live(900, pub)}, pub, model.GradeF, CodeLiveOverThreshold},
		{"live without dollars", []model.Finding{{
			Status: model.StatusLive, Confidence: model.ConfidenceHigh,
			Locations: []model.Location{{Target: priv, Kind: model.LocationFile, Path: "f"}},
		}}, priv, model.GradeD, CodeLiveKey},
		{"unknown visibility is not public", []model.Finding{live(10, unknown)}, unknown, model.GradeD, CodeLiveKey},
		{"suppressed live only", []model.Finding{finding(model.StatusLive, model.ConfidenceHigh, true, 900, pub)}, pub, model.GradeA, CodeClean},
		{"other target only", []model.Finding{live(900, pub)}, priv, model.GradeA, CodeClean},
		{"dead", []model.Finding{finding(model.StatusDead, model.ConfidenceHigh, false, 0, priv)}, priv, model.GradeB, CodeOtherFinding},
		{"unverified low only", []model.Finding{finding(model.StatusNotVerified, model.ConfidenceLow, false, 0, priv)}, priv, model.GradeB, CodeOtherFinding},
		{"unverified medium only", []model.Finding{finding(model.StatusUnknown, model.ConfidenceMedium, false, 0, priv)}, priv, model.GradeB, CodeOtherFinding},
		{"unverified high", []model.Finding{finding(model.StatusNotVerified, model.ConfidenceHigh, false, 0, priv)}, priv, model.GradeC, CodeUnverifiedHighConfidence},
		{"rate limited high", []model.Finding{finding(model.StatusRateLimited, model.ConfidenceHigh, false, 0, priv)}, priv, model.GradeC, CodeUnverifiedHighConfidence},
	}
	g := newGrader(t, Options{})
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			grades, overall, reasons := g.Grade(tc.findings, []model.Target{tc.target})
			if len(grades) != 1 || grades[0].Target != tc.target || grades[0].Grade != tc.want || overall != tc.want {
				t.Fatalf("Grade = %v, %s", grades, overall)
			}
			if len(grades[0].Reasons) != 1 || !strings.HasPrefix(grades[0].Reasons[0], tc.code+": ") {
				t.Errorf("reasons = %q, want code %s", grades[0].Reasons, tc.code)
			}
			if len(reasons) != 1 || !strings.HasPrefix(reasons[0], tc.code+": ") {
				t.Errorf("overall reasons = %q, want code %s", reasons, tc.code)
			}
		})
	}
}

func TestThresholdOption(t *testing.T) {
	f := func(usd float64) []model.Finding {
		return []model.Finding{finding(model.StatusLive, model.ConfidenceHigh, false, usd, priv)}
	}
	for _, tc := range []struct {
		name string
		thr  float64
		usd  float64
		want model.Grade
	}{
		{"unset uses 500", 0, 500, model.GradeF},
		{"unset under 500", 0, 499.99, model.GradeD},
		{"negative uses 500", -1, 499.99, model.GradeD},
		{"custom 100 at", 100, 100, model.GradeF},
		{"custom 100 under", 100, 99.99, model.GradeD},
		{"custom 1000 over 500", 1000, 600, model.GradeD},
		{"fractional cents", 0.1, 0.1, model.GradeF},
		{"tiny threshold needs a cent", 0.001, 0, model.GradeD},
		{"tiny threshold at one cent", 0.001, 0.01, model.GradeF},
		{"NaN dollars count as 0", 0, math.NaN(), model.GradeD},
		{"Inf dollars count as 0", 0, math.Inf(1), model.GradeD},
		{"negative dollars count as 0", 0, -50, model.GradeD},
		{"huge dollars saturate", 0, 1e300, model.GradeF},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, overall, reasons := newGrader(t, Options{FThresholdUSDPerDay: tc.thr}).Grade(f(tc.usd), []model.Target{priv})
			if overall != tc.want {
				t.Errorf("grade = %s, want %s (%v)", overall, tc.want, reasons)
			}
		})
	}
	_, _, reasons := newGrader(t, Options{FThresholdUSDPerDay: 1234.5}).Grade(f(2000), []model.Target{priv})
	if !strings.Contains(reasons[0], "$2,000.00") || !strings.Contains(reasons[0], "$1,234.50") {
		t.Errorf("reason = %q", reasons[0])
	}
}

func TestMultiTarget(t *testing.T) {
	g := newGrader(t, Options{})
	all := []model.Finding{
		finding(model.StatusLive, model.ConfidenceHigh, false, 10, pub),
		finding(model.StatusNotVerified, model.ConfidenceLow, false, 0, unknown),
	}
	grades, overall, reasons := g.Grade(all, []model.Target{unknown, pub, priv})
	if len(grades) != 3 || grades[0].Grade != model.GradeB || grades[1].Grade != model.GradeF || grades[2].Grade != model.GradeA || overall != model.GradeF {
		t.Fatalf("grades = %v, overall %s", grades, overall)
	}
	if grades[0].Target != unknown || grades[1].Target != pub || grades[2].Target != priv {
		t.Errorf("grades not in target order: %v", grades)
	}
	if len(reasons) != 1 || !strings.HasPrefix(reasons[0], "live_public: In repo pub: ") {
		t.Errorf("overall reasons = %q", reasons)
	}
	// Two targets sharing the worst grade both explain it.
	_, _, reasons = g.Grade([]model.Finding{
		finding(model.StatusLive, model.ConfidenceHigh, false, 10, priv),
		finding(model.StatusLive, model.ConfidenceHigh, false, 10, unknown),
	}, []model.Target{priv, unknown})
	if len(reasons) != 2 {
		t.Errorf("reasons = %q, want one per worst target", reasons)
	}
	// A finding seen in two targets counts in both.
	both := finding(model.StatusLive, model.ConfidenceHigh, false, 10, priv)
	both.Locations = append(both.Locations, model.Location{Target: pub, Kind: model.LocationFile, Path: "g"})
	grades, _, _ = g.Grade([]model.Finding{both}, []model.Target{priv, pub})
	if grades[0].Grade != model.GradeD || grades[1].Grade != model.GradeF {
		t.Errorf("shared finding grades = %v", grades)
	}
}

func TestNoTargets(t *testing.T) {
	grades, overall, reasons := newGrader(t, Options{}).Grade(nil, nil)
	if overall != model.GradeA || grades == nil || len(grades) != 0 || len(reasons) != 1 || !strings.HasPrefix(reasons[0], CodeClean+": ") {
		t.Errorf("no targets = %v, %s, %q", grades, overall, reasons)
	}
}

func TestReasonsAreASCII(t *testing.T) {
	odd := model.Target{Kind: model.TargetRepo, ID: "r\u00e9po\x1b[31m", Visibility: model.VisibilityPublic}
	_, _, reasons := newGrader(t, Options{}).Grade(
		[]model.Finding{finding(model.StatusLive, model.ConfidenceHigh, false, 1, odd)}, []model.Target{odd})
	for _, r := range reasons {
		for _, c := range []byte(r) {
			if c < 0x20 || c >= 0x7f {
				t.Errorf("reason %q has byte 0x%02x", r, c)
			}
		}
	}
}

func TestFormatHelpers(t *testing.T) {
	for in, want := range map[int64]string{0: "$0.00", 5: "$0.05", 99999: "$999.99", 50000: "$500.00", 123456789: "$1,234,567.89"} {
		if got := usd(in); got != want {
			t.Errorf("usd(%d) = %q, want %q", in, got, want)
		}
	}
	if count(1, "live key") != "1 live key" || count(2, "live key") != "2 live keys" {
		t.Error("count")
	}
}
