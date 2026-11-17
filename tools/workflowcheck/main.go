// Command workflowcheck enforces the workflow hygiene rules of AD-27 on every GitHub
// Actions workflow:
//
//   - every remote `uses:` (step or reusable workflow) is pinned to a full 40-hex
//     commit SHA; `docker://` images are pinned by `@sha256:` digest; local `./`
//     references need no pin;
//   - the top-level `permissions` is exactly `contents: read`;
//   - write scopes (and `write-all`) appear only at job level, and a job never asks
//     for `write-all`;
//   - no workflow other than npm-bootstrap.yml references NPM_TOKEN,
//     NPM_BOOTSTRAP_TOKEN or NODE_AUTH_TOKEN, or gives actions/setup-node a
//     registry-url (which writes a token .npmrc): npm publishes through OIDC trusted publishing, and the
//     one-time bootstrap token is confined to that workflow (Story 4.5);
//   - no workflow references PYPI_API_TOKEN or PYPI_TOKEN in any case (TEST_PYPI_*
//     included), sets a TWINE_PASSWORD or INPUT_PASSWORD env key, or gives
//     pypa/gh-action-pypi-publish a password: PyPI wheels upload through OIDC trusted
//     publishing only (Story 4.6).
//
// Each problem is reported as "file:line: message". With no arguments it checks
// .github/workflows/*.yml and *.yaml; with arguments it checks those files instead.
//
// Usage: go run ./tools/workflowcheck [file ...]
//
// Exit codes: 0 all workflows pass, 1 at least one problem, 2 the check could not run.
package main

import (
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/goccy/go-yaml/ast"
	"github.com/goccy/go-yaml/parser"
)

const workflowsDir = ".github/workflows"

// npmBootstrap is the only workflow allowed to reference an npm token.
const npmBootstrap = "npm-bootstrap.yml"

var (
	shaPin    = regexp.MustCompile(`@[0-9a-f]{40}$`)
	digestPin = regexp.MustCompile(`@sha256:[0-9a-f]{64}$`)
	npmToken  = regexp.MustCompile(`NPM_(BOOTSTRAP_)?TOKEN|NODE_AUTH_TOKEN`)
	pypiToken = regexp.MustCompile(`(?i)PYPI_(API_)?TOKEN`)
	pypiPass  = regexp.MustCompile(`(?i)^\s*(TWINE_PASSWORD|INPUT_PASSWORD)\s*:`)
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// problem is one rule violation at a file and line.
type problem struct {
	file string
	line int
	msg  string
}

func (p problem) String() string { return fmt.Sprintf("%s:%d: %s", p.file, p.line, p.msg) }

func run(args []string, stdout, stderr io.Writer) int {
	files := args
	if len(files) == 0 {
		var err error
		files, err = workflowFiles(workflowsDir)
		if err != nil {
			_, _ = fmt.Fprintf(stderr, "workflowcheck: cannot list %s\n", workflowsDir)
			return 2
		}
		if len(files) == 0 {
			_, _ = fmt.Fprintf(stderr, "workflowcheck: no workflow files in %s\n", workflowsDir)
			return 2
		}
	}
	var all []problem
	for _, name := range files {
		data, err := os.ReadFile(name)
		if err != nil {
			_, _ = fmt.Fprintf(stderr, "workflowcheck: %s: cannot read\n", filepath.ToSlash(name))
			return 2
		}
		probs, err := check(filepath.ToSlash(name), data)
		if err != nil {
			_, _ = fmt.Fprintf(stderr, "workflowcheck: %s: not valid YAML\n", filepath.ToSlash(name))
			return 2
		}
		all = append(all, probs...)
	}
	for _, p := range all {
		_, _ = fmt.Fprintln(stdout, p.String())
	}
	if len(all) > 0 {
		_, _ = fmt.Fprintf(stderr, "workflowcheck: %d problem(s) in %d file(s) checked\n", len(all), len(files))
		return 1
	}
	_, _ = fmt.Fprintf(stdout, "workflowcheck: %d workflow(s) pass\n", len(files))
	return 0
}

// workflowFiles returns the sorted *.yml and *.yaml files in dir.
func workflowFiles(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var files []string
	for _, e := range entries {
		ext := filepath.Ext(e.Name())
		if !e.IsDir() && (ext == ".yml" || ext == ".yaml") {
			files = append(files, filepath.Join(dir, e.Name()))
		}
	}
	sort.Strings(files)
	return files, nil
}

// check returns every rule violation in one workflow file.
func check(name string, data []byte) ([]problem, error) {
	f, err := parser.ParseBytes(data, 0)
	if err != nil {
		return nil, err
	}
	var probs []problem
	add := func(n ast.Node, format string, a ...any) {
		probs = append(probs, problem{file: name, line: lineOf(n), msg: fmt.Sprintf(format, a...)})
	}
	empty := true
	for _, doc := range f.Docs {
		if doc.Body != nil {
			if _, isComment := doc.Body.(*ast.CommentNode); !isComment {
				empty = false
			}
		}
	}
	if empty {
		return []problem{{file: name, line: 1, msg: "workflow is empty"}}, nil
	}
	probs = append(probs, npmTokenProblems(name, data)...)
	probs = append(probs, pypiTokenProblems(name, data)...)
	for _, doc := range f.Docs {
		root := doc.Body
		if root == nil {
			continue
		}
		if len(entries(root)) == 0 {
			add(root, "workflow is not a mapping")
			continue
		}
		perm, ok := lookup(root, "permissions")
		if !ok {
			add(root, "top-level permissions missing; want exactly contents: read")
		} else if !onlyContentsRead(perm) {
			add(perm, "top-level permissions must be exactly contents: read; grant write scopes per job")
		}
		jobs, _ := lookup(root, "jobs")
		for _, job := range entries(jobs) {
			jobName := keyOf(job)
			if p, ok := lookup(job.Value, "permissions"); ok {
				if s, isScalar := scalar(p); isScalar && s == "write-all" {
					add(p, "job %q: permissions write-all is too broad; list the scopes it needs", jobName)
				}
			}
			if u, ok := lookup(job.Value, "uses"); ok {
				if msg := pinProblem(u); msg != "" {
					add(u, "job %q: %s", jobName, msg)
				}
			}
			steps, _ := lookup(job.Value, "steps")
			for _, step := range items(steps) {
				if u, ok := lookup(step, "uses"); ok {
					if msg := pinProblem(u); msg != "" {
						add(u, "job %q: %s", jobName, msg)
					}
					if ref, _ := scalar(u); strings.HasPrefix(ref, "actions/setup-node@") && path.Base(name) != npmBootstrap {
						with, _ := lookup(step, "with")
						if r, ok := lookup(with, "registry-url"); ok {
							add(r, "job %q: setup-node registry-url writes a token .npmrc; npm publishes with OIDC trusted publishing and only %s may use a token", jobName, npmBootstrap)
						}
					}
					if ref, _ := scalar(u); strings.HasPrefix(strings.ToLower(ref), "pypa/gh-action-pypi-publish@") {
						with, _ := lookup(step, "with")
						if p, ok := lookup(with, "password"); ok {
							add(p, "job %q: pypa/gh-action-pypi-publish has a password; PyPI publishes with OIDC trusted publishing and no token", jobName)
						}
					}
				}
			}
		}
	}
	return probs, nil
}

// npmTokenProblems reports every line that references an npm token, unless the file
// is npm-bootstrap.yml. It reads the raw text, so comments and expressions count too.
func npmTokenProblems(name string, data []byte) []problem {
	if path.Base(name) == npmBootstrap {
		return nil
	}
	var probs []problem
	for i, line := range strings.Split(string(data), "\n") {
		for _, m := range npmToken.FindAllString(line, -1) {
			probs = append(probs, problem{file: name, line: i + 1, msg: fmt.Sprintf("%s is referenced; npm publishes with OIDC trusted publishing and only %s may use a token", m, npmBootstrap)})
		}
	}
	return probs
}

// pypiTokenProblems reports every line that references a PyPI token or sets a
// TWINE_PASSWORD or INPUT_PASSWORD key, in any workflow.
// It reads the raw text, so comments and expressions count too.
func pypiTokenProblems(name string, data []byte) []problem {
	var probs []problem
	for i, line := range strings.Split(string(data), "\n") {
		for _, m := range pypiToken.FindAllString(line, -1) {
			probs = append(probs, problem{file: name, line: i + 1, msg: fmt.Sprintf("%s is referenced; PyPI publishes with OIDC trusted publishing and no token", m)})
		}
		if m := pypiPass.FindStringSubmatch(line); m != nil {
			probs = append(probs, problem{file: name, line: i + 1, msg: fmt.Sprintf("env key %s sets a PyPI upload password; PyPI publishes with OIDC trusted publishing and no token", m[1])})
		}
	}
	return probs
}

// pinProblem returns why a uses: value is not pinned, or "" when it is.
func pinProblem(n ast.Node) string {
	ref, ok := scalar(n)
	if !ok || ref == "" {
		return "uses: is not a plain string"
	}
	switch {
	case strings.HasPrefix(ref, "./"):
		return ""
	case strings.HasPrefix(ref, "docker://"):
		if digestPin.MatchString(ref) {
			return ""
		}
		return fmt.Sprintf("%s is not pinned by @sha256: digest", ref)
	case shaPin.MatchString(ref):
		return ""
	default:
		return fmt.Sprintf("%s is not pinned to a full 40-hex commit SHA", ref)
	}
}

// onlyContentsRead reports whether a permissions node is exactly {contents: read}.
func onlyContentsRead(n ast.Node) bool {
	es := entries(n)
	if len(es) != 1 || keyOf(es[0]) != "contents" {
		return false
	}
	v, ok := scalar(es[0].Value)
	return ok && v == "read"
}

// entries returns the key/value pairs of a mapping node (nil for anything else).
func entries(n ast.Node) []*ast.MappingValueNode {
	switch m := unwrap(n).(type) {
	case *ast.MappingNode:
		return m.Values
	case *ast.MappingValueNode:
		return []*ast.MappingValueNode{m}
	}
	return nil
}

// items returns the elements of a sequence node (nil for anything else).
func items(n ast.Node) []ast.Node {
	if s, ok := unwrap(n).(*ast.SequenceNode); ok {
		return s.Values
	}
	return nil
}

// lookup returns the value of key in a mapping node.
func lookup(n ast.Node, key string) (ast.Node, bool) {
	for _, e := range entries(n) {
		if keyOf(e) == key {
			return e.Value, true
		}
	}
	return nil, false
}

func keyOf(e *ast.MappingValueNode) string {
	if e == nil || e.Key == nil {
		return ""
	}
	return e.Key.GetToken().Value
}

// scalar returns the text of a scalar node.
func scalar(n ast.Node) (string, bool) {
	switch v := unwrap(n).(type) {
	case *ast.StringNode:
		return v.Value, true
	case *ast.LiteralNode:
		return v.Value.Value, true
	case nil:
		return "", false
	case *ast.MappingNode, *ast.MappingValueNode, *ast.SequenceNode:
		return "", false
	default:
		return v.GetToken().Value, true
	}
}

// unwrap strips tags and anchors so the underlying node can be inspected.
func unwrap(n ast.Node) ast.Node {
	for {
		switch v := n.(type) {
		case *ast.TagNode:
			n = v.Value
		case *ast.AnchorNode:
			n = v.Value
		default:
			return n
		}
	}
}

func lineOf(n ast.Node) int {
	if n == nil || n.GetToken() == nil {
		return 1
	}
	return n.GetToken().Position.Line
}
