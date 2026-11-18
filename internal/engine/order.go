package engine

import (
	"cmp"
	"slices"

	"github.com/aiagentpro/tokenhound/pkg/model"
)

// AD-9 orders. Kinds not listed sort last.
var (
	targetKindOrder   = []model.TargetKind{model.TargetRepo, model.TargetMachine, model.TargetImage, model.TargetOrgRepo, model.TargetStdin}
	locationKindOrder = []model.LocationKind{
		model.LocationFile, model.LocationStaged, model.LocationCommit, model.LocationImage,
		model.LocationArchive, model.LocationNotebook, model.LocationSurface, model.LocationStdin,
	}
)

func indexOf[T comparable](order []T, v T) int {
	if i := slices.Index(order, v); i >= 0 {
		return i
	}
	return len(order)
}

// compareTarget orders targets by kind (repo, machine, image, org-repo, stdin), id and
// visibility.
func compareTarget(a, b model.Target) int {
	return cmp.Or(
		cmp.Compare(indexOf(targetKindOrder, a.Kind), indexOf(targetKindOrder, b.Kind)),
		cmp.Compare(a.Kind, b.Kind),
		cmp.Compare(a.ID, b.ID),
		cmp.Compare(a.Visibility, b.Visibility),
	)
}

// compareLocation orders locations per AD-9: target, location kind in model order,
// path, line, column and commit; the remaining fields only break ties, so the order is
// total.
func compareLocation(a, b model.Location) int {
	return cmp.Or(
		compareTarget(a.Target, b.Target),
		cmp.Compare(indexOf(locationKindOrder, a.Kind), indexOf(locationKindOrder, b.Kind)),
		cmp.Compare(a.Kind, b.Kind),
		cmp.Compare(a.Path, b.Path),
		cmp.Compare(a.Line, b.Line),
		cmp.Compare(a.Column, b.Column),
		cmp.Compare(a.Commit, b.Commit),
		cmp.Compare(a.Cell, b.Cell),
		cmp.Compare(a.Layer, b.Layer),
		cmp.Compare(a.SurfaceID, b.SurfaceID),
		cmp.Compare(a.Field, b.Field),
		cmp.Compare(a.Branch, b.Branch),
		cmp.Compare(a.Author, b.Author),
		a.Date.Time().Compare(b.Date.Time()),
	)
}

// classRank is the AD-9 status class rank: live 0, unverified high confidence 1,
// unverified other 2, dead 3, suppressed 4.
func classRank(f model.Finding) int {
	if f.Suppressed {
		return 4
	}
	switch f.Status.Class() {
	case model.ClassLive:
		return 0
	case model.ClassUnverified:
		if f.Confidence == model.ConfidenceHigh {
			return 1
		}
		return 2
	case model.ClassDead:
		return 3
	}
	return 2
}

// compareMoneyDesc orders amounts descending with missing amounts last.
func compareMoneyDesc(a, b *model.USD) int {
	switch {
	case a == nil && b == nil:
		return 0
	case a == nil:
		return 1
	case b == nil:
		return -1
	}
	return cmp.Compare(*b, *a)
}

// compareFinding orders findings per AD-9: class rank, dollars at risk descending,
// potential dollars descending, id, then first location.
func compareFinding(a, b model.Finding) int {
	if c := cmp.Or(
		cmp.Compare(classRank(a), classRank(b)),
		compareMoneyDesc(a.DollarsAtRiskPerDay, b.DollarsAtRiskPerDay),
		compareMoneyDesc(a.PotentialDollarsAtRiskPerDay, b.PotentialDollarsAtRiskPerDay),
		cmp.Compare(a.ID, b.ID),
	); c != 0 {
		return c
	}
	switch {
	case len(a.Locations) == 0 && len(b.Locations) == 0:
		return 0
	case len(a.Locations) == 0:
		return -1
	case len(b.Locations) == 0:
		return 1
	}
	return compareLocation(a.Locations[0], b.Locations[0])
}
