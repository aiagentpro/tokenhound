package agenthook

import (
	"bytes"
	"encoding/json"
	"errors"
	"unicode/utf8"
)

// Node kinds of the JSON tree.
const (
	kindScalar = iota
	kindObject
	kindArray
)

// bom is the UTF-8 byte order mark, kept when a file starts with it.
var bom = []byte("\xef\xbb\xbf")

// node is one JSON value. A scalar keeps its literal bytes; a container read from a
// file keeps its source span in raw and is written back from it until it is dirty.
type node struct {
	kind    int
	raw     []byte
	members []member // objects, in file order
	elems   []*node  // arrays
	dirty   bool
}

// member is one object key (its literal bytes, escapes kept) and value.
type member struct {
	key  []byte
	name string
	val  *node
}

// document is a parsed settings file: the bytes around the root value, the root and
// the layout to render changed containers in.
type document struct {
	lead, trail []byte
	root        *node
	indent, nl  string
}

// syntaxError is invalid JSON at a 1-based line and column.
type syntaxError struct{ line, col int }

func (e *syntaxError) Error() string { return "agenthook: invalid JSON" }

// newDocument is the document of a missing or empty file: an empty object in the
// default layout (two spaces, LF, a trailing newline).
func newDocument() *document {
	return &document{root: &node{kind: kindObject}, trail: []byte("\n"), indent: "  ", nl: "\n"}
}

// parseDocument parses data. Empty or whitespace-only data is an empty object. Invalid
// JSON is a *syntaxError carrying only a position, never file content.
func parseDocument(data []byte) (*document, error) {
	lead := []byte(nil)
	body := data
	if bytes.HasPrefix(body, bom) {
		lead, body = bom, body[len(bom):]
	}
	if len(bytes.TrimSpace(body)) == 0 {
		d := newDocument()
		d.lead = lead
		return d, nil
	}
	var probe json.RawMessage
	if err := json.Unmarshal(body, &probe); err != nil {
		off := int64(1)
		var syn *json.SyntaxError
		if errors.As(err, &syn) {
			off = syn.Offset
		}
		line, col := position(body, off)
		return nil, &syntaxError{line: line, col: col}
	}
	p := &parser{data: body}
	p.space()
	start := p.pos
	root := p.value()
	end := p.pos
	d := &document{
		lead:   append(lead, body[:start]...),
		trail:  body[end:],
		root:   root,
		indent: detectIndent(body),
		nl:     "\n",
	}
	if bytes.Contains(body, []byte("\r\n")) {
		d.nl = "\r\n"
	}
	return d, nil
}

// position turns the byte count of a json.SyntaxError (bytes read up to and including
// the offending one) into a 1-based line and column.
func position(data []byte, off int64) (line, col int) {
	n := min(max(int(off), 1), len(data))
	before := data[:n-1]
	line = 1 + bytes.Count(before, []byte("\n"))
	col = utf8.RuneCount(before[bytes.LastIndexByte(before, '\n')+1:]) + 1
	return line, col
}

// detectIndent returns the leading whitespace of the first indented line, or two
// spaces when no line is indented.
func detectIndent(data []byte) string {
	for _, line := range bytes.Split(data, []byte("\n")) {
		trimmed := bytes.TrimLeft(line, " \t")
		if len(trimmed) == len(line) || len(bytes.TrimSpace(trimmed)) == 0 {
			continue
		}
		return string(line[:len(line)-len(trimmed)])
	}
	return "  "
}

// render writes the document: unchanged subtrees as they were read, changed
// containers in the document's layout.
func (d *document) render() []byte {
	var b bytes.Buffer
	b.Write(d.lead)
	d.write(&b, d.root, 0)
	b.Write(d.trail)
	return b.Bytes()
}

func (d *document) write(b *bytes.Buffer, n *node, depth int) {
	if n.kind == kindScalar || (n.raw != nil && !n.dirty) {
		b.Write(n.raw)
		return
	}
	open, closing, count := byte('{'), byte('}'), len(n.members)
	if n.kind == kindArray {
		open, closing, count = '[', ']', len(n.elems)
	}
	b.WriteByte(open)
	if count == 0 {
		b.WriteByte(closing)
		return
	}
	for i := range count {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(d.nl)
		d.pad(b, depth+1)
		if n.kind == kindObject {
			m := n.members[i]
			b.Write(m.key)
			b.WriteString(": ")
			d.write(b, m.val, depth+1)
		} else {
			d.write(b, n.elems[i], depth+1)
		}
	}
	b.WriteString(d.nl)
	d.pad(b, depth)
	b.WriteByte(closing)
}

func (d *document) pad(b *bytes.Buffer, depth int) {
	for range depth {
		b.WriteString(d.indent)
	}
}

// parser reads JSON that encoding/json already validated, recording source spans.
type parser struct {
	data []byte
	pos  int
}

func (p *parser) space() {
	for p.pos < len(p.data) {
		switch p.data[p.pos] {
		case ' ', '\t', '\n', '\r':
			p.pos++
		default:
			return
		}
	}
}

func (p *parser) value() *node {
	start := p.pos
	switch p.data[p.pos] {
	case '{':
		n := &node{kind: kindObject}
		p.pos++
		p.space()
		for p.data[p.pos] != '}' {
			key := p.str()
			var name string
			_ = json.Unmarshal(key, &name) // validated above
			p.space()
			p.pos++ // ':'
			p.space()
			n.members = append(n.members, member{key: key, name: name, val: p.value()})
			p.space()
			if p.data[p.pos] == ',' {
				p.pos++
				p.space()
			}
		}
		p.pos++
		n.raw = p.data[start:p.pos]
		return n
	case '[':
		n := &node{kind: kindArray}
		p.pos++
		p.space()
		for p.data[p.pos] != ']' {
			n.elems = append(n.elems, p.value())
			p.space()
			if p.data[p.pos] == ',' {
				p.pos++
				p.space()
			}
		}
		p.pos++
		n.raw = p.data[start:p.pos]
		return n
	case '"':
		return &node{kind: kindScalar, raw: p.str()}
	}
	for p.pos < len(p.data) {
		switch p.data[p.pos] {
		case ',', ']', '}', ' ', '\t', '\n', '\r':
			return &node{kind: kindScalar, raw: p.data[start:p.pos]}
		}
		p.pos++
	}
	return &node{kind: kindScalar, raw: p.data[start:p.pos]}
}

// str reads one string literal and returns its bytes, quotes included.
func (p *parser) str() []byte {
	start := p.pos
	p.pos++
	for p.data[p.pos] != '"' {
		if p.data[p.pos] == '\\' {
			p.pos++
		}
		p.pos++
	}
	p.pos++
	return p.data[start:p.pos]
}

// get returns the index and value of key in an object (the last one when a key
// repeats, as JSON.parse reads it), or -1.
func (n *node) get(key string) (int, *node) {
	for i := len(n.members) - 1; i >= 0; i-- {
		if n.members[i].name == key {
			return i, n.members[i].val
		}
	}
	return -1, nil
}

// set replaces the value of key, or appends key at the end.
func (n *node) set(key string, val *node) {
	if i, _ := n.get(key); i >= 0 {
		n.members[i].val = val
	} else {
		n.members = append(n.members, member{key: stringNode(key).raw, name: key, val: val})
	}
	n.dirty = true
}

// del removes the member or element at i.
func (n *node) del(i int) {
	if n.kind == kindObject {
		n.members = append(n.members[:i], n.members[i+1:]...)
	} else {
		n.elems = append(n.elems[:i], n.elems[i+1:]...)
	}
	n.dirty = true
}

// str returns the value of a string scalar.
func (n *node) str() (string, bool) {
	if n == nil || n.kind != kindScalar || len(n.raw) == 0 || n.raw[0] != '"' {
		return "", false
	}
	var s string
	if json.Unmarshal(n.raw, &s) != nil {
		return "", false
	}
	return s, true
}

// stringNode is a new string scalar, encoded without HTML escaping.
func stringNode(s string) *node {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s) // a string always encodes
	return &node{kind: kindScalar, raw: bytes.TrimSuffix(b.Bytes(), []byte("\n"))}
}

// field is one key and value of a new object.
type field struct {
	key string
	val *node
}

// objectNode is a new object of fields, in order.
func objectNode(fields ...field) *node {
	n := &node{kind: kindObject}
	for _, f := range fields {
		n.set(f.key, f.val)
	}
	return n
}
