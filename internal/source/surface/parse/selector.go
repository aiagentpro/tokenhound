package parse

import (
	"errors"
	"strconv"
	"strings"
)

// ErrSelector is returned for a selector that is not valid.
var ErrSelector = errors.New("surface parse: invalid field selector")

type segment struct {
	name string // literal key; empty for * and **
	star bool   // *: every key of an object
	deep bool   // **: every string at or below the node (last segment only)
	arr  bool   // []: every element of the array the segment names
}

// Selector picks values from a Node tree: a.b names keys, [] after a name takes every
// element of that array, * takes every key of an object and ** as the last part takes
// every string at any depth below that point (the node itself when it is a string).
type Selector struct {
	text string
	segs []segment
}

// String returns the selector as written.
func (s Selector) String() string { return s.text }

// ParseSelector parses a selector such as "permissions.allow[]" or "mcpServers.*.env.*".
func ParseSelector(text string) (Selector, error) {
	if text == "" || len(text) > 256 {
		return Selector{}, ErrSelector
	}
	parts := strings.Split(text, ".")
	sel := Selector{text: text}
	for i, p := range parts {
		var sg segment
		if rest, ok := strings.CutSuffix(p, "[]"); ok {
			sg.arr = true
			p = rest
		}
		switch {
		case p == "**":
			if sg.arr || i != len(parts)-1 {
				return Selector{}, ErrSelector
			}
			sg.deep = true
		case p == "*":
			sg.star = true
		case p == "" || strings.ContainsAny(p, "[]*"):
			return Selector{}, ErrSelector
		default:
			sg.name = p
		}
		sel.segs = append(sel.segs, sg)
	}
	return sel, nil
}

// Item is one string value selected from a file.
type Item struct {
	// Key is the object key of a member of a Group; empty otherwise.
	Key   string
	Value string
	// Line is the 1-based source line of the value.
	Line int
}

// Match is one selected unit: either a single string (an array element, a named key
// or a ** leaf) or a Group, the string members of one object reached by a trailing *.
type Match struct {
	// Field is the concrete field path, for example "permissions.allow[3]"; for a
	// Group it is the path of the parent object ("mcpServers.github.env").
	Field string
	Group bool
	Items []Item
}

// Select returns the matches of every selector in a tree, in selector order and then
// document order. A field selected twice is returned once.
func Select(root *Node, sels []Selector) []Match {
	if root == nil {
		return nil
	}
	var out []Match
	seen := map[any]bool{}
	for _, sel := range sels {
		w := walker{seen: seen, out: &out}
		w.walk(root, sel.segs, "")
	}
	return out
}

type walker struct {
	seen map[any]bool
	out  *[]Match
}

// groupKey marks a map group in the seen set, by its parent node.
type groupKey struct{ n *Node }

// emit records m once per node: a value reached by two selectors is returned once, but
// two values whose rendered fields are equal (duplicate keys) are both returned.
func (w walker) emit(m Match, n *Node) {
	var k any = n
	if m.Group {
		k = groupKey{n}
	}
	if w.seen[k] {
		return
	}
	w.seen[k] = true
	*w.out = append(*w.out, m)
}

func join(path, key string) string {
	if path == "" {
		return key
	}
	return path + "." + key
}

func (w walker) walk(n *Node, segs []segment, path string) {
	if len(segs) == 0 {
		if n.Kind == KindString {
			w.emit(Match{Field: path, Items: []Item{{Value: n.Str, Line: n.Line}}}, n)
		}
		return
	}
	sg, rest := segs[0], segs[1:]
	if sg.deep {
		w.leaves(n, path, 0)
		return
	}
	if n.Kind != KindObject {
		return
	}
	if sg.star && !sg.arr && len(rest) == 0 {
		var items []Item
		for i, k := range n.Kids {
			if k.Kind == KindString {
				items = append(items, Item{Key: n.Keys[i], Value: k.Str, Line: k.Line})
			}
		}
		if len(items) > 0 {
			w.emit(Match{Field: path, Group: true, Items: items}, n)
		}
		return
	}
	for i, kid := range n.Kids {
		if !sg.star && n.Keys[i] != sg.name {
			continue
		}
		p := join(path, n.Keys[i])
		if !sg.arr {
			w.walk(kid, rest, p)
			continue
		}
		if kid.Kind != KindArray {
			continue
		}
		for j, el := range kid.Kids {
			w.walk(el, rest, p+"["+strconv.Itoa(j)+"]")
		}
	}
}

// leaves emits every string at or below n.
func (w walker) leaves(n *Node, path string, depth int) {
	if depth > MaxDepth+1 {
		return
	}
	switch n.Kind {
	case KindString:
		w.emit(Match{Field: path, Items: []Item{{Value: n.Str, Line: n.Line}}}, n)
	case KindObject:
		for i, k := range n.Kids {
			w.leaves(k, join(path, n.Keys[i]), depth+1)
		}
	case KindArray:
		for i, k := range n.Kids {
			w.leaves(k, path+"["+strconv.Itoa(i)+"]", depth+1)
		}
	}
}
