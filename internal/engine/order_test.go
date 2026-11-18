package engine

import (
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/aiagentpro/tokenhound/pkg/model"
)

func usd(v float64) *model.USD { u := model.USD(v); return &u }

// TestFindingOrder lists findings in AD-9 order and checks every shuffle sorts back.
func TestFindingOrder(t *testing.T) {
	repo := model.Target{Kind: model.TargetRepo, ID: "r", Visibility: model.VisibilityUnknown}
	at := func(path string) []model.Location {
		return []model.Location{{Target: repo, Kind: model.LocationFile, Path: path}}
	}
	want := []model.Finding{
		{ID: "th_b", Status: model.StatusLive, DollarsAtRiskPerDay: usd(500)},
		{ID: "th_a", Status: model.StatusLive, DollarsAtRiskPerDay: usd(20)},
		{ID: "th_c", Status: model.StatusLive},
		{ID: "th_d", Status: model.StatusUnknown, Confidence: model.ConfidenceHigh, PotentialDollarsAtRiskPerDay: usd(9)},
		{ID: "th_e", Status: model.StatusRateLimited, Confidence: model.ConfidenceHigh},
		{ID: "th_f", Status: model.StatusNotVerified, Confidence: model.ConfidenceHigh, Locations: at("a")},
		{ID: "th_f", Status: model.StatusNotVerified, Confidence: model.ConfidenceHigh, Locations: at("b")},
		{ID: "th_a", Status: model.StatusNotVerified, Confidence: model.ConfidenceLow},
		{ID: "th_b", Status: "bogus"},
		{ID: "th_a", Status: model.StatusDead},
		{ID: "th_a", Status: model.StatusLive, Suppressed: true},
		{ID: "th_z", Status: model.StatusNotVerified, Suppressed: true},
		{ID: "th_z", Status: model.StatusNotVerified, Suppressed: true, Locations: at("a")},
	}
	rng := rand.New(rand.NewPCG(3, 4))
	for range 50 {
		got := slices.Clone(want)
		rng.Shuffle(len(got), func(i, j int) { got[i], got[j] = got[j], got[i] })
		slices.SortStableFunc(got, compareFinding)
		for i := range got {
			if got[i].ID != want[i].ID || got[i].Status != want[i].Status || compareFinding(got[i], want[i]) != 0 {
				t.Fatalf("position %d: got %+v, want %+v", i, got[i], want[i])
			}
		}
	}
	if compareFinding(want[12], want[12]) != 0 || compareFinding(want[11], want[11]) != 0 {
		t.Error("finding does not compare equal to itself")
	}
}

func TestLocationAndTargetOrder(t *testing.T) {
	tg := func(k model.TargetKind, id string) model.Target {
		return model.Target{Kind: k, ID: id, Visibility: model.VisibilityUnknown}
	}
	want := []model.Location{
		{Target: tg(model.TargetRepo, "a"), Kind: model.LocationFile, Path: "z"},
		{Target: tg(model.TargetRepo, "a"), Kind: model.LocationCommit, Path: "a", Line: 1, Commit: "a"},
		{Target: tg(model.TargetRepo, "a"), Kind: model.LocationCommit, Path: "a", Line: 1, Commit: "b"},
		{Target: tg(model.TargetRepo, "b"), Kind: model.LocationFile, Path: "a"},
		{Target: tg(model.TargetMachine, "m"), Kind: model.LocationSurface, Path: "~/x", SurfaceID: "s"},
		{Target: tg(model.TargetImage, "i"), Kind: model.LocationImage, Path: "p", Layer: "l"},
		{Target: tg(model.TargetOrgRepo, "o"), Kind: model.LocationFile, Path: "p", Line: 1, Column: 2},
		{Target: tg(model.TargetOrgRepo, "o"), Kind: model.LocationFile, Path: "p", Line: 1, Column: 3},
		{Target: tg(model.TargetStdin, "stdin"), Kind: model.LocationStdin, Path: "-"},
		{Target: tg("future", "x"), Kind: "future", Path: "p"},
	}
	got := slices.Clone(want)
	slices.Reverse(got)
	slices.SortFunc(got, compareLocation)
	if !slices.Equal(got, want) {
		t.Errorf("location order:\n got %v\nwant %v", got, want)
	}
	if indexOf(targetKindOrder, "future") != len(targetKindOrder) {
		t.Error("unknown kinds must sort last")
	}
}
