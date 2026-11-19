// Package yamlschema parses single-document YAML files and validates them against a
// JSON Schema, reporting every problem as "file:line: field: message". The messages
// are written here; they never contain the schema library's or the parser's text, nor
// the values being validated, so they are safe to print (AD-3). The provider registry
// and the tokenhound.yaml config loader share it.
package yamlschema

import (
	"cmp"
	"slices"
	"strconv"
)

// RootField names the document itself in an issue.
const RootField = "(root)"

// Issue is one validation problem, printed as "file:line: field: message". Line 0
// means the source has no lines (for example an environment variable) and is left
// out of the printed form; an empty File or Field is left out too.
type Issue struct {
	File    string `json:"file"`
	Line    int    `json:"line"`
	Field   string `json:"field"`
	Message string `json:"message"`
}

// String formats the issue as "file:line: field: message".
func (i Issue) String() string {
	s := ""
	if i.File != "" {
		s = i.File
		if i.Line > 0 {
			s += ":" + strconv.Itoa(i.Line)
		}
		s += ": "
	}
	if i.Field != "" {
		s += i.Field + ": "
	}
	return s + i.Message
}

// Issues collects issues during a load.
type Issues []Issue

// Add records an issue with a line of at least 1 and a field of at least RootField.
func (l *Issues) Add(file string, line int, field, msg string) {
	if line < 1 {
		line = 1
	}
	if field == "" {
		field = RootField
	}
	*l = append(*l, Issue{File: file, Line: line, Field: field, Message: msg})
}

// Sorted returns the issues sorted by file, line, field and message with exact
// duplicates removed, or nil when there are none.
func Sorted(issues []Issue) []Issue {
	if len(issues) == 0 {
		return nil
	}
	out := slices.Clone(issues)
	slices.SortFunc(out, func(a, b Issue) int {
		return cmp.Or(
			cmp.Compare(a.File, b.File),
			cmp.Compare(a.Line, b.Line),
			cmp.Compare(a.Field, b.Field),
			cmp.Compare(a.Message, b.Message),
		)
	})
	return slices.Compact(out)
}
