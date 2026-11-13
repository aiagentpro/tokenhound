package registry

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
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

	"github.com/goccy/go-yaml"
	"github.com/goccy/go-yaml/ast"
	"github.com/goccy/go-yaml/parser"
	"github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/santhosh-tekuri/jsonschema/v6/kind"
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
  "required": ["snapshot_version", "schema_version", "min_binary_version"],
  "properties": {
    "snapshot_version": {"type": "string", "pattern": "^[0-9]{4}\\.[0-9]{2}\\.[0-9]{2}(\\.[0-9]+)?$"},
    "schema_version": {"const": 1},
    "min_binary_version": {"type": "string", "pattern": "^[0-9]+\\.[0-9]+\\.[0-9]+$"}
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
	if err := iss.err(); err != nil || !snapOK {
		return nil, nil, err
	}
	return build(snap, provs), warns, nil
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

func compileSchema(url string, data []byte) (*jsonschema.Schema, error) {
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	c := jsonschema.NewCompiler()
	c.DefaultDraft(jsonschema.Draft2020)
	c.AssertFormat()
	if err := c.AddResource(url, doc); err != nil {
		return nil, err
	}
	return c.Compile(url)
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

// yamlDoc is one parsed YAML document: its AST for line numbers and its value in
// JSON form for validation and decoding.
type yamlDoc struct {
	body ast.Node
	json []byte
	val  any
}

func parseYAML(data []byte, file string, iss *issues) (yamlDoc, bool) {
	f, err := parser.ParseBytes(data, 0)
	if err != nil {
		iss.add(file, yamlErrLine(err), rootField, "invalid YAML syntax")
		return yamlDoc{}, false
	}
	var body ast.Node
	if len(f.Docs) > 1 {
		iss.add(file, nodeLine(f.Docs[1]), rootField, "file must contain a single YAML document")
		return yamlDoc{}, false
	}
	if len(f.Docs) == 1 {
		body = f.Docs[0].Body
	}
	// Anchors and aliases are rejected before expansion, so a small file cannot
	// expand into a huge value (billion laughs).
	if body != nil {
		if line, ok := firstAnchorOrAlias(body); ok {
			iss.add(file, line, rootField, "anchors and aliases are not allowed")
			return yamlDoc{}, false
		}
	}
	var v any
	if body != nil {
		if err := yaml.NodeToValue(body, &v); err != nil {
			iss.add(file, yamlErrLine(err), rootField, "invalid YAML value")
			return yamlDoc{}, false
		}
	}
	js, err := json.Marshal(v)
	if err != nil {
		iss.add(file, nodeLine(body), rootField, "value cannot be represented as JSON")
		return yamlDoc{}, false
	}
	inst, err := jsonschema.UnmarshalJSON(bytes.NewReader(js))
	if err != nil {
		iss.add(file, nodeLine(body), rootField, "value cannot be represented as JSON")
		return yamlDoc{}, false
	}
	return yamlDoc{body: body, json: js, val: inst}, true
}

// firstAnchorOrAlias returns the line of the first anchor or alias node in body.
func firstAnchorOrAlias(body ast.Node) (int, bool) {
	nodes := append(ast.Filter(ast.AnchorType, body), ast.Filter(ast.AliasType, body)...)
	if len(nodes) == 0 {
		return 0, false
	}
	line := nodeLine(nodes[0])
	for _, n := range nodes[1:] {
		line = min(line, nodeLine(n))
	}
	return line, true
}

func yamlErrLine(err error) int {
	var ye yaml.Error
	if errors.As(err, &ye) {
		if tk := ye.GetToken(); tk != nil && tk.Position != nil {
			return tk.Position.Line
		}
	}
	return 1
}

func nodeLine(n ast.Node) int {
	if n == nil {
		return 1
	}
	switch t := n.(type) {
	case *ast.MappingValueNode:
		if t.Key != nil {
			n = t.Key
		}
	case *ast.DocumentNode:
		// DocumentNode.GetToken dereferences Start, which is nil without "---".
		if t.Start != nil && t.Start.Position != nil {
			return t.Start.Position.Line
		}
		return nodeLine(t.Body)
	}
	if tk := n.GetToken(); tk != nil && tk.Position != nil {
		return tk.Position.Line
	}
	return 1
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
	if w := checkKnown(authSchemes, dig(doc.val, "verify", "auth", "scheme"), file, DetailUnknownAuthScheme); w != nil {
		return loadedProvider{}, w, false
	}
	if !validate(sch, doc, file, iss) {
		return loadedProvider{}, nil, false
	}
	var p Provider
	if !decodeStrict(doc, &p, file, iss) {
		return loadedProvider{}, nil, false
	}
	p.Source = file
	lp := loadedProvider{Provider: p, file: file, body: doc.body, val: doc.val}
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
	dec := json.NewDecoder(bytes.NewReader(doc.json))
	dec.DisallowUnknownFields()
	if err := dec.Decode(out); err != nil {
		iss.add(file, nodeLine(doc.body), rootField, "value does not match the registry model")
		return false
	}
	return true
}

// validate checks doc against sch and records one issue per failing leaf.
func validate(sch *jsonschema.Schema, doc yamlDoc, file string, iss *issues) bool {
	err := sch.Validate(doc.val)
	if err == nil {
		return true
	}
	var ve *jsonschema.ValidationError
	if !errors.As(err, &ve) {
		iss.add(file, nodeLine(doc.body), rootField, "invalid value")
		return false
	}
	before := len(*iss)
	collect(ve, func(loc []string, msg string) {
		iss.add(file, locate(doc.body, loc), fieldPath(doc.val, loc), msg)
	})
	if len(*iss) == before {
		iss.add(file, nodeLine(doc.body), rootField, "invalid value")
	}
	return false
}

// collect walks a validation error tree and reports each leaf as an instance
// location plus a message written here (never the library's text).
func collect(ve *jsonschema.ValidationError, report func(loc []string, msg string)) {
	loc := ve.InstanceLocation
	switch k := ve.ErrorKind.(type) {
	case *kind.Required:
		for _, m := range k.Missing {
			report(appendLoc(loc, m), "required field is missing")
		}
		return
	case *kind.AdditionalProperties:
		for _, p := range k.Properties {
			report(appendLoc(loc, p), "unknown field")
		}
		return
	}
	if len(ve.Causes) > 0 {
		for _, c := range ve.Causes {
			collect(c, report)
		}
		return
	}
	report(loc, message(ve.ErrorKind))
}

func appendLoc(loc []string, s string) []string {
	return append(slices.Clone(loc), s)
}

func message(k jsonschema.ErrorKind) string {
	switch k := k.(type) {
	case *kind.Enum:
		want := make([]string, len(k.Want))
		for i, w := range k.Want {
			want[i] = show(w)
		}
		if len(want) == 1 {
			return "value must be " + want[0]
		}
		return "value must be one of " + strings.Join(want, ", ")
	case *kind.Const:
		return "value must be " + show(k.Want)
	case *kind.Type:
		return "value must be of type " + strings.Join(k.Want, " or ")
	case *kind.Pattern:
		return "value must match " + k.Want
	case *kind.Format:
		return "value must be a valid " + k.Want
	case *kind.MinLength:
		if k.Want == 1 {
			return "value must not be empty"
		}
		return "value must be at least " + strconv.Itoa(k.Want) + " characters"
	case *kind.MaxLength:
		return "value must be at most " + strconv.Itoa(k.Want) + " characters"
	case *kind.MinItems:
		return "must have at least " + strconv.Itoa(k.Want) + " item(s)"
	case *kind.MaxItems:
		return "must have at most " + strconv.Itoa(k.Want) + " item(s)"
	case *kind.MinProperties:
		return "must have at least " + strconv.Itoa(k.Want) + " field(s)"
	case *kind.MaxProperties:
		return "must have at most " + strconv.Itoa(k.Want) + " field(s)"
	case *kind.UniqueItems:
		return "items must be unique"
	case *kind.Minimum:
		return "value must be >= " + rat(k.Want)
	case *kind.Maximum:
		return "value must be <= " + rat(k.Want)
	case *kind.ExclusiveMinimum:
		return "value must be > " + rat(k.Want)
	case *kind.ExclusiveMaximum:
		return "value must be < " + rat(k.Want)
	case *kind.FalseSchema:
		return "field is not allowed"
	}
	return "invalid value"
}

func rat(r *big.Rat) string {
	if r == nil {
		return "?"
	}
	if r.IsInt() {
		return r.Num().String()
	}
	return r.FloatString(3)
}

func show(v any) string {
	switch v := v.(type) {
	case string:
		return v
	case json.Number:
		return v.String()
	case bool:
		return strconv.FormatBool(v)
	case nil:
		return "null"
	}
	return fmt.Sprint(v)
}

// fieldPath formats an instance location as patterns[0].confidence, using the value
// to tell array indexes from object keys.
func fieldPath(v any, loc []string) string {
	var b strings.Builder
	for _, seg := range loc {
		if arr, ok := v.([]any); ok {
			b.WriteString("[" + seg + "]")
			if i, err := strconv.Atoi(seg); err == nil && i >= 0 && i < len(arr) {
				v = arr[i]
			} else {
				v = nil
			}
			continue
		}
		if b.Len() > 0 {
			b.WriteByte('.')
		}
		b.WriteString(seg)
		if m, ok := v.(map[string]any); ok {
			v = m[seg]
		} else {
			v = nil
		}
	}
	if b.Len() == 0 {
		return rootField
	}
	return b.String()
}

// locate returns the line of the deepest node along loc that exists in the AST:
// the key line for object fields and the item line for array items.
func locate(body ast.Node, loc []string) int {
	line := nodeLine(body)
	n := body
	for _, seg := range loc {
		n = unwrap(n)
		switch t := n.(type) {
		case *ast.MappingNode:
			mv := findKey(t.Values, seg)
			if mv == nil {
				return line
			}
			line, n = nodeLine(mv), mv.Value
		case *ast.MappingValueNode:
			mv := findKey([]*ast.MappingValueNode{t}, seg)
			if mv == nil {
				return line
			}
			line, n = nodeLine(mv), mv.Value
		case *ast.SequenceNode:
			i, err := strconv.Atoi(seg)
			if err != nil || i < 0 || i >= len(t.Values) {
				return line
			}
			n = t.Values[i]
			line = nodeLine(n)
		default:
			return line
		}
	}
	return line
}

func unwrap(n ast.Node) ast.Node {
	for {
		switch t := n.(type) {
		case *ast.TagNode:
			n = t.Value
		case *ast.AnchorNode:
			n = t.Value
		default:
			return n
		}
	}
}

func findKey(values []*ast.MappingValueNode, key string) *ast.MappingValueNode {
	for _, mv := range values {
		if mv == nil || mv.Key == nil {
			continue
		}
		if tk := mv.Key.GetToken(); tk != nil && tk.Value == key {
			return mv
		}
	}
	return nil
}

// checkProvider runs the checks JSON Schema cannot express: regexes compile as RE2
// with bounded repeats, capture groups exist, pattern names are unique and
// credential parts name real patterns.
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
		if pt.SecretGroup > re.NumSubexp() {
			add([]string{"patterns", idx, "secret_group"}, "regex has no capture group "+strconv.Itoa(pt.SecretGroup))
		}
	}
	if lp.Verify != nil {
		for _, h := range slices.Sorted(maps.Keys(lp.Verify.Headers)) {
			if !headerName.MatchString(h) {
				add([]string{"verify", "headers", h}, "invalid header name")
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
		for i, part := range lp.Credential.Parts {
			idx := strconv.Itoa(i)
			if parts[part.Name] {
				add([]string{"credential", "parts", idx, "name"}, "duplicate part name "+strconv.Quote(part.Name))
			}
			parts[part.Name] = true
			if !seen[part.Pattern] {
				add([]string{"credential", "parts", idx, "pattern"}, "unknown pattern "+strconv.Quote(part.Pattern))
			}
		}
	}
	return len(*iss) == before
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

func build(snap Snapshot, provs []loadedProvider) *Registry {
	slices.SortFunc(provs, func(a, b loadedProvider) int { return strings.Compare(a.ID, b.ID) })
	r := &Registry{
		snapshot: snap,
		byID:     map[string]int{},
		detByID:  map[string]int{},
		aliasOf:  map[string]string{},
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
