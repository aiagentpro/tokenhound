package suppress

import (
	"errors"
	"fmt"
	"slices"

	"github.com/aiagentpro/tokenhound/internal/candidate"
	"github.com/aiagentpro/tokenhound/internal/ignore"
	"github.com/aiagentpro/tokenhound/internal/stagereg"
	"github.com/aiagentpro/tokenhound/pkg/model"
)

// Suppressor is the suppress stage interface. Only suppress sets the Finding's
// Suppressed and SuppressionReason fields, and it never reads key material: it
// decides from the Finding's id, detector and locations and from the predicates
// detect precomputed (SuppressCtx).
//
// Finding-level facts (an id or detector rule, the test marker) suppress the whole
// finding. Location-level facts (path and loc rules, inline allow markers) suppress
// it only when every location is covered by at least one of them. The reason is the
// first one in model.SuppressionReasons order among everything that matched.
type Suppressor interface {
	// Suppress decides on c as it stands: its Locations and c.Ctx (Allows and
	// FirstID). It only ever sets Suppressed and SuppressionReason.
	Suppress(c *candidate.Candidate)
	// Hold reports whether c must wait for every location before its decision: its
	// first location is covered by a location-level fact and no id or detector rule
	// decides it already. Locations seen later may be uncovered, so a held
	// candidate is decided again on the merged locations.
	Hold(c candidate.Candidate) bool
	// Compare sets NewVsBaseline on an unsuppressed finding when a baseline is
	// loaded: false when f's id (its final id) is in the baseline, true otherwise.
	// Suppressed findings and runs without a baseline keep it nil. It changes no
	// other field and never changes a suppression decision.
	Compare(f *model.Finding)
}

// Options configures a suppressor.
type Options struct {
	// IncludeTestKeys keeps findings from generated test keys unsuppressed.
	IncludeTestKeys bool
	// Rules are the ignore rules to apply.
	Rules []model.IgnoreRule
	// Baseline is the accepted set of findings Compare uses; nil means none.
	Baseline *model.Baseline
	// NoInlineAllow ignores inline tokenhound:allow markers: they cover no location.
	NoInlineAllow bool
}

// Factory builds a Suppressor.
type Factory func(Options) (Suppressor, error)

var adapters stagereg.Registry[Factory]

// Register adds a suppress adapter. Adapters call it from init().
func Register(name string, f Factory) { adapters.Register(name, f) }

// Lookup returns the suppress adapter registered under name.
func Lookup(name string) (Factory, bool) { return adapters.Lookup(name) }

// Default is the name of the default suppressor.
const Default = "default"

// ErrInvalidRule is returned by the default factory for a rule that fails
// validation. The error names the rule index, never its value.
var ErrInvalidRule = errors.New("suppress: invalid ignore rule")

// ErrInvalidBaseline is returned by the default factory for a baseline with a schema
// version above model.BaselineSchemaVersion or a malformed finding id. The error
// names the finding index, never its value.
var ErrInvalidBaseline = errors.New("suppress: invalid baseline")

func init() {
	Register(Default, New)
}

// New compiles the rules once and returns the default suppressor.
func New(o Options) (Suppressor, error) {
	s := &rules{include: o.IncludeTestKeys, noInline: o.NoInlineAllow, ids: map[string]bool{}, detectors: map[string]bool{}}
	for i, r := range o.Rules {
		if err := ignore.Check(r); err != nil {
			return nil, fmt.Errorf("%w %d: %w", ErrInvalidRule, i, err)
		}
		switch r.Kind {
		case model.IgnoreID:
			s.ids[r.Pattern] = true
		case model.IgnoreDetector:
			s.detectors[r.Pattern] = true
		case model.IgnorePath:
			g, err := ignore.Compile(r.Pattern)
			if err != nil {
				return nil, fmt.Errorf("%w %d: %w", ErrInvalidRule, i, err)
			}
			s.paths = append(s.paths, pathRule{machine: r.Scope == model.IgnoreScopeMachine, glob: g})
		case model.IgnoreLoc:
			s.locs = append(s.locs, locRule{machine: r.Scope == model.IgnoreScopeMachine, path: r.Pattern, line: r.Line})
		}
	}
	if b := o.Baseline; b != nil {
		if b.SchemaVersion > model.BaselineSchemaVersion {
			return nil, fmt.Errorf("%w: unsupported schema version", ErrInvalidBaseline)
		}
		s.baseline = make(map[string]bool, len(b.Findings))
		for i, f := range b.Findings {
			if !ignore.ValidID(f.ID) {
				return nil, fmt.Errorf("%w: finding %d: malformed id", ErrInvalidBaseline, i)
			}
			s.baseline[f.ID] = true
		}
	}
	return s, nil
}

type pathRule struct {
	machine bool
	glob    ignore.Glob
}

type locRule struct {
	machine bool
	path    string
	line    int
}

// rules is the default suppressor.
type rules struct {
	include   bool
	noInline  bool
	ids       map[string]bool
	detectors map[string]bool
	paths     []pathRule
	locs      []locRule
	// baseline holds the baseline ids; nil when no baseline is loaded.
	baseline map[string]bool
}

// coverage is which location-level facts cover one location.
type coverage struct{ path, loc, inline bool }

func (c coverage) any() bool { return c.path || c.loc || c.inline }

// knownIDs returns the ids c is known under: its own and the first-sight id.
func knownIDs(c *candidate.Candidate) []string {
	if c.Ctx.FirstID != "" && c.Ctx.FirstID != c.Finding.ID {
		return []string{c.Finding.ID, c.Ctx.FirstID}
	}
	return []string{c.Finding.ID}
}

// cover returns the location-level facts covering l. Project rules match locations
// whose target is not the machine; machine rules match machine locations only.
func (s *rules) cover(l model.Location, allows []candidate.LocationAllow, ids []string) coverage {
	var cv coverage
	machine := l.Target.Kind == model.TargetMachine
	for _, p := range s.paths {
		if p.machine == machine && p.glob.Match(l.Path) {
			cv.path = true
			break
		}
	}
	for _, r := range s.locs {
		if r.machine == machine && r.line == l.Line && r.path == l.Path {
			cv.loc = true
			break
		}
	}
	if s.noInline {
		allows = nil
	}
	for _, a := range allows {
		if a.Location == l && a.Covers(ids...) {
			cv.inline = true
			break
		}
	}
	return cv
}

// findingLevel reports which finding-level facts apply: an id rule (own or
// first-sight id), a detector rule (the winning detector only) and the test marker.
func (s *rules) findingLevel(c *candidate.Candidate) (idHit, detHit, marker bool) {
	idHit = slices.ContainsFunc(knownIDs(c), func(id string) bool { return s.ids[id] })
	detHit = s.detectors[c.Finding.Detector]
	marker = c.Ctx.TestMarker && !s.include
	return idHit, detHit, marker
}

// Suppress sets Suppressed and SuppressionReason when a finding-level fact applies
// or every location is covered by a location-level fact.
func (s *rules) Suppress(c *candidate.Candidate) {
	idHit, detHit, marker := s.findingLevel(c)
	var all coverage
	covered := len(c.Finding.Locations) > 0
	ids := knownIDs(c)
	for _, l := range c.Finding.Locations {
		cv := s.cover(l, c.Ctx.Allows, ids)
		if !cv.any() {
			covered = false
			break
		}
		all.path, all.loc, all.inline = all.path || cv.path, all.loc || cv.loc, all.inline || cv.inline
	}
	reason := ""
	switch {
	case idHit:
		reason = model.ReasonIgnoreID
	case detHit:
		reason = model.ReasonIgnoreDetector
	case covered && all.path:
		reason = model.ReasonIgnorePath
	case covered && all.loc:
		reason = model.ReasonIgnoreLoc
	case covered && all.inline:
		reason = model.ReasonInlineAllow
	case marker:
		reason = model.ReasonTestMarker
	}
	if reason != "" {
		c.Finding.Suppressed = true
		c.Finding.SuppressionReason = reason
	}
}

// Hold reports whether the first location is covered by a location-level fact, or
// carries an id-form inline marker (it may name the final id), while no id or
// detector rule applies.
func (s *rules) Hold(c candidate.Candidate) bool {
	if len(c.Finding.Locations) == 0 {
		return false
	}
	if idHit, detHit, _ := s.findingLevel(&c); idHit || detHit {
		return false
	}
	first := c.Finding.Locations[0]
	if s.cover(first, c.Ctx.Allows, knownIDs(&c)).any() {
		return true
	}
	// An id-form marker may name the final id, which is known only after the merge:
	// hold, and let the merged decision decide.
	return !s.noInline && slices.ContainsFunc(c.Ctx.Allows, func(a candidate.LocationAllow) bool {
		return a.Location == first && len(a.IDs) > 0
	})
}

// Compare sets NewVsBaseline on an unsuppressed finding when a baseline is loaded.
func (s *rules) Compare(f *model.Finding) {
	if s.baseline == nil || f.Suppressed {
		return
	}
	isNew := !s.baseline[f.ID]
	f.NewVsBaseline = &isNew
}
