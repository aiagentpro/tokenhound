package parse

import (
	"bytes"

	"github.com/goccy/go-yaml/ast"
	"github.com/goccy/go-yaml/parser"
)

// maxYAMLIndent bounds the leading spaces of a line, which bounds the nesting the
// YAML library itself recurses into.
const maxYAMLIndent = 256

// ParseYAML parses every document of a YAML file with the goccy/go-yaml AST, which
// carries line numbers. Scalars become text; anchors are followed but aliases are not
// expanded (an alias is a KindOther node), so a small file cannot expand into a huge
// tree.
func ParseYAML(data []byte) ([]*Node, error) {
	data = bytes.TrimPrefix(data, bom)
	if !yamlShapeOK(data) {
		return nil, ErrParse
	}
	f, err := safeYAML(data)
	if err != nil {
		return nil, ErrParse
	}
	b := &builder{}
	var roots []*Node
	for _, doc := range f.Docs {
		if doc == nil || doc.Body == nil {
			continue
		}
		n, err := yamlNode(b, doc.Body, 0)
		if err != nil {
			return nil, err
		}
		roots = append(roots, n)
	}
	if len(roots) == 0 {
		n, err := b.node(KindOther, 1)
		if err != nil {
			return nil, err
		}
		roots = append(roots, n)
	}
	return roots, nil
}

// safeYAML runs the library parser and turns a panic into an error.
func safeYAML(data []byte) (f *ast.File, err error) {
	defer func() {
		if recover() != nil {
			f, err = nil, ErrParse
		}
	}()
	return parser.ParseBytes(data, 0)
}

// yamlShapeOK is a cheap pre-check that rejects input nested far deeper than any
// agent file: flow brackets deeper than MaxDepth or a line indented past
// maxYAMLIndent.
func yamlShapeOK(data []byte) bool {
	flow, indent, atStart := 0, 0, true
	for _, c := range data {
		switch {
		case c == '\n':
			indent, atStart = 0, true
			continue
		case c == ' ' && atStart:
			indent++
			if indent > maxYAMLIndent {
				return false
			}
			continue
		}
		atStart = false
		switch c {
		case '[', '{':
			flow++
			if flow > MaxDepth {
				return false
			}
		case ']', '}':
			flow = max(flow-1, 0)
		}
	}
	return true
}

func tokenLine(n ast.Node) int {
	if n == nil {
		return 1
	}
	if tk := n.GetToken(); tk != nil && tk.Position != nil {
		return tk.Position.Line
	}
	return 1
}

func tokenText(n ast.Node) string {
	if tk := n.GetToken(); tk != nil {
		return tk.Value
	}
	return ""
}

func yamlNode(b *builder, n ast.Node, depth int) (*Node, error) {
	if depth > MaxDepth {
		return nil, ErrParse
	}
	switch t := n.(type) {
	case *ast.TagNode:
		if t.Value == nil {
			return b.node(KindOther, tokenLine(t))
		}
		return yamlNode(b, t.Value, depth+1)
	case *ast.AnchorNode:
		if t.Value == nil {
			return b.node(KindOther, tokenLine(t))
		}
		return yamlNode(b, t.Value, depth+1)
	case *ast.MappingNode:
		obj, err := b.node(KindObject, tokenLine(t))
		if err != nil {
			return nil, err
		}
		for _, mv := range t.Values {
			if err := yamlMember(b, obj, mv, depth); err != nil {
				return nil, err
			}
		}
		return obj, nil
	case *ast.MappingValueNode:
		obj, err := b.node(KindObject, nodeLineOf(t))
		if err != nil {
			return nil, err
		}
		if err := yamlMember(b, obj, t, depth); err != nil {
			return nil, err
		}
		return obj, nil
	case *ast.SequenceNode:
		arr, err := b.node(KindArray, tokenLine(t))
		if err != nil {
			return nil, err
		}
		for _, v := range t.Values {
			var kid *Node
			if v == nil {
				kid, err = b.node(KindOther, arr.Line)
			} else {
				kid, err = yamlNode(b, v, depth+1)
			}
			if err != nil {
				return nil, err
			}
			addKid(arr, "", kid)
		}
		return arr, nil
	case *ast.StringNode:
		s, err := b.node(KindString, tokenLine(t))
		if err != nil {
			return nil, err
		}
		s.Str = t.Value
		return s, nil
	case *ast.LiteralNode:
		s, err := b.node(KindString, tokenLine(t))
		if err != nil {
			return nil, err
		}
		if t.Value != nil {
			s.Str = t.Value.Value
		}
		return s, nil
	case *ast.IntegerNode, *ast.FloatNode, *ast.BoolNode, *ast.InfinityNode, *ast.NanNode:
		s, err := b.node(KindString, tokenLine(n))
		if err != nil {
			return nil, err
		}
		s.Str = tokenText(n)
		return s, nil
	}
	// null, alias, merge key, comments and anything else.
	return b.node(KindOther, tokenLine(n))
}

// nodeLineOf is the key line of a mapping value.
func nodeLineOf(mv *ast.MappingValueNode) int {
	if mv.Key != nil {
		return tokenLine(mv.Key)
	}
	return tokenLine(mv)
}

func yamlMember(b *builder, obj *Node, mv *ast.MappingValueNode, depth int) error {
	if mv == nil || mv.Key == nil {
		return nil
	}
	var kid *Node
	var err error
	if mv.Value == nil {
		kid, err = b.node(KindOther, nodeLineOf(mv))
	} else {
		kid, err = yamlNode(b, mv.Value, depth+1)
	}
	if err != nil {
		return err
	}
	addKid(obj, tokenText(mv.Key), kid)
	return nil
}
