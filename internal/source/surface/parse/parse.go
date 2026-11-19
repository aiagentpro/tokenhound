// Package parse reads the file formats of agent surfaces (json, jsonc, jsonl, toml,
// yaml, ini, dotenv, shell-history and ipynb) into a small tree that keeps the 1-based source line of every
// value, and selects string values from it with field selectors.
//
// Parsers never panic and never run unbounded: nesting is capped at MaxDepth and the
// tree at MaxNodes. A malformed file gives ErrParse; the error carries no file
// content, so it is safe to turn into a warning.
package parse

import (
	"errors"
	"strings"

	"github.com/aiagentpro/tokenhound/internal/registry"
)

// Limits that keep a hostile file from using unbounded time or memory.
const (
	// MaxDepth is the deepest nesting of objects and arrays a parser accepts.
	MaxDepth = 64
	// MaxNodes is the most tree nodes one file may produce.
	MaxNodes = 1 << 20
	// MaxKeyBytes is the longest object key kept; longer keys are cut.
	MaxKeyBytes = 256
)

// ErrParse is the error of every malformed or over-limit file. It never carries file
// content.
var ErrParse = errors.New("surface parse: malformed file")

// ErrUnsupported is returned for a format with no parser in this binary.
var ErrUnsupported = errors.New("surface parse: unsupported format")

// Kind is the kind of a Node.
type Kind uint8

// Node kinds.
const (
	// KindOther is a scalar that is not extracted (a JSON number, boolean or null).
	// It keeps its place so array indexes stay real.
	KindOther Kind = iota
	KindString
	KindObject
	KindArray
)

// Node is one value of a parsed file.
type Node struct {
	Kind Kind
	// Line is the 1-based line where the value starts.
	Line int
	// Str is the text of a KindString node.
	Str string
	// Keys holds the keys of a KindObject node, parallel to Kids (duplicates kept).
	Keys []string
	// Kids are the members of an object or the elements of an array.
	Kids []*Node
}

// Result is a parsed file: the root of each document in it and how many lines or
// entries a tolerant parser skipped.
type Result struct {
	Roots []*Node
	// Skipped counts the dotenv lines that were not KEY=value assignments and were left
	// out. Other formats are strict and never skip.
	Skipped int
}

// Parse parses data as format and returns the root of each document in it (one for
// every format but yaml). Formats with no parser here (jsonl, which is read with
// ScanJSONL) return ErrUnsupported.
func Parse(format string, data []byte) ([]*Node, error) {
	res, err := ParseResult(format, data)
	return res.Roots, err
}

// ParseResult is Parse that also reports what a tolerant parser skipped.
func ParseResult(format string, data []byte) (Result, error) {
	var (
		root    *Node
		err     error
		skipped int
	)
	switch format {
	case registry.ParseJSON:
		root, err = ParseJSON(data)
	case registry.ParseJSONC:
		root, err = ParseJSONC(data)
	case registry.ParseTOML:
		root, err = ParseTOML(data)
	case registry.ParseINI:
		root, err = ParseINI(data)
	case registry.ParseDotenv:
		root, skipped, err = ParseDotenvLines(data)
	case registry.ParseShellHistory:
		root, err = ParseShellHistory(data)
	case registry.ParseIPYNB:
		root, err = ParseIPYNB(data)
	case registry.ParseYAML:
		roots, err := ParseYAML(data)
		return Result{Roots: roots}, err
	default:
		return Result{}, ErrUnsupported
	}
	if err != nil {
		return Result{}, err
	}
	return Result{Roots: []*Node{root}, Skipped: skipped}, nil
}

// Supported reports whether Parse (or ScanJSONL for jsonl) can read format.
func Supported(format string) bool {
	switch format {
	case registry.ParseJSON, registry.ParseJSONC, registry.ParseTOML, registry.ParseINI,
		registry.ParseDotenv, registry.ParseYAML, registry.ParseJSONL, registry.ParseShellHistory,
		registry.ParseIPYNB:
		return true
	}
	return false
}

// builder counts nodes against MaxNodes while a parser builds a tree.
type builder struct{ n int }

func (b *builder) node(k Kind, line int) (*Node, error) {
	b.n++
	if b.n > MaxNodes {
		return nil, ErrParse
	}
	return &Node{Kind: k, Line: max(line, 1)}, nil
}

// addKid appends a member to an object (with key) or array node.
func addKid(parent *Node, key string, kid *Node) {
	if parent.Kind == KindObject {
		parent.Keys = append(parent.Keys, cutKey(key))
	}
	parent.Kids = append(parent.Kids, kid)
}

// cutKey bounds a key and replaces control characters, so a key can be shown in a
// field path. Replacing turns each invalid UTF-8 byte into a three-byte U+FFFD, so
// the replaced key is cut again to stay within MaxKeyBytes.
func cutKey(k string) string {
	if len(k) > MaxKeyBytes {
		k = strings.ToValidUTF8(k[:MaxKeyBytes], "")
	}
	if strings.IndexFunc(k, func(r rune) bool { return r < 0x20 || r == 0x7f }) < 0 {
		return k
	}
	k = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return '_'
		}
		return r
	}, k)
	if len(k) > MaxKeyBytes {
		k = strings.ToValidUTF8(k[:MaxKeyBytes], "")
	}
	return k
}

// lineCounter turns increasing byte offsets into 1-based line numbers.
type lineCounter struct {
	data []byte
	pos  int
	line int
}

func newLineCounter(data []byte) *lineCounter { return &lineCounter{data: data, line: 1} }

// at returns the line of byte offset off. Offsets must not decrease between calls.
func (l *lineCounter) at(off int) int {
	off = min(max(off, l.pos), len(l.data))
	for _, b := range l.data[l.pos:off] {
		if b == '\n' {
			l.line++
		}
	}
	l.pos = off
	return l.line
}
