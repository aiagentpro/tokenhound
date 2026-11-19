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
	"github.com/aiagentpro/tokenhound/pkg/model"
)

// Detector is the detect stage interface. Detect finds credentials in one chunk. The
// first sighting of a credential is emitted as a Candidate (emit returns false when
// the scan is stopping) with a finding-detected event; later sightings only add
// locations to the dedupe record, with a location-added event each. After the engine
// barrier, Merged(first-sight id) returns the detect-owned fields of a finding with
// every location, computed from the best winner over every sighting, and MergedCtx
// its suppression context with the inline allow facts of every location. Detect only
// records facts; it never sets Suppressed.
//
// Begin starts a Batch: one source chunk plus every chunk decoded from it. Parts of a
// multi-part credential are paired only within one Batch, at End; Detect equals
// Begin, Batch.Detect and Batch.End on one chunk.
// Detect, Begin and Merged are safe for concurrent use; one Batch is used by one
// goroutine. event is called with an internal lock held and must not block.
type Detector interface {
	Detect(ctx context.Context, c candidate.Chunk, emit func(candidate.Candidate) bool, event func(model.Event))
	Begin() Batch
	Merged(id string) (model.Finding, bool)
	// MergedCtx returns the suppression context of the finding forwarded under the
	// first-sight id, merged over every sighting: the test marker, the first-sight id
	// and the inline allow facts of every location Merged returns.
	MergedCtx(id string) (candidate.SuppressCtx, bool)
}

// Batch detects in the chunks of one source chunk. Detect handles one chunk (the
// source chunk or a chunk decoded from it) and records single-part credentials at
// once; parts of multi-part credentials are buffered until End pairs them and records
// the result. End must be called once, after the last Detect, with the same emit; it
// stops early when ctx is done.
type Batch interface {
	Detect(ctx context.Context, c candidate.Chunk, emit func(candidate.Candidate) bool, event func(model.Event))
	End(ctx context.Context, emit func(candidate.Candidate) bool, event func(model.Event))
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

// rank orders detectors competing for the same raw secret: registry provider
// detectors before the generic detector, then keyword context, then higher computed
// confidence, then the lexically smaller detector id.
type rank struct {
	generic    bool
	provider   string
	keyword    bool
	confidence model.Confidence
	id         string
}

// better reports whether a beats b.
func (a rank) better(b rank) bool {
	if a.generic != b.generic {
		return !a.generic
	}
	if a.keyword != b.keyword {
		return a.keyword
	}
	if ca, cb := level(a.confidence), level(b.confidence); ca != cb {
		return ca > cb
	}
	return a.id < b.id
}

// record is the dedupe state of one credential: the best winner over every sighting,
// every location, the key parts and the suppression context. It never holds content.
type record struct {
	firstID   string // the id forwarded on first sight
	winner    rank
	redacted  string
	matched   map[string]bool // every detector that matched, winner included
	locations map[model.Location]bool
	// surfaceAt and fileAt index the surface locations and the file and notebook
	// locations by place, so a file or notebook location of the same place collapses
	// into the surface one.
	surfaceAt map[placeKey]bool
	fileAt    map[placeKey][]model.Location
	parts     []secret.Secret // the credential parts in declared order; parts[0] is the key
	names     []string        // part names; nil for a single-part key
	unpaired  bool
	ctx       candidate.SuppressCtx
	// allows holds the inline allow facts by place, merged over every sighting; a
	// file location that collapses into a surface location keeps its facts.
	allows map[placeKey]allowFact
}

// Pattern is the registry pattern detector.
type Pattern struct {
	detectors []registry.Detector
	// prefixes holds the prefixed pattern shapes for the generic near-miss rule.
	prefixes []prefixShape
	// parts maps the detector id of every credential part of a provider with two or
	// more parts to that part.
	parts map[string]partRef

	mu sync.Mutex
	// records is keyed by the sha256 of the credential parts joined by NUL (the raw
	// secret for a single-part key), so one credential has one record whichever
	// provider wins in each chunk; byFirst maps first-sight ids to it.
	records map[[sha256.Size]byte]*record
	byFirst map[string]*record
}

// NewPatterns returns a detector running every pattern of opts.Registry.
func NewPatterns(opts Options) (Detector, error) {
	if opts.Registry == nil {
		return nil, ErrNoRegistry
	}
	dets := opts.Registry.Detectors()
	return &Pattern{
		detectors: dets,
		prefixes:  buildPrefixShapes(dets),
		parts:     credentialParts(opts.Registry),
		records:   map[[sha256.Size]byte]*record{},
		byFirst:   map[string]*record{},
	}, nil
}

// group is every match of one raw secret within one chunk.
type group struct {
	raw     string
	winner  rank
	matched map[string]bool
	starts  map[int]bool // byte offsets of the secret in the chunk
}

// Detect runs every pattern and the generic detector over c alone: it is Begin,
// Batch.Detect and Batch.End on one chunk.
func (p *Pattern) Detect(ctx context.Context, c candidate.Chunk, emit func(candidate.Candidate) bool, event func(model.Event)) {
	b := p.Begin()
	b.Detect(ctx, c, emit, event)
	b.End(ctx, emit, event)
}

// Begin starts a Batch for one source chunk and the chunks decoded from it.
func (p *Pattern) Begin() Batch { return &batch{p: p} }

// batch is the detect state of one source chunk: the buffered occurrences of
// multi-part credential parts, paired at End.
type batch struct {
	p   *Pattern
	occ map[occKey]*partOcc
	// stopped is set when emit reported that the scan is stopping.
	stopped bool
}

// Detect runs every pattern and the generic detector over c. Single-part credentials
// are recorded at once; parts of multi-part credentials wait for End. For a decoded
// chunk, locations point at the line and column in the source chunk where the encoded
// form of the secret starts.
func (b *batch) Detect(ctx context.Context, c candidate.Chunk, emit func(candidate.Candidate) bool, event func(model.Event)) {
	if b.stopped || ctx.Err() != nil || len(c.Data) == 0 {
		return
	}
	p := b.p
	v, ok := newView(c)
	if !ok {
		return
	}
	groups := map[string]*group{}
	var order []string
	// provSpans are the provider match spans of this chunk, so a generic value that
	// overlaps one joins that provider's group instead of becoming its own finding.
	type provSpan struct {
		start, end int
		raw        string
	}
	var provSpans []provSpan
	add := func(start, end int, r rank) {
		raw := string(c.Data[start:end])
		g, ok := groups[raw]
		if !ok {
			g = &group{raw: raw, winner: r, matched: map[string]bool{}, starts: map[int]bool{}}
			groups[raw] = g
			order = append(order, raw)
		} else if r.better(g.winner) {
			g.winner = r
		}
		g.matched[r.id] = true
		g.starts[v.rootStart(start)] = true
	}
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
			if e := d.Pattern.Entropy; e != nil && shannon(c.Data[start:end]) < e.Min {
				continue
			}
			kw := v.keyword(start, end, d.Pattern.Keywords)
			if d.Pattern.RequiresKeywords && !kw {
				continue
			}
			conf := patternConfidence(model.Confidence(d.Pattern.Confidence), kw, v.decoded() && d.Pattern.Prefix == "")
			add(start, end, rank{provider: d.Provider, keyword: kw, confidence: conf, id: d.ID})
			provSpans = append(provSpans, provSpan{start, end, string(c.Data[start:end])})
		}
	}
generic:
	for _, g := range genericMatches(c.Data) {
		for _, ps := range provSpans {
			if g.start < ps.end && ps.start < g.end {
				groups[ps.raw].matched[model.DetectorGenericHighEntropy] = true
				continue generic
			}
		}
		if p.skipGeneric(c.Data[g.nameStart:g.nameEnd], c.Data[g.start:g.end]) {
			continue // not a credential, or the provider finding arrives through decode
		}
		add(g.start, g.end, rank{
			generic: true, provider: model.ProviderGeneric,
			confidence: genericConfidence(g.entropy, v.decoded()), id: model.DetectorGenericHighEntropy,
		})
	}
	if len(groups) == 0 {
		return
	}
	lines := v.lineIndex()
	marked := bytes.Contains(v.root, []byte(allowMarker))
	for _, raw := range order {
		g := groups[raw]
		starts := make([]int, 0, len(g.starts))
		for s := range g.starts {
			starts = append(starts, s)
		}
		slices.Sort(starts)
		locs := make([]model.Location, len(starts))
		lineNos := make([]int, len(starts))
		allows := make([]allowFact, len(starts))
		for i, s := range starts {
			loc := c.Location
			loc.Line, loc.Column = lines.position(v.root, s)
			locs[i] = loc
			lineNos[i] = loc.Line
			if marked {
				allows[i] = allowAt(v.root, s)
			}
		}
		if ref, ok := p.parts[g.winner.id]; ok {
			b.buffer(ref, g, starts, lineNos, locs, allows, c.Location)
			continue
		}
		if !p.record(credential{parts: []string{g.raw}, winner: g.winner, matched: g.matched}, locs, allows, emit, event) {
			b.stopped = true
			return
		}
	}
}

// view is a chunk as detect sees it: its data and, for a decoded chunk, the source
// chunk (root) its bytes map back to.
type view struct {
	data   []byte
	root   []byte
	origin *candidate.Origin
}

// newView checks a decoded chunk's offset map; a chunk whose map does not fit is
// skipped rather than mislocated.
func newView(c candidate.Chunk) (view, bool) {
	o := c.Origin
	if o == nil {
		return view{data: c.Data, root: c.Data}, true
	}
	if len(o.Offsets) != len(c.Data) {
		return view{}, false
	}
	for _, off := range o.Offsets {
		if off < 0 || int(off) >= len(o.Root) {
			return view{}, false
		}
	}
	return view{data: c.Data, root: o.Root, origin: o}, true
}

// lineIndex returns the newline index of the root: shared per source chunk for a
// decoded chunk that carries one, built here otherwise.
func (v view) lineIndex() lineIndex {
	if v.origin != nil && v.origin.Index != nil {
		return lineIndex(v.origin.Index.Newlines())
	}
	return newLineIndex(v.root)
}

func (v view) decoded() bool { return v.origin != nil && v.origin.Depth >= 1 }

// rootStart maps a data offset to its root offset.
func (v view) rootStart(i int) int {
	if v.origin == nil {
		return i
	}
	return int(v.origin.Offsets[i])
}

// keyword reports keyword context for data[start:end]: in the data, and for a
// decoded chunk also in the root around the mapped span.
func (v view) keyword(start, end int, keywords []string) bool {
	if len(keywords) == 0 {
		return false
	}
	if hasKeyword(v.data, start, end, keywords) {
		return true
	}
	if v.origin == nil {
		return false
	}
	rs := int(v.origin.Offsets[start])
	re := max(int(v.origin.Offsets[end-1])+1, rs+1)
	return hasKeyword(v.root, rs, re, keywords)
}

// credential is one credential ready to be recorded: its raw parts in declared order
// (one for a single-part key), the part names (nil for a single-part key), the winner,
// every detector that matched, and whether it is an unpaired primary part.
type credential struct {
	parts    []string
	names    []string
	winner   rank
	matched  map[string]bool
	unpaired bool
}

// record merges one credential into the dedupe map, with the inline allow fact of
// each location (allows is parallel to locs). It emits a candidate on first sight and
// returns false when emit reports that the scan is stopping.
func (p *Pattern) record(cr credential, locs []model.Location, allows []allowFact, emit func(candidate.Candidate) bool, event func(model.Event)) bool {
	h := sha256.Sum256([]byte(strings.Join(cr.parts, "\x00")))

	p.mu.Lock()
	rec, seen := p.records[h]
	var added []model.Location
	if !seen {
		keys := make([]secret.Secret, len(cr.parts))
		marker := false
		for i, raw := range cr.parts {
			keys[i] = secret.New(raw)
			marker = marker || HasTestMarker(raw)
		}
		rec = &record{
			firstID:   Fingerprint(cr.winner.provider, cr.parts...),
			winner:    cr.winner,
			redacted:  keys[0].Redacted(),
			matched:   map[string]bool{},
			locations: map[model.Location]bool{},
			surfaceAt: map[placeKey]bool{},
			fileAt:    map[placeKey][]model.Location{},
			parts:     keys,
			names:     slices.Clone(cr.names),
			unpaired:  cr.unpaired,
			ctx:       candidate.SuppressCtx{TestMarker: marker},
			allows:    map[placeKey]allowFact{},
		}
		p.records[h] = rec
		p.byFirst[rec.firstID] = rec
	} else if cr.winner.better(rec.winner) {
		rec.winner = cr.winner
	}
	for d := range cr.matched {
		rec.matched[d] = true
	}
	for i, l := range locs {
		if rec.add(l) {
			added = append(added, l)
		}
		if i < len(allows) && !allows[i].zero() {
			k := placeOf(l)
			f := rec.allows[k]
			f.merge(allows[i])
			rec.allows[k] = f
		}
	}
	var cand candidate.Candidate
	if !seen {
		cand = candidate.Candidate{Finding: rec.finding(locs[:1]), Key: rec.parts[0], Unpaired: rec.unpaired, Ctx: rec.firstCtx(locs[0])}
		if rec.names != nil {
			cand.Parts = make([]candidate.Part, len(rec.parts))
			for i, k := range rec.parts {
				cand.Parts[i] = candidate.Part{Name: rec.names[i], Key: k}
			}
		}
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

// placeKey is the place a file location and a surface location can share: the same
// target, path, line, commit, layer and cell. The column is left out on purpose: a
// surface location is parsed out of a field, so its column is 1 and never the file
// column (see docs/surfaces.md), while the working tree source reports the real one.
type placeKey struct {
	target model.Target
	path   string
	line   int
	commit string
	layer  string
	cell   int
}

func placeOf(l model.Location) placeKey {
	return placeKey{l.Target, l.Path, l.Line, l.Commit, l.Layer, l.Cell}
}

// add records a location and reports whether it is new. A surface location and a file
// location at the same place (a .env read by both the working tree source and the
// dotenv surface) collapse into the surface one, which keeps surface_id and field,
// whichever arrives first; so do a surface location and a notebook location at the same
// cell and line (a checkpoint read by the working tree and the jupyter surface). Other
// kinds never collapse, and notebook locations of different cells stay apart (the cell
// is part of the place). Call with p.mu held.
func (r *record) add(l model.Location) bool {
	if r.locations[l] {
		return false
	}
	key := placeOf(l)
	switch l.Kind {
	case model.LocationSurface:
		for _, f := range r.fileAt[key] {
			delete(r.locations, f)
		}
		delete(r.fileAt, key)
		r.surfaceAt[key] = true
	case model.LocationFile, model.LocationNotebook:
		if r.surfaceAt[key] {
			return false
		}
		r.fileAt[key] = append(r.fileAt[key], l)
	}
	r.locations[l] = true
	return true
}

// finding returns the detect-owned fields of the record's best winner with the given
// locations. The id is the fingerprint of the parts under the winner's provider. Call
// with p.mu held.
func (r *record) finding(locs []model.Location) model.Finding {
	var also []string
	for d := range r.matched {
		if d != r.winner.id {
			also = append(also, d)
		}
	}
	slices.Sort(also)
	raws := make([]string, len(r.parts))
	for i, k := range r.parts {
		raws[i] = k.Reveal()
	}
	var parts []model.CredentialPart
	if r.names != nil {
		parts = make([]model.CredentialPart, len(r.parts))
		for i, k := range r.parts {
			parts[i] = model.CredentialPart{Name: r.names[i], Redacted: k.Redacted()}
		}
	}
	return model.Finding{
		ID:              Fingerprint(r.winner.provider, raws...),
		Provider:        r.winner.provider,
		Detector:        r.winner.id,
		AlsoMatchedBy:   also,
		Confidence:      r.winner.confidence,
		Redacted:        r.redacted,
		CredentialParts: parts,
		Locations:       locs,
	}
}

// firstCtx is the suppression context of the candidate emitted on first sight: the
// test marker, the first-sight id and the inline allow fact of its first location.
// Call with p.mu held.
func (r *record) firstCtx(first model.Location) candidate.SuppressCtx {
	ctx := candidate.SuppressCtx{TestMarker: r.ctx.TestMarker, FirstID: r.firstID}
	if f, ok := r.allows[placeOf(first)]; ok {
		a := locationAllow(first, f)
		ctx.Allows = []candidate.LocationAllow{a}
		ctx.InlineAllow = a.Covers(r.firstID)
	}
	return ctx
}

// MergedCtx returns the suppression context of the finding forwarded under the
// first-sight id: the test marker, the first-sight id and the inline allow fact of
// every location Merged returns that has one, in the same order. InlineAllow is set
// when at least one location is covered for the first-sight or the final id.
func (p *Pattern) MergedCtx(id string) (candidate.SuppressCtx, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	rec, ok := p.byFirst[id]
	if !ok {
		return candidate.SuppressCtx{}, false
	}
	ctx := candidate.SuppressCtx{TestMarker: rec.ctx.TestMarker, FirstID: rec.firstID}
	if len(rec.allows) == 0 {
		return ctx, true
	}
	final := rec.finding(nil).ID
	for _, l := range rec.sortedLocations() {
		if f, ok := rec.allows[placeOf(l)]; ok {
			a := locationAllow(l, f)
			ctx.Allows = append(ctx.Allows, a)
			ctx.InlineAllow = ctx.InlineAllow || a.Covers(rec.firstID, final)
		}
	}
	return ctx, true
}

// sortedLocations returns every location of the record in compareLocation order.
// Call with p.mu held.
func (r *record) sortedLocations() []model.Location {
	locs := make([]model.Location, 0, len(r.locations))
	for l := range r.locations {
		locs = append(locs, l)
	}
	slices.SortFunc(locs, compareLocation)
	return locs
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
	return rec.finding(rec.sortedLocations()), true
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

// hasKeyword reports whether any keyword appears, case-insensitively, on the line
// of data[start:end], the previous line or the next line, but outside the match
// itself.
func hasKeyword(data []byte, start, end int, keywords []string) bool {
	if len(keywords) == 0 {
		return false
	}
	ls := bytes.LastIndexByte(data[:start], '\n') + 1 // match line start
	if ls > 0 {
		ls = bytes.LastIndexByte(data[:ls-1], '\n') + 1 // previous line start
	}
	le := len(data)
	if i := bytes.IndexByte(data[end:], '\n'); i >= 0 { // match line end
		le = end + i
		if j := bytes.IndexByte(data[le+1:], '\n'); j >= 0 { // next line end
			le = le + 1 + j
		} else {
			le = len(data)
		}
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
