package parse

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
)

var bom = []byte("\xef\xbb\xbf")

// ParseJSON parses one JSON value from the token stream of encoding/json. Only
// strings are kept as values; numbers, booleans and null become KindOther nodes.
func ParseJSON(data []byte) (*Node, error) {
	data = bytes.TrimPrefix(data, bom)
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	lc := newLineCounter(data)
	b := &builder{}

	type frame struct {
		n       *Node
		key     string
		haveKey bool
	}
	var (
		stack []frame
		root  *Node
	)
	// attach places a finished value into the open container, or makes it the root.
	attach := func(v *Node) error {
		if len(stack) == 0 {
			if root != nil {
				return ErrParse
			}
			root = v
			return nil
		}
		top := &stack[len(stack)-1]
		if top.n.Kind == KindObject {
			if !top.haveKey {
				return ErrParse
			}
			addKid(top.n, top.key, v)
			top.haveKey = false
			return nil
		}
		addKid(top.n, "", v)
		return nil
	}
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, ErrParse
		}
		line := lc.at(int(dec.InputOffset()))
		switch t := tok.(type) {
		case json.Delim:
			switch t {
			case '{', '[':
				if len(stack) >= MaxDepth {
					return nil, ErrParse
				}
				k := KindObject
				if t == '[' {
					k = KindArray
				}
				n, err := b.node(k, line)
				if err != nil {
					return nil, err
				}
				if err := attach(n); err != nil {
					return nil, err
				}
				stack = append(stack, frame{n: n})
			default: // '}' or ']'
				if len(stack) == 0 {
					return nil, ErrParse
				}
				stack = stack[:len(stack)-1]
			}
		case string:
			if len(stack) > 0 {
				top := &stack[len(stack)-1]
				if top.n.Kind == KindObject && !top.haveKey {
					top.key, top.haveKey = t, true
					continue
				}
			}
			n, err := b.node(KindString, line)
			if err != nil {
				return nil, err
			}
			n.Str = t
			if err := attach(n); err != nil {
				return nil, err
			}
		default: // number, boolean, null
			n, err := b.node(KindOther, line)
			if err != nil {
				return nil, err
			}
			if err := attach(n); err != nil {
				return nil, err
			}
		}
	}
	if root == nil || len(stack) != 0 {
		return nil, ErrParse
	}
	return root, nil
}

// ParseJSONC parses JSON with // and /* */ comments and trailing commas. Comments are
// blanked out and newlines kept, so every value keeps its line.
func ParseJSONC(data []byte) (*Node, error) {
	clean, err := stripJSONC(bytes.TrimPrefix(data, bom))
	if err != nil {
		return nil, err
	}
	return ParseJSON(clean)
}

// stripJSONC returns data with comments replaced by spaces and trailing commas
// removed. Strings are left alone.
func stripJSONC(data []byte) ([]byte, error) {
	out := make([]byte, len(data))
	copy(out, data)
	comma := -1 // index of a comma not yet followed by another token
	for i := 0; i < len(out); {
		c := out[i]
		switch {
		case c == '"':
			comma = -1
			i++
			for i < len(out) && out[i] != '"' {
				if out[i] == '\\' {
					i++
				}
				if i < len(out) && out[i] == '\n' {
					return nil, ErrParse
				}
				i++
			}
			if i >= len(out) {
				return nil, ErrParse
			}
			i++
		case c == '/' && i+1 < len(out) && out[i+1] == '/':
			for i < len(out) && out[i] != '\n' {
				out[i] = ' '
				i++
			}
		case c == '/' && i+1 < len(out) && out[i+1] == '*':
			j := bytes.Index(out[i+2:], []byte("*/"))
			if j < 0 {
				return nil, ErrParse
			}
			end := i + 2 + j + 2
			for ; i < end; i++ {
				if out[i] != '\n' {
					out[i] = ' '
				}
			}
		case c == ',':
			comma = i
			i++
		case c == ']' || c == '}':
			if comma >= 0 {
				out[comma] = ' '
			}
			comma = -1
			i++
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			i++
		default:
			comma = -1
			i++
		}
	}
	return out, nil
}
