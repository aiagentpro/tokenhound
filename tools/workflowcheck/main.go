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
//     publishing only (Story 4.6);
//   - the tap and bucket credentials HOMEBREW_TAP_DEPLOY_KEY, SCOOP_BUCKET_DEPLOY_KEY
//     (Story 4.28) and the fallback tokens HOMEBREW_TAP_TOKEN, SCOOP_BUCKET_TOKEN appear
//     only inside the tap-publish job of release.yml, that job asks for no id-token,
//     and no workflow uses toJSON(secrets) or `secrets: inherit` (Story 4.4);
//   - `packages: write` (or a job's `write-all`) appears only in the docker-publish job
//     of release.yml, the one job that pushes the container image to ghcr.io
//     (Story 4.7);
//   - in release.yml (the release chain, with a release-please job) every job except release-please, changelog and tag-signature
//     depends on tag-signature, directly or through its needs chain, so nothing is
//     built or published before the release tag's signature is checked (Story 4.12);
//   - release-gates.yml asks for no write scope, and post-publish.yml for none but
//     `issues: write` (the release-blocker issue): the gate and install checks run
//     release-PR and published code, so they never get a token that can push,
//     publish, sign or comment on pull requests (Story 4.18); nightly.yml (the heavy
//     CI tier) asks for none but `issues: write` (the ci-nightly issue) and
//     `id-token: write` (keyless signing in the Action self-test) (Story 4.29).
//   - no workflow references TOKENHOUND_READ_TOKEN or GOPRIVATE (the benchmark lives
//     in benchmark/ and builds TokenHound from the same checkout, so no private-module
//     token or setup is needed) or a model provider credential (ANTHROPIC_API_KEY,
//     ANTHROPIC_AUTH_TOKEN, CLAUDE_CODE_OAUTH_TOKEN, OPENAI_API_KEY, CODEX_API_KEY),
//     in any case: CI runs the coding-agent baseline only with the fake agent
//     (Story 4.22);
//   - a job that runs in benchmark/ (a job or step working-directory of benchmark,
//     or a run: script with -C benchmark or cd benchmark) checks out the full history (actions/checkout with fetch-depth: 0): the benchmark exports the
//     TokenHound commit pinned in benchmark/tools.lock from the same clone, and on a
//     shallow clone its tests skip instead of running (Story 4.22).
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
	tapToken  = regexp.MustCompile(`(?i)HOMEBREW_TAP_(?:TOKEN|DEPLOY_KEY)|SCOOP_BUCKET_(?:TOKEN|DEPLOY_KEY)`)
	// benchSecret matches what the benchmark must never need in CI: the old
	// private-module token and setup, and model provider keys.
	benchSecret = regexp.MustCompile(`(?i)TOKENHOUND_READ_TOKEN|GOPRIVATE|ANTHROPIC_API_KEY|ANTHROPIC_AUTH_TOKEN|CLAUDE_CODE_OAUTH_TOKEN|OPENAI_API_KEY|CODEX_API_KEY`)
	// benchRun matches a run: script that works in benchmark/.
	benchRun = regexp.MustCompile(`(^|[\s;&|(])(-C\s+|cd\s+)(\./)?benchmark(/|\s|$|[;&|)])`)
	// secretsAll matches toJSON(secrets) and `secrets: inherit`, which pass every secret.
	secretsAll = regexp.MustCompile(`(?i)toJSON\(\s*secrets\s*\)|secrets\s*:\s*inherit\b`)
)

// In release.yml every job except these needs the tag-signature job.
const tagSignatureJob = "tag-signature"

var tagSignatureExempt = map[string]bool{"release-please": true, "changelog": true, tagSignatureJob: true}

// The tap and bucket deploy keys and tokens may be used only by this job of this workflow.
const (
	tapWorkflow = "release.yml"
	tapJob      = "tap-publish"
)

// Only this job of release.yml may ask for packages: write (push to ghcr.io).
const dockerJob = "docker-publish"

// gateWorkflows are the release gate, post-publish and nightly workflows, with the
// only write scopes their jobs may ask for (Stories 4.18 and 4.29).
var gateWorkflows = map[string]map[string]bool{
	"release-gates.yml": {},
	"post-publish.yml":  {"issues": true},
	"nightly.yml":       {"issues": true, "id-token": true},
}

// benchmarkDir is the benchmark's directory; jobs that run there need full history.
const benchmarkDir = "benchmark"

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
	probs = append(probs, tapTokenProblems(name, data, f.Docs)...)
	probs = append(probs, benchSecretProblems(name, data)...)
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
		// The release chain is the release.yml that runs release-please.
		if _, chain := lookup(jobs, "release-please"); chain && path.Base(name) == tapWorkflow {
			probs = append(probs, tagSignatureProblems(name, jobs)...)
		}
		for _, job := range entries(jobs) {
			jobName := keyOf(job)
			if p, ok := lookup(job.Value, "permissions"); ok {
				if s, isScalar := scalar(p); isScalar && s == "write-all" {
					add(p, "job %q: permissions write-all is too broad; list the scopes it needs", jobName)
				}
			}
			if p, ok := lookup(job.Value, "permissions"); ok && (jobName != dockerJob || path.Base(name) != tapWorkflow) {
				if v, ok := lookup(p, "packages"); ok {
					if s, _ := scalar(v); s == "write" {
						add(v, "job %q: packages: write is allowed only in the %s job of %s", jobName, dockerJob, tapWorkflow)
					}
				}
			}
			if allowed, gate := gateWorkflows[path.Base(name)]; gate {
				if p, ok := lookup(job.Value, "permissions"); ok {
					for _, scope := range entries(p) {
						if s, _ := scalar(scope.Value); s == "write" && !allowed[keyOf(scope)] {
							add(scope, "job %q: %s may not ask for %s: write", jobName, path.Base(name), keyOf(scope))
						}
					}
				}
			}
			if jobName == tapJob && path.Base(name) == tapWorkflow {
				if p, ok := lookup(job.Value, "permissions"); ok {
					if _, idToken := lookup(p, "id-token"); idToken {
						add(p, "job %q: holds the tap and bucket credentials and must not ask for id-token", jobName)
					}
				}
			}
			if u, ok := lookup(job.Value, "uses"); ok {
				if msg := pinProblem(u); msg != "" {
					add(u, "job %q: %s", jobName, msg)
				}
			}
			steps, _ := lookup(job.Value, "steps")
			if n := benchmarkNode(job.Value, steps); n != nil && !fullHistory(steps) {
				add(n, "job %q: runs in %s/ but does not check out the full history (actions/checkout with fetch-depth: 0); the benchmark builds the pinned TokenHound commit from this clone", jobName, benchmarkDir)
			}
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

// isBenchmarkDir reports whether a working-directory value names benchmark/.
func isBenchmarkDir(n ast.Node) bool {
	dir, _ := scalar(n)
	return strings.TrimSuffix(strings.TrimPrefix(dir, "./"), "/") == benchmarkDir
}

// benchmarkNode returns the first node showing that a job works in benchmark/:
// defaults.run.working-directory, a step's working-directory, or a run: script
// with -C benchmark or cd benchmark. It returns nil for any other job.
func benchmarkNode(job, steps ast.Node) ast.Node {
	if d, ok := lookup(job, "defaults"); ok {
		if r, ok := lookup(d, "run"); ok {
			if wd, ok := lookup(r, "working-directory"); ok && isBenchmarkDir(wd) {
				return wd
			}
		}
	}
	for _, step := range items(steps) {
		if wd, ok := lookup(step, "working-directory"); ok && isBenchmarkDir(wd) {
			return wd
		}
		if r, ok := lookup(step, "run"); ok {
			if text, _ := scalar(r); benchRun.MatchString(text) {
				return r
			}
		}
	}
	return nil
}

// fullHistory reports whether steps check out the full history: an
// actions/checkout step with fetch-depth: 0.
func fullHistory(steps ast.Node) bool {
	for _, step := range items(steps) {
		u, ok := lookup(step, "uses")
		if ref, _ := scalar(u); !ok || !strings.HasPrefix(ref, "actions/checkout@") {
			continue
		}
		with, _ := lookup(step, "with")
		if d, ok := lookup(with, "fetch-depth"); ok {
			if v, _ := scalar(d); v == "0" {
				return true
			}
		}
	}
	return false
}

// benchSecretProblems reports every line that references the old private-module
// token or setup or a model provider key, in any workflow. It reads the raw text,
// so comments and expressions count too.
func benchSecretProblems(name string, data []byte) []problem {
	var probs []problem
	for i, line := range strings.Split(string(data), "\n") {
		for _, m := range benchSecret.FindAllString(line, -1) {
			probs = append(probs, problem{file: name, line: i + 1, msg: fmt.Sprintf("%s is referenced; the benchmark builds TokenHound from this checkout and CI never runs a live coding agent", m)})
		}
	}
	return probs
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

// tapTokenProblems reports every line that references a tap or bucket credential
// (HOMEBREW_TAP_DEPLOY_KEY, SCOOP_BUCKET_DEPLOY_KEY, HOMEBREW_TAP_TOKEN or
// SCOOP_BUCKET_TOKEN) outside the tap-publish job of release.yml, and every
// toJSON(secrets) or `secrets: inherit` in any workflow (both hand every secret,
// tap credentials included, to code outside that job). The job spans from its key line to
// the line before the next key indented at or above the job key (the next job, or a
// top-level key after jobs:). It reads the raw text, so comments and expressions
// count too.
func tapTokenProblems(name string, data []byte, docs []*ast.DocumentNode) []problem {
	lines := strings.Split(string(data), "\n")
	first, last := 0, -1
	if path.Base(name) == tapWorkflow {
		for _, doc := range docs {
			if doc.Body == nil {
				continue
			}
			jobs, _ := lookup(doc.Body, "jobs")
			for _, job := range entries(jobs) {
				if keyOf(job) != tapJob {
					continue
				}
				first = lineOf(job.Key)
				indent := indentOf(lines[first-1])
				last = len(lines)
				for n := first + 1; n <= len(lines); n++ {
					l := lines[n-1]
					t := strings.TrimSpace(l)
					if t == "" || strings.HasPrefix(t, "#") {
						continue
					}
					if indentOf(l) <= indent {
						last = n - 1
						break
					}
				}
			}
		}
	}
	var probs []problem
	for i, line := range lines {
		n := i + 1
		for _, m := range secretsAll.FindAllString(line, -1) {
			probs = append(probs, problem{file: name, line: n, msg: fmt.Sprintf("%s passes every secret, tap credentials included; reference each secret by name", m)})
		}
		if n >= first && n <= last {
			continue
		}
		for _, m := range tapToken.FindAllString(line, -1) {
			probs = append(probs, problem{file: name, line: n, msg: fmt.Sprintf("%s is referenced outside the %s job of %s; each tap credential is confined to that job", m, tapJob, tapWorkflow)})
		}
	}
	return probs
}

// tagSignatureProblems reports every job of release.yml, other than release-please,
// changelog and tag-signature, that does not depend on tag-signature directly or
// through its needs chain.
func tagSignatureProblems(name string, jobs ast.Node) []problem {
	needs := map[string][]string{}
	var order []*ast.MappingValueNode
	for _, job := range entries(jobs) {
		order = append(order, job)
		n, _ := lookup(job.Value, "needs")
		if s, ok := scalar(n); ok && s != "" {
			needs[keyOf(job)] = []string{s}
			continue
		}
		for _, it := range items(n) {
			if s, ok := scalar(it); ok {
				needs[keyOf(job)] = append(needs[keyOf(job)], s)
			}
		}
	}
	var dependsOn func(job string, seen map[string]bool) bool
	dependsOn = func(job string, seen map[string]bool) bool {
		if seen[job] {
			return false
		}
		seen[job] = true
		for _, n := range needs[job] {
			if n == tagSignatureJob || dependsOn(n, seen) {
				return true
			}
		}
		return false
	}
	var probs []problem
	for _, job := range order {
		j := keyOf(job)
		if tagSignatureExempt[j] || dependsOn(j, map[string]bool{}) {
			continue
		}
		probs = append(probs, problem{file: name, line: lineOf(job.Key), msg: fmt.Sprintf("job %q: does not depend on %s (needs, directly or through another job); nothing may build or publish before the release tag signature is checked", j, tagSignatureJob)})
	}
	return probs
}

// indentOf returns the number of leading spaces of a line.
func indentOf(line string) int {
	return len(line) - len(strings.TrimLeft(line, " "))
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
