package yamlschema

import (
	"encoding/json"
	"math/big"
	"slices"
	"strings"
	"testing"
)

const testSchema = `{
  "$schema": "https://json-schema.org/draft/2020-12/schema",
  "type": "object",
  "additionalProperties": false,
  "required": ["name"],
  "properties": {
    "name": {"type": "string", "minLength": 1, "maxLength": 5},
    "code": {"type": "string", "minLength": 2, "pattern": "^[a-z]+$"},
    "mode": {"enum": ["a", "b"]},
    "one": {"enum": ["only"]},
    "fixed": {"const": 1},
    "n": {"type": "number", "minimum": 0, "maximum": 10.5},
    "x": {"type": "number", "exclusiveMinimum": 0, "exclusiveMaximum": 5},
    "list": {"type": "array", "minItems": 1, "maxItems": 2, "uniqueItems": true, "items": {"type": "string"}},
    "obj": {"type": "object", "minProperties": 1, "maxProperties": 1},
    "host": {"type": "string", "format": "hostname"},
    "never": false
  }
}`

func check(t *testing.T, yml string) []string {
	t.Helper()
	sch, err := Compile("https://example.com/test.json", []byte(testSchema))
	if err != nil {
		t.Fatal(err)
	}
	var iss Issues
	doc, ok := Parse([]byte(yml), "f.yaml", &iss)
	if ok {
		Validate(sch, doc, "f.yaml", &iss)
	}
	out := make([]string, 0, len(iss))
	for _, is := range Sorted(iss) {
		out = append(out, is.String())
	}
	return out
}

func TestValidateMessages(t *testing.T) {
	tests := []struct{ yml, want string }{
		{"name: x\nmode: c\n", "f.yaml:2: mode: value must be one of a, b"},
		{"name: x\none: two\n", "f.yaml:2: one: value must be only"},
		{"name: x\nfixed: 2\n", "f.yaml:2: fixed: value must be 1"},
		{"name: 3\n", "f.yaml:1: name: value must be of type string"},
		{"name: \"\"\n", "f.yaml:1: name: value must not be empty"},
		{"name: toolong\n", "f.yaml:1: name: value must be at most 5 characters"},
		{"name: x\ncode: a\n", "f.yaml:2: code: value must be at least 2 characters"},
		{"name: x\ncode: AB\n", "f.yaml:2: code: value must match ^[a-z]+$"},
		{"name: x\nn: -1\n", "f.yaml:2: n: value must be >= 0"},
		{"name: x\nn: 11\n", "f.yaml:2: n: value must be <= 10.500"},
		{"name: x\nx: 0\n", "f.yaml:2: x: value must be > 0"},
		{"name: x\nx: 5\n", "f.yaml:2: x: value must be < 5"},
		{"name: x\nlist: []\n", "f.yaml:2: list: must have at least 1 item(s)"},
		{"name: x\nlist: [a, b, c]\n", "f.yaml:2: list: must have at most 2 item(s)"},
		{"name: x\nlist:\n  - a\n  - a\n", "f.yaml:2: list: items must be unique"},
		{"name: x\nlist:\n  - a\n  - 1\n", "f.yaml:4: list[1]: value must be of type string"},
		{"name: x\nobj: {}\n", "f.yaml:2: obj: must have at least 1 field(s)"},
		{"name: x\nobj: {a: 1, b: 2}\n", "f.yaml:2: obj: must have at most 1 field(s)"},
		{"name: x\nhost: \"bad host\"\n", "f.yaml:2: host: value must be a valid hostname"},
		{"name: x\nnever: 1\n", "f.yaml:2: never: field is not allowed"},
		{"name: x\nother: 1\n", "f.yaml:2: other: unknown field"},
		{"mode: a\n", "f.yaml:1: name: required field is missing"},
		{"- 1\n", "f.yaml:1: (root): value must be of type object"},
		{"name: [\n", "f.yaml:1: (root): invalid YAML syntax"},
		{"a: 1\n---\nb: 2\n", "f.yaml:2: (root): file must contain a single YAML document"},
		{"name: &a x\ncode: *a\n", "f.yaml:1: (root): anchors and aliases are not allowed"},
	}
	for _, tt := range tests {
		got := check(t, tt.yml)
		if !slices.Contains(got, tt.want) {
			t.Errorf("%q: issues = %q, want %q", tt.yml, got, tt.want)
		}
	}
	if got := check(t, "name: ok\n"); len(got) != 0 {
		t.Errorf("valid doc: %q", got)
	}
	// An empty document parses with no body and fails only the schema.
	if got := check(t, ""); !slices.Equal(got, []string{"f.yaml:1: (root): value must be of type object"}) {
		t.Errorf("empty doc: %q", got)
	}
}

func TestIssueString(t *testing.T) {
	tests := []struct {
		is   Issue
		want string
	}{
		{Issue{File: "f", Line: 3, Field: "a", Message: "m"}, "f:3: a: m"},
		{Issue{File: "ENV", Field: "a", Message: "m"}, "ENV: a: m"},
		{Issue{File: "f", Message: "m"}, "f: m"},
		{Issue{Message: "m"}, "m"},
	}
	for _, tt := range tests {
		if got := tt.is.String(); got != tt.want {
			t.Errorf("%+v = %q, want %q", tt.is, got, tt.want)
		}
	}
	var l Issues
	l.Add("f", 0, "", "m")
	l.Add("f", 0, "", "m")
	l.Add("e", 2, "x", "m")
	if got := Sorted(l); len(got) != 2 || got[0].File != "e" || got[1] != (Issue{File: "f", Line: 1, Field: RootField, Message: "m"}) {
		t.Errorf("Sorted = %+v", got)
	}
	if Sorted(nil) != nil {
		t.Error("Sorted(nil)")
	}
}

func TestHelpers(t *testing.T) {
	if FieldPath(nil, nil) != RootField || FieldPath([]any{}, []string{"5", "x"}) != "[5].x" ||
		FieldPath(map[string]any{"a": []any{"x"}}, []string{"a", "0"}) != "a[0]" {
		t.Error("FieldPath")
	}
	if Locate(nil, []string{"x"}) != 1 || NodeLine(nil) != 1 {
		t.Error("Locate/NodeLine nil")
	}
	if Show(nil) != "null" || Show(true) != "true" || Show(1.5) != "1.5" || Show(json.Number("2")) != "2" || Show("s") != "s" {
		t.Error("Show")
	}
	if Rat(nil) != "?" || Rat(big.NewRat(3, 1)) != "3" || Rat(big.NewRat(1, 4)) != "0.250" {
		t.Error("Rat")
	}
	if Message(nil) != "invalid value" {
		t.Error("Message(nil)")
	}
	if _, err := Compile("https://example.com/bad.json", []byte("{")); err == nil {
		t.Error("bad schema JSON compiled")
	}
	if _, err := Compile("https://example.com/bad2.json", []byte(`{"type": 5}`)); err == nil {
		t.Error("invalid schema compiled")
	}
	// Locate walks sequences and nested maps, and stops at missing keys.
	var iss Issues
	doc, ok := Parse([]byte("a:\n  b:\n    - x\n    - y\nc: !!str 1\n"), "f", &iss)
	if !ok {
		t.Fatal(iss)
	}
	for _, tc := range []struct {
		loc  []string
		line int
	}{
		{[]string{"a", "b", "1"}, 4},
		{[]string{"a", "b", "9"}, 2},
		{[]string{"a", "b", "z"}, 2},
		{[]string{"a", "zz"}, 1},
		{[]string{"c"}, 5},
		{[]string{"c", "d"}, 5},
	} {
		if got := Locate(doc.Body, tc.loc); got != tc.line {
			t.Errorf("Locate(%v) = %d, want %d", tc.loc, got, tc.line)
		}
	}
	// A single-key document body is a MappingValueNode.
	doc, _ = Parse([]byte("k: v\n"), "f", &iss)
	if Locate(doc.Body, []string{"k"}) != 1 || Locate(doc.Body, []string{"nope"}) != 1 {
		t.Error("Locate on a single mapping value")
	}
	if !strings.Contains(string(doc.JSON), `"k":"v"`) {
		t.Errorf("JSON = %s", doc.JSON)
	}
}
