package decode

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"

	"github.com/aiagentpro/tokenhound/internal/candidate"
	"github.com/aiagentpro/tokenhound/internal/registry"
	"github.com/aiagentpro/tokenhound/pkg/model"
	"github.com/aiagentpro/tokenhound/tools/testkeys/keygen"
)

// bs is one backslash, so escapes are built without writing them literally.
const bs = `\`

func testKey(t *testing.T, id string, seed uint64) string {
	t.Helper()
	r, _, err := registry.Default()
	if err != nil {
		t.Fatal(err)
	}
	k, err := keygen.Key(r, id, seed)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func src(data string) candidate.Chunk {
	return candidate.Chunk{Location: model.Location{Kind: model.LocationFile, Path: "dir/f.txt"}, Data: []byte(data)}
}

type result struct {
	chunks   []candidate.Chunk
	warnings []model.Warning
}

func decodeAll(t *testing.T, d Decoder, data string) result {
	t.Helper()
	var r result
	d.Decode(context.Background(), src(data),
		func(c candidate.Chunk) bool { r.chunks = append(r.chunks, c); return true },
		func(w model.Warning) { r.warnings = append(r.warnings, w) })
	if len(r.chunks) == 0 || string(r.chunks[0].Data) != data || r.chunks[0].Origin != nil {
		t.Fatalf("the source chunk was not emitted first, unchanged")
	}
	for _, c := range r.chunks[1:] {
		checkChunk(t, c, len(data))
	}
	return r
}

// checkChunk asserts the Origin invariants of a decoded chunk.
func checkChunk(t testing.TB, c candidate.Chunk, rootLen int) {
	t.Helper()
	o := c.Origin
	if o == nil || o.Depth < 1 || len(o.Offsets) != len(c.Data) || len(o.Root) != rootLen {
		t.Fatalf("decoded chunk has a bad origin")
	}
	for _, off := range o.Offsets {
		if off < 0 || int(off) >= rootLen {
			t.Fatalf("offset %d outside root of %d bytes", off, rootLen)
		}
	}
}

// rootOffset returns the root offset of the first decoded chunk holding key, or -1.
func (r result) rootOffset(key string) (off, depth int) {
	for _, c := range r.chunks[1:] {
		if i := bytes.Index(c.Data, []byte(key)); i >= 0 {
			return int(c.Origin.Offsets[i]), c.Origin.Depth
		}
	}
	return -1, 0
}

func std(t *testing.T, depth int) Decoder {
	t.Helper()
	f, ok := Lookup(Standard)
	if !ok {
		t.Fatal("standard decoder not registered")
	}
	d, err := f(Options{MaxDepth: depth})
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestPassThrough(t *testing.T) {
	f, ok := Lookup(PassThrough)
	if !ok {
		t.Fatal("passthrough not registered")
	}
	d, err := f(Options{})
	if err != nil {
		t.Fatal(err)
	}
	in := candidate.Chunk{Location: model.Location{Kind: model.LocationFile, Path: "a"}, Data: []byte("x")}
	var got []candidate.Chunk
	d.Decode(context.Background(), in, func(c candidate.Chunk) bool { got = append(got, c); return true }, nil)
	if len(got) != 1 || got[0].Location != in.Location || string(got[0].Data) != "x" {
		t.Errorf("Decode emitted %v", got)
	}
}

func TestEncodings(t *testing.T) {
	key := testKey(t, "openai", 1)
	ant := testKey(t, "anthropic", 2)
	cases := []struct {
		name, prefix, encoded, suffix string
		key                           string
		depth                         int
	}{
		{"base64 std", "a\nb\ncfg: ", keygen.B64(key), "\n", key, 1},
		{"base64 url unpadded", "x ", keygen.B64URL(ant), " y", ant, 1},
		{"base64 url padded key", "", strings.TrimRight(keygen.B64URL(key+"!"), "="), "", key, 1},
		{"percent", "u=", keygen.Pct(key), "&z=1", key, 1},
		{"json escape", `{"k": "`, keygen.JSONEsc(key), `"}`, key, 1},
		{"env double quoted", "export TOKEN=\"", key + bs + "$x", "\" # c", key, 1},
		{"nested base64 x3", "v: ", keygen.B64(keygen.B64(keygen.B64(key))), "", key, 3},
		{"base64 of percent", "v: ", keygen.B64(keygen.Pct(key)), "", key, 2},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			data := tc.prefix + tc.encoded + tc.suffix
			r := decodeAll(t, std(t, 0), data)
			off, depth := r.rootOffset(tc.key)
			if off < 0 {
				t.Fatalf("key not found in any decoded chunk (%d chunks)", len(r.chunks))
			}
			if want := len(tc.prefix); tc.name != "env double quoted" && off != want {
				t.Errorf("root offset %d, want the encoded span start %d", off, want)
			}
			if depth != tc.depth {
				t.Errorf("depth %d, want %d", depth, tc.depth)
			}
			if len(r.warnings) != 0 {
				t.Errorf("warnings %v", r.warnings)
			}
		})
	}
}

func TestEnvLocationIsTheValue(t *testing.T) {
	data := "A=1\nK=\"ab" + bs + "\"cdefghij\" # note\n"
	r := decodeAll(t, std(t, 0), data)
	var got []string
	for _, c := range r.chunks[1:] {
		got = append(got, string(c.Data))
		if string(c.Data) == `ab"cdefghij` && c.Origin.Offsets[0] != int32(strings.Index(data, "ab")) {
			t.Errorf("env value offset %d", c.Origin.Offsets[0])
		}
	}
	if len(got) != 1 || got[0] != `ab"cdefghij` {
		t.Errorf("decoded %q", got)
	}
}

func TestEnvForms(t *testing.T) {
	cases := map[string]string{
		"K='lit" + bs + "eral-value'":                                 "", // single quotes are literal: unchanged, not emitted
		"K=bare-value-123 # comment":                                  "", // bare values are unchanged
		"  export  A.B_c = \"xx" + bs + "ty" + bs + "nz" + bs + "q\"": "xx\ty\nz" + bs + "q",
		"K=\"unterminated" + bs + "t":                                 "",
		"K=":                                                          "",
		"=v":                                                          "",
		"1K=\"a" + bs + "tbcdefgh\"":                                  "",
		"K \"x\"":                                                     "",
		"K=\"a" + bs + "tbcdefgh\"\r":                                 "a\tbcdefgh",
		"exportK=\"a" + bs + "tbcdefgh\"":                             "a\tbcdefgh",
		"K='unterminated":                                             "",
		"K=   \t":                                                     "",
	}
	for line, want := range cases {
		var got string
		for _, sp := range envSpans([]byte(line)) {
			if keep([]byte(line), sp) {
				got = string(sp.data)
			}
			if len(sp.offsets) != len(sp.data) {
				t.Errorf("%q: offsets and data differ in length", line)
			}
		}
		if got != want {
			t.Errorf("%q: decoded %q, want %q", line, got, want)
		}
	}
}

func TestDepthLimit(t *testing.T) {
	key := testKey(t, "openai", 4)
	data := "v: " + keygen.B64(keygen.B64(keygen.B64(keygen.B64(key)))) + "\n"
	r := decodeAll(t, std(t, 0), data)
	if off, _ := r.rootOffset(key); off >= 0 {
		t.Error("key found past the default depth of 3")
	}
	want := model.Warning{Code: model.CodeDecodeDepthLimit, Location: "dir/f.txt", DetailCode: DetailMaxDepth}
	if len(r.warnings) != 1 || r.warnings[0] != want {
		t.Errorf("warnings = %v, want [%v]", r.warnings, want)
	}

	r = decodeAll(t, std(t, 4), data)
	if off, depth := r.rootOffset(key); off != 3 || depth != 4 {
		t.Errorf("depth 4: offset %d depth %d", off, depth)
	}
	if len(r.warnings) != 0 {
		t.Errorf("depth 4: warnings %v", r.warnings)
	}

	// Two over-deep spans in one chunk still give one warning.
	r = decodeAll(t, std(t, 1), "a "+keygen.B64(keygen.B64(key))+"\nb "+keygen.B64(keygen.Pct(key)))
	if len(r.warnings) != 1 {
		t.Errorf("warnings = %v, want one", r.warnings)
	}
}

func TestSizeBudget(t *testing.T) {
	key := testKey(t, "anthropic", 5)
	data := "a " + keygen.B64(key) + "\nb " + keygen.Pct(key) + "\n"
	d := standard{maxDepth: 3, factor: 0, floor: len(key) + 10}
	r := decodeAll(t, d, data)
	if off, _ := r.rootOffset(key); off < 0 {
		t.Error("first span should fit the budget")
	}
	want := model.Warning{Code: model.CodeDecodeDepthLimit, Location: "dir/f.txt", DetailCode: DetailSizeBudget}
	if len(r.warnings) != 1 || r.warnings[0] != want {
		t.Errorf("warnings = %v", r.warnings)
	}
}

func TestCorruptInput(t *testing.T) {
	key := testKey(t, "openai", 6)
	inputs := []string{
		"YWJj=====" + strings.Repeat("A", 17) + "=",
		strings.Repeat("Q", 17),
		"%G1%4%%" + keygen.Pct("abcdefghij") + "%",
		bs + "u12 " + bs + " " + bs + "uD800x " + bs + "uD800" + bs + "u0041abcdefgh " + bs + "uDC00abcdefghij " + bs + "q" + bs,
		"\x00\x01\xff\xfe" + keygen.B64("\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00"),
		"K=\"" + bs,
		"mix+/-_abcdefghijklmnop",
		"",
	}
	for _, in := range inputs {
		data := in + "\n" + keygen.B64(key) + "\n"
		r := decodeAll(t, std(t, 0), data)
		if off, _ := r.rootOffset(key); off != len(in)+1 {
			t.Errorf("%q: key next to corrupt input not found (offset %d)", in, off)
		}
		if len(r.warnings) != 0 {
			t.Errorf("%q: warnings %v", in, r.warnings)
		}
	}
}

func TestJSONEscapes(t *testing.T) {
	cases := map[string]string{
		"a" + bs + "u0041" + bs + "/" + bs + "\\" + bs + "b" + bs + "f" + bs + "n" + bs + "r" + bs + "tz": "aA/" + bs + "\b\f\n\r\tz",
		"x" + bs + "uD83D" + bs + "uDE00yzabcdef":                                                         "x\U0001F600yzabcdef",
		"x" + bs + "uD83Dyzabcdefgh":                                                                      "x" + bs + "uD83Dyzabcdefgh",
		"x" + bs + "uDE00" + bs + "uD83Dyz":                                                               "x" + bs + "uDE00" + bs + "uD83Dyz",
		"x" + bs + "uD83D" + bs + "u0041yzabcd":                                                           "x" + bs + "uD83DAyzabcd",
		"abc" + bs + "u00e9defgh":                                                                         "abc\xc3\xa9defgh",
	}
	for in, want := range cases {
		sps := jsonSpans([]byte(in))
		if len(sps) != 1 || string(sps[0].data) != want || len(sps[0].offsets) != len(sps[0].data) {
			t.Errorf("%q: spans %d, decoded %q, want %q", in, len(sps), firstData(sps), want)
		}
	}
	// A quote ends the run, so \" is never decoded inside a run.
	if sps := jsonSpans([]byte(`"ab` + bs + `"cd"`)); len(sps) != 1 || string(sps[0].data) != `ab`+bs {
		t.Errorf("quote handling: %q", firstData(sps))
	}
}

func firstData(sps []span) string {
	if len(sps) == 0 {
		return ""
	}
	return string(sps[0].data)
}

func TestKeepFilter(t *testing.T) {
	in := []byte("0123456789abcdef")
	mk := func(data string) span {
		return span{start: 0, end: len(in), data: []byte(data), offsets: make([]int32, len(data))}
	}
	for data, want := range map[string]bool{
		"short":                    false,
		"0123456789abcdef":         false, // unchanged
		"printable text":           true,
		"bin\x00\x01\x02\x03aaaaa": false,
		"\xff\xfeinvalid utf8":     false,
		"tab\tnew\nline\r ok":      true,
	} {
		if got := keep(in, mk(data)); got != want {
			t.Errorf("keep(%q) = %v", data, got)
		}
	}
	if keep(in, span{start: 0, end: 99, data: []byte("printable text"), offsets: make([]int32, 14)}) {
		t.Error("kept a span past the input")
	}
	if keep(in, span{start: 0, end: 4, data: []byte("printable text"), offsets: make([]int32, 3)}) {
		t.Error("kept a span with a short offset map")
	}
}

func TestStopAndCancel(t *testing.T) {
	key := testKey(t, "openai", 7)
	data := "a " + keygen.B64(key) + "\nb " + keygen.Pct(key) + "\n"
	n := 0
	std(t, 0).Decode(context.Background(), src(data), func(candidate.Chunk) bool { n++; return n < 2 }, nil)
	if n != 2 {
		t.Errorf("emit called %d times, want 2 (stop after the first decoded chunk)", n)
	}
	n = 0
	std(t, 0).Decode(context.Background(), src(data), func(candidate.Chunk) bool { n++; return false }, nil)
	if n != 1 {
		t.Errorf("emit called %d times after the source chunk stopped the scan", n)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	n = 0
	std(t, 0).Decode(ctx, src(data), func(candidate.Chunk) bool { n++; return true }, nil)
	if n != 1 {
		t.Errorf("canceled: emit called %d times, want only the source chunk", n)
	}
}

func TestDecodedChunkInput(t *testing.T) {
	key := testKey(t, "openai", 8)
	data := "x " + keygen.B64(keygen.B64(key))
	first := decodeAll(t, std(t, 0), data)
	var mid candidate.Chunk
	for _, c := range first.chunks[1:] {
		if c.Origin.Depth == 1 {
			mid = c
		}
	}
	if mid.Origin == nil {
		t.Fatal("no depth-1 chunk")
	}
	var got []candidate.Chunk
	std(t, 0).Decode(context.Background(), mid, func(c candidate.Chunk) bool { got = append(got, c); return true }, nil)
	if len(got) != 2 || got[1].Origin.Depth != 2 || got[1].Origin.Offsets[0] != 2 || !bytes.Equal(got[1].Origin.Root, []byte(data)) {
		t.Errorf("redecoding a decoded chunk: %d chunks", len(got))
	}
	bad := mid
	bad.Origin = &candidate.Origin{Root: mid.Origin.Root, Offsets: mid.Origin.Offsets[:1], Depth: 1}
	got = nil
	std(t, 0).Decode(context.Background(), bad, func(c candidate.Chunk) bool { got = append(got, c); return true }, nil)
	if len(got) != 1 {
		t.Errorf("a chunk with a broken origin was decoded further")
	}
}

// TestNeverLogs runs every encoding with the default logger at debug level and
// requires that nothing at all is logged.
func TestNeverLogs(t *testing.T) {
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(prev) })
	key := testKey(t, "openai", 9)
	data := strings.Join([]string{
		keygen.B64(key), keygen.B64URL(key), keygen.Pct(key), keygen.JSONEsc(key),
		"K=\"" + key + bs + "$\"", keygen.B64(keygen.B64(keygen.B64(keygen.B64(key)))), "%G1 " + bs + "u12",
	}, "\n")
	decodeAll(t, std(t, 0), data)
	if buf.Len() != 0 {
		t.Errorf("decode logged %d bytes", buf.Len())
	}
}

func TestSharedRootIndexPerSource(t *testing.T) {
	key := testKey(t, "openai", 10)
	r := decodeAll(t, std(t, 0), "a "+keygen.B64(key)+"\nb "+keygen.Pct(key)+"\n")
	if len(r.chunks) < 3 {
		t.Fatalf("%d chunks, want at least two decoded", len(r.chunks))
	}
	idx := r.chunks[1].Origin.Index
	for _, c := range r.chunks[1:] {
		if c.Origin.Index == nil || c.Origin.Index != idx {
			t.Fatal("decoded chunks of one source do not share one root index")
		}
	}
	if nl := idx.Newlines(); len(nl) != 2 {
		t.Errorf("newlines = %v", nl)
	}
}

func TestOversizedRootNotDecoded(t *testing.T) {
	prev := maxRootBytes
	maxRootBytes = 16
	t.Cleanup(func() { maxRootBytes = prev })
	r := decodeAll(t, std(t, 0), "v: "+keygen.B64(testKey(t, "openai", 11)))
	if len(r.chunks) != 1 || len(r.warnings) != 0 {
		t.Errorf("a root above maxRootBytes was decoded: %d chunks", len(r.chunks))
	}
}
