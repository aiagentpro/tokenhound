package enrich

import (
	"testing"
	"time"

	"github.com/aiagentpro/tokenhound/internal/ownership"
	"github.com/aiagentpro/tokenhound/pkg/model"
)

var now = time.Date(2026, 11, 13, 12, 0, 0, 0, time.UTC)

func commitLoc(id, author string, date time.Time) model.Location {
	return model.Location{Kind: model.LocationCommit, Path: "a.env", Line: 1, Commit: id, Author: author, Date: model.Timestamp(date)}
}

func TestApplyFirstSeenEarliestAndAge(t *testing.T) {
	f := model.Finding{Locations: []model.Location{
		{Kind: model.LocationFile, Path: "a.env"},
		commitLoc("bbb", "Later", now.Add(-24*time.Hour)),
		commitLoc("aaa", "Earliest", now.Add(-10*24*time.Hour-time.Hour)),
		{Kind: model.LocationStaged, Path: "a.env"},
	}}
	ApplyFirstSeen(&f, now)
	if f.FirstSeen == nil || f.FirstSeen.Commit != "aaa" || f.FirstSeen.Author != "Earliest" ||
		!f.FirstSeen.Date.Time().Equal(now.Add(-10*24*time.Hour-time.Hour)) {
		t.Fatalf("first_seen = %+v", f.FirstSeen)
	}
	// 10 days and one hour: age is floored to 10.
	if f.AgeDays == nil || *f.AgeDays != 10 {
		t.Errorf("age_days = %v", f.AgeDays)
	}
}

func TestApplyFirstSeenTieBreakByCommitID(t *testing.T) {
	d := now.Add(-48 * time.Hour)
	for _, order := range [][]string{{"ccc", "bbb", "ddd"}, {"ddd", "ccc", "bbb"}} {
		var f model.Finding
		for _, id := range order {
			f.Locations = append(f.Locations, commitLoc(id, "A-"+id, d))
		}
		ApplyFirstSeen(&f, now)
		if f.FirstSeen.Commit != "bbb" || f.FirstSeen.Author != "A-bbb" {
			t.Errorf("order %v: first_seen = %+v", order, f.FirstSeen)
		}
	}
}

func TestApplyFirstSeenAgeNeverNegative(t *testing.T) {
	f := model.Finding{Locations: []model.Location{commitLoc("aaa", "A", now.Add(48*time.Hour))}}
	ApplyFirstSeen(&f, now)
	if f.AgeDays == nil || *f.AgeDays != 0 {
		t.Errorf("age_days = %v, want 0", f.AgeDays)
	}
	// Whole days only: 23h59m is 0.
	f = model.Finding{Locations: []model.Location{commitLoc("aaa", "A", now.Add(-23*time.Hour-59*time.Minute))}}
	ApplyFirstSeen(&f, now)
	if *f.AgeDays != 0 {
		t.Errorf("age_days = %d, want 0", *f.AgeDays)
	}
}

func TestApplyFirstSeenWithoutCommitLocation(t *testing.T) {
	f := model.Finding{Locations: []model.Location{
		{Kind: model.LocationFile, Path: "a.env"},
		{Kind: model.LocationStaged, Path: "a.env"},
		commitLoc("nodate", "A", time.Time{}),
	}}
	ApplyFirstSeen(&f, now)
	if f.FirstSeen != nil || f.AgeDays != nil {
		t.Errorf("first_seen = %+v age_days = %v, want nil", f.FirstSeen, f.AgeDays)
	}
}

func TestApplyFirstSeenFieldOwnership(t *testing.T) {
	before := ownership.Full()
	after := ownership.Full()
	after.Locations = append(after.Locations, commitLoc("aaa", "A", now.Add(-72*time.Hour)))
	before.Locations = append(before.Locations, after.Locations[len(after.Locations)-1])
	ApplyFirstSeen(&after, now)
	if changed := ownership.Changed(before, after, ownership.Enrich); len(changed) != 0 {
		t.Errorf("ApplyFirstSeen changed fields it does not own: %v", changed)
	}
	if after.FirstSeen == nil || after.FirstSeen.Commit != "aaa" || *after.AgeDays != 3 {
		t.Errorf("first_seen = %+v, age_days = %v", after.FirstSeen, after.AgeDays)
	}
}
