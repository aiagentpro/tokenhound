package parse

import "strings"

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
// Cell source is read as a string or an array of strings (the pieces are joined
// as written, since nbformat splits one text into pieces that keep their line
// breaks). Outputs contribute their "text" and data["text/plain"] (a string or array
// of strings, joined as written) and their "traceback" (an array whose elements are
// lines); each output starts on a new line.
//
// A file that is not JSON, is not an object or has no "cells" array gives ErrParse.
// Nesting and size are capped like every other parser. A BOM is tolerated.
func ParseIPYNB(data []byte) (*Node, error) {
	nb, err := ParseJSON(data)
	if err != nil {
		return nil, err
	}
	cells := member(nb, "cells")
	if cells == nil || cells.Kind != KindArray {
		return nil, ErrParse
	}
	var b builder
	root, err := b.node(KindObject, 1)
	if err != nil {
		return nil, err
	}
	list, err := b.node(KindArray, 1)
	if err != nil {
		return nil, err
	}
	addKid(root, "cells", list)
	for _, c := range cells.Kids {
		cell, err := notebookCell(&b, c)
		if err != nil {
			return nil, err
		}
		addKid(list, "", cell)
	}
	return root, nil
}

func notebookCell(b *builder, c *Node) (*Node, error) {
	if c.Kind != KindObject {
		return b.node(KindOther, c.Line)
	}
	cell, err := b.node(KindObject, c.Line)
	if err != nil {
		return nil, err
	}
	src, err := lineArray(b, c.Line, sourceText(member(c, "source")))
	if err != nil {
		return nil, err
	}
	addKid(cell, "source", src)
	out, err := lineArray(b, c.Line, outputsText(member(c, "outputs")))
	if err != nil {
		return nil, err
	}
	addKid(cell, "outputs", out)
	return cell, nil
}

// member returns the last value of key in an object node (the one encoding/json would
// keep), or nil.
func member(n *Node, key string) *Node {
	if n == nil || n.Kind != KindObject {
		return nil
	}
	for i := len(n.Keys) - 1; i >= 0; i-- {
		if n.Keys[i] == key {
			return n.Kids[i]
		}
	}
	return nil
}

// sourceText returns a multiline string value: a string, or the pieces of an array
// joined as written.
func sourceText(n *Node) string {
	if n == nil {
		return ""
	}
	switch n.Kind {
	case KindString:
		return n.Str
	case KindArray:
		var sb strings.Builder
		for _, k := range n.Kids {
			if k.Kind == KindString {
				sb.WriteString(k.Str)
			}
		}
		return sb.String()
	}
	return ""
}

// outputsText joins the text of every output of a cell, each output starting on its
// own line.
func outputsText(outs *Node) string {
	if outs == nil || outs.Kind != KindArray {
		return ""
	}
	var sb strings.Builder
	piece := func(s string) {
		if s == "" {
			return
		}
		if sb.Len() > 0 && !strings.HasSuffix(sb.String(), "\n") {
			sb.WriteByte('\n')
		}
		sb.WriteString(s)
	}
	for _, o := range outs.Kids {
		if o.Kind != KindObject {
			continue
		}
		piece(sourceText(member(o, "text")))
		if data := member(o, "data"); data != nil {
			piece(sourceText(member(data, "text/plain")))
		}
		if tb := member(o, "traceback"); tb != nil {
			switch tb.Kind {
			case KindString:
				piece(tb.Str)
			case KindArray:
				var lines []string
				for _, k := range tb.Kids {
					if k.Kind == KindString {
						lines = append(lines, k.Str)
					}
				}
				piece(strings.Join(lines, "\n"))
			}
		}
	}
	return sb.String()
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
