package parse_test

import (
	"errors"
	"fmt"
	"io"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/aiagentpro/tokenhound/internal/source/surface/parse"
)

func sel(t *testing.T, texts ...string) []parse.Selector {
	t.Helper()
	var out []parse.Selector
	for _, s := range texts {
		x, err := parse.ParseSelector(s)
		if err != nil {
			t.Fatalf("ParseSelector(%q): %v", s, err)
		}
		out = append(out, x)
	}
	return out
}

// flat renders matches as "field[group] line:value,key=line:value" strings.
func flat(ms []parse.Match) []string {
	var out []string
	for _, m := range ms {
		var parts []string
		for _, it := range m.Items {
			p := fmt.Sprintf("%d:%s", it.Line, it.Value)
			if it.Key != "" {
				p = fmt.Sprintf("%s=%d:%s", it.Key, it.Line, it.Value)
			}
			parts = append(parts, p)
		}
		g := ""
		if m.Group {
			g = "[group]"
		}
		out = append(out, m.Field+g+" "+strings.Join(parts, ","))
	}
	return out
}

func selectAll(t *testing.T, format, text string, sels ...string) []string {
	t.Helper()
	roots, err := parse.Parse(format, []byte(text))
	if err != nil {
		t.Fatalf("Parse(%s): %v", format, err)
	}
	var out []string
	for _, r := range roots {
		out = append(out, flat(parse.Select(r, sel(t, sels...)))...)
	}
	return out
}

func equal(t *testing.T, got, want []string) {
	t.Helper()
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("got:\n  %s\nwant:\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
}

func TestSelectorSyntax(t *testing.T) {
	for _, ok := range []string{"a", "a.b", "permissions.allow[]", "env.*", "mcpServers.*.env.*", "a.*[]", "message.content.**", "**", "a-b.c_d"} {
		if _, err := parse.ParseSelector(ok); err != nil {
			t.Errorf("ParseSelector(%q) = %v", ok, err)
		}
	}
	for _, bad := range []string{"", "a..b", ".a", "a.", "a[0]", "a.**.b", "**[]", "a*", "a.[]", "a]"} {
		if _, err := parse.ParseSelector(bad); !errors.Is(err, parse.ErrSelector) {
			t.Errorf("ParseSelector(%q) = %v, want ErrSelector", bad, err)
		}
	}
}

func TestJSONSelect(t *testing.T) {
	doc := `{
  "permissions": {
    "allow": ["Bash(ls)", 5, "Bash(curl -H x)", null, "last"]
  },
  "env": {"A": "one", "B": 2, "C": "three"},
  "apiKeyHelper": "echo helper",
  "mcpServers": {
    "gh": {"args": ["-y", "pkg"], "env": {"T": "tok"}, "headers": {"Authorization": "Bearer x"}},
    "other": {"env": {"U": "u1", "V": "v1"}}
  }
}`
	got := selectAll(t, "json", doc, "permissions.allow[]", "env.*", "apiKeyHelper", "mcpServers.*.env.*", "mcpServers.*.args[]", "mcpServers.*.headers.*")
	equal(t, got, []string{
		"permissions.allow[0] 3:Bash(ls)",
		"permissions.allow[2] 3:Bash(curl -H x)",
		"permissions.allow[4] 3:last",
		"env[group] A=5:one,C=5:three",
		"apiKeyHelper 6:echo helper",
		"mcpServers.gh.env[group] T=8:tok",
		"mcpServers.other.env[group] U=9:u1,V=9:v1",
		"mcpServers.gh.args[0] 8:-y",
		"mcpServers.gh.args[1] 8:pkg",
		"mcpServers.gh.headers[group] Authorization=8:Bearer x",
	})
}

func TestSelectDeepAndDuplicates(t *testing.T) {
	doc := `{"message": {"content": [{"type": "text", "text": "hello"}, {"content": ["nested"]}]}, "s": {"content": "plain"}}`
	got := selectAll(t, "json", doc, "message.content.**", "message.content.**")
	equal(t, got, []string{
		"message.content[0].type 1:text",
		"message.content[0].text 1:hello",
		"message.content[1].content[0] 1:nested",
	})
	equal(t, selectAll(t, "json", `{"message": {"content": "just text"}}`, "message.content.**"),
		[]string{"message.content 1:just text"})
	equal(t, selectAll(t, "json", `{"projects": {"/a.b": {"mcpServers": {"x": {"env": {"K": "v"}}}}}}`, "projects.*.mcpServers.*.env.*"),
		[]string{"projects./a.b.mcpServers.x.env[group] K=1:v"})
}

func TestJSONErrors(t *testing.T) {
	for name, in := range map[string]string{
		"truncated": `{"a": "b"`,
		"empty":     ``,
		"trailing":  `{"a":1} {"b":2}`,
		"bare":      `{a: 1}`,
		"comma":     `{"a": 1,}`,
		"close":     `]`,
		"two keys":  `{"a" "b"}`,
	} {
		if _, err := parse.ParseJSON([]byte(in)); !errors.Is(err, parse.ErrParse) {
			t.Errorf("%s: err = %v, want ErrParse", name, err)
		}
	}
	if _, err := parse.ParseJSON([]byte("\xef\xbb\xbf" + `{"a":"b"}`)); err != nil {
		t.Errorf("BOM: %v", err)
	}
}

func TestDepthAndNodeCaps(t *testing.T) {
	deep := strings.Repeat("[", parse.MaxDepth+1) + strings.Repeat("]", parse.MaxDepth+1)
	if _, err := parse.ParseJSON([]byte(deep)); !errors.Is(err, parse.ErrParse) {
		t.Errorf("deep json: %v", err)
	}
	ok := strings.Repeat("[", parse.MaxDepth) + strings.Repeat("]", parse.MaxDepth)
	if _, err := parse.ParseJSON([]byte(ok)); err != nil {
		t.Errorf("max depth json: %v", err)
	}
	if _, err := parse.ParseYAML([]byte(strings.Repeat("[", 5000))); !errors.Is(err, parse.ErrParse) {
		t.Errorf("deep yaml: %v", err)
	}
	n := parse.MaxDepth + 5
	if _, err := parse.ParseTOML([]byte("a = " + strings.Repeat("[", n) + strings.Repeat("]", n))); !errors.Is(err, parse.ErrParse) {
		t.Errorf("deep toml: %v", err)
	}
	big := "[" + strings.Repeat("0,", parse.MaxNodes) + "0]"
	if _, err := parse.ParseJSON([]byte(big)); !errors.Is(err, parse.ErrParse) {
		t.Errorf("node cap: %v", err)
	}
}

func TestJSONC(t *testing.T) {
	doc := `// settings
{
  /* block
     comment */
  "env": {
    "A": "http://x//not-a-comment", // trailing
    "B": "b", /* c */
  },
  "list": ["x", "y",],
}
`
	got := selectAll(t, "jsonc", doc, "env.*", "list[]")
	equal(t, got, []string{
		"env[group] A=6:http://x//not-a-comment,B=7:b",
		"list[0] 9:x",
		"list[1] 9:y",
	})
	for _, bad := range []string{"{/* open", `{"a": "unterminated}`} {
		if _, err := parse.ParseJSONC([]byte(bad)); !errors.Is(err, parse.ErrParse) {
			t.Errorf("ParseJSONC(%q) = %v", bad, err)
		}
	}
}

func TestJSONL(t *testing.T) {
	in := `{"message": {"content": "first"}}

not json
{"message": {"content": [{"text": "third"}]}}
{"message": {"content": "` + strings.Repeat("x", 300) + `"}}
{"message": {"content": "last"}}`
	var got []string
	res, err := parse.ScanJSONL(strings.NewReader(in), 200, func(line int, root *parse.Node) bool {
		for _, m := range parse.Select(root, sel(t, "message.content.**")) {
			got = append(got, fmt.Sprintf("%d %s %s", line, m.Field, m.Items[0].Value))
		}
		return true
	})
	if err != nil {
		t.Fatal(err)
	}
	equal(t, got, []string{"1 message.content first", "4 message.content[0].text third", "6 message.content last"})
	if res.Malformed != 1 || res.TooLong != 1 {
		t.Errorf("result = %+v, want 1 malformed and 1 too long", res)
	}
	n := 0
	_, _ = parse.ScanJSONL(strings.NewReader(in), 200, func(int, *parse.Node) bool { n++; return false })
	if n != 1 {
		t.Errorf("fn called %d times after returning false", n)
	}
}

// aBytes is a reader of n 'a' bytes.
type aBytes struct{ n int }

func (r *aBytes) Read(p []byte) (int, error) {
	if r.n <= 0 {
		return 0, io.EOF
	}
	n := min(len(p), r.n)
	for i := range p[:n] {
		p[i] = 'a'
	}
	r.n -= n
	return n, nil
}

func TestJSONLLongLineIsSkipped(t *testing.T) {
	res, err := parse.ScanJSONL(&aBytes{n: 50 << 20}, 1024, func(int, *parse.Node) bool { t.Error("record emitted"); return true })
	if err != nil || res.TooLong != 1 {
		t.Errorf("res = %+v, err = %v", res, err)
	}
}

func TestTOML(t *testing.T) {
	doc := `# codex
model = "gpt"
count = 3

[mcp_servers.github]
command = "npx"
args = ["-y", "pkg"]
env = { TOKEN = "t1", OTHER = 'lit' }

[mcp_servers.github.headers]
Authorization = "Bearer x"

[[items]]
name = "one"

[[items]]
name = "two"
multi = """
first
second"""
a.b.c = "dotted"
`
	got := selectAll(t, "toml", doc, "model", "count", "mcp_servers.*.args[]", "mcp_servers.*.env.*", "mcp_servers.*.headers.*", "items[].name", "items[].multi", "items[].a.b.c")
	equal(t, got, []string{
		"model 2:gpt",
		"count 3:3",
		"mcp_servers.github.args[0] 7:-y",
		"mcp_servers.github.args[1] 7:pkg",
		"mcp_servers.github.env[group] TOKEN=8:t1,OTHER=8:lit",
		"mcp_servers.github.headers[group] Authorization=11:Bearer x",
		"items[0].name 14:one",
		"items[1].name 17:two",
		"items[1].multi 18:first\nsecond",
		"items[1].a.b.c 21:dotted",
	})
	for name, bad := range map[string]string{
		"no value": "a =", "bad key": "= 1", "unterminated": `a = "x`, "bad escape": `a = "\q"`,
		"junk": "a = 1 2", "header": "[a", "newline in string": "a = \"x\ny\"", "bare": "a = hello",
	} {
		if _, err := parse.ParseTOML([]byte(bad)); !errors.Is(err, parse.ErrParse) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

func TestYAML(t *testing.T) {
	doc := `# config
name: demo
env:
  KEY: "value1"
  NUM: 42
  EMPTY:
list:
  - one
  - two: x
  - |
    block text
anchored: &a
  k: v
alias: *a
---
second: doc
`
	got := selectAll(t, "yaml", doc, "name", "env.*", "list[]", "list[].two", "anchored.k", "second", "alias.k")
	equal(t, got, []string{
		"name 2:demo",
		"env[group] KEY=4:value1,NUM=5:42",
		"list[0] 8:one",
		"list[2] 10:block text\n",
		"list[1].two 9:x",
		"anchored.k 13:v",
		"second 16:doc",
	})
	if _, err := parse.ParseYAML([]byte("a: [1, 2")); !errors.Is(err, parse.ErrParse) {
		t.Errorf("bad yaml: %v", err)
	}
}

func TestINI(t *testing.T) {
	doc := `; comment
top = "quoted"
[auth]
token = abc123
key: value
# note
[other section]
x=1
`
	equal(t, selectAll(t, "ini", doc, "top", "auth.*"), []string{
		"top 2:quoted",
		"auth[group] token=4:abc123,key=5:value",
	})
	for _, bad := range []string{"[open", "no separator", "=value"} {
		if _, err := parse.ParseINI([]byte(bad)); !errors.Is(err, parse.ErrParse) {
			t.Errorf("ParseINI(%q) = %v", bad, err)
		}
	}
}

func TestDotenv(t *testing.T) {
	doc := `# env
A=one
export B="two words" # c
C='single $x'
D="multi
line"
E=bare # trailing
F=
`
	equal(t, selectAll(t, "dotenv", doc, "*"), []string{
		"[group] A=2:one,B=3:two words,C=4:single $x,D=5:multi\nline,E=7:bare,F=8:",
	})
	// An unparsable line is skipped and counted; the other lines are still read.
	for _, bad := range []string{"just words", "1BAD=x", `A="open`, `A="x" junk`, "BARE"} {
		n, skipped, err := parse.ParseDotenvLines([]byte(bad + "\nK=value-123\n"))
		if err != nil || skipped != 1 || len(n.Kids) != 1 || n.Keys[0] != "K" || n.Kids[0].Str != "value-123" {
			t.Errorf("ParseDotenvLines(%q) = %+v skipped=%d err=%v", bad, n, skipped, err)
		}
	}
	res, err := parse.ParseResult("dotenv", []byte("FOO\nKEY=abc\nBAR\n"))
	if err != nil || res.Skipped != 2 || len(res.Roots) != 1 || res.Roots[0].Kids[0].Line != 2 {
		t.Errorf("ParseResult dotenv = %+v err=%v", res, err)
	}
}

func TestShellHistory(t *testing.T) {
	cases := []struct {
		name, in string
		want     []string
	}{
		{"bash", "#1700000000\nexport KEY=abcdefgh\n#1700000001\nls -la /tmp\n\n", []string{"2:export KEY=abcdefgh", "4:ls -la /tmp"}},
		{"bash comment command", "# note abcdefgh\n", []string{"1:# note abcdefgh"}},
		{"zsh extended", ": 1700000000:0;export KEY=abcdefgh\n: 1700000001:12;curl -H x\nplain command\n", []string{"1:export KEY=abcdefgh", "2:curl -H x", "3:plain command"}},
		{"zsh continuation", ": 1700000000:0;echo one \\\n  two \\\n  three\nnext cmd\n", []string{"1:echo one \n  two \n  three", "4:next cmd"}},
		{"escaped backslash is no continuation", "cd C:\\\\\nnext\n", []string{"1:cd C:\\\\", "2:next"}},
		{"fish", "- cmd: curl -H \"x-api-key: abcdefgh\"\n  when: 1700000000\n  paths:\n    - /home/u\n- cmd: echo a\\nb \\\\ c\n  when: 1\n", []string{"1:curl -H \"x-api-key: abcdefgh\"", "5:echo a\nb \\ c"}},
		{"powershell", "Get-Process\r\n$env:KEY = 'abcdefgh'\r\n", []string{"1:Get-Process", "2:$env:KEY = 'abcdefgh'"}},
		{"malformed lines skipped", "a\x00b\n- cmd:nospace\n- cmd: \n: 12:0;\nok command\n", []string{"5:ok command"}},
		{"unfinished continuation", "echo a \\", []string{"1:echo a "}},
		{"empty", "", nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			roots, err := parse.Parse("shell-history", []byte(tc.in))
			if err != nil || len(roots) != 1 {
				t.Fatalf("Parse: %v %v", roots, err)
			}
			var got []string
			for _, m := range parse.Select(roots[0], sel(t, "commands[]")) {
				got = append(got, fmt.Sprintf("%d:%s", m.Items[0].Line, m.Items[0].Value))
			}
			equal(t, got, tc.want)
		})
	}
	// The field names the command index, not the line.
	roots, _ := parse.Parse("shell-history", []byte("one one one\n\ntwo two two\n"))
	ms := parse.Select(roots[0], sel(t, "commands[]"))
	if len(ms) != 2 || ms[1].Field != "commands[1]" || ms[1].Items[0].Line != 3 {
		t.Errorf("fields = %+v", ms)
	}
}

func TestShellHistoryLimits(t *testing.T) {
	long := strings.Repeat("x", parse.MaxCommandBytes+1)
	roots, err := parse.Parse("shell-history", []byte(long+"\nshort command\n"))
	if err != nil || len(roots[0].Kids[0].Kids) != 1 {
		t.Errorf("over-long line: %v %+v", err, roots)
	}
	// A continuation chain past the cap is dropped as one command.
	chunk := strings.Repeat("y", 1<<19) + "\\\n"
	roots, err = parse.Parse("shell-history", []byte(chunk+chunk+chunk+"tail\nafter\n"))
	if err != nil || len(roots[0].Kids[0].Kids) != 1 || roots[0].Kids[0].Kids[0].Str != "after" {
		t.Errorf("long continuation: %v", err)
	}
}

func TestParseUnsupported(t *testing.T) {
	for _, f := range []string{"ipynb", "jsonl", "nope"} {
		if _, err := parse.Parse(f, []byte("{}")); !errors.Is(err, parse.ErrUnsupported) {
			t.Errorf("Parse(%q) = %v", f, err)
		}
	}
	for _, f := range []string{"json", "jsonc", "toml", "yaml", "ini", "dotenv", "jsonl", "shell-history"} {
		if !parse.Supported(f) {
			t.Errorf("Supported(%q) = false", f)
		}
	}
	if parse.Supported("ipynb") {
		t.Error("ipynb is not supported yet")
	}
}

func TestErrorsCarryNoContent(t *testing.T) {
	const secret = "TOPSECRETVALUE"
	for _, f := range []string{"json", "jsonc", "toml", "yaml", "ini", "dotenv"} {
		_, err := parse.Parse(f, []byte(`{"k": "`+secret+`" `))
		if err != nil && strings.Contains(err.Error(), secret) {
			t.Errorf("%s: error text carries content", f)
		}
	}
}

func TestDotenvUnterminatedQuoteIsLinear(t *testing.T) {
	in := "A=\"" + strings.Repeat("line of text\n", 200000)
	start := time.Now()
	if n, skipped, err := parse.ParseDotenvLines([]byte(in)); err != nil || skipped < 1 || len(n.Kids) != 0 {
		t.Errorf("err = %v skipped = %d", err, skipped)
	}
	// Many unterminated quotes (each one a skipped line) stay linear too.
	many := strings.Repeat("A=\"x\n", 200000)
	start2 := time.Now()
	if _, skipped, err := parse.ParseDotenvLines([]byte(many)); err != nil || skipped == 0 {
		t.Errorf("many: err = %v skipped = %d", err, skipped)
	}
	if d := time.Since(start2); d > 5*time.Second {
		t.Errorf("many took %v", d)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("took %v", d)
	}
	n, err := parse.ParseDotenv([]byte("A=\"x\ny\nz\"\nB=2\n"))
	if err != nil || len(n.Kids) != 2 || n.Kids[0].Str != "x\ny\nz" || n.Kids[1].Line != 4 {
		t.Errorf("multi-line quoted value: %v %+v", err, n)
	}
}

func TestYAMLTagChainIsBounded(t *testing.T) {
	in := strings.Repeat("!a ", 5000) + "x"
	if _, err := parse.ParseYAML([]byte("k: " + in)); err != nil && !errors.Is(err, parse.ErrParse) {
		t.Errorf("err = %v", err)
	}
	chain := strings.Repeat("&a ", 200) + "x"
	if _, err := parse.ParseYAML([]byte("k: " + chain)); err != nil && !errors.Is(err, parse.ErrParse) {
		t.Errorf("err = %v", err)
	}
}

func TestJSONLLimitNormalised(t *testing.T) {
	for _, limit := range []int64{0, -5, math.MaxInt64} {
		n := 0
		res, err := parse.ScanJSONL(strings.NewReader("{\"a\":\"b\"}\n{\"a\":\"c\"}\n"), limit, func(int, *parse.Node) bool { n++; return true })
		if err != nil || n != 2 || res.TooLong != 0 {
			t.Errorf("limit %d: n=%d res=%+v err=%v", limit, n, res, err)
		}
	}
}

func TestSelectKeepsDuplicateKeys(t *testing.T) {
	got := selectAll(t, "json", `{"env": {"K": "first-value", "K": "second-value"}, "a": {"x": "v1v1v1v1"}, "a": {"x": "v2v2v2v2"}}`, "env.*", "a.x", "a.x")
	equal(t, got, []string{"env[group] K=1:first-value,K=1:second-value", "a.x 1:v1v1v1v1", "a.x 1:v2v2v2v2"})
}
