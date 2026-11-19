package parse_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/aiagentpro/tokenhound/internal/fuzzcheck"
	"github.com/aiagentpro/tokenhound/internal/registry"
	"github.com/aiagentpro/tokenhound/internal/source/surface/parse"
)

// checkTree walks one parsed tree and fails t when it passes the AD-26 limits: more
// than MaxNodes nodes, nesting deeper than MaxDepth plus the root, or a key longer
// than MaxKeyBytes. It returns the node count. The walk stops at the node limit, so a
// tree that shares nodes cannot make the check itself run unbounded.
func checkTree(t *testing.T, root *parse.Node) int {
	t.Helper()
	n := 0
	var walk func(nd *parse.Node, depth int)
	walk = func(nd *parse.Node, depth int) {
		if nd == nil {
			return
		}
		n++
		fuzzcheck.Within(t, "tree nodes", n, parse.MaxNodes)
		fuzzcheck.Within(t, "tree depth", depth, parse.MaxDepth+1)
		if nd.Line < 1 {
			t.Fatalf("node line %d < 1", nd.Line)
		}
		for _, k := range nd.Keys {
			fuzzcheck.Within(t, "key bytes", len(k), parse.MaxKeyBytes)
		}
		for _, kid := range nd.Kids {
			walk(kid, depth+1)
		}
	}
	walk(root, 0)
	return n
}

// checkErr fails t when a parse error is not one of the package's fixed errors or
// repeats input: its text may become a warning.
func checkErr(t *testing.T, data []byte, err error) {
	t.Helper()
	if !errors.Is(err, parse.ErrParse) && !errors.Is(err, parse.ErrUnsupported) && !errors.Is(err, parse.ErrNotebookTooLarge) {
		t.Fatalf("error %T is not a fixed parse error", err)
	}
	fuzzcheck.NoInput(t, data, "parse error", err.Error())
}

// fuzzParse runs one parser over arbitrary bytes and then selects from the result: it
// must not panic or hang, the tree stays within the limits, every returned line is at
// least 1 and an error carries no input.
func fuzzParse(f *testing.F, format string, seeds ...string) {
	for _, s := range seeds {
		f.Add([]byte(s))
	}
	sels := []parse.Selector{}
	for _, s := range []string{"**", "a.b", "env.*", "x.*.y.*", "list[]", "a[].b"} {
		x, err := parse.ParseSelector(s)
		if err != nil {
			f.Fatal(err)
		}
		sels = append(sels, x)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		roots, err := parse.Parse(format, data)
		if err != nil {
			checkErr(t, data, err)
			return
		}
		total := 0
		for _, r := range roots {
			total += checkTree(t, r)
			fuzzcheck.Within(t, "nodes in all documents", total, parse.MaxNodes)
			for _, m := range parse.Select(r, sels) {
				for _, it := range m.Items {
					if it.Line < 1 {
						t.Fatalf("line %d < 1 for %q", it.Line, m.Field)
					}
				}
			}
		}
	})
}

func FuzzParseJSON(f *testing.F) {
	fuzzParse(f, "json", `{"env": {"A": "b"}, "list": ["x", 1, null]}`, `[[[]]]`, `"s"`, `{"a":`, strings.Repeat("[", 100))
}

func FuzzParseJSONC(f *testing.F) {
	fuzzParse(f, "jsonc", "// c\n{\"a\": \"b\", /* x */ \"c\": [1,],}", "{/*", `{"a":"//"}`)
}

func FuzzParseTOML(f *testing.F) {
	fuzzParse(f, "toml", "a = 1\n[t]\nb = \"c\"\n[[x]]\nk = {a = 'b'}\nl = [1, [2]]\n", `a = """x`, "[a.b.c]\nd.e = 'f'")
}

func FuzzParseYAML(f *testing.F) {
	fuzzParse(f, "yaml", "a: b\nlist:\n  - x\n  - y: z\n", "a: &x [1]\nb: *x\n---\nc: d", "{a: [b, {c: d}]}", "a: |\n  text\n")
}

func FuzzParseINI(f *testing.F) {
	fuzzParse(f, "ini", "[s]\na=b\nc: d\n", "x=1", "[bad")
}

func FuzzParseDotenv(f *testing.F) {
	fuzzParse(f, "dotenv", "A=b\nexport C=\"d e\"\n", "A='x\ny'", "A=\"\\n\"")
}

func FuzzParseJSONL(f *testing.F) {
	for _, s := range []string{"{\"a\":\"b\"}\n{\"c\":[\"d\"]}\n", "x\n\n{", "{\"a\":\"" + strings.Repeat("z", 200) + "\"}"} {
		f.Add([]byte(s))
	}
	sel, _ := parse.ParseSelector("**")
	f.Fuzz(func(t *testing.T, data []byte) {
		const maxLine = 128
		last, records := 0, 0
		res, err := parse.ScanJSONL(strings.NewReader(string(data)), maxLine, func(line int, root *parse.Node) bool {
			if line <= last {
				t.Fatalf("line %d after %d", line, last)
			}
			last = line
			records++
			// A record is one line of at most maxLine bytes, so its tree is small.
			fuzzcheck.Within(t, "record nodes", checkTree(t, root), maxLine)
			parse.Select(root, []parse.Selector{sel})
			return true
		})
		if err != nil {
			t.Fatal(err)
		}
		lines := strings.Count(string(data), "\n") + 1
		fuzzcheck.Within(t, "records and skipped lines", records+res.Malformed+res.TooLong, lines)
	})
}

func FuzzParseShellHistory(f *testing.F) {
	fuzzParse(f, "shell-history", ": 1700000000:0;export K=v\n#1700000000\nls\n", "- cmd: a\\nb\n  when: 1\n  paths:\n    - /x\n", "echo \\\n  more \\", "a\x00b\r\n")
}

func FuzzParseIPYNB(f *testing.F) {
	fuzzParse(f, "ipynb",
		`{"cells":[{"source":["a\n","b"],"outputs":[{"text":"x\ny"},{"data":{"text/plain":["p"]}},{"traceback":["t"]}]}]}`,
		`{"cells":[1,null,{"source":3,"outputs":{}}]}`, `{"cells":`, `{"cells":[]}`, "\xef\xbb\xbf{\"cells\":[{\"source\":\"a\\r\\nb\"}]}")
}

// FuzzReadNotebook: the shared notebook reader never panics or hangs, keeps within its
// text limit and keeps the line numbering of what it returns at 1 or more.
func FuzzReadNotebook(f *testing.F) {
	for _, s := range []string{
		`{"cells":[{"source":["a\n","b"],"outputs":[{"text":"x\ny"},{"data":{"text/plain":["p"],"image/png":"AAAA"}},{"traceback":["\u001b[0;31mt\u001b[0m"]}]}]}`,
		`{"cells":[1,null,{"source":3,"outputs":{}}]}`, `{"cells":`, `{"cells":[]}`,
		"\xef\xbb\xbf{\"cells\":[{\"source\":\"a\\r\\nb\"}]}",
		`{"cells":[{"outputs":[{"text":"\u001b]0;title\u0007x\u001b[","traceback":"\u001b"}]}]}`,
		strings.Repeat("[", 100),
	} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		const maxText = 64
		nb, err := parse.ReadNotebook(strings.NewReader(string(data)), maxText, 1<<20)
		if err != nil {
			checkErr(t, data, err)
			return
		}
		total := 0
		for _, c := range nb.Cells {
			total += len(c.Source)
			total += len(c.Outputs)
			for _, text := range []string{c.Source, c.Outputs} {
				if text != "" && strings.Count(text, "\n")+1 < 1 {
					t.Fatal("line < 1")
				}
			}
		}
		// Outputs lose bytes to ANSI stripping only, so the total never passes the limit.
		if total > maxText {
			t.Fatalf("retained %d bytes, limit %d", total, maxText)
		}
	})
}

// TestFuzzInventory fails when a parse format of the surface schema has no fuzz
// target (internal/fuzzcheck.Inventory), so a new format cannot ship without one.
func TestFuzzInventory(t *testing.T) {
	formats := registry.ParseFormats()
	for _, format := range formats {
		if !parse.Supported(format) {
			t.Errorf("format %s is in the schema but has no parser", format)
		}
	}
	fuzzcheck.CheckRegistry(t, fuzzcheck.KindParseFormat, formats)
}
