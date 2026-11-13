package detect

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"slices"
	"sort"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/aiagentpro/tokenhound/internal/candidate"
	"github.com/aiagentpro/tokenhound/internal/registry"
	"github.com/aiagentpro/tokenhound/internal/secret"
	"github.com/aiagentpro/tokenhound/internal/stagereg"
	"github.com/aiagentpro/tokenhound/model"
)

// Detector is the detect stage interface. Detect finds credentials in one chunk. The
// first sighting of a credential is emitted as a Candidate (emit returns false when
// the scan is stopping) with a finding-detected event; later sightings only add
// locations to the dedupe record, with a location-added event each. After the engine
// barrier, Merged(first-sight id) returns the detect-owned fields of a finding with
// every location, computed from the best winner over every sighting.
// Detect is safe for concurrent use; event is called with an internal lock held and
// must not block.
type Detector interface {
	Detect(ctx context.Context, c candidate.Chunk, emit func(candidate.Candidate) bool, event func(model.Event))
	Merged(id string) (model.Finding, bool)
}

// Options configures a detector.
type Options struct {
	// Registry supplies the patterns. Required.
	Registry *registry.Registry
}

// Factory builds a Detector.
type Factory func(Options) (Detector, error)

var adapters stagereg.Registry[Factory]

// Register adds a detect adapter. Adapters call it from init().
func Register(name string, f Factory) { adapters.Register(name, f) }

// Lookup returns the detect adapter registered under name.
func Lookup(name string) (Factory, bool) { return adapters.Lookup(name) }

// Patterns is the name of the registry pattern adapter.
const Patterns = "registry"

// ErrNoRegistry is returned when Options.Registry is nil.
var ErrNoRegistry = errors.New("detect: no registry")

func init() { Register(Patterns, NewPatterns) }

// testMarker is the plain marker of generated test keys (AD-16), and testMarkerHex its
// hex encoding, matched in either case.
const testMarker = "TOKENHOUNDTEST"

var testMarkerHex = hex.EncodeToString([]byte(testMarker))

// HasTestMarker reports whether raw carries the test key marker, plain or hex
// encoded (either case).
func HasTestMarker(raw string) bool {
	return strings.Contains(raw, testMarker) || strings.Contains(strings.ToLower(raw), testMarkerHex)
}

// rank orders detectors competing for the same raw secret: keyword context first,
// then higher declared confidence, then the lexically smaller detector id.
type rank struct {
	provider   string
	keyword    bool
	confidence model.Confidence
	id         string
}

func confidenceRank(c model.Confidence) int {
	switch c {
	case model.ConfidenceHigh:
		return 3
	case model.ConfidenceMedium:
		return 2
	case model.ConfidenceLow:
		return 1
	}
	return 0
}

// better reports whether a beats b.
func (a rank) better(b rank) bool {
	if a.keyword != b.keyword {
		return a.keyword
	}
	if ca, cb := confidenceRank(a.confidence), confidenceRank(b.confidence); ca != cb {
		return ca > cb
	}
	return a.id < b.id
}

// record is the dedupe state of one credential: the best winner over every sighting,
// every location, the key and the suppression context. It never holds content.
type record struct {
	firstID   string // the id forwarded on first sight
	winner    rank
	redacted  string
	matched   map[string]bool // every detector that matched, winner included
	locations map[model.Location]bool
	key       secret.Secret
	ctx       candidate.SuppressCtx
}

// Pattern is the registry pattern detector.
type Pattern struct {
	detectors []registry.Detector

	mu sync.Mutex
	// records is keyed by the sha256 of the raw secret, so one credential has one
	// record whichever provider wins in each chunk; byFirst maps first-sight ids to it.
	records map[[sha256.Size]byte]*record
	byFirst map[string]*record
}

// NewPatterns returns a detector running every pattern of opts.Registry.
func NewPatterns(opts Options) (Detector, error) {
	if opts.Registry == nil {
		return nil, ErrNoRegistry
	}
	return &Pattern{detectors: opts.Registry.Detectors(), records: map[[sha256.Size]byte]*record{}, byFirst: map[string]*record{}}, nil
}

// group is every match of one raw secret within one chunk.
type group struct {
	raw     string
	winner  rank
	matched map[string]bool
	starts  map[int]bool // byte offsets of the secret in the chunk
}

// Detect runs every pattern over c and records what it finds.
func (p *Pattern) Detect(ctx context.Context, c candidate.Chunk, emit func(candidate.Candidate) bool, event func(model.Event)) {
	if ctx.Err() != nil || len(c.Data) == 0 {
		return
	}
	groups := map[string]*group{}
	var order []string
	for _, d := range p.detectors {
		if ctx.Err() != nil {
			return
		}
		for _, m := range d.FindAllSubmatchIndex(c.Data, -1) {
			start, end := m[0], m[1]
			if sg := d.Pattern.SecretGroup; sg > 0 {
				if 2*sg+1 >= len(m) || m[2*sg] < 0 {
					continue // the secret group did not take part in the match
				}
				start, end = m[2*sg], m[2*sg+1]
			}
			if start >= end {
				continue
			}
			raw := string(c.Data[start:end])
			r := rank{provider: d.Provider, keyword: hasKeyword(c.Data, start, end, d.Pattern.Keywords), confidence: model.Confidence(d.Pattern.Confidence), id: d.ID}
			g, ok := groups[raw]
			if !ok {
				g = &group{raw: raw, winner: r, matched: map[string]bool{}, starts: map[int]bool{}}
				groups[raw] = g
				order = append(order, raw)
			} else if r.better(g.winner) {
				g.winner = r
			}
			g.matched[d.ID] = true
			g.starts[start] = true
		}
	}
	if len(groups) == 0 {
		return
	}
	lines := newLineIndex(c.Data)
	for _, raw := range order {
		g := groups[raw]
		starts := make([]int, 0, len(g.starts))
		for s := range g.starts {
			starts = append(starts, s)
		}
		slices.Sort(starts)
		locs := make([]model.Location, len(starts))
		for i, s := range starts {
			loc := c.Location
			loc.Line, loc.Column = lines.position(c.Data, s)
			locs[i] = loc
		}
		if !p.record(g, locs, emit, event) {
			return
		}
	}
}

// record merges one group into the dedupe map. It emits a candidate on first sight and
// returns false when emit reports that the scan is stopping.
func (p *Pattern) record(g *group, locs []model.Location, emit func(candidate.Candidate) bool, event func(model.Event)) bool {
	h := sha256.Sum256([]byte(g.raw))

	p.mu.Lock()
	rec, seen := p.records[h]
	var added []model.Location
	if !seen {
		key := secret.New(g.raw)
		rec = &record{
			firstID:   Fingerprint(g.winner.provider, g.raw),
			winner:    g.winner,
			redacted:  key.Redacted(),
			matched:   map[string]bool{},
			locations: map[model.Location]bool{},
			key:       key,
			ctx:       candidate.SuppressCtx{TestMarker: HasTestMarker(g.raw)},
		}
		p.records[h] = rec
		p.byFirst[rec.firstID] = rec
	} else if g.winner.better(rec.winner) {
		rec.winner = g.winner
	}
	for d := range g.matched {
		rec.matched[d] = true
	}
	for _, l := range locs {
		if !rec.locations[l] {
			rec.locations[l] = true
			added = append(added, l)
		}
	}
	var cand candidate.Candidate
	if !seen {
		cand = candidate.Candidate{Finding: rec.finding(locs[:1]), Key: rec.key, Ctx: rec.ctx}
	}
	// Events are sent under the lock, so finding-detected always precedes the
	// location-added events of the same credential. event must not block. Events carry
	// the first-sight id, the id the engine collects the finding under.
	id, provider := rec.firstID, rec.winner.provider
	for i, l := range added {
		kind := model.EventLocationAdded
		if !seen && i == 0 {
			kind = model.EventFindingDetected
		}
		loc := l
		event(model.Event{Kind: kind, ID: id, Provider: provider, Detector: rec.winner.id, Redacted: rec.redacted, Location: &loc})
	}
	p.mu.Unlock()

	if !seen {
		return emit(cand)
	}
	return true
}

// finding returns the detect-owned fields of the record's best winner with the given
// locations. The id is the fingerprint under the winner's provider. Call with p.mu
// held.
func (r *record) finding(locs []model.Location) model.Finding {
	var also []string
	for d := range r.matched {
		if d != r.winner.id {
			also = append(also, d)
		}
	}
	slices.Sort(also)
	return model.Finding{
		ID:            Fingerprint(r.winner.provider, r.key.Reveal()),
		Provider:      r.winner.provider,
		Detector:      r.winner.id,
		AlsoMatchedBy: also,
		Confidence:    r.winner.confidence,
		Redacted:      r.redacted,
		Locations:     locs,
	}
}

// Merged returns the detect-owned fields of the finding forwarded under the first-sight
// id, with every location sorted. Its ID, Provider, Detector, Confidence and
// AlsoMatchedBy come from the best winner over every sighting, so they do not depend on
// the order chunks arrived in; the ID may differ from the first-sight id.
func (p *Pattern) Merged(id string) (model.Finding, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	rec, ok := p.byFirst[id]
	if !ok {
		return model.Finding{}, false
	}
	locs := make([]model.Location, 0, len(rec.locations))
	for l := range rec.locations {
		locs = append(locs, l)
	}
	slices.SortFunc(locs, compareLocation)
	return rec.finding(locs), true
}

// compareLocation is a total order on locations, so Merged is deterministic. The engine
// applies the AD-9 order afterwards.
func compareLocation(a, b model.Location) int {
	return cmp.Or(
		cmp.Compare(a.Target.Kind, b.Target.Kind),
		cmp.Compare(a.Target.ID, b.Target.ID),
		cmp.Compare(a.Target.Visibility, b.Target.Visibility),
		cmp.Compare(a.Kind, b.Kind),
		cmp.Compare(a.Path, b.Path),
		cmp.Compare(a.Line, b.Line),
		cmp.Compare(a.Column, b.Column),
		cmp.Compare(a.Commit, b.Commit),
		cmp.Compare(a.Layer, b.Layer),
		cmp.Compare(a.SurfaceID, b.SurfaceID),
		cmp.Compare(a.Field, b.Field),
		cmp.Compare(a.Cell, b.Cell),
		cmp.Compare(a.Branch, b.Branch),
		cmp.Compare(a.Author, b.Author),
		a.Date.Time().Compare(b.Date.Time()),
	)
}

// hasKeyword reports whether any keyword appears, case-insensitively, on the line of
// the match but outside the match itself.
func hasKeyword(data []byte, start, end int, keywords []string) bool {
	if len(keywords) == 0 {
		return false
	}
	ls := bytes.LastIndexByte(data[:start], '\n') + 1
	le := len(data)
	if i := bytes.IndexByte(data[end:], '\n'); i >= 0 {
		le = end + i
	}
	before := bytes.ToLower(data[ls:start])
	after := bytes.ToLower(data[end:le])
	for _, k := range keywords {
		k := []byte(strings.ToLower(k))
		if len(k) > 0 && (bytes.Contains(before, k) || bytes.Contains(after, k)) {
			return true
		}
	}
	return false
}

// lineIndex holds the byte offsets of every newline in a chunk.
type lineIndex []int

func newLineIndex(data []byte) lineIndex {
	var idx lineIndex
	for i, b := range data {
		if b == '\n' {
			idx = append(idx, i)
		}
	}
	return idx
}

// position returns the 1-based line and the 1-based column, in runes, of offset off.
func (idx lineIndex) position(data []byte, off int) (line, column int) {
	n := sort.SearchInts(idx, off) // newlines before off
	ls := 0
	if n > 0 {
		ls = idx[n-1] + 1
	}
	return n + 1, utf8.RuneCount(data[ls:off]) + 1
}
