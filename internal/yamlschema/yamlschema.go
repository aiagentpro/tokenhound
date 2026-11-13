package yamlschema

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"slices"
	"strconv"
	"strings"

	"github.com/goccy/go-yaml"
	"github.com/goccy/go-yaml/ast"
	"github.com/goccy/go-yaml/parser"
	"github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/santhosh-tekuri/jsonschema/v6/kind"
)

// MaxFileSize bounds one YAML file read by a loader (1 MiB).
const MaxFileSize = 1 << 20

// Doc is one parsed YAML document: its AST for line numbers, its value as JSON and
// its value in the JSON Schema instance form (numbers are json.Number) for
// validation and decoding. Body and Val are nil for an empty document.
type Doc struct {
	Body ast.Node
	JSON []byte
	Val  any
}

// Parse parses data as a single YAML document. Multi-document files, anchors and
// aliases (which could expand a small file into a huge value) and values that have
// no JSON form are rejected with an issue at their line.
func Parse(data []byte, file string, iss *Issues) (Doc, bool) {
	f, err := parser.ParseBytes(data, 0)
	if err != nil {
		iss.Add(file, yamlErrLine(err), RootField, "invalid YAML syntax")
		return Doc{}, false
	}
	var body ast.Node
	if len(f.Docs) > 1 {
		iss.Add(file, NodeLine(f.Docs[1]), RootField, "file must contain a single YAML document")
		return Doc{}, false
	}
	if len(f.Docs) == 1 {
		body = f.Docs[0].Body
	}
	// Anchors and aliases are rejected before expansion, so a small file cannot
	// expand into a huge value (billion laughs).
	if body != nil {
		if line, ok := firstAnchorOrAlias(body); ok {
			iss.Add(file, line, RootField, "anchors and aliases are not allowed")
			return Doc{}, false
		}
	}
	var v any
	if body != nil {
		if err := yaml.NodeToValue(body, &v); err != nil {
			iss.Add(file, yamlErrLine(err), RootField, "invalid YAML value")
			return Doc{}, false
		}
	}
	js, err := json.Marshal(v)
	if err != nil {
		iss.Add(file, NodeLine(body), RootField, "value cannot be represented as JSON")
		return Doc{}, false
	}
	inst, err := jsonschema.UnmarshalJSON(bytes.NewReader(js))
	if err != nil {
		iss.Add(file, NodeLine(body), RootField, "value cannot be represented as JSON")
		return Doc{}, false
	}
	return Doc{Body: body, JSON: js, Val: inst}, true
}

// firstAnchorOrAlias returns the line of the first anchor or alias node in body.
func firstAnchorOrAlias(body ast.Node) (int, bool) {
	nodes := append(ast.Filter(ast.AnchorType, body), ast.Filter(ast.AliasType, body)...)
	if len(nodes) == 0 {
		return 0, false
	}
	line := NodeLine(nodes[0])
	for _, n := range nodes[1:] {
		line = min(line, NodeLine(n))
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

// NodeLine returns the line of n: the key line of a mapping value, 1 for nil.
func NodeLine(n ast.Node) int {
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
		return NodeLine(t.Body)
	}
	if tk := n.GetToken(); tk != nil && tk.Position != nil {
		return tk.Position.Line
	}
	return 1
}

// Compile compiles a Draft 2020-12 JSON Schema with format assertions on.
func Compile(url string, data []byte) (*jsonschema.Schema, error) {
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

// Validate checks doc against sch and records one issue per failing leaf, at the
// line of the deepest node that exists in doc's AST.
func Validate(sch *jsonschema.Schema, doc Doc, file string, iss *Issues) bool {
	err := sch.Validate(doc.Val)
	if err == nil {
		return true
	}
	var ve *jsonschema.ValidationError
	if !errors.As(err, &ve) {
		iss.Add(file, NodeLine(doc.Body), RootField, "invalid value")
		return false
	}
	before := len(*iss)
	Collect(ve, func(loc []string, msg string) {
		iss.Add(file, Locate(doc.Body, loc), FieldPath(doc.Val, loc), msg)
	})
	if len(*iss) == before {
		iss.Add(file, NodeLine(doc.Body), RootField, "invalid value")
	}
	return false
}

// Collect walks a validation error tree and reports each leaf as an instance
// location plus a message written here (never the library's text).
func Collect(ve *jsonschema.ValidationError, report func(loc []string, msg string)) {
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
			Collect(c, report)
		}
		return
	}
	report(loc, Message(ve.ErrorKind))
}

func appendLoc(loc []string, s string) []string {
	return append(slices.Clone(loc), s)
}

// Message is the issue message for one validation error kind. Enum and const
// messages name the allowed values from the schema, never the rejected value.
func Message(k jsonschema.ErrorKind) string {
	switch k := k.(type) {
	case *kind.Enum:
		want := make([]string, len(k.Want))
		for i, w := range k.Want {
			want[i] = Show(w)
		}
		if len(want) == 1 {
			return "value must be " + want[0]
		}
		return "value must be one of " + strings.Join(want, ", ")
	case *kind.Const:
		return "value must be " + Show(k.Want)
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
		return "value must be >= " + Rat(k.Want)
	case *kind.Maximum:
		return "value must be <= " + Rat(k.Want)
	case *kind.ExclusiveMinimum:
		return "value must be > " + Rat(k.Want)
	case *kind.ExclusiveMaximum:
		return "value must be < " + Rat(k.Want)
	case *kind.FalseSchema:
		return "field is not allowed"
	}
	return "invalid value"
}

// Rat formats a schema bound: an integer, or a decimal with three places.
func Rat(r *big.Rat) string {
	if r == nil {
		return "?"
	}
	if r.IsInt() {
		return r.Num().String()
	}
	return r.FloatString(3)
}

// Show formats a schema value (an enum or const member) for a message.
func Show(v any) string {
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

// FieldPath formats an instance location as patterns[0].confidence, using the value
// to tell array indexes from object keys.
func FieldPath(v any, loc []string) string {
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
		return RootField
	}
	return b.String()
}

// Locate returns the line of the deepest node along loc that exists in the AST:
// the key line for object fields and the item line for array items.
func Locate(body ast.Node, loc []string) int {
	line := NodeLine(body)
	n := body
	for _, seg := range loc {
		n = unwrap(n)
		switch t := n.(type) {
		case *ast.MappingNode:
			mv := findKey(t.Values, seg)
			if mv == nil {
				return line
			}
			line, n = NodeLine(mv), mv.Value
		case *ast.MappingValueNode:
			mv := findKey([]*ast.MappingValueNode{t}, seg)
			if mv == nil {
				return line
			}
			line, n = NodeLine(mv), mv.Value
		case *ast.SequenceNode:
			i, err := strconv.Atoi(seg)
			if err != nil || i < 0 || i >= len(t.Values) {
				return line
			}
			n = t.Values[i]
			line = NodeLine(n)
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
