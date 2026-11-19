package decode

import (
	"context"
	"math"

	"github.com/aiagentpro/tokenhound/internal/candidate"
	"github.com/aiagentpro/tokenhound/internal/stagereg"
	"github.com/aiagentpro/tokenhound/internal/warnx"
	"github.com/aiagentpro/tokenhound/pkg/model"
)

// Decoder is the decode stage interface. Decode emits the chunk itself first and then
// every chunk decoded from it; emit returns false when the scan is stopping, and
// Decode then returns early. warn receives decode warnings (codes only, never
// content). Decode never errors, never panics and never logs: input that does not
// decode is simply not decoded.
type Decoder interface {
	Decode(ctx context.Context, c candidate.Chunk, emit func(candidate.Chunk) bool, warn func(model.Warning))
}

// DefaultMaxDepth is the decoding depth used when Options.MaxDepth is 0 or less.
const DefaultMaxDepth = 3

// Options configures a decoder.
type Options struct {
	// MaxDepth bounds nested decoding (limits.decode_max_depth); 0 or less means
	// DefaultMaxDepth.
	MaxDepth int
}

// Factory builds a Decoder.
type Factory func(Options) (Decoder, error)

var adapters stagereg.Registry[Factory]

// Register adds a decode adapter. Adapters call it from init().
func Register(name string, f Factory) { adapters.Register(name, f) }

// Lookup returns the decode adapter registered under name.
func Lookup(name string) (Factory, bool) { return adapters.Lookup(name) }

// Adapter names.
const (
	// PassThrough is the adapter that emits each chunk unchanged.
	PassThrough = "passthrough"
	// Standard is the adapter that also decodes base64, percent-encoding, JSON
	// escapes and env-file values, recursively.
	Standard = "standard"
)

// Detail codes of decode_depth_limit warnings.
const (
	// DetailMaxDepth: a span nested deeper than MaxDepth was not decoded.
	DetailMaxDepth = "max_depth"
	// DetailSizeBudget: the decoded bytes of one chunk reached their budget.
	DetailSizeBudget = "size_budget"
)

func init() {
	Register(PassThrough, func(Options) (Decoder, error) { return passThrough{}, nil })
	Register(Standard, func(o Options) (Decoder, error) { return NewStandard(o), nil })
}

type passThrough struct{}

// Decode emits c unchanged.
func (passThrough) Decode(_ context.Context, c candidate.Chunk, emit func(candidate.Chunk) bool, _ func(model.Warning)) {
	emit(c)
}

// maxRootBytes is the largest source chunk that is decoded: offsets are int32.
// A variable so tests can lower it.
var maxRootBytes = math.MaxInt32

// minBudget is the smallest decoded-bytes budget of one source chunk.
const minBudget = 64 << 10

// budgetFactor bounds the decoded bytes of one source chunk to this multiple of its
// size (at least minBudget).
const budgetFactor = 4

// standard is the recursive in-memory decoder.
type standard struct {
	maxDepth int
	// factor and floor size the decoded-bytes budget of one source chunk:
	// max(factor x len(root), floor).
	factor, floor int
}

// NewStandard returns the standard decoder.
func NewStandard(o Options) Decoder {
	d := o.MaxDepth
	if d <= 0 {
		d = DefaultMaxDepth
	}
	return standard{maxDepth: d, factor: budgetFactor, floor: minBudget}
}

// encoding is one encoding the standard adapter decodes.
type encoding struct {
	// name is the encoding's name in the fuzz inventory (internal/fuzzcheck).
	name  string
	spans func([]byte) []span
}

// decoders run in this order on every chunk, so output order is deterministic.
var decoders = []encoding{
	{"base64", base64Spans}, {"percent", percentSpans}, {"json-escape", jsonSpans}, {"env", envSpans},
}

// run is the state of decoding one source chunk.
type run struct {
	ctx      context.Context
	src      candidate.Chunk
	root     []byte
	index    *candidate.RootIndex
	maxDepth int
	budget   int
	used     int
	emit     func(candidate.Chunk) bool
	warn     func(model.Warning)
	warned   map[string]bool
}

// Decode emits c, then every decoded chunk, depth first.
func (d standard) Decode(ctx context.Context, c candidate.Chunk, emit func(candidate.Chunk) bool, warn func(model.Warning)) {
	if !emit(c) {
		return
	}
	root, offs, depth, index := c.Data, []int32(nil), 0, (*candidate.RootIndex)(nil)
	if o := c.Origin; o != nil {
		if len(o.Offsets) != len(c.Data) {
			return // not a chunk this package produced; do not guess
		}
		root, offs, depth, index = o.Root, o.Offsets, o.Depth, o.Index
	}
	if len(root) > maxRootBytes {
		return // offsets are int32: a larger root is scanned as it is, not decoded
	}
	if index == nil {
		index = candidate.NewRootIndex(root)
	}
	if warn == nil {
		warn = func(model.Warning) {}
	}
	r := &run{
		ctx: ctx, src: c, root: root, index: index, maxDepth: d.maxDepth,
		budget: max(d.factor*len(root), d.floor),
		emit:   emit, warn: warn, warned: map[string]bool{},
	}
	r.walk(c.Data, offs, depth)
}

// walk decodes data (at depth, with offsets into root, nil meaning data is root) and
// recurses into every emitted chunk. It returns false when decoding must stop.
func (r *run) walk(data []byte, offs []int32, depth int) bool {
	for _, dec := range decoders {
		for _, sp := range dec.spans(data) {
			if r.ctx.Err() != nil {
				return false
			}
			if !keep(data, sp) {
				continue
			}
			if depth >= r.maxDepth {
				r.warnOnce(DetailMaxDepth)
				continue
			}
			r.used += len(sp.data)
			if r.used > r.budget {
				r.warnOnce(DetailSizeBudget)
				return false
			}
			composed := make([]int32, len(sp.offsets))
			for i, o := range sp.offsets {
				if offs == nil {
					composed[i] = o
				} else {
					composed[i] = offs[o]
				}
			}
			child := candidate.Chunk{
				Location: r.src.Location,
				Data:     sp.data,
				Origin:   &candidate.Origin{Root: r.root, Offsets: composed, Depth: depth + 1, Index: r.index},
			}
			if !r.emit(child) {
				return false
			}
			if !r.walk(sp.data, composed, depth+1) {
				return false
			}
		}
	}
	return true
}

// warnOnce sends one decode_depth_limit warning per detail and source chunk.
func (r *run) warnOnce(detail string) {
	if r.warned[detail] {
		return
	}
	r.warned[detail] = true
	r.warn(warnx.From(warnx.WithDetail(model.CodeDecodeDepthLimit, r.src.Location.Path, detail, nil)))
}
