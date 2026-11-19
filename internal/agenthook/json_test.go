package agenthook

import (
	"errors"
	"strings"
	"testing"
)

func TestRoundTrip(t *testing.T) {
	inputs := map[string]string{
		"two spaces":     "{\n  \"a\": 1,\n  \"b\": [\n    true,\n    null\n  ]\n}\n",
		"tabs":           "{\n\t\"a\": {\n\t\t\"b\": \"c\"\n\t}\n}\n",
		"four spaces":    "{\n    \"a\": [],\n    \"b\": {}\n}",
		"crlf":           "{\r\n  \"a\": 1\r\n}\r\n",
		"no newline":     "{\"a\":1}",
		"escapes":        "{\"k\\u0041\": \"\\u00e9\\n\\\"q\\\" <&> \\/\", \"x\": \"\\\\\"}\n",
		"big numbers":    "{\"n\": 123456789012345678901234567890, \"f\": 1.50E+10, \"neg\": -0.0e-0}\n",
		"inline mixed":   "{ \"a\" : [ 1 ,2,  {\"b\":[ ]} ] ,\n\"c\":{ }  }  \n\n",
		"bom":            "\xef\xbb\xbf{\"a\": 1}\n",
		"leading spaces": "  \n {\"a\": 1}",
		"duplicate keys": "{\"a\": 1, \"a\": 2}",
	}
	for name, in := range inputs {
		t.Run(name, func(t *testing.T) {
			d, err := parseDocument([]byte(in))
			if err != nil {
				t.Fatal(err)
			}
			if got := string(d.render()); got != in {
				t.Errorf("round trip\n got %q\nwant %q", got, in)
			}
		})
	}
}

func TestDetectLayout(t *testing.T) {
	tests := []struct{ in, indent, nl string }{
		{"{\n  \"a\": 1\n}", "  ", "\n"},
		{"{\n\t\"a\": 1\n}", "\t", "\n"},
		{"{\r\n    \"a\": 1\r\n}", "    ", "\r\n"},
		{"{\"a\": 1}", "  ", "\n"},
		{"{\n\n   \n  \"a\": 1}", "  ", "\n"},
	}
	for _, tt := range tests {
		d, err := parseDocument([]byte(tt.in))
		if err != nil {
			t.Fatal(err)
		}
		if d.indent != tt.indent || d.nl != tt.nl {
			t.Errorf("%q: indent %q nl %q, want %q %q", tt.in, d.indent, d.nl, tt.indent, tt.nl)
		}
	}
}

func TestRenderChanged(t *testing.T) {
	in := "{\r\n\t\"keep\": [1,2],\r\n\t\"obj\": {\"x\": 1}\r\n}"
	d, err := parseDocument([]byte(in))
	if err != nil {
		t.Fatal(err)
	}
	_, obj := d.root.get("obj")
	obj.set("y", stringNode("a<b>&\u2028"))
	obj.set("x", &node{kind: kindArray})
	d.root.dirty = true
	want := "{\r\n\t\"keep\": [1,2],\r\n\t\"obj\": {\r\n\t\t\"x\": [],\r\n\t\t\"y\": \"a<b>&\\u2028\"\r\n\t}\r\n}"
	if got := string(d.render()); got != want {
		t.Errorf("got %q\nwant %q", got, want)
	}
}

func TestEmptyDocument(t *testing.T) {
	for _, in := range []string{"", "  \n\t", "\xef\xbb\xbf"} {
		d, err := parseDocument([]byte(in))
		if err != nil || d.root.kind != kindObject || len(d.root.members) != 0 {
			t.Fatalf("%q: %v %+v", in, err, d)
		}
	}
}

func TestSyntaxPosition(t *testing.T) {
	tests := []struct {
		in        string
		line, col int
	}{
		{"{\n  \"a\": 1,\n    x\n}", 3, 5},
		{"{\"a\": }", 1, 7},
		{"{\"a\": 1", 1, 7},
		{"{\r\n  \"a\" 1\r\n}", 2, 7},
		{"[1,]", 1, 4},
		{"{} x", 1, 4},
		{"{\"\u00e9\u00e9\": x}", 1, 8},
		{"{\n  \"caf\u00e9\": 1,\n  \"\u4e2d\": x}", 3, 8},
	}
	for _, tt := range tests {
		_, err := parseDocument([]byte(tt.in))
		var syn *syntaxError
		if !errors.As(err, &syn) || syn.line != tt.line || syn.col != tt.col {
			t.Errorf("%q: %v, want line %d col %d", tt.in, syn, tt.line, tt.col)
		}
		if err != nil && strings.Contains(err.Error(), tt.in) {
			t.Errorf("error text quotes the input")
		}
	}
}

func TestNodeHelpers(t *testing.T) {
	if _, ok := (&node{kind: kindScalar, raw: []byte("1")}).str(); ok {
		t.Error("a number read as a string")
	}
	var n *node
	if _, ok := n.str(); ok {
		t.Error("nil node read as a string")
	}
	o := objectNode(field{"a", stringNode("1")}, field{"b", stringNode("2")})
	o.del(0)
	if i, _ := o.get("a"); i != -1 || len(o.members) != 1 {
		t.Errorf("del: %+v", o.members)
	}
	a := &node{kind: kindArray, elems: []*node{stringNode("x"), stringNode("y")}}
	a.del(1)
	if len(a.elems) != 1 {
		t.Error("array del")
	}
}
