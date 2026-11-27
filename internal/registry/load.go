package registry

import (
	"bytes"
	"encoding/json"
	"io"
	"io/fs"
	"maps"
	"math/big"
	"path"
	"regexp"
	"regexp/syntax"
	"slices"
	"strconv"
	"strings"

	"github.com/goccy/go-yaml/ast"
	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/aiagentpro/tokenhound/internal/yamlschema"
)

// Paths inside the registry file system.
const (
	snapshotFile = "snapshot.yaml"
	schemaFile   = "schema/provider.json"
	providersDir = "providers"

	// displayRoot prefixes every path in issues and warnings: the file system
	// handed to Load is the registry directory.
	displayRoot = "registry/"

	// maxFileSize bounds one registry file.
	maxFileSize = 1 << 20

	schemaURL         = "https://github.com/aiagentpro/tokenhound/registry/schema/provider.json"
	snapshotSchemaURL = "https://github.com/aiagentpro/tokenhound/registry/schema/snapshot.json"
)

// snapshotSchema validates snapshot.yaml.
const snapshotSchema = `{
  "$schema": "https://json-schema.org/draft/2020-12/schema",
  "type": "object",
  "additionalProperties": false,
  "required": ["snapshot_version", "schema_version", "min_binary_version", "links"],
  "properties": {
    "snapshot_version": {"type": "string", "pattern": "^[0-9]{4}\\.[0-9]{2}\\.[0-9]{2}(\\.[0-9]+)?$"},
    "schema_version": {"const": 1},
    "min_binary_version": {"type": "string", "pattern": "^[0-9]+\\.[0-9]+\\.[0-9]+$"},
    "links": {
      "type": "object",
      "additionalProperties": false,
      "required": ["scopekeeper"],
      "properties": {
        "scopekeeper": {"type": "string", "format": "uri", "pattern": "^https://[^\\s]+$", "maxLength": 2048}
      }
    }
  }
}`

// Load reads and validates a registry file system laid out like the registry
// directory: snapshot.yaml, schema/provider.json and providers/*.yaml. Files whose
// names start with "_" or "." are ignored.
//
// Any invalid file fails the load with a *LoadError listing every issue as
// "registry/<path>:<line>: <field>: <message>". A provider file naming a verify auth
// scheme this binary does not implement is skipped with a Warning instead, and the
// rest of the snapshot loads.
func Load(fsys fs.FS) (*Registry, []Warning, error) {
	var iss issues
	snap, snapOK := loadSnapshot(fsys, &iss)
	sch := compileProviderSchema(fsys, &iss)
	if sch == nil {
		return nil, nil, iss.err()
	}
	names, ok := providerFiles(fsys, &iss)
	if !ok {
		return nil, nil, iss.err()
	}

	var (
		warns []Warning
		provs []loadedProvider
	)
	for _, name := range names {
		p, w, ok := loadProvider(fsys, name, sch, &iss)
		if w != nil {
			warns = append(warns, *w)
		}
		if ok {
			provs = append(provs, p)
		}
	}
	checkUniqueIDs(provs, &iss)
	ids := map[string]bool{}
	for _, p := range provs {
		ids[p.ID] = true
	}
	spend := loadSpend(fsys, ids, &iss)
	surfaces, surfaceWarns := loadSurfaces(fsys, &iss)
	warns = append(warns, surfaceWarns...)
	if err := iss.err(); err != nil || !snapOK {
		return nil, nil, err
	}
	r := build(snap, provs, spend)
	r.surfaces = surfaces
	r.surfaceByID = make(map[string]int, len(surfaces))
	for i, s := range surfaces {
		r.surfaceByID[s.ID] = i
	}
	return r, warns, nil
}

// loadedProvider is a provider plus what later checks need to report issues.
type loadedProvider struct {
	Provider
	file string
	body ast.Node
	val  any
	res  []*regexp.Regexp
}

func display(name string) string { return displayRoot + name }

func loadSnapshot(fsys fs.FS, iss *issues) (Snapshot, bool) {
	file := display(snapshotFile)
	data, ok := readFile(fsys, snapshotFile, file, iss)
	if !ok {
		return Snapshot{}, false
	}
	doc, ok := parseYAML(data, file, iss)
	if !ok {
		return Snapshot{}, false
	}
	sch, err := compileSchema(snapshotSchemaURL, []byte(snapshotSchema))
	if err != nil {
		iss.add(file, 1, rootField, "internal snapshot schema is invalid")
		return Snapshot{}, false
	}
	if !validate(sch, doc, file, iss) {
		return Snapshot{}, false
	}
	var s Snapshot
	if !decodeStrict(doc, &s, file, iss) {
		return Snapshot{}, false
	}
	return s, true
}

func compileProviderSchema(fsys fs.FS, iss *issues) *jsonschema.Schema {
	file := display(schemaFile)
	data, ok := readFile(fsys, schemaFile, file, iss)
	if !ok {
		return nil
	}
	sch, err := compileSchema(schemaURL, data)
	if err != nil {
		iss.add(file, 1, rootField, "invalid JSON Schema")
		return nil
	}
	return sch
}

// providerFiles lists the provider files to load, sorted by name.
func providerFiles(fsys fs.FS, iss *issues) ([]string, bool) {
	entries, err := fs.ReadDir(fsys, providersDir)
	if err != nil {
		iss.add(display(providersDir), 1, rootField, "cannot read the providers directory")
		return nil, false
	}
	var names []string
	for _, e := range entries {
		n := e.Name()
		if e.IsDir() || strings.HasPrefix(n, "_") || strings.HasPrefix(n, ".") {
			continue
		}
		if ext := path.Ext(n); ext != ".yaml" && ext != ".yml" {
			continue
		}
		names = append(names, path.Join(providersDir, n))
	}
	slices.Sort(names)
	return names, true
}

func readFile(fsys fs.FS, name, file string, iss *issues) ([]byte, bool) {
	f, err := fsys.Open(name)
	if err != nil {
		iss.add(file, 1, rootField, "cannot read file")
		return nil, false
	}
	defer func() { _ = f.Close() }()
	var buf bytes.Buffer
	n, err := buf.ReadFrom(io.LimitReader(f, maxFileSize+1))
	if err != nil {
		iss.add(file, 1, rootField, "cannot read file")
		return nil, false
	}
	if n > maxFileSize {
		iss.add(file, 1, rootField, "file is larger than 1 MiB")
		return nil, false
	}
	return buf.Bytes(), true
}

// loadProvider loads one provider file. It returns ok=false when the file is invalid
// (issues recorded) or skipped (warning returned).
func loadProvider(fsys fs.FS, name string, sch *jsonschema.Schema, iss *issues) (loadedProvider, *Warning, bool) {
	file := display(name)
	data, ok := readFile(fsys, name, file, iss)
	if !ok {
		return loadedProvider{}, nil, false
	}
	doc, ok := parseYAML(data, file, iss)
	if !ok {
		return loadedProvider{}, nil, false
	}
	// Unknown names are checked before schema validation, so a newer snapshot loads
	// in an older binary with the entry skipped.
	if w := checkKnown(authSchemes, dig(doc.Val, "verify", "auth", "scheme"), file, DetailUnknownAuthScheme); w != nil {
		return loadedProvider{}, w, false
	}
	if pts, ok := dig(doc.Val, "patterns").([]any); ok {
		for _, pt := range pts {
			if w := checkKnown(authSchemes, dig(pt, "verify", "auth", "scheme"), file, DetailUnknownAuthScheme); w != nil {
				return loadedProvider{}, w, false
			}
		}
	}
	if !validate(sch, doc, file, iss) {
		return loadedProvider{}, nil, false
	}
	var p Provider
	if !decodeStrict(doc, &p, file, iss) {
		return loadedProvider{}, nil, false
	}
	p.Source = file
	lp := loadedProvider{Provider: p, file: file, body: doc.Body, val: doc.Val}
	if !checkProvider(&lp, iss) {
		return loadedProvider{}, nil, false
	}
	return lp, nil, true
}

func dig(v any, keys ...string) any {
	for _, k := range keys {
		m, ok := v.(map[string]any)
		if !ok {
			return nil
		}
		v = m[k]
	}
	return v
}

func decodeStrict(doc yamlDoc, out any, file string, iss *issues) bool {
	dec := json.NewDecoder(bytes.NewReader(doc.JSON))
	dec.DisallowUnknownFields()
	if err := dec.Decode(out); err != nil {
		iss.add(file, nodeLine(doc.Body), rootField, "value does not match the registry model")
		return false
	}
	return true
}

// checkProvider runs the checks JSON Schema cannot express: regexes compile as RE2
// with bounded repeats, capture groups exist, pattern names are unique,
// requires_keywords comes with keywords, credential parts name real patterns (each
// pattern at most once) and templated verify URLs are consistent with their host
// suffixes and credential parts.
func checkProvider(lp *loadedProvider, iss *issues) bool {
	before := len(*iss)
	add := func(loc []string, msg string) {
		iss.add(lp.file, locate(lp.body, loc), fieldPath(lp.val, loc), msg)
	}
	seen := map[string]bool{}
	lp.res = make([]*regexp.Regexp, len(lp.Patterns))
	for i, pt := range lp.Patterns {
		idx := strconv.Itoa(i)
		if seen[pt.Name] {
			add([]string{"patterns", idx, "name"}, "duplicate pattern name "+strconv.Quote(pt.Name))
		}
		seen[pt.Name] = true
		re, msg := compileRegex(pt.Regex)
		if msg != "" {
			add([]string{"patterns", idx, "regex"}, msg)
			continue
		}
		lp.res[i] = re
		if pt.Prefix != "" && !strings.HasPrefix(literalPrefix(pt.Regex), pt.Prefix) {
			add([]string{"patterns", idx, "prefix"}, "prefix is not a literal prefix of regex")
		}
		if pt.RequiresKeywords && len(pt.Keywords) == 0 {
			add([]string{"patterns", idx, "requires_keywords"}, "requires at least one keyword")
		}
		if pt.SecretGroup > re.NumSubexp() {
			add([]string{"patterns", idx, "secret_group"}, "regex has no capture group "+strconv.Itoa(pt.SecretGroup))
		}
	}
	partNames := map[string]bool{}
	if lp.Credential != nil {
		for _, part := range lp.Credential.Parts {
			partNames[part.Name] = true
		}
	}
	if lp.Verify != nil {
		checkVerify(*lp.Verify, []string{"verify"}, partNames, add)
	}
	for i, pt := range lp.Patterns {
		if pt.Verify != nil {
			checkVerify(*pt.Verify, []string{"patterns", strconv.Itoa(i), "verify"}, partNames, add)
			if pt.DetectOnly {
				add([]string{"patterns", strconv.Itoa(i), "detect_only"}, "a detect_only pattern cannot have a verify block")
			}
		}
	}
	for i, a := range lp.Aliases {
		if a == lp.ID {
			add([]string{"aliases", strconv.Itoa(i)}, "alias equals the provider id")
		}
	}
	if lp.Credential != nil {
		parts := map[string]bool{}
		usedBy := map[string]bool{}
		for i, part := range lp.Credential.Parts {
			idx := strconv.Itoa(i)
			if parts[part.Name] {
				add([]string{"credential", "parts", idx, "name"}, "duplicate part name "+strconv.Quote(part.Name))
			}
			parts[part.Name] = true
			if !seen[part.Pattern] {
				add([]string{"credential", "parts", idx, "pattern"}, "unknown pattern "+strconv.Quote(part.Pattern))
			}
			if usedBy[part.Pattern] {
				add([]string{"credential", "parts", idx, "pattern"}, "pattern "+strconv.Quote(part.Pattern)+" is named by two parts")
			}
			usedBy[part.Pattern] = true
		}
	}
	return len(*iss) == before
}

// checkVerify runs the semantic checks of one verify block at loc: header names, and
// for a templated URL its host suffix and placeholder. partNames are the provider's
// credential part names.
func checkVerify(v Verify, loc []string, partNames map[string]bool, add func([]string, string)) {
	at := func(field ...string) []string { return append(slices.Clone(loc), field...) }
	for _, h := range slices.Sorted(maps.Keys(v.Headers)) {
		if !headerName.MatchString(h) {
			add(at("headers", h), "invalid header name")
		}
	}
	ph := v.Placeholders()
	if len(ph) == 0 {
		if len(v.HostSuffixes) > 0 {
			add(at("host_suffixes"), "host_suffixes requires a templated url")
		}
		return
	}
	if len(ph) > 1 {
		add(at("url"), "at most one placeholder is allowed")
	}
	for _, name := range ph {
		if !partNames[name] {
			add(at("url"), "placeholder "+strconv.Quote(name)+" names no credential part")
		}
	}
	suffix := v.templateSuffix()
	if suffix == "" {
		add(at("url"), "a placeholder must be the whole first host label, followed by two or more literal labels")
		return
	}
	if len(v.HostSuffixes) == 0 {
		add(at("url"), "a templated url requires host_suffixes")
		return
	}
	if !slices.Contains(v.HostSuffixes, suffix) {
		add(at("host_suffixes"), "the url host suffix "+strconv.Quote(suffix)+" is not listed")
	}
	for i, s := range v.HostSuffixes {
		if s != suffix {
			add(at("host_suffixes", strconv.Itoa(i)), "suffix "+strconv.Quote(s)+" is not the url host suffix")
		}
	}
}

// headerName is the allowed shape of a verify request header name.
var headerName = regexp.MustCompile(`^[A-Za-z0-9-]{1,64}$`)

// compileRegex compiles an RE2 regex and rejects unbounded repeats. It returns a
// message (written here) on failure.
func compileRegex(expr string) (*regexp.Regexp, string) {
	tree, err := syntax.Parse(expr, syntax.Perl)
	if err != nil {
		return nil, "invalid regular expression"
	}
	if unbounded(tree) {
		return nil, "unbounded repeat; use {m} or {m,n} instead of *, + or {m,}"
	}
	re, err := regexp.Compile(expr)
	if err != nil {
		return nil, "invalid regular expression"
	}
	if re.MatchString("") {
		return nil, "regex matches the empty string"
	}
	return re, ""
}

// literalPrefix returns the literal text every match of expr starts with, skipping
// leading empty-width assertions such as \b and ^.
func literalPrefix(expr string) string {
	tree, err := syntax.Parse(expr, syntax.Perl)
	if err != nil {
		return ""
	}
	subs := []*syntax.Regexp{tree}
	if tree.Op == syntax.OpConcat {
		subs = tree.Sub
	}
	var b strings.Builder
loop:
	for _, sub := range subs {
		switch sub.Op {
		case syntax.OpBeginLine, syntax.OpBeginText, syntax.OpWordBoundary, syntax.OpNoWordBoundary, syntax.OpEmptyMatch:
			if b.Len() == 0 {
				continue
			}
		case syntax.OpLiteral:
			if sub.Flags&syntax.FoldCase == 0 {
				b.WriteString(string(sub.Rune))
				continue
			}
		}
		break loop
	}
	return b.String()
}

func unbounded(re *syntax.Regexp) bool {
	switch re.Op {
	case syntax.OpStar, syntax.OpPlus:
		return true
	case syntax.OpRepeat:
		if re.Max < 0 {
			return true
		}
	}
	for _, s := range re.Sub {
		if unbounded(s) {
			return true
		}
	}
	return false
}

// checkUniqueIDs rejects duplicate provider ids and aliases across files.
func checkUniqueIDs(provs []loadedProvider, iss *issues) {
	owner := map[string]string{} // id or alias -> file
	for _, p := range provs {
		names := append([]string{p.ID}, p.Aliases...)
		for i, n := range names {
			loc := []string{"id"}
			what := "provider id"
			if i > 0 {
				loc = []string{"aliases", strconv.Itoa(i - 1)}
				what = "alias"
			}
			if f, dup := owner[n]; dup {
				iss.add(p.file, locate(p.body, loc), fieldPath(p.val, loc),
					"duplicate "+what+" "+strconv.Quote(n)+" (already used in "+f+")")
				continue
			}
			owner[n] = p.file
		}
	}
}

func build(snap Snapshot, provs []loadedProvider, spend []loadedSpend) *Registry {
	slices.SortFunc(provs, func(a, b loadedProvider) int { return strings.Compare(a.ID, b.ID) })
	r := &Registry{
		snapshot: snap,
		byID:     map[string]int{},
		detByID:  map[string]int{},
		aliasOf:  map[string]string{},

		spendByID: map[string]int{},
	}
	slices.SortFunc(spend, func(a, b loadedSpend) int { return strings.Compare(a.Provider, b.Provider) })
	for i, s := range spend {
		r.spend = append(r.spend, s.Spend)
		r.spendByID[s.Provider] = i
	}
	for i, lp := range provs {
		r.providers = append(r.providers, lp.Provider)
		r.byID[lp.ID] = i
		for _, a := range lp.Aliases {
			r.byID[a] = i
			r.aliasOf[a] = lp.ID
		}
		for j, pt := range lp.Patterns {
			r.detectors = append(r.detectors, Detector{
				ID:       lp.ID + "." + pt.Name,
				Provider: lp.ID,
				Pattern:  pt,
				re:       lp.res[j],
			})
		}
	}
	slices.SortFunc(r.detectors, func(a, b Detector) int { return strings.Compare(a.ID, b.ID) })
	for i, d := range r.detectors {
		r.detByID[d.ID] = i
	}
	return r
}

// The YAML and schema machinery lives in internal/yamlschema, shared with the config
// loader. These wrappers keep the registry's own issue list type.

type yamlDoc = yamlschema.Doc

func parseYAML(data []byte, file string, iss *issues) (yamlDoc, bool) {
	return yamlschema.Parse(data, file, (*yamlschema.Issues)(iss))
}

func validate(sch *jsonschema.Schema, doc yamlDoc, file string, iss *issues) bool {
	return yamlschema.Validate(sch, doc, file, (*yamlschema.Issues)(iss))
}

func compileSchema(url string, data []byte) (*jsonschema.Schema, error) {
	return yamlschema.Compile(url, data)
}

func nodeLine(n ast.Node) int                { return yamlschema.NodeLine(n) }
func locate(body ast.Node, loc []string) int { return yamlschema.Locate(body, loc) }
func fieldPath(v any, loc []string) string   { return yamlschema.FieldPath(v, loc) }
func show(v any) string                      { return yamlschema.Show(v) }
func rat(r *big.Rat) string                  { return yamlschema.Rat(r) }
