// Command communitycheck validates the community and governance files of Story 4.14,
// reporting each problem as "file:line: message":
//
//   - .github/ISSUE_TEMPLATE: bug.yml, false-positive.yml, provider.yml, surface.yml
//     and config.yml exist; every form has a name, a description and a body of known
//     element types with unique ids and labels; its first element is a markdown
//     warning never to paste a full key; its labels exist in .github/labels.yml; the
//     false-positive form asks only for the finding id (th_ + 16 hex), the detector id
//     and the redacted form; config.yml disables blank issues and routes security
//     reports to private advisories and questions to Discussions;
//   - .github/labels.yml (tools/internal/labels);
//   - CITATION.cff has the keys the citation needs and names the author by GitHub
//     handle only (no email); `cffconvert --validate` checks the full schema in CI;
//   - .all-contributorsrc is valid JSON for this repository;
//   - .github/CODEOWNERS covers the paths that always need a maintainer and registry/;
//   - .github/pull_request_template.md has the checklist items;
//   - examples/: the pre-commit config names hooks .pre-commit-hooks.yaml defines, the
//     Claude Code settings run the TokenHound hook, and the workflow uses the Action by
//     its in-repository path, pinned to a release tag or a commit SHA.
//
// Usage: go run ./tools/communitycheck [-root .]
//
// Exit codes: 0 all pass, 1 at least one problem, 2 the check could not run.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/goccy/go-yaml"
	"github.com/goccy/go-yaml/ast"
	"github.com/goccy/go-yaml/parser"

	"github.com/aiagentpro/tokenhound/tools/internal/labels"
)

const templateDir = ".github/ISSUE_TEMPLATE"

// forms are the issue forms that must exist.
var forms = []string{"bug.yml", "false-positive.yml", "provider.yml", "surface.yml"}

// keyWarning must appear in the first (markdown) element of every form.
const keyWarning = "Never paste a full key"

// falsePositiveIDs are exactly the fields the false-positive form asks for.
var falsePositiveIDs = []string{"finding-id", "detector", "redacted"}

var (
	findingIDRe = regexp.MustCompile(`^th_[0-9a-f]{16}$`)
	formIDRe    = regexp.MustCompile(`^[a-z0-9_-]+$`)
	emailRe     = regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}`)
)

// elementTypes are the issue form body element types GitHub accepts.
var elementTypes = map[string]bool{"markdown": true, "input": true, "textarea": true, "dropdown": true, "checkboxes": true}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

type problem struct {
	file string
	line int
	msg  string
}

func (p problem) String() string { return fmt.Sprintf("%s:%d: %s", p.file, p.line, p.msg) }

type checker struct {
	root  string
	probs []problem
}

func (c *checker) add(file string, line int, format string, a ...any) {
	if line < 1 {
		line = 1
	}
	c.probs = append(c.probs, problem{file: file, line: line, msg: fmt.Sprintf(format, a...)})
}

func (c *checker) read(rel string) ([]byte, bool) {
	data, err := os.ReadFile(filepath.Join(c.root, filepath.FromSlash(rel)))
	if err != nil {
		c.add(rel, 1, "missing or unreadable")
		return nil, false
	}
	return data, true
}

func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("communitycheck", flag.ContinueOnError)
	fs.SetOutput(stderr)
	root := fs.String("root", ".", "the repository root")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 {
		_, _ = fmt.Fprintln(stderr, "usage: communitycheck [-root .]")
		return 2
	}
	if fi, err := os.Stat(filepath.Join(*root, ".github")); err != nil || !fi.IsDir() {
		_, _ = fmt.Fprintf(stderr, "communitycheck: %s has no .github directory\n", *root)
		return 2
	}
	c := &checker{root: *root}
	labelNames := c.checkLabels()
	for _, f := range forms {
		c.checkForm(path.Join(templateDir, f), labelNames)
	}
	c.checkChooser()
	c.checkCitation()
	c.checkAllContributors()
	c.checkCodeowners()
	c.checkPRTemplate()
	c.checkExamples()
	for _, p := range c.probs {
		_, _ = fmt.Fprintln(stdout, p.String())
	}
	if len(c.probs) > 0 {
		_, _ = fmt.Fprintf(stderr, "communitycheck: %d problem(s)\n", len(c.probs))
		return 1
	}
	_, _ = fmt.Fprintln(stdout, "communitycheck: issue forms, labels, CITATION.cff, .all-contributorsrc, CODEOWNERS, pull request template and examples pass")
	return 0
}

// checkLabels validates the labels file and returns its label names.
func (c *checker) checkLabels() map[string]bool {
	data, ok := c.read(labels.Path)
	if !ok {
		return nil
	}
	f, probs := labels.Parse(data)
	if probs == nil {
		probs = labels.Check(f)
	}
	for _, p := range probs {
		c.add(labels.Path, p.Line, "%s", p.Msg)
	}
	if f == nil {
		return nil
	}
	names := map[string]bool{}
	for _, n := range f.Names() {
		names[n] = true
	}
	// issue-guard.yml adds this label; the comment is posted first, but the label
	// must exist with its description.
	if !names["possible-secret"] {
		c.add(labels.Path, 1, "the possible-secret label that .github/workflows/issue-guard.yml adds is missing")
	}
	return names
}

// yamlDoc parses rel into a generic value and its AST (for line numbers).
func (c *checker) yamlDoc(rel string) (any, *ast.File, bool) {
	data, ok := c.read(rel)
	if !ok {
		return nil, nil, false
	}
	var v any
	if err := yaml.Unmarshal(data, &v); err != nil {
		c.add(rel, 1, "not valid YAML")
		return nil, nil, false
	}
	f, err := parser.ParseBytes(data, 0)
	if err != nil {
		c.add(rel, 1, "not valid YAML")
		return nil, nil, false
	}
	return v, f, true
}

// lineOf returns the line of the node at a YAML path ("$.body[0].id"), or 1.
func lineOf(f *ast.File, p string) int {
	yp, err := yaml.PathString(p)
	if err != nil {
		return 1
	}
	n, err := yp.FilterFile(f)
	if err != nil || n == nil || n.GetToken() == nil {
		return 1
	}
	return n.GetToken().Position.Line
}

func str(m map[string]any, k string) string {
	s, _ := m[k].(string)
	return s
}

func (c *checker) checkForm(rel string, labelNames map[string]bool) {
	v, f, ok := c.yamlDoc(rel)
	if !ok {
		return
	}
	top, isMap := v.(map[string]any)
	if !isMap {
		c.add(rel, 1, "an issue form is a mapping")
		return
	}
	for _, k := range []string{"name", "description"} {
		if strings.TrimSpace(str(top, k)) == "" {
			c.add(rel, 1, "%s is missing or empty", k)
		}
	}
	if ls, has := top["labels"]; has {
		list, isList := ls.([]any)
		if !isList {
			c.add(rel, lineOf(f, "$.labels"), "labels must be a list")
		}
		for i, l := range list {
			name, _ := l.(string)
			if labelNames != nil && !labelNames[name] {
				c.add(rel, lineOf(f, fmt.Sprintf("$.labels[%d]", i)), "label %q is not in %s", name, labels.Path)
			}
		}
	}
	body, _ := top["body"].([]any)
	if len(body) == 0 {
		c.add(rel, 1, "body is missing or empty")
		return
	}
	ids := map[string]bool{}
	fieldLabels := map[string]bool{}
	var fieldIDs []string
	for i, e := range body {
		at := fmt.Sprintf("$.body[%d]", i)
		el, _ := e.(map[string]any)
		typ := str(el, "type")
		if !elementTypes[typ] {
			c.add(rel, lineOf(f, at), "body[%d]: unknown type %q", i, typ)
			continue
		}
		attrs, _ := el["attributes"].(map[string]any)
		if typ == "markdown" {
			if strings.TrimSpace(str(attrs, "value")) == "" {
				c.add(rel, lineOf(f, at), "body[%d]: markdown needs attributes.value", i)
			}
			if i == 0 && !strings.Contains(str(attrs, "value"), keyWarning) {
				c.add(rel, lineOf(f, at), "body[0]: the first element must warn %q", keyWarning)
			}
			continue
		}
		if i == 0 {
			c.add(rel, lineOf(f, at), "body[0]: the first element must be a markdown warning %q", keyWarning)
		}
		id := str(el, "id")
		switch {
		case !formIDRe.MatchString(id):
			c.add(rel, lineOf(f, at), "body[%d]: id %q must be lowercase letters, digits, - or _", i, id)
		case ids[id]:
			c.add(rel, lineOf(f, at), "body[%d]: duplicate id %q", i, id)
		}
		ids[id] = true
		fieldIDs = append(fieldIDs, id)
		label := strings.TrimSpace(str(attrs, "label"))
		if label == "" {
			c.add(rel, lineOf(f, at), "body[%d]: attributes.label is required", i)
		} else if fieldLabels[label] {
			c.add(rel, lineOf(f, at), "body[%d]: duplicate label %q", i, label)
		}
		fieldLabels[label] = true
		if typ == "dropdown" || typ == "checkboxes" {
			opts, _ := attrs["options"].([]any)
			if len(opts) == 0 {
				c.add(rel, lineOf(f, at), "body[%d]: %s needs attributes.options", i, typ)
			}
		}
		if id == "finding-id" {
			if ph := str(attrs, "placeholder"); !findingIDRe.MatchString(ph) {
				c.add(rel, lineOf(f, at), "body[%d]: the finding id placeholder %q is not th_ followed by 16 hex characters", i, ph)
			}
			if !strings.Contains(str(attrs, "description"), "`th_` followed by 16 hex") {
				c.add(rel, lineOf(f, at), "body[%d]: the finding id description must say `th_` followed by 16 hex characters", i)
			}
		}
	}
	if path.Base(rel) == "false-positive.yml" && !slices.Equal(fieldIDs, falsePositiveIDs) {
		c.add(rel, lineOf(f, "$.body"), "the false-positive form must ask only for %v, in that order; it asks for %v", falsePositiveIDs, fieldIDs)
	}
}

func (c *checker) checkChooser() {
	rel := path.Join(templateDir, "config.yml")
	v, f, ok := c.yamlDoc(rel)
	if !ok {
		return
	}
	top, _ := v.(map[string]any)
	if b, isBool := top["blank_issues_enabled"].(bool); !isBool || b {
		c.add(rel, lineOf(f, "$.blank_issues_enabled"), "blank_issues_enabled must be false")
	}
	links, _ := top["contact_links"].([]any)
	var advisory, discussions bool
	for _, l := range links {
		m, _ := l.(map[string]any)
		u := str(m, "url")
		advisory = advisory || strings.HasSuffix(u, "/security/advisories/new")
		discussions = discussions || strings.HasSuffix(u, "/discussions")
	}
	if !advisory {
		c.add(rel, lineOf(f, "$.contact_links"), "no contact link to private security advisories (/security/advisories/new)")
	}
	if !discussions {
		c.add(rel, lineOf(f, "$.contact_links"), "no contact link to Discussions (/discussions)")
	}
}

func (c *checker) checkCitation() {
	const rel = "CITATION.cff"
	v, f, ok := c.yamlDoc(rel)
	if !ok {
		return
	}
	top, _ := v.(map[string]any)
	for _, k := range []string{"cff-version", "message", "title", "authors", "repository-code", "license"} {
		if _, has := top[k]; !has {
			c.add(rel, 1, "%s is missing", k)
		}
	}
	authors, _ := top["authors"].([]any)
	for i, a := range authors {
		m, _ := a.(map[string]any)
		at := lineOf(f, fmt.Sprintf("$.authors[%d]", i))
		for _, k := range []string{"given-names", "family-names", "name", "email"} {
			if _, has := m[k]; has {
				c.add(rel, at, "authors[%d]: %s is set; authors are named by GitHub handle (alias) only", i, k)
			}
		}
		if str(m, "alias") == "" {
			c.add(rel, at, "authors[%d]: alias (the GitHub handle) is missing", i)
		}
	}
	if data, ok := c.read(rel); ok && emailRe.Match(data) {
		c.add(rel, 1, "holds an email address")
	}
}

func (c *checker) checkAllContributors() {
	const rel = ".all-contributorsrc"
	data, ok := c.read(rel)
	if !ok {
		return
	}
	var rc struct {
		ProjectName  string `json:"projectName"`
		ProjectOwner string `json:"projectOwner"`
		Contributors []struct {
			Login         string   `json:"login"`
			Contributions []string `json:"contributions"`
		} `json:"contributors"`
	}
	if err := json.Unmarshal(data, &rc); err != nil {
		c.add(rel, 1, "not valid JSON")
		return
	}
	if rc.ProjectName != "tokenhound" || rc.ProjectOwner != "aiagentpro" {
		c.add(rel, 1, "projectName/projectOwner must be tokenhound/aiagentpro")
	}
	if len(rc.Contributors) == 0 {
		c.add(rel, 1, "no contributors")
	}
	for _, ct := range rc.Contributors {
		if ct.Login == "" || len(ct.Contributions) == 0 {
			c.add(rel, 1, "a contributor without login or contributions")
		}
	}
	if emailRe.Match(data) {
		c.add(rel, 1, "holds an email address")
	}
}

// codeowned are the paths that always need a maintainer, plus the registry.
var codeowned = []string{"/internal/secret/", "/internal/netx/", "/.github/workflows/", "/.goreleaser.yaml", "/registry/"}

func (c *checker) checkCodeowners() {
	const rel = ".github/CODEOWNERS"
	data, ok := c.read(rel)
	if !ok {
		return
	}
	owned := map[string]bool{}
	for _, line := range strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 2 && !strings.HasPrefix(fields[0], "#") && strings.HasPrefix(fields[1], "@") {
			owned[fields[0]] = true
		}
	}
	for _, p := range codeowned {
		if !owned[p] {
			c.add(rel, 1, "%s has no owner line", p)
		}
	}
}

// prChecklist are substrings the pull request template's checklist must hold.
var prChecklist = []string{"- [ ] Tests", "Docs", "Conventional Commits", "[TH-<epic>.<story>]", "No full key", "em or en dashes"}

func (c *checker) checkPRTemplate() {
	const rel = ".github/pull_request_template.md"
	data, ok := c.read(rel)
	if !ok {
		return
	}
	for _, want := range prChecklist {
		if !strings.Contains(string(data), want) {
			c.add(rel, 1, "the checklist lacks %q", want)
		}
	}
}

func (c *checker) checkExamples() {
	// The pre-commit example names hooks the repository defines.
	hooksData, ok := c.read(".pre-commit-hooks.yaml")
	defined := map[string]bool{}
	if ok {
		var hooks []struct {
			ID string `yaml:"id"`
		}
		if yaml.Unmarshal(hooksData, &hooks) != nil {
			c.add(".pre-commit-hooks.yaml", 1, "not valid YAML")
		}
		for _, h := range hooks {
			defined[h.ID] = true
		}
	}
	const pc = "examples/pre-commit/.pre-commit-config.yaml"
	if v, f, ok := c.yamlDoc(pc); ok {
		top, _ := v.(map[string]any)
		repos, _ := top["repos"].([]any)
		n := 0
		for i, r := range repos {
			m, _ := r.(map[string]any)
			if str(m, "repo") != "https://github.com/aiagentpro/tokenhound" {
				continue
			}
			hooks, _ := m["hooks"].([]any)
			for j, h := range hooks {
				hm, _ := h.(map[string]any)
				n++
				if id := str(hm, "id"); !defined[id] {
					c.add(pc, lineOf(f, fmt.Sprintf("$.repos[%d].hooks[%d]", i, j)), "hook %q is not defined in .pre-commit-hooks.yaml", id)
				}
			}
		}
		if n == 0 {
			c.add(pc, 1, "no hook from https://github.com/aiagentpro/tokenhound")
		}
	}

	const cc = "examples/claude-code/settings.json"
	if data, ok := c.read(cc); ok {
		var s struct {
			Hooks map[string][]struct {
				Matcher string `json:"matcher"`
				Hooks   []struct {
					Type    string `json:"type"`
					Command string `json:"command"`
				} `json:"hooks"`
			} `json:"hooks"`
		}
		if err := json.Unmarshal(data, &s); err != nil {
			c.add(cc, 1, "not valid JSON")
		} else {
			for _, event := range []string{"PreToolUse", "SessionEnd"} {
				found := false
				for _, g := range s.Hooks[event] {
					for _, h := range g.Hooks {
						if h.Type == "command" && strings.HasPrefix(h.Command, "tokenhound hook run --agent claude-code") {
							found = true
						}
					}
				}
				if !found {
					c.add(cc, 1, "no %s hook running tokenhound hook run --agent claude-code", event)
				}
			}
		}
	}

	const gha = "examples/github-actions/tokenhound.yml"
	if v, _, ok := c.yamlDoc(gha); ok {
		data, _ := c.read(gha)
		if _, isMap := v.(map[string]any); !isMap {
			c.add(gha, 1, "not a workflow using %s", actionPath)
		} else {
			c.checkActionUses(gha, string(data))
		}
	}
}

// actionPath is the Action's reference: a path in this repository, not its own repository.
const actionPath = "aiagentpro/tokenhound/dist/github-action"

// actionRefRe is a pinned Action ref: a release tag (vX.Y.Z, optionally a pre-release)
// or a full commit SHA. A moving major tag such as v1 does not match.
var actionRefRe = regexp.MustCompile(`^(v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?|[0-9a-f]{40})$`)

// checkActionUses requires at least one `uses: aiagentpro/tokenhound/dist/github-action@<ref>`
// pinned by actionRefRe, and rejects any other reference to an aiagentpro/tokenhound
// action (such as the old separate Action repository, or an unpinned or moving ref).
func (c *checker) checkActionUses(file, data string) {
	found := false
	n := 0
	for line := range strings.Lines(data) {
		n++
		_, ref, ok := strings.Cut(line, "uses:")
		if !ok {
			continue
		}
		ref, _, _ = strings.Cut(ref, "#")
		ref = strings.Trim(strings.TrimSpace(ref), `"'`)
		if !strings.HasPrefix(ref, "aiagentpro/tokenhound") {
			continue
		}
		name, at, hasAt := strings.Cut(ref, "@")
		switch {
		case name != actionPath:
			c.add(file, n, "%s is not the Action; use %s@vX.Y.Z (or a commit SHA)", name, actionPath)
		case !hasAt || !actionRefRe.MatchString(at):
			c.add(file, n, "%s@%s is not pinned to a release tag (vX.Y.Z) or a full commit SHA", actionPath, at)
		default:
			found = true
		}
	}
	if !found {
		c.add(file, 1, "not a workflow using %s@<release tag or commit SHA>", actionPath)
	}
}
