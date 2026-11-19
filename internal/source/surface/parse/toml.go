package parse

import (
	"bytes"
	"strconv"
	"strings"
	"unicode/utf8"
)

// ParseTOML parses the TOML subset agent configs use: tables, arrays of tables,
// dotted keys, basic and literal strings (also multi-line), scalars (kept as their
// text), arrays and inline tables. Dates and numbers are not validated beyond their
// first character.
func ParseTOML(data []byte) (*Node, error) {
	p := &tomlParser{data: bytes.TrimPrefix(data, bom), line: 1}
	root, err := p.b.node(KindObject, 1)
	if err != nil {
		return nil, err
	}
	cur := root
	for {
		p.skipBlank()
		if p.eof() {
			return root, nil
		}
		if p.peek() == '[' {
			t, err := p.header(root)
			if err != nil {
				return nil, err
			}
			cur = t
			if err := p.endOfLine(); err != nil {
				return nil, err
			}
			continue
		}
		if err := p.keyValue(cur, 0); err != nil {
			return nil, err
		}
		if err := p.endOfLine(); err != nil {
			return nil, err
		}
	}
}

type tomlParser struct {
	data []byte
	i    int
	line int
	b    builder
}

func (p *tomlParser) eof() bool { return p.i >= len(p.data) }

func (p *tomlParser) peek() byte {
	if p.eof() {
		return 0
	}
	return p.data[p.i]
}

func (p *tomlParser) next() byte {
	c := p.data[p.i]
	p.i++
	if c == '\n' {
		p.line++
	}
	return c
}

// skipSpace skips spaces and tabs.
func (p *tomlParser) skipSpace() {
	for !p.eof() && (p.peek() == ' ' || p.peek() == '\t') {
		p.i++
	}
}

// skipBlank skips whitespace, newlines and comments.
func (p *tomlParser) skipBlank() {
	for !p.eof() {
		switch p.peek() {
		case ' ', '\t', '\r', '\n':
			p.next()
		case '#':
			p.skipComment()
		default:
			return
		}
	}
}

func (p *tomlParser) skipComment() {
	for !p.eof() && p.peek() != '\n' {
		p.i++
	}
}

// endOfLine requires the rest of the line to be empty or a comment.
func (p *tomlParser) endOfLine() error {
	p.skipSpace()
	if p.eof() {
		return nil
	}
	switch p.peek() {
	case '#':
		p.skipComment()
		return nil
	case '\r':
		p.i++
		if p.peek() != '\n' {
			return ErrParse
		}
		p.next()
		return nil
	case '\n':
		p.next()
		return nil
	}
	return ErrParse
}

// header reads [a.b] or [[a.b]] and returns the table to fill.
func (p *tomlParser) header(root *Node) (*Node, error) {
	p.i++ // [
	array := false
	if p.peek() == '[' {
		array = true
		p.i++
	}
	keys, err := p.keyPath()
	if err != nil {
		return nil, err
	}
	p.skipSpace()
	if p.peek() != ']' {
		return nil, ErrParse
	}
	p.i++
	if array {
		if p.peek() != ']' {
			return nil, ErrParse
		}
		p.i++
	}
	line := p.line
	cur := root
	for i, k := range keys {
		last := i == len(keys)-1
		switch {
		case last && array:
			arr := lastKid(cur, k, KindArray)
			if arr == nil {
				if arr, err = p.add(cur, k, KindArray, line); err != nil {
					return nil, err
				}
			}
			cur, err = p.addTo(arr, KindObject, line)
		default:
			cur, err = p.table(cur, k, line)
		}
		if err != nil {
			return nil, err
		}
	}
	return cur, nil
}

// table returns the object named k under parent (the last element when k names an
// array of tables), creating it when missing.
func (p *tomlParser) table(parent *Node, k string, line int) (*Node, error) {
	if kid := lastKid(parent, k, KindObject); kid != nil {
		return kid, nil
	}
	if arr := lastKid(parent, k, KindArray); arr != nil {
		if n := len(arr.Kids); n > 0 && arr.Kids[n-1].Kind == KindObject {
			return arr.Kids[n-1], nil
		}
		return nil, ErrParse
	}
	return p.add(parent, k, KindObject, line)
}

func lastKid(parent *Node, key string, kind Kind) *Node {
	key = cutKey(key)
	for i := len(parent.Kids) - 1; i >= 0; i-- {
		if parent.Kind == KindObject && parent.Keys[i] == key && parent.Kids[i].Kind == kind {
			return parent.Kids[i]
		}
	}
	return nil
}

func (p *tomlParser) add(parent *Node, key string, kind Kind, line int) (*Node, error) {
	n, err := p.b.node(kind, line)
	if err != nil {
		return nil, err
	}
	addKid(parent, key, n)
	return n, nil
}

func (p *tomlParser) addTo(arr *Node, kind Kind, line int) (*Node, error) {
	n, err := p.b.node(kind, line)
	if err != nil {
		return nil, err
	}
	addKid(arr, "", n)
	return n, nil
}

// keyPath reads a dotted key.
func (p *tomlParser) keyPath() ([]string, error) {
	var keys []string
	for {
		p.skipSpace()
		k, err := p.key()
		if err != nil {
			return nil, err
		}
		keys = append(keys, k)
		if len(keys) > MaxDepth {
			return nil, ErrParse
		}
		p.skipSpace()
		if p.peek() != '.' {
			return keys, nil
		}
		p.i++
	}
}

func (p *tomlParser) key() (string, error) {
	switch p.peek() {
	case '"':
		p.i++
		return p.basicString(false)
	case '\'':
		p.i++
		return p.literalString(false)
	}
	start := p.i
	for !p.eof() {
		c := p.peek()
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-' {
			p.i++
			continue
		}
		break
	}
	if p.i == start {
		return "", ErrParse
	}
	return string(p.data[start:p.i]), nil
}

// keyValue reads key = value into table.
func (p *tomlParser) keyValue(table *Node, depth int) error {
	keys, err := p.keyPath()
	if err != nil {
		return err
	}
	p.skipSpace()
	if p.peek() != '=' {
		return ErrParse
	}
	p.i++
	p.skipSpace()
	line := p.line
	cur := table
	for _, k := range keys[:len(keys)-1] {
		if cur, err = p.table(cur, k, line); err != nil {
			return err
		}
	}
	return p.value(cur, keys[len(keys)-1], depth)
}

// value reads a value and adds it to parent under key (array elements use "").
func (p *tomlParser) value(parent *Node, key string, depth int) error {
	if depth > MaxDepth {
		return ErrParse
	}
	if p.eof() {
		return ErrParse
	}
	line := p.line
	switch c := p.peek(); c {
	case '"', '\'':
		s, err := p.stringValue(c)
		if err != nil {
			return err
		}
		n, err := p.add(parent, key, KindString, line)
		if err != nil {
			return err
		}
		n.Str = s
		return nil
	case '[':
		p.i++
		arr, err := p.add(parent, key, KindArray, line)
		if err != nil {
			return err
		}
		for {
			p.skipBlank()
			if p.peek() == ']' {
				p.i++
				return nil
			}
			if p.eof() {
				return ErrParse
			}
			if err := p.value(arr, "", depth+1); err != nil {
				return err
			}
			p.skipBlank()
			switch p.peek() {
			case ',':
				p.i++
			case ']':
			default:
				return ErrParse
			}
		}
	case '{':
		p.i++
		obj, err := p.add(parent, key, KindObject, line)
		if err != nil {
			return err
		}
		for first := true; ; first = false {
			p.skipSpace()
			if p.peek() == '}' {
				p.i++
				return nil
			}
			if !first {
				if p.peek() != ',' {
					return ErrParse
				}
				p.i++
				p.skipSpace()
			}
			if p.eof() {
				return ErrParse
			}
			if err := p.keyValue(obj, depth+1); err != nil {
				return err
			}
		}
	}
	start := p.i
	for !p.eof() {
		c := p.peek()
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.IndexByte("_+-.:", c) >= 0 {
			p.i++
			continue
		}
		break
	}
	tok := string(p.data[start:p.i])
	if tok == "" {
		return ErrParse
	}
	c := tok[0]
	numeric := c >= '0' && c <= '9' || c == '+' || c == '-'
	if !numeric && tok != "true" && tok != "false" && tok != "inf" && tok != "nan" {
		return ErrParse
	}
	n, err := p.add(parent, key, KindString, line)
	if err != nil {
		return err
	}
	n.Str = tok
	return nil
}

func (p *tomlParser) stringValue(q byte) (string, error) {
	triple := p.i+2 < len(p.data) && p.data[p.i+1] == q && p.data[p.i+2] == q
	if triple {
		p.i += 3
		// A newline right after the opening quotes is dropped.
		if p.peek() == '\r' && p.i+1 < len(p.data) && p.data[p.i+1] == '\n' {
			p.i++
		}
		if p.peek() == '\n' {
			p.next()
		}
	} else {
		p.i++
	}
	if q == '"' {
		return p.basicString(triple)
	}
	return p.literalString(triple)
}

// literalString reads up to the closing quote(s); the opening quote is consumed.
func (p *tomlParser) literalString(triple bool) (string, error) {
	start := p.i
	for !p.eof() {
		c := p.peek()
		if c == '\'' {
			if !triple {
				s := string(p.data[start:p.i])
				p.i++
				return s, nil
			}
			if p.i+2 < len(p.data) && p.data[p.i+1] == '\'' && p.data[p.i+2] == '\'' {
				s := string(p.data[start:p.i])
				p.i += 3
				return s, nil
			}
		}
		if c == '\n' && !triple {
			return "", ErrParse
		}
		p.next()
	}
	return "", ErrParse
}

// basicString reads an escaped string; the opening quote is consumed.
func (p *tomlParser) basicString(triple bool) (string, error) {
	var sb strings.Builder
	for !p.eof() {
		c := p.peek()
		switch {
		case c == '"':
			if !triple {
				p.i++
				return sb.String(), nil
			}
			if p.i+2 < len(p.data) && p.data[p.i+1] == '"' && p.data[p.i+2] == '"' {
				p.i += 3
				return sb.String(), nil
			}
			sb.WriteByte(p.next())
		case c == '\n' && !triple:
			return "", ErrParse
		case c == '\\':
			p.i++
			if p.eof() {
				return "", ErrParse
			}
			e := p.next()
			switch e {
			case 'b':
				sb.WriteByte('\b')
			case 't':
				sb.WriteByte('\t')
			case 'n':
				sb.WriteByte('\n')
			case 'f':
				sb.WriteByte('\f')
			case 'r':
				sb.WriteByte('\r')
			case '"', '\\':
				sb.WriteByte(e)
			case 'u', 'U':
				w := 4
				if e == 'U' {
					w = 8
				}
				if p.i+w > len(p.data) {
					return "", ErrParse
				}
				v, err := strconv.ParseUint(string(p.data[p.i:p.i+w]), 16, 32)
				if err != nil || !utf8.ValidRune(rune(v)) {
					return "", ErrParse
				}
				p.i += w
				sb.WriteRune(rune(v))
			case '\n', ' ', '\t', '\r':
				if !triple {
					return "", ErrParse
				}
				// A line-ending backslash trims the newline and the whitespace after it.
				p.i--
				if e == '\n' {
					p.line--
				}
				for !p.eof() && strings.IndexByte(" \t\r\n", p.peek()) >= 0 {
					p.next()
				}
			default:
				return "", ErrParse
			}
		default:
			sb.WriteByte(p.next())
		}
	}
	return "", ErrParse
}
