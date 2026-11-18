package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"math/big"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"syscall"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/aiagentpro/tokenhound/docs/schema"
	"github.com/aiagentpro/tokenhound/internal/warnx"
	"github.com/aiagentpro/tokenhound/internal/yamlschema"
	"github.com/aiagentpro/tokenhound/pkg/model"
)

// BaselineFile is the default baseline file at the scan root
// (docs/schema/baseline.v1.json).
const BaselineFile = ".tokenhound-baseline.json"

const baselineSchemaDisplayFile = "docs/schema/baseline.v1.json"

// compiledBaselineSchema compiles the embedded baseline schema once per process.
var compiledBaselineSchema = sync.OnceValues(func() (*jsonschema.Schema, error) {
	return yamlschema.Compile(schema.BaselineV1ID, schema.BaselineV1)
})

// BaselinePath returns the baseline file of a resolved configuration: the baseline
// key from any tier (a project-tier value already kept lexically inside the root),
// or <root>/.tokenhound-baseline.json. A project-tier or default file that resolves
// through a symlink to a place outside root (the file itself, or the directory it
// would be written to) is an issue: a repository must not make TokenHound read or
// overwrite a file outside it. cwd names the file in the issue.
func BaselinePath(res Resolved, root, cwd string) (string, *Error) {
	file, trusted := filepath.Join(root, BaselineFile), false
	if p, ok := res.Paths["baseline"]; ok && p.Path != "" {
		file, trusted = p.Path, p.Tier != TierProject
	}
	if !trusted && baselineEscapes(root, file) {
		return "", &Error{Issues: []yamlschema.Issue{{Message: "baseline file " + strconv.Quote(DisplayPath(cwd, file)) + " is outside the project root"}}}
	}
	return file, nil
}

// baselineEscapes reports whether file, or for a file that does not exist yet its
// deepest existing ancestor plus the missing components, resolves through symlinks
// to a place outside root. A dangling symlink
// counts as escaping. Paths that cannot be
// resolved at all are left to the read or write.
func baselineEscapes(root, file string) bool {
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return false
	}
	// Resolve the deepest existing ancestor and rejoin the components that do not
	// exist yet: the write creates them under wherever that ancestor leads.
	var rest []string
	p := file
	for {
		resolved, err := filepath.EvalSymlinks(p)
		if err == nil {
			real := filepath.Join(append([]string{resolved}, rest...)...)
			rel, err := filepath.Rel(realRoot, real)
			return err != nil || !filepath.IsLocal(rel)
		}
		if info, lerr := os.Lstat(p); lerr == nil && info.Mode()&fs.ModeSymlink != 0 {
			return true // a dangling symlink: writing would create its target
		}
		parent := filepath.Dir(p)
		if parent == p {
			return false
		}
		rest = append([]string{filepath.Base(p)}, rest...)
		p = parent
	}
}

// DisplayPath is how a file is named to the user: relative to cwd with forward
// slashes when it is inside cwd, else its absolute slash path.
func DisplayPath(cwd, file string) string {
	if rel, err := filepath.Rel(cwd, file); err == nil && filepath.IsLocal(rel) {
		return filepath.ToSlash(rel)
	}
	return filepath.ToSlash(file)
}

// loadBaseline reads and validates the baseline file into res.Baseline. An absent
// file (or one under a path component that is not a directory) is no baseline, silently, unless new_only is on: then a baseline_missing
// warning names the expected file and every finding counts for fail_on. A file that
// cannot be read, is not valid JSON, fails the schema or has a newer schema_version
// is an issue "<file>: <field>: <message>" that never repeats a value.
func (r *resolver) loadBaseline(res *Resolved) {
	file, perr := BaselinePath(*res, r.root, r.cwd)
	if perr != nil {
		r.iss = append(r.iss, perr.Issues...)
		return
	}
	display := DisplayPath(r.cwd, file)
	data, err := r.in.ReadFile(file)
	switch {
	case err != nil && (errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR)):
		if res.NewOnly {
			r.warns = append(r.warns, warnx.From(warnx.New(model.CodeBaselineMissing, display, fs.ErrNotExist)))
		}
		return
	case err != nil:
		r.iss = append(r.iss, yamlschema.Issue{Message: "baseline file " + strconv.Quote(display) + " cannot be read"})
		return
	case len(data) > yamlschema.MaxFileSize:
		r.iss = append(r.iss, yamlschema.Issue{File: display, Field: yamlschema.RootField, Message: "file is larger than 1 MiB"})
		return
	}
	b, iss := ParseBaseline(data, display)
	if len(iss) > 0 {
		r.iss = append(r.iss, iss...)
		return
	}
	res.Baseline = b
}

// ParseBaseline parses and validates one baseline file. display names the file in
// issues, which read "<display>: <field>: <message>" (no line) and never contain a
// value from the file.
func ParseBaseline(data []byte, display string) (*model.Baseline, []yamlschema.Issue) {
	issue := func(field, msg string) []yamlschema.Issue {
		return []yamlschema.Issue{{File: display, Field: field, Message: msg}}
	}
	if !json.Valid(data) {
		return nil, issue(yamlschema.RootField, "invalid JSON syntax")
	}
	inst, err := jsonschema.UnmarshalJSON(bytes.NewReader(data))
	if err != nil {
		return nil, issue(yamlschema.RootField, "invalid JSON syntax")
	}
	if msg, bad := baselineVersion(inst); bad {
		return nil, issue("schema_version", msg)
	}
	sch, err := compiledBaselineSchema()
	if err != nil {
		return nil, []yamlschema.Issue{{File: baselineSchemaDisplayFile, Field: yamlschema.RootField, Message: "internal baseline schema is invalid"}}
	}
	var iss yamlschema.Issues
	if !yamlschema.Validate(sch, yamlschema.Doc{Val: inst}, display, &iss) {
		out := make([]yamlschema.Issue, len(iss))
		for i, is := range iss {
			is.Line = 0 // a JSON file is named without lines
			out[i] = is
		}
		return nil, yamlschema.Sorted(out)
	}
	var b model.Baseline
	if err := json.Unmarshal(data, &b); err != nil {
		return nil, issue(yamlschema.RootField, "invalid value")
	}
	seen := make(map[string]bool, len(b.Findings))
	for i, f := range b.Findings {
		if seen[f.ID] {
			return nil, issue("findings["+strconv.Itoa(i)+"].id", "duplicate id")
		}
		seen[f.ID] = true
	}
	if b.Findings == nil {
		b.Findings = []model.BaselineFinding{}
	}
	return &b, nil
}

// baselineVersion checks schema_version before schema validation, so a newer file
// is named as unsupported rather than as a schema violation. A missing or
// non-integer value is left to the schema.
func baselineVersion(inst any) (string, bool) {
	m, ok := inst.(map[string]any)
	if !ok {
		return "", false
	}
	n, ok := m["schema_version"].(json.Number)
	if !ok {
		return "", false
	}
	rat, ok := new(big.Rat).SetString(string(n))
	if !ok || !rat.IsInt() || rat.Cmp(big.NewRat(model.BaselineSchemaVersion, 1)) <= 0 {
		return "", false
	}
	v := rat.Num().String()
	if len(v) > 20 {
		v = "" // a huge number is not repeated
	}
	msg := "unsupported baseline version " + v + " (supported: " + strconv.Itoa(model.BaselineSchemaVersion) + ")"
	if v == "" {
		msg = "unsupported baseline version (supported: " + strconv.Itoa(model.BaselineSchemaVersion) + ")"
	}
	return msg, true
}
