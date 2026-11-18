package surface

import (
	"strings"

	"github.com/aiagentpro/tokenhound/internal/candidate"
	"github.com/aiagentpro/tokenhound/internal/source/surface/parse"
	"github.com/aiagentpro/tokenhound/pkg/model"
)

const (
	// MinValueBytes is the shortest string value that becomes a chunk on its own: no
	// supported key is shorter. Entries of a map group are kept at any length.
	MinValueBytes = 8
	// maxSkeletonLines bounds the shared line table (one byte and one index entry per
	// line). A record past it is scanned, but its line number is not exact.
	maxSkeletonLines = 1 << 22
	minSkeletonLines = 1 << 12
)

// seg is one line of a chunk and the file line it came from.
type seg struct {
	line int
	text string
}

// skeleton is a shared run of newlines. A chunk whose Origin points at it reports
// line L for any byte mapped to offset L-1, so a value deep in a big file gets its real
// line without padding the chunk with L-1 newlines. It holds no file content.
type skeleton struct {
	root  []byte
	index *candidate.RootIndex
}

type chunker struct {
	sk *skeleton
}

// ensure returns a skeleton with at least n lines.
func (c *chunker) ensure(n int) *skeleton {
	if c.sk != nil && len(c.sk.root) >= n {
		return c.sk
	}
	size := minSkeletonLines
	if c.sk != nil {
		size = len(c.sk.root)
	}
	for size < n {
		size *= 2
	}
	root := []byte(strings.Repeat("\n", size))
	c.sk = &skeleton{root: root, index: candidate.NewRootIndex(root)}
	return c.sk
}

// chunk builds a chunk from segments. Each segment is one line of the chunk data and
// reports its own file line; a segment text has no newline.
func (c *chunker) chunk(loc model.Location, segs []seg) candidate.Chunk {
	var sb strings.Builder
	last := 1
	for i, sg := range segs {
		if i > 0 {
			sb.WriteByte('\n')
		}
		sb.WriteString(sg.text)
		last = max(last, sg.line)
	}
	data := []byte(sb.String())
	if last > maxSkeletonLines {
		return candidate.Chunk{Location: loc, Data: data}
	}
	sk := c.ensure(last)
	offs := make([]int32, len(data))
	pos := 0
	for i, sg := range segs {
		n := len(sg.text)
		if i < len(segs)-1 {
			n++ // the separator belongs to the line it ends
		}
		for j := range n {
			offs[pos+j] = int32(max(sg.line, 1) - 1)
		}
		pos += n
	}
	return candidate.Chunk{
		Location: loc,
		Data:     data,
		Origin:   &candidate.Origin{Root: sk.root, Offsets: offs, Index: sk.index},
	}
}

// oneLine replaces line breaks with spaces so that a value stays on its own line.
func oneLine(s string) string {
	if !strings.ContainsAny(s, "\r\n") {
		return s
	}
	return strings.NewReplacer("\r\n", " ", "\n", " ", "\r", " ").Replace(s)
}

// matchChunk turns one selector match into a chunk. A single value is one chunk with
// the value as data; a map group is one chunk whose data has one KEY=value line per
// entry, each tied to the entry's real file line. ok is false when nothing is worth
// scanning. base is added to the line of every value (jsonl record offsets).
func (c *chunker) matchChunk(loc model.Location, m parse.Match, base int) (candidate.Chunk, bool) {
	loc.Field = m.Field
	var segs []seg
	for _, it := range m.Items {
		if it.Value == "" {
			continue
		}
		if !m.Group && len(it.Value) < MinValueBytes {
			continue
		}
		text := oneLine(it.Value)
		if m.Group {
			text = oneLine(it.Key) + "=" + text
		}
		segs = append(segs, seg{line: base + it.Line - 1, text: text})
	}
	if len(segs) == 0 {
		return candidate.Chunk{}, false
	}
	return c.chunk(loc, segs), true
}
