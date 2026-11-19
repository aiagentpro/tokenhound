package parse

import (
	"bytes"
	"strings"
)

// ParseINI parses an INI file: [section] headers, key=value or key: value lines and
// ; or # comment lines. Keys before the first section sit at the top level; each
// section is an object. Values are the text after the separator, trimmed, with one
// pair of surrounding quotes removed. A line that is none of these is malformed.
func ParseINI(data []byte) (*Node, error) {
	data = bytes.TrimPrefix(data, bom)
	var b builder
	root, err := b.node(KindObject, 1)
	if err != nil {
		return nil, err
	}
	cur := root
	line := 0
	for raw := range bytes.Lines(data) {
		line++
		text := strings.TrimSpace(string(raw))
		if text == "" || text[0] == ';' || text[0] == '#' {
			continue
		}
		if text[0] == '[' {
			name, ok := strings.CutSuffix(text, "]")
			if !ok {
				return nil, ErrParse
			}
			sec, err := b.node(KindObject, line)
			if err != nil {
				return nil, err
			}
			addKid(root, strings.TrimSpace(name[1:]), sec)
			cur = sec
			continue
		}
		i := strings.IndexAny(text, "=:")
		if i <= 0 {
			return nil, ErrParse
		}
		key := strings.TrimSpace(text[:i])
		if key == "" {
			return nil, ErrParse
		}
		n, err := b.node(KindString, line)
		if err != nil {
			return nil, err
		}
		n.Str = unquote(strings.TrimSpace(text[i+1:]))
		addKid(cur, key, n)
	}
	return root, nil
}

// unquote removes one pair of matching surrounding quotes.
func unquote(s string) string {
	if len(s) >= 2 && (s[0] == '"' || s[0] == '\'') && s[len(s)-1] == s[0] {
		return s[1 : len(s)-1]
	}
	return s
}
