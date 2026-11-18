package enrich

import (
	"strings"
	"time"

	"github.com/aiagentpro/tokenhound/pkg/model"
)

// ApplyFirstSeen sets FirstSeen and AgeDays on f from its commit Locations. It runs
// after the barrier, once every Location of the finding has been merged, because an
// enricher that runs per candidate cannot see them all.
//
// FirstSeen is the earliest commit Location: the smallest date, then the smallest
// commit id. AgeDays is the whole days from that date to generatedAt, never below 0.
// A finding with no dated commit Location keeps its FirstSeen and AgeDays as they are
// (nil for a fresh finding). It sets no other field.
func ApplyFirstSeen(f *model.Finding, generatedAt time.Time) {
	var best *model.Location
	for i := range f.Locations {
		l := &f.Locations[i]
		if l.Kind != model.LocationCommit || l.Commit == "" || l.Date.IsZero() {
			continue
		}
		if best == nil || earlier(l, best) {
			best = l
		}
	}
	if best == nil {
		return
	}
	f.FirstSeen = &model.FirstSeen{Commit: best.Commit, Author: best.Author, Date: best.Date}
	days := max(int(generatedAt.UTC().Sub(best.Date.Time())/(24*time.Hour)), 0)
	f.AgeDays = &days
}

// earlier reports whether a was seen before b: by date, then by commit id.
func earlier(a, b *model.Location) bool {
	if c := a.Date.Time().Compare(b.Date.Time()); c != 0 {
		return c < 0
	}
	return strings.Compare(a.Commit, b.Commit) < 0
}
