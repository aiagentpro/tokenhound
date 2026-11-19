package detect

import (
	"cmp"
	"context"
	"slices"

	"github.com/aiagentpro/tokenhound/internal/candidate"
	"github.com/aiagentpro/tokenhound/internal/registry"
	"github.com/aiagentpro/tokenhound/pkg/model"
)

// Pairing scopes of a multi-part credential (registry credential.pairing).
const (
	pairingSameFile         = "same-file"
	pairingSameSurfaceEntry = "same-surface-entry"
)

// credSpec is the multi-part credential of one provider, as the registry declares it.
type credSpec struct {
	provider string
	names    []string // part names in declared order; names[0] is the primary
	// detectors are the detector ids of the parts, in declared order.
	detectors []string
	pairing   string
	// label marks the parts that fill a verify URL placeholder of the primary
	// pattern: their value must be a valid template label.
	label []bool
}

// partRef is one part of a credSpec.
type partRef struct {
	spec  *credSpec
	index int
}

// credentialParts maps the detector id of every part of every provider with two or
// more credential parts to that part. Everything comes from the registry; no provider
// is special-cased.
func credentialParts(reg *registry.Registry) map[string]partRef {
	out := map[string]partRef{}
	for _, p := range reg.Providers() {
		if p.Credential == nil || len(p.Credential.Parts) < 2 {
			continue
		}
		spec := &credSpec{provider: p.ID, pairing: p.Credential.Pairing}
		for _, part := range p.Credential.Parts {
			spec.names = append(spec.names, part.Name)
			spec.detectors = append(spec.detectors, p.ID+"."+part.Pattern)
			spec.label = append(spec.label, p.PlaceholderPart(part.Name))
		}
		for i, id := range spec.detectors {
			out[id] = partRef{spec: spec, index: i}
		}
	}
	return out
}

// occKey identifies the buffered occurrences of one raw part value in one scope.
type occKey struct {
	provider string
	scope    string
	part     int
	raw      string
}

// partOcc is every occurrence of one raw part value in one scope of a batch: the best
// winner, every detector that matched, and each root offset with its line and
// location.
type partOcc struct {
	occKey
	spec    *credSpec
	winner  rank
	matched map[string]bool
	starts  map[int]partPos
}

// partPos is one occurrence of a part: its root line, its location and its inline
// allow fact.
type partPos struct {
	line  int
	loc   model.Location
	allow allowFact
}

// scopeKey returns the pairing scope of a chunk at loc: the whole batch for
// same-file, and the surface entry (surface id and field) for same-surface-entry. On a
// plain file both are empty, so both scopes pair across the whole file.
func scopeKey(pairing string, loc model.Location) string {
	if pairing == pairingSameSurfaceEntry {
		return loc.SurfaceID + "\x00" + loc.Field
	}
	return ""
}

// buffer adds the occurrences of one group whose winner is a credential part. A part
// that fills a verify URL placeholder is discarded when it is not a valid label.
func (b *batch) buffer(ref partRef, g *group, starts, lines []int, locs []model.Location, allows []allowFact, at model.Location) {
	if ref.spec.label[ref.index] && !registry.ValidLabel(g.raw) {
		return
	}
	k := occKey{provider: ref.spec.provider, scope: scopeKey(ref.spec.pairing, at), part: ref.index, raw: g.raw}
	if b.occ == nil {
		b.occ = map[occKey]*partOcc{}
	}
	o, ok := b.occ[k]
	if !ok {
		o = &partOcc{occKey: k, spec: ref.spec, winner: g.winner, matched: map[string]bool{}, starts: map[int]partPos{}}
		b.occ[k] = o
	} else if g.winner.better(o.winner) {
		o.winner = g.winner
	}
	for d := range g.matched {
		o.matched[d] = true
	}
	for i, s := range starts {
		if _, ok := o.starts[s]; !ok {
			o.starts[s] = partPos{line: lines[i], loc: locs[i], allow: allows[i]}
		}
	}
}

// first returns the earliest root offset of o.
func (o *partOcc) first() int {
	f := -1
	for s := range o.starts {
		if f < 0 || s < f {
			f = s
		}
	}
	return f
}

// sortedStarts returns the root offsets of o in order.
func (o *partOcc) sortedStarts() []int {
	out := make([]int, 0, len(o.starts))
	for s := range o.starts {
		out = append(out, s)
	}
	slices.Sort(out)
	return out
}

// distance is the smallest line distance between any occurrence of a and of b.
func distance(a, b *partOcc) int {
	d := -1
	for _, pa := range a.starts {
		for _, pb := range b.starts {
			x := pa.line - pb.line
			if x < 0 {
				x = -x
			}
			if d < 0 || x < d {
				d = x
			}
		}
	}
	return d
}

// End pairs the buffered parts and records the result. Per provider and scope, every
// non-primary part is assigned greedily to primaries: candidate pairs are ordered by
// line distance, then the primary's earliest root offset, then the part's, and each
// raw value is used once. A primary with every part assigned becomes one credential;
// a primary missing a part is recorded alone as unpaired with low confidence; a
// non-primary part left over yields nothing.
func (b *batch) End(ctx context.Context, emit func(candidate.Candidate) bool, event func(model.Event)) {
	if b.stopped || len(b.occ) == 0 || ctx.Err() != nil {
		b.occ = nil
		return
	}
	type scope struct{ provider, scope string }
	byScope := map[scope][]*partOcc{}
	for _, o := range b.occ {
		k := scope{o.provider, o.scope}
		byScope[k] = append(byScope[k], o)
	}
	b.occ = nil
	scopes := make([]scope, 0, len(byScope))
	for k := range byScope {
		scopes = append(scopes, k)
	}
	slices.SortFunc(scopes, func(a, c scope) int {
		return cmp.Or(cmp.Compare(a.provider, c.provider), cmp.Compare(a.scope, c.scope))
	})
	for _, k := range scopes {
		if ctx.Err() != nil {
			return
		}
		for _, cr := range pair(byScope[k]) {
			if !b.p.record(cr.credential, cr.locs, cr.allows, emit, event) {
				return
			}
		}
	}
}

// paired is one credential produced by pairing, with the primary's locations and
// their inline allow facts.
type paired struct {
	credential
	locs   []model.Location
	allows []allowFact
}

// pair pairs the occurrences of one provider in one scope. The result depends only
// on the occurrences, never on the order they were buffered in.
func pair(occs []*partOcc) []paired {
	slices.SortFunc(occs, func(a, c *partOcc) int {
		return cmp.Or(cmp.Compare(a.part, c.part), cmp.Compare(a.first(), c.first()), cmp.Compare(a.raw, c.raw))
	})
	spec := occs[0].spec
	var primaries []*partOcc
	byPart := make([][]*partOcc, len(spec.names))
	for _, o := range occs {
		if o.part == 0 {
			primaries = append(primaries, o)
		} else {
			byPart[o.part] = append(byPart[o.part], o)
		}
	}
	// assigned[i][j] is the occurrence of part j assigned to primary i.
	assigned := make([][]*partOcc, len(primaries))
	for i := range assigned {
		assigned[i] = make([]*partOcc, len(spec.names))
		assigned[i][0] = primaries[i]
	}
	for j := 1; j < len(spec.names); j++ {
		type cand struct{ pi, oi, dist int }
		var cands []cand
		for pi, pr := range primaries {
			for oi, o := range byPart[j] {
				cands = append(cands, cand{pi, oi, distance(pr, o)})
			}
		}
		slices.SortFunc(cands, func(a, c cand) int {
			return cmp.Or(
				cmp.Compare(a.dist, c.dist),
				cmp.Compare(primaries[a.pi].first(), primaries[c.pi].first()),
				cmp.Compare(primaries[a.pi].raw, primaries[c.pi].raw),
				cmp.Compare(byPart[j][a.oi].first(), byPart[j][c.oi].first()),
				cmp.Compare(byPart[j][a.oi].raw, byPart[j][c.oi].raw),
			)
		})
		used := make([]bool, len(byPart[j]))
		for _, c := range cands {
			if assigned[c.pi][j] != nil || used[c.oi] {
				continue
			}
			assigned[c.pi][j] = byPart[j][c.oi]
			used[c.oi] = true
		}
	}
	own := map[string]bool{}
	for _, d := range spec.detectors {
		own[d] = true
	}
	out := make([]paired, 0, len(primaries))
	for i, pr := range primaries {
		complete := true
		for _, o := range assigned[i] {
			if o == nil {
				complete = false
			}
		}
		cr := credential{winner: pr.winner, matched: map[string]bool{}}
		members := assigned[i]
		if complete {
			cr.names = spec.names
			for _, o := range members {
				cr.parts = append(cr.parts, o.raw)
			}
		} else {
			members = members[:1]
			cr.names = spec.names[:1]
			cr.parts = []string{pr.raw}
			cr.unpaired = true
			cr.winner.confidence = model.ConfidenceLow
		}
		for _, o := range members {
			for d := range o.matched {
				if !own[d] || d == cr.winner.id {
					cr.matched[d] = true
				}
			}
		}
		locs := make([]model.Location, 0, len(pr.starts))
		allows := make([]allowFact, 0, len(pr.starts))
		for _, s := range pr.sortedStarts() {
			locs = append(locs, pr.starts[s].loc)
			allows = append(allows, pr.starts[s].allow)
		}
		out = append(out, paired{credential: cr, locs: locs, allows: allows})
	}
	return out
}
