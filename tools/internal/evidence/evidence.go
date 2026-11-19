// Package evidence resolves the evidence references that documents in this repository
// cite, so a checker can fail when a cited test, CI job or file no longer exists. It is
// shared by tools/threatmodelcheck (docs/threat-model.md) and tools/checklistcheck
// (docs/release/v1-checklist.md).
//
// References are backticked in the documents and carry a kind prefix:
//
//   - `test:<dir>.<Func>`: a test function named <Func> with the signature go test runs
//     (func TestX(t *testing.T), FuzzX(f *testing.F), BenchmarkX(b *testing.B) or
//     ExampleX()) in a *_test.go file directly in <dir> (repo-relative, forward
//     slashes). Any build tag counts (e2e, benchmark, an OS) except one that no build
//     can satisfy, such as //go:build ignore: go test never runs such a file;
//   - `job:<workflow>/<job id>`: a job id under jobs: in .github/workflows/<workflow>;
//   - `file:<path>`: a repo-relative file or directory.
package evidence

import (
	"fmt"
	"go/build/constraint"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/goccy/go-yaml"
)

// Workflows is the directory of the GitHub Actions workflows, relative to the root.
const Workflows = ".github/workflows"

var (
	testName = regexp.MustCompile(`^(Test|Fuzz|Benchmark|Example)[A-Za-z0-9_]*$`)
	jobID    = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_-]*$`)
)

// Resolver resolves references against one repository root, caching parsed workflows.
type Resolver struct {
	root string
	jobs map[string]map[string]bool // workflow file name -> job ids (nil: unreadable)
}

// New returns a Resolver for the repository at root.
func New(root string) *Resolver {
	return &Resolver{root: root, jobs: map[string]map[string]bool{}}
}

// Root returns the repository root the Resolver reads.
func (r *Resolver) Root() string { return r.root }

// CleanRel returns ref as a clean repo-relative slash path, or "" when it is absolute
// or leaves the root.
func CleanRel(ref string) string {
	if ref == "" || strings.HasPrefix(ref, "/") || strings.Contains(ref, `\`) || filepath.IsAbs(ref) {
		return ""
	}
	p := path.Clean(ref)
	if p == ".." || strings.HasPrefix(p, "../") {
		return ""
	}
	return p
}

// Test returns why `test:<ref>` does not exist, or "" when it does.
func (r *Resolver) Test(ref string) string {
	dot := strings.LastIndex(ref, ".")
	if dot <= 0 || dot == len(ref)-1 {
		return fmt.Sprintf("test %s: want <dir>.<TestName>", ref)
	}
	dir, fn := ref[:dot], ref[dot+1:]
	rel := CleanRel(dir)
	if rel == "" {
		return fmt.Sprintf("test %s: directory must be relative to the repository root", ref)
	}
	if !testName.MatchString(fn) {
		return fmt.Sprintf("test %s: %s is not a Test, Fuzz, Benchmark or Example function name", ref, fn)
	}
	files, err := filepath.Glob(filepath.Join(r.root, filepath.FromSlash(rel), "*_test.go"))
	if err != nil || len(files) == 0 {
		return fmt.Sprintf("test %s: no *_test.go files in %s", ref, rel)
	}
	decl := regexp.MustCompile(`(?m)^func ` + regexp.QuoteMeta(fn) + `\(` + signature(fn) + `\)\s*\{`)
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err == nil && decl.Match(data) && buildable(data) {
			return ""
		}
	}
	return fmt.Sprintf("test %s: no func %s in %s/*_test.go (with the go test signature, in a file some build compiles)", ref, fn, rel)
}

// signature is the parameter list regexp go test requires for a function named fn.
func signature(fn string) string {
	switch {
	case strings.HasPrefix(fn, "Test"):
		return `[A-Za-z_][A-Za-z0-9_]* \*testing\.T`
	case strings.HasPrefix(fn, "Fuzz"):
		return `[A-Za-z_][A-Za-z0-9_]* \*testing\.F`
	case strings.HasPrefix(fn, "Benchmark"):
		return `[A-Za-z_][A-Za-z0-9_]* \*testing\.B`
	}
	return ``
}

// buildable reports whether some build compiles the file: its //go:build line (if
// any) holds for some setting of its tags with "ignore" unset. A file tagged
// //go:build ignore (alone or ANDed with other tags) is never built.
func buildable(data []byte) bool {
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "package ") {
			return true
		}
		if !constraint.IsGoBuild(line) {
			continue
		}
		expr, err := constraint.Parse(line)
		if err != nil {
			return false
		}
		var tags []string
		collectTags(expr, &tags)
		if len(tags) > 16 {
			return true // too many to enumerate; assume a build exists
		}
		for set := 0; set < 1<<len(tags); set++ {
			on := map[string]bool{}
			for i, tag := range tags {
				on[tag] = set&(1<<i) != 0 && tag != "ignore"
			}
			if expr.Eval(func(tag string) bool { return on[tag] }) {
				return true
			}
		}
		return false
	}
	return true
}

// collectTags appends the distinct tags of expr to tags.
func collectTags(expr constraint.Expr, tags *[]string) {
	switch x := expr.(type) {
	case *constraint.TagExpr:
		for _, t := range *tags {
			if t == x.Tag {
				return
			}
		}
		*tags = append(*tags, x.Tag)
	case *constraint.NotExpr:
		collectTags(x.X, tags)
	case *constraint.AndExpr:
		collectTags(x.X, tags)
		collectTags(x.Y, tags)
	case *constraint.OrExpr:
		collectTags(x.X, tags)
		collectTags(x.Y, tags)
	}
}

// Job returns why `job:<ref>` does not exist, or "" when it does.
func (r *Resolver) Job(ref string) string {
	slash := strings.Index(ref, "/")
	if slash <= 0 || slash == len(ref)-1 {
		return fmt.Sprintf("job %s: want <workflow file>/<job id>", ref)
	}
	wf, id := ref[:slash], ref[slash+1:]
	if strings.ContainsAny(wf, `/\`) || wf == "." || wf == ".." || !jobID.MatchString(id) {
		return fmt.Sprintf("job %s: want <workflow file>/<job id>", ref)
	}
	jobs := r.Jobs(wf)
	if jobs == nil {
		return fmt.Sprintf("job %s: %s/%s does not exist or is not a workflow", ref, Workflows, wf)
	}
	if !jobs[id] {
		return fmt.Sprintf("job %s: %s has no job %q", ref, wf, id)
	}
	return ""
}

// Jobs returns the job ids of one workflow file name, or nil when it cannot be read or
// has no jobs.
func (r *Resolver) Jobs(wf string) map[string]bool {
	if jobs, ok := r.jobs[wf]; ok {
		return jobs
	}
	var ids map[string]bool
	if data, err := os.ReadFile(filepath.Join(r.root, filepath.FromSlash(Workflows), wf)); err == nil {
		var doc struct {
			Jobs map[string]any `yaml:"jobs"`
		}
		if yaml.Unmarshal(data, &doc) == nil && len(doc.Jobs) > 0 {
			ids = make(map[string]bool, len(doc.Jobs))
			for id := range doc.Jobs {
				ids[id] = true
			}
		}
	}
	r.jobs[wf] = ids
	return ids
}

// File returns why `file:<ref>` does not exist, or "" when it does.
func (r *Resolver) File(ref string) string {
	rel := CleanRel(strings.TrimSuffix(ref, "/"))
	if rel == "" {
		return fmt.Sprintf("file %s: path must be relative to the repository root", ref)
	}
	if _, err := os.Stat(filepath.Join(r.root, filepath.FromSlash(rel))); err != nil {
		return fmt.Sprintf("file %s: does not exist", ref)
	}
	return ""
}
