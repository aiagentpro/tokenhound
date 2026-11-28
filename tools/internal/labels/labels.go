// Package labels reads and validates .github/labels.yml, the repository labels that
// tools/labelsync syncs to GitHub and tools/communitycheck checks in CI (Story 4.14).
package labels

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/goccy/go-yaml"
	"github.com/goccy/go-yaml/parser"
	"github.com/goccy/go-yaml/token"
)

// Path is the labels file, relative to the repository root.
const Path = ".github/labels.yml"

// BackportPrefix starts the label of every supported release branch.
const BackportPrefix = "backport "

// Required are the labels the story and the workflows rely on: issue forms,
// issue-guard (possible-secret), triage and the nightly CI issue (ci-nightly).
var Required = []string{
	"good first issue", "registry", "false-positive", "provider", "surface", "security",
	"fuzz", "possible-secret", "release-blocker", "ci-nightly",
}

// Label is one repository label.
type Label struct {
	Name        string `yaml:"name"`
	Color       string `yaml:"color"`
	Description string `yaml:"description"`
	// Line is the line of the label's entry in the file.
	Line int `yaml:"-"`
}

// File is the parsed labels file.
type File struct {
	SupportedBranches []string `yaml:"supported_branches"`
	Labels            []Label  `yaml:"labels"`
}

// Problem is one validation error at a line of the file.
type Problem struct {
	Line int
	Msg  string
}

func (p Problem) String() string { return fmt.Sprintf("%s:%d: %s", Path, p.Line, p.Msg) }

var (
	colorRe  = regexp.MustCompile(`^[0-9a-f]{6}$`)
	branchRe = regexp.MustCompile(`^release/v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`)
)

// maxName and maxDescription are GitHub's limits.
const (
	maxName        = 50
	maxDescription = 100
)

// Parse decodes data strictly (unknown fields are errors) and records each label's
// line. A decode error is returned as a single problem.
func Parse(data []byte) (*File, []Problem) {
	var f File
	if err := yaml.UnmarshalWithOptions(data, &f, yaml.Strict()); err != nil {
		return nil, []Problem{{Line: errLine(err), Msg: "not a valid labels file (unknown field, wrong type or YAML syntax error)"}}
	}
	if ast, err := parser.ParseBytes(data, 0); err == nil {
		for i := range f.Labels {
			p, perr := yaml.PathString(fmt.Sprintf("$.labels[%d]", i))
			if perr != nil {
				continue
			}
			if n, ferr := p.FilterFile(ast); ferr == nil && n != nil && n.GetToken() != nil {
				f.Labels[i].Line = n.GetToken().Position.Line
			}
		}
	}
	for i := range f.Labels {
		if f.Labels[i].Line == 0 {
			f.Labels[i].Line = 1
		}
	}
	return &f, nil
}

// Check validates a parsed labels file.
func Check(f *File) []Problem {
	var probs []Problem
	add := func(line int, format string, a ...any) {
		probs = append(probs, Problem{Line: line, Msg: fmt.Sprintf(format, a...)})
	}
	if len(f.Labels) == 0 {
		add(1, "labels: no labels")
	}
	seen := map[string]bool{}
	for _, l := range f.Labels {
		switch {
		case strings.TrimSpace(l.Name) != l.Name || l.Name == "":
			add(l.Line, "name %q: must be non-empty without leading or trailing spaces", l.Name)
		case strings.HasPrefix(l.Name, "-"):
			add(l.Line, "name %q: must not start with '-' (it would read as a gh flag)", l.Name)
		case len(l.Name) > maxName:
			add(l.Line, "name %q: longer than %d characters", l.Name, maxName)
		}
		key := strings.ToLower(l.Name)
		if seen[key] {
			add(l.Line, "name %q: duplicate (GitHub label names are case-insensitive)", l.Name)
		}
		seen[key] = true
		if !colorRe.MatchString(l.Color) {
			add(l.Line, "label %q: color %q must be six lowercase hex digits without '#'", l.Name, l.Color)
		}
		if strings.TrimSpace(l.Description) == "" {
			add(l.Line, "label %q: description is empty", l.Name)
		} else if len(l.Description) > maxDescription {
			add(l.Line, "label %q: description is longer than %d characters", l.Name, maxDescription)
		}
		if b, ok := strings.CutPrefix(l.Name, BackportPrefix); ok && !slices.Contains(f.SupportedBranches, b) {
			add(l.Line, "label %q: %s is not in supported_branches", l.Name, b)
		}
	}
	for _, r := range Required {
		if !seen[r] {
			add(1, "required label %q is missing", r)
		}
	}
	branches := map[string]bool{}
	for _, b := range f.SupportedBranches {
		if !branchRe.MatchString(b) {
			add(1, "supported_branches: %q is not release/vX.Y", b)
		}
		if branches[b] {
			add(1, "supported_branches: %q is listed twice", b)
		}
		branches[b] = true
		if !seen[BackportPrefix+b] {
			add(1, "supported_branches: %q has no %q label", b, BackportPrefix+b)
		}
	}
	return probs
}

// Names returns the label names of f.
func (f *File) Names() []string {
	out := make([]string, 0, len(f.Labels))
	for _, l := range f.Labels {
		out = append(out, l.Name)
	}
	return out
}

// errLine returns the line of a goccy/go-yaml decode error's token, or 1. The error
// text is never read (AD-3).
func errLine(err error) int {
	var te interface{ GetToken() *token.Token }
	if errors.As(err, &te) {
		if tk := te.GetToken(); tk != nil && tk.Position != nil && tk.Position.Line > 0 {
			return tk.Position.Line
		}
	}
	return 1
}
