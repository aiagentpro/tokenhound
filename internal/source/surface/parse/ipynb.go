package parse

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"math"
	"strings"
)

// NotebookCell is the text of one cell of a Jupyter notebook: its source as written, and
// its outputs (the "text" of an output, then its data["text/plain"], then its
// "traceback", each non-empty output starting on a new line) with ANSI escape sequences
// removed. Malformed is set for a cell that is not a JSON object; it keeps its place in
// the cell list so that an index plus one is the cell number of the notebook.
type NotebookCell struct {
	Source, Outputs string
	Malformed       bool
}

// Notebook is what ReadNotebook retained of a notebook.
type Notebook struct {
	Cells []NotebookCell
	// Truncated is set when the retained text reached its limit: the rest of the
	// notebook was dropped and the cells hold what was read before that.
	Truncated bool
}

// ErrNotebookTooLarge is returned when the raw notebook is larger than the raw limit.
var ErrNotebookTooLarge = errors.New("notebook: raw size limit")

// NotebookRawFactor is how many times larger than the text limit a raw notebook may
// be. The text limit applies to the retained text (sources and text outputs); image and
// other binary payloads are never retained, so the raw file may be bigger.
const NotebookRawFactor = 8

// NotebookRawLimit returns the raw size limit of a notebook for the text limit.
func NotebookRawLimit(textLimit int64) int64 {
	if textLimit > math.MaxInt64/NotebookRawFactor {
		return math.MaxInt64
	}
	return textLimit * NotebookRawFactor
}

var errNotebookStop = errors.New("notebook: text limit")

// capReader fails once more than max bytes were read.
type capReader struct {
	r        io.Reader
	n, max   int64
	exceeded bool
}

func (c *capReader) Read(p []byte) (int, error) {
	if c.exceeded {
		return 0, ErrNotebookTooLarge
	}
	room := c.max - c.n + 1 // one byte more than the limit tells it is exceeded
	if room < int64(len(p)) {
		p = p[:room]
	}
	n, err := c.r.Read(p)
	c.n += int64(n)
	if c.n > c.max {
		c.exceeded = true
		return n, ErrNotebookTooLarge
	}
	return n, err
}

// ReadNotebook reads Jupyter notebook JSON (nbformat) from r with a streaming decoder.
// It keeps the text of every cell source and cell output and nothing else: "metadata",
// "attachments" and every data member that is not "text/plain" (images, audio, binary)
// are skipped without being retained. maxText bounds the retained text (the sum of all
// source and output text); when it is reached the rest is dropped and Truncated is set,
// with no error. maxRaw bounds the bytes read; more gives ErrNotebookTooLarge.
//
// Cell source is a string or an array of strings (joined as written); a field of the
// wrong type is skipped. A file that is not JSON, is not an object, has no "cells"
// array, is truncated, nests deeper than MaxDepth or has more than MaxNodes cells gives
// ErrParse. A BOM is tolerated. Duplicate keys keep the last value, as encoding/json.
func ReadNotebook(r io.Reader, maxText, maxRaw int64) (Notebook, error) {
	cr := &capReader{r: r, max: min(maxRaw, math.MaxInt64-1)}
	br := bufio.NewReader(cr)
	if b, err := br.Peek(3); err == nil && bytes.Equal(b, []byte("\xef\xbb\xbf")) {
		_, _ = br.Discard(3)
	}
	p := &nbParser{dec: json.NewDecoder(br), budget: maxText}
	nb, err := p.notebook()
	switch {
	case err == nil:
		return nb, nil
	case errors.Is(err, errNotebookStop):
		nb.Truncated = true
		return nb, nil
	case cr.exceeded:
		return Notebook{}, ErrNotebookTooLarge
	}
	return Notebook{}, ErrParse
}

type nbParser struct {
	dec          *json.Decoder
	depth        int
	budget, used int64
	cells        []NotebookCell
}

// next returns the next token, counting nesting. A premature end is an error.
func (p *nbParser) next() (json.Token, error) {
	t, err := p.dec.Token()
	if err != nil {
		if err == io.EOF {
			err = io.ErrUnexpectedEOF
		}
		return nil, err
	}
	if d, ok := t.(json.Delim); ok {
		if d == '{' || d == '[' {
			p.depth++
			if p.depth > MaxDepth {
				return nil, ErrParse
			}
		} else {
			p.depth--
		}
	}
	return t, nil
}

// charge accounts n retained bytes, or stops the read when the limit would be passed.
func (p *nbParser) charge(n int) error {
	if p.used+int64(n) > p.budget {
		return errNotebookStop
	}
	p.used += int64(n)
	return nil
}

// skip skips the value that starts with the token t.
func (p *nbParser) skip(t json.Token) error {
	d, ok := t.(json.Delim)
	if !ok || (d != '{' && d != '[') {
		return nil
	}
	for target := p.depth - 1; p.depth > target; {
		if _, err := p.next(); err != nil {
			return err
		}
	}
	return nil
}

// members calls fn for each member of the object whose '{' was read, with the key.
// fn must consume the value.
func (p *nbParser) members(fn func(key string) error) error {
	for p.dec.More() {
		kt, err := p.next()
		if err != nil {
			return err
		}
		key, ok := kt.(string)
		if !ok {
			return ErrParse
		}
		if err := fn(key); err != nil {
			return err
		}
	}
	_, err := p.next() // '}'
	return err
}

// elements calls fn for each element of the array whose '[' was read, with its first
// token. fn must consume the element.
func (p *nbParser) elements(fn func(t json.Token) error) error {
	for p.dec.More() {
		t, err := p.next()
		if err != nil {
			return err
		}
		if err := fn(t); err != nil {
			return err
		}
	}
	_, err := p.next() // ']'
	return err
}

func isDelim(t json.Token, d json.Delim) bool {
	x, ok := t.(json.Delim)
	return ok && x == d
}

// text reads a value that is a string or an array of strings, joined with sep; any
// other value is skipped and gives "". The text is charged to the budget.
func (p *nbParser) text(t json.Token, sep string) (string, error) {
	switch {
	case isDelim(t, '['):
		var sb strings.Builder
		wrote := false // an element was written, even an empty one
		err := p.elements(func(e json.Token) error {
			s, ok := e.(string)
			if !ok {
				return p.skip(e)
			}
			add := len(s)
			if wrote {
				add += len(sep)
			}
			if err := p.charge(add); err != nil {
				return err
			}
			if wrote {
				sb.WriteString(sep)
			}
			wrote = true
			sb.WriteString(s)
			return nil
		})
		return sb.String(), err
	case isDelim(t, '{'):
		return "", p.skip(t)
	}
	s, ok := t.(string)
	if !ok {
		return "", nil
	}
	if err := p.charge(len(s)); err != nil {
		return "", err
	}
	return s, nil
}

// notebook reads the whole document. On errNotebookStop the cells read so far are
// returned with the error.
func (p *nbParser) notebook() (Notebook, error) {
	t, err := p.next()
	if err != nil || !isDelim(t, '{') {
		return Notebook{}, ErrParse
	}
	have := false
	err = p.members(func(key string) error {
		t, err := p.next()
		if err != nil {
			return err
		}
		if key != "cells" {
			return p.skip(t)
		}
		p.cells, have = nil, false
		p.used = 0
		if !isDelim(t, '[') {
			return p.skip(t)
		}
		have = true
		return p.elements(p.cell)
	})
	nb := Notebook{Cells: p.cells}
	if err != nil {
		return nb, err
	}
	if !have {
		return Notebook{}, ErrParse
	}
	if _, err := p.dec.Token(); err != io.EOF {
		return Notebook{}, ErrParse
	}
	return nb, nil
}

// cell reads one element of "cells".
func (p *nbParser) cell(t json.Token) error {
	if len(p.cells) >= MaxNodes {
		return ErrParse
	}
	p.cells = append(p.cells, NotebookCell{})
	i := len(p.cells) - 1
	if !isDelim(t, '{') {
		p.cells[i].Malformed = true
		return p.skip(t)
	}
	var srcLen, outLen int
	return p.members(func(key string) error {
		t, err := p.next()
		if err != nil {
			return err
		}
		switch key {
		case "source":
			p.used -= int64(srcLen)
			p.cells[i].Source = ""
			s, err := p.text(t, "")
			p.cells[i].Source, srcLen = s, len(s)
			return err
		case "outputs":
			p.used -= int64(outLen)
			p.cells[i].Outputs = ""
			s, err := p.outputs(t)
			p.cells[i].Outputs, outLen = stripANSI(s), len(s)
			return err
		}
		return p.skip(t)
	})
}

// outputs joins the text of every output of a cell, each output starting on its own
// line. On a stop it returns what was joined so far.
func (p *nbParser) outputs(t json.Token) (string, error) {
	if !isDelim(t, '[') {
		return "", p.skip(t)
	}
	var sb strings.Builder
	piece := func(s string) error {
		if s == "" {
			return nil
		}
		nl := sb.Len() > 0 && !strings.HasSuffix(sb.String(), "\n")
		if nl {
			if err := p.charge(1); err != nil {
				return err
			}
			sb.WriteByte('\n')
		}
		sb.WriteString(s) // already charged when read
		return nil
	}
	err := p.elements(func(e json.Token) error {
		if !isDelim(e, '{') {
			return p.skip(e)
		}
		var text, plain, tb string
		err := p.members(func(key string) error {
			t, err := p.next()
			if err != nil {
				return err
			}
			switch key {
			case "text":
				p.used -= int64(len(text))
				text = ""
				text, err = p.text(t, "")
				return err
			case "data":
				if !isDelim(t, '{') {
					return p.skip(t)
				}
				return p.members(func(mime string) error {
					t, err := p.next()
					if err != nil {
						return err
					}
					if mime != "text/plain" {
						return p.skip(t) // images and other payloads are never kept
					}
					p.used -= int64(len(plain))
					plain = ""
					plain, err = p.text(t, "")
					return err
				})
			case "traceback":
				p.used -= int64(len(tb))
				tb = ""
				tb, err = p.text(t, "\n")
				return err
			}
			return p.skip(t)
		})
		if err != nil {
			return err
		}
		for _, s := range []string{text, plain, tb} {
			// the pieces were charged when read; only the separator is charged here
			if err := piece(s); err != nil {
				return err
			}
		}
		return nil
	})
	return sb.String(), err
}

// stripANSI removes ANSI escape sequences: CSI (ESC [ parameters, intermediates, a final
// byte) and OSC (ESC ] ... BEL or ESC \). Line breaks are kept, so line numbers do not
// change. An escape that is not a complete sequence is left as it is.
func stripANSI(s string) string {
	i := strings.IndexByte(s, 0x1b)
	if i < 0 {
		return s
	}
	var sb strings.Builder
	sb.Grow(len(s))
	sb.WriteString(s[:i])
	for i < len(s) {
		n, nls := escapeLen(s, i)
		if n == 0 {
			sb.WriteByte(s[i])
			i++
			continue
		}
		sb.WriteString(strings.Repeat("\n", nls))
		i += n
	}
	return sb.String()
}

// maxOSC is the longest OSC sequence stripped.
const maxOSC = 4096

// escapeLen returns the length of the escape sequence at s[i] (0 when s[i] does not
// start a complete one) and the number of line breaks inside it.
func escapeLen(s string, i int) (n, newlines int) {
	if s[i] != 0x1b || i+1 >= len(s) {
		return 0, 0
	}
	switch s[i+1] {
	case '[':
		j := i + 2
		for j < len(s) && s[j] >= 0x30 && s[j] <= 0x3f {
			j++
		}
		for j < len(s) && s[j] >= 0x20 && s[j] <= 0x2f {
			j++
		}
		if j < len(s) && s[j] >= 0x40 && s[j] <= 0x7e {
			return j + 1 - i, 0
		}
	case ']':
		// An OSC that does not end within maxOSC bytes is incomplete, so a run of
		// unterminated starts is not rescanned to the end of the text each time.
		for j := i + 2; j < len(s) && j-i <= maxOSC; j++ {
			switch {
			case s[j] == 0x07:
				return j + 1 - i, strings.Count(s[i:j], "\n")
			case s[j] == 0x1b && j+1 < len(s) && s[j+1] == '\\':
				return j + 2 - i, strings.Count(s[i:j], "\n")
			}
		}
	}
	return 0, 0
}

// ParseIPYNB reads a Jupyter notebook (nbformat JSON) into one object
//
//	{cells: [ {source: [line, ...], outputs: [line, ...]}, ... ]}
//
// where every array element is one text line with its line break stripped. The Line
// of a source element is its 1-based line in the cell's source; the Line of an
// outputs element is its 1-based line in the cell's outputs joined in order. The
// cell keeps its position in cells even when it is empty or malformed, so the index
// of a cell in the tree is its index in the notebook; a cell that is not an object is
// a KindOther placeholder and a field of the wrong type is skipped, never an error.
//
// The text is read by ReadNotebook (see there for what a cell holds and what is
// skipped); outputs have ANSI escape sequences removed. A file that is not JSON, is not
// an object or has no "cells" array gives ErrParse. Nesting and size are capped like
// every other parser. A BOM is tolerated.
func ParseIPYNB(data []byte) (*Node, error) {
	n, _, err := ParseIPYNBReader(bytes.NewReader(data), math.MaxInt64, math.MaxInt64)
	return n, err
}

// ParseIPYNBReader is ParseIPYNB reading from r with the limits of ReadNotebook. The
// bool is true when the retained text hit maxText and the tree holds only what was read
// before.
func ParseIPYNBReader(r io.Reader, maxText, maxRaw int64) (*Node, bool, error) {
	nb, err := ReadNotebook(r, maxText, maxRaw)
	if err != nil {
		return nil, false, err
	}
	var b builder
	root, err := b.node(KindObject, 1)
	if err != nil {
		return nil, false, err
	}
	list, err := b.node(KindArray, 1)
	if err != nil {
		return nil, false, err
	}
	addKid(root, "cells", list)
	for _, c := range nb.Cells {
		cell, err := notebookCell(&b, c)
		if err != nil {
			return nil, false, err
		}
		addKid(list, "", cell)
	}
	return root, nb.Truncated, nil
}

func notebookCell(b *builder, c NotebookCell) (*Node, error) {
	if c.Malformed {
		return b.node(KindOther, 1)
	}
	cell, err := b.node(KindObject, 1)
	if err != nil {
		return nil, err
	}
	src, err := lineArray(b, 1, c.Source)
	if err != nil {
		return nil, err
	}
	addKid(cell, "source", src)
	out, err := lineArray(b, 1, c.Outputs)
	if err != nil {
		return nil, err
	}
	addKid(cell, "outputs", out)
	return cell, nil
}

// lineArray makes an array node with one string element per line of text. Empty lines
// are kept so that index plus one is the line number.
func lineArray(b *builder, at int, text string) (*Node, error) {
	arr, err := b.node(KindArray, at)
	if err != nil {
		return nil, err
	}
	for i := 1; text != ""; i++ {
		line := text
		if j := strings.IndexByte(text, '\n'); j >= 0 {
			line, text = text[:j], text[j+1:]
		} else {
			text = ""
		}
		n, err := b.node(KindString, i)
		if err != nil {
			return nil, err
		}
		n.Str = strings.TrimSuffix(line, "\r")
		addKid(arr, "", n)
	}
	return arr, nil
}
