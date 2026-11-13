package registry

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
)

// Issue is one registry validation problem, printed as "file:line: field: message".
// Messages are written by this package; they never contain foreign error text.
type Issue struct {
	File    string `json:"file"`
	Line    int    `json:"line"`
	Field   string `json:"field"`
	Message string `json:"message"`
}

// String formats the issue as "file:line: field: message".
func (i Issue) String() string {
	return i.File + ":" + strconv.Itoa(i.Line) + ": " + i.Field + ": " + i.Message
}

// LoadError is returned by Load when any registry file is invalid. It lists every
// issue found, sorted by file, line and field.
type LoadError struct {
	Issues []Issue
}

// Error returns one "file:line: field: message" line per issue.
func (e *LoadError) Error() string {
	lines := make([]string, len(e.Issues))
	for i, is := range e.Issues {
		lines[i] = is.String()
	}
	return strings.Join(lines, "\n")
}

// issues collects issues during a load.
type issues []Issue

func (l *issues) add(file string, line int, field, msg string) {
	if line < 1 {
		line = 1
	}
	if field == "" {
		field = rootField
	}
	*l = append(*l, Issue{File: file, Line: line, Field: field, Message: msg})
}

// err returns a sorted, de-duplicated *LoadError, or nil when there are no issues.
func (l issues) err() error {
	if len(l) == 0 {
		return nil
	}
	out := slices.Clone(l)
	slices.SortFunc(out, func(a, b Issue) int {
		return cmp.Or(
			cmp.Compare(a.File, b.File),
			cmp.Compare(a.Line, b.Line),
			cmp.Compare(a.Field, b.Field),
			cmp.Compare(a.Message, b.Message),
		)
	})
	out = slices.Compact(out)
	return &LoadError{Issues: out}
}

// rootField names the document itself in an issue.
const rootField = "(root)"

func sortStrings(s []string) { slices.Sort(s) }
