package registry

import (
	"slices"
	"strings"

	"github.com/aiagentpro/tokenhound/internal/yamlschema"
)

// Issue is one registry validation problem, printed as "file:line: field: message".
// Messages are written by this package and internal/yamlschema; they never contain
// foreign error text.
type Issue = yamlschema.Issue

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
	(*yamlschema.Issues)(l).Add(file, line, field, msg)
}

// err returns a sorted, de-duplicated *LoadError, or nil when there are no issues.
func (l issues) err() error {
	if len(l) == 0 {
		return nil
	}
	return &LoadError{Issues: yamlschema.Sorted(l)}
}

// rootField names the document itself in an issue.
const rootField = yamlschema.RootField

func sortStrings(s []string) { slices.Sort(s) }
