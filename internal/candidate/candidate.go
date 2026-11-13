package candidate

import (
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"strconv"

	"github.com/aiagentpro/tokenhound/internal/secret"
	"github.com/aiagentpro/tokenhound/model"
)

// Candidate is what detect hands on toward verify: the Finding detect owns so far,
// the key material sealed in a secret.Secret, and the raw-key predicates that only
// detect can compute but only suppress decides on. It is internal and never part of
// the public API; verify drops Key when it turns a Candidate into a Finding.
type Candidate struct {
	Finding model.Finding `json:"finding"`
	Key     secret.Secret `json:"key"`
	Ctx     SuppressCtx   `json:"ctx"`
}

// SuppressCtx holds the suppression predicates detect precomputes from the raw key
// and its surroundings.
type SuppressCtx struct {
	// TestMarker is true when the key carries the TOKENHOUNDTEST marker.
	TestMarker bool `json:"test_marker"`
	// InlineAllow is true when an inline allow comment covers the match.
	InlineAllow bool `json:"inline_allow"`
	// AllowlistHits lists the allowlist entries the key matched.
	AllowlistHits []string `json:"allowlist_hits"`
}

// Chunk is the stage envelope from source through decode to detect: one readable
// unit of content and the Location it came from (Line and Column unset; detect sets
// them per match on a copy). Data is content and must never be printed, logged or put into
// a warning, so every print, log and marshal method shows only the path and size.
type Chunk struct {
	Location model.Location
	Data     []byte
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
