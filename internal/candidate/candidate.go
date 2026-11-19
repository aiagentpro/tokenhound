package candidate

import (
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"strconv"
	"sync"

	"github.com/aiagentpro/tokenhound/internal/secret"
	"github.com/aiagentpro/tokenhound/pkg/model"
)

// Candidate is what detect hands on toward verify: the Finding detect owns so far,
// the key material sealed in a secret.Secret, and the raw-key predicates that only
// detect can compute but only suppress decides on. It is internal and never part of
// the public API; verify drops Key when it turns a Candidate into a Finding.
//
// For a multi-part credential, Key is the primary part and Parts holds every part in
// the registry's declared order (nil for a single-part key). Unpaired marks a primary
// part found without its partners: verify reports it not-verified/unpaired.
type Candidate struct {
	Finding  model.Finding `json:"finding"`
	Key      secret.Secret `json:"key"`
	Parts    []Part        `json:"parts,omitempty"`
	Unpaired bool          `json:"unpaired,omitempty"`
	Ctx      SuppressCtx   `json:"ctx"`
}

// Part is one named part of a multi-part credential. Key prints, logs and marshals
// only its redacted form.
type Part struct {
	Name string        `json:"name"`
	Key  secret.Secret `json:"key"`
}

// SuppressCtx holds the suppression predicates detect precomputes from the raw key
// and its surroundings.
type SuppressCtx struct {
	// TestMarker is true when the key carries the TOKENHOUNDTEST marker.
	TestMarker bool `json:"test_marker"`
	// InlineAllow is true when an inline allow comment covers the candidate's first
	// location (a bare marker, or the id form naming the first-sight id).
	InlineAllow bool `json:"inline_allow"`
	// AllowlistHits lists the allowlist entries the key matched.
	AllowlistHits []string `json:"allowlist_hits"`
	// FirstID is the first-sight id of the credential, so an id rule or an inline
	// id-form marker naming it still applies when a better winner changes the id.
	FirstID string `json:"first_id,omitempty"`
	// Allows are the inline allow facts per location, merged over every sighting:
	// only locations with a marker on the match line or the line above are listed.
	// On an emitted candidate it covers the first location only; the merged context
	// detect returns after the barrier covers every location.
	Allows []LocationAllow `json:"allows,omitempty"`
}

// LocationAllow is the inline allow fact of one location: Bare for a bare
// tokenhound:allow marker (any finding), IDs for the id form (only the named ids,
// sorted).
type LocationAllow struct {
	Location model.Location `json:"location"`
	Bare     bool           `json:"bare,omitempty"`
	IDs      []string       `json:"ids,omitempty"`
}

// Covers reports whether the fact allows a finding known under any of ids.
func (a LocationAllow) Covers(ids ...string) bool {
	if a.Bare {
		return true
	}
	for _, id := range ids {
		if slices.Contains(a.IDs, id) {
			return true
		}
	}
	return false
}

// Chunk is the stage envelope from source through decode to detect: one readable
// unit of content and the Location it came from (Line and Column unset; detect sets
// them per match on a copy). Data is content and must never be printed, logged or put into
// a warning, so every print, log and marshal method shows only the path and size.
//
// Origin is nil for a chunk a source read. A chunk decode produced from another one
// carries its Origin, which maps every byte of Data back to the source chunk, so
// detect can report where the encoded form starts in the original content.
type Chunk struct {
	Location model.Location
	Data     []byte
	Origin   *Origin
}

// Origin maps a decoded chunk back to the source chunk it was decoded from. Root is
// content too: it is never printed, logged or marshalled.
type Origin struct {
	// Root is the Data of the source chunk, shared, not copied.
	Root []byte
	// Offsets has one entry per byte of the decoded Data: byte i of Data comes from
	// Root[Offsets[i]].
	Offsets []int32
	// Depth is the number of decoding steps from Root (1 = decoded once).
	Depth int
	// Index is the newline index of Root, shared by every chunk decoded from one
	// source chunk; nil means the reader builds its own.
	Index *RootIndex
}

// RootIndex lazily computes the byte offsets of every newline in a root, once, and is
// safe for concurrent use.
type RootIndex struct {
	root     []byte
	once     sync.Once
	newlines []int
}

// NewRootIndex returns an index of root; nothing is computed until Newlines.
func NewRootIndex(root []byte) *RootIndex { return &RootIndex{root: root} }

// Newlines returns the sorted byte offsets of every newline in the root. Callers must
// not modify the result.
func (x *RootIndex) Newlines() []int {
	x.once.Do(func() {
		for i, b := range x.root {
			if b == '\n' {
				x.newlines = append(x.newlines, i)
			}
		}
	})
	return x.newlines
}

// Format prints the depth and the root length, never the root.
func (o Origin) Format(f fmt.State, _ rune) {
	_, _ = io.WriteString(f, "origin depth "+strconv.Itoa(o.Depth)+" ("+strconv.Itoa(len(o.Root))+" bytes)")
}

// LogValue logs the depth and the root length, never the root.
func (o Origin) LogValue() slog.Value {
	return slog.GroupValue(slog.Int("depth", o.Depth), slog.Int("root_bytes", len(o.Root)))
}

// MarshalJSON marshals the depth and the root length, never the root.
func (o Origin) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Depth     int `json:"depth"`
		RootBytes int `json:"root_bytes"`
	}{o.Depth, len(o.Root)})
}

// Format prints the location path and the data length, never the data.
func (c Chunk) Format(f fmt.State, _ rune) {
	_, _ = io.WriteString(f, "chunk "+c.Location.Path+" ("+strconv.Itoa(len(c.Data))+" bytes)")
}

// LogValue logs the location path and the data length, never the data.
func (c Chunk) LogValue() slog.Value {
	return slog.GroupValue(slog.String("path", c.Location.Path), slog.Int("bytes", len(c.Data)))
}

// MarshalJSON marshals the location and the data length, never the data.
func (c Chunk) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Location model.Location `json:"location"`
		Bytes    int            `json:"bytes"`
	}{c.Location, len(c.Data)})
}
