package report

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	tokenhound "github.com/aiagentpro/tokenhound/pkg/tokenhound"
)

// Compile-time guarantee: the card renderer takes CardData and nothing else.
var _ func(io.Writer, CardData) error = RenderCard

// liveCardReport has 2 live keys worth $3,100 a day, a dead key, an unverified key and
// a suppressed live key, at grade D.
func liveCardReport() *tokenhound.Report {
	a := finding("th_0000000000000001", "openai", "sk-pro...zzzz (164)", tokenhound.StatusLive, fileLoc("a.env", 1))
	a.DollarsAtRiskPerDay = usdp(2880)
	b := finding("th_0000000000000002", "anthropic", "sk-ant...x9Qa (108)", tokenhound.StatusLive, fileLoc("b.env", 2))
	b.DollarsAtRiskPerDay = usdp(220)
	dead := finding("th_0000000000000003", "openai", "sk-pro...dead (164)", tokenhound.StatusDead, fileLoc("c.env", 3))
	unver := finding("th_0000000000000004", "groq", "gsk_ab...cdef (56)", tokenhound.StatusNotVerified, fileLoc("d.env", 4))
	unver.PotentialDollarsAtRiskPerDay = usdp(95)
	sup := finding("th_0000000000000005", "openai", "sk-pro...supp (164)", tokenhound.StatusLive, fileLoc("e.env", 5))
	sup.DollarsAtRiskPerDay = usdp(10000)
	sup.Suppressed, sup.SuppressionReason = true, "test_key"
	return &tokenhound.Report{
		Meta: meta(9, 0), Targets: []tokenhound.Target{repo}, Grade: tokenhound.GradeD,
		Findings: []tokenhound.Finding{a, b, dead, unver, sup},
	}
}

func deadCardReport() *tokenhound.Report {
	r := &tokenhound.Report{Meta: meta(4, 0), Targets: []tokenhound.Target{repo}, Grade: tokenhound.GradeB}
	for i := 1; i <= 3; i++ {
		r.Findings = append(r.Findings, finding("th_000000000000000"+strconv.Itoa(i), "openai",
			"sk-pro...dea"+strconv.Itoa(i)+" (164)", tokenhound.StatusDead, fileLoc("old"+strconv.Itoa(i)+".env", i)))
	}
	return r
}

// fCardReport has 1,204 live keys at grade F.
func fCardReport() *tokenhound.Report {
	r := &tokenhound.Report{Meta: meta(2000, 0), Targets: []tokenhound.Target{repo}, Grade: tokenhound.GradeF}
	for i := range 1204 {
		f := finding("th_"+strconv.Itoa(1000000+i), "openai", "sk-pro...live (164)", tokenhound.StatusLive, fileLoc("k.env", i+1))
		f.DollarsAtRiskPerDay = usdp(102.5)
		r.Findings = append(r.Findings, f)
	}
	return r
}

func cardBytes(t *testing.T, d CardData) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := RenderCard(&buf, d); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func goldenBytes(t *testing.T, name string, got []byte) {
	t.Helper()
	path := filepath.Join("testdata", name)
	if *updateGolden {
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("missing %s; run go test ./report/... -update", path)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("%s mismatch: got %d bytes, want %d", path, len(got), len(want))
	}
}

type pngChunk struct {
	typ  string
	data []byte
}

// pngChunks walks p's chunks, checking the signature and every CRC.
func pngChunks(t *testing.T, p []byte) []pngChunk {
	t.Helper()
	if !bytes.HasPrefix(p, []byte("\x89PNG\r\n\x1a\n")) {
		t.Fatal("no PNG signature")
	}
	var out []pngChunk
	for rest := p[8:]; len(rest) > 0; {
		if len(rest) < 12 {
			t.Fatalf("truncated chunk (%d bytes left)", len(rest))
		}
		n := int(binary.BigEndian.Uint32(rest))
		if len(rest) < 12+n {
			t.Fatal("chunk overruns the file")
		}
		typ, data := string(rest[4:8]), rest[8:8+n]
		if crc := binary.BigEndian.Uint32(rest[8+n:]); crc != crc32.ChecksumIEEE(rest[4:8+n]) {
			t.Fatalf("%s chunk has a bad CRC", typ)
		}
		out = append(out, pngChunk{typ, data})
		rest = rest[12+n:]
	}
	return out
}

func TestCardGoldens(t *testing.T) {
	tests := []struct {
		golden string
		d      CardData
		alt    string
		tile   color.RGBA
	}{
		{"card-live.png", CardDataFrom(liveCardReport(), ""), "2 live keys, $3,100 a day at risk, grade D", gradeColors[tokenhound.GradeD]},
		{"card-clean.png", CardDataFrom(cleanReport(), ""), "0 live keys, $0 a day at risk, grade A", gradeColors[tokenhound.GradeA]},
		{"card-dead.png", CardDataFrom(deadCardReport(), ""), "0 live keys, $0 a day at risk, grade B", gradeColors[tokenhound.GradeB]},
		{"card-f.png", CardDataFrom(fCardReport(), ""), "1,204 live keys, $123,410 a day at risk, grade F", gradeColors[tokenhound.GradeF]},
		{"card-label.png", CardDataFrom(liveCardReport(), "acme/api"), "2 live keys, $3,100 a day at risk, grade D", gradeColors[tokenhound.GradeD]},
	}
	for _, tt := range tests {
		t.Run(tt.golden, func(t *testing.T) {
			if got := CardAltText(tt.d); got != tt.alt {
				t.Errorf("alt = %q, want %q", got, tt.alt)
			}
			p := cardBytes(t, tt.d)
			if again := cardBytes(t, tt.d); !bytes.Equal(p, again) {
				t.Error("two renders differ")
			}
			goldenBytes(t, tt.golden, p)

			cfg, err := png.DecodeConfig(bytes.NewReader(p))
			if err != nil || cfg.Width != CardWidth || cfg.Height != CardHeight {
				t.Fatalf("config = %+v (%v), want 1200x630", cfg, err)
			}
			var texts []pngChunk
			for _, c := range pngChunks(t, p) {
				switch c.typ {
				case "IHDR", "IDAT", "IEND", "PLTE", "tRNS":
				case "tEXt":
					texts = append(texts, c)
				default:
					t.Errorf("unexpected %s chunk", c.typ)
				}
			}
			if len(texts) != 1 || string(texts[0].data) != "Description\x00"+tt.alt {
				t.Errorf("text chunks = %q, want one Description with %q", texts, tt.alt)
			}

			img, err := png.Decode(bytes.NewReader(p))
			if err != nil {
				t.Fatal(err)
			}
			checkPixel(t, img, 2, 2, colorInk, "background corner")
			checkPixel(t, img, CardWidth-3, CardHeight-3, colorInk, "background corner")
			checkPixel(t, img, CardWidth/2, cardRuleY+1, colorHound, "accent rule")
			checkPixel(t, img, cardTileX+cardTileR+4, cardTileY+6, tt.tile, "grade tile")
			checkPixel(t, img, cardTileX+cardTileSize-8, cardTileY+cardTileSize-30, tt.tile, "grade tile")
			// Rounded corner: the very corner pixel is background.
			checkPixel(t, img, cardTileX, cardTileY, colorInk, "tile corner")
			// The letter is drawn in ink at the tile centre column.
			if !hasColorInRect(img, image.Rect(cardTileX+40, cardTileY+40, cardTileX+cardTileSize-40, cardTileY+cardTileSize-40), colorInk) {
				t.Error("no ink letter inside the grade tile")
			}
		})
	}
}

func checkPixel(t *testing.T, img image.Image, x, y int, want color.RGBA, what string) {
	t.Helper()
	got := color.RGBAModel.Convert(img.At(x, y)).(color.RGBA)
	if got != want {
		t.Errorf("%s at (%d,%d) = %v, want %v", what, x, y, got, want)
	}
}

func hasColorInRect(img image.Image, r image.Rectangle, c color.RGBA) bool {
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			if color.RGBAModel.Convert(img.At(x, y)).(color.RGBA) == c {
				return true
			}
		}
	}
	return false
}

func TestCardNoGrade(t *testing.T) {
	r := cleanReport()
	r.Grade = ""
	d := CardDataFrom(r, "")
	if got := CardAltText(d); !strings.HasSuffix(got, "grade ?") {
		t.Errorf("alt = %q, want it to end with grade ?", got)
	}
	img, err := png.Decode(bytes.NewReader(cardBytes(t, d)))
	if err != nil {
		t.Fatal(err)
	}
	checkPixel(t, img, cardTileX+cardTileR+4, cardTileY+6, color.RGBA{0x9A, 0xA4, 0xB2, 0xFF}, "unknown grade tile")
	// An unknown grade string is never drawn either.
	d.Grade = "Z<x>"
	if got := CardAltText(d); !strings.HasSuffix(got, "grade ?") {
		t.Errorf("alt = %q", got)
	}
}

func TestCardLabel(t *testing.T) {
	tests := map[string]string{
		"acme/api":                  "acme/api",
		"  padded  ":                "padded",
		"tab\there\x1b[31m":         "tab?here?[31m",
		"café":                      "caf?",
		strings.Repeat("abcde", 10): strings.Repeat("abcde", 8),
		"":                          "",
	}
	for in, want := range tests {
		if got := CardDataFrom(cleanReport(), in).Label; got != want {
			t.Errorf("label %q = %q, want %q", in, got, want)
		}
	}
	// A label set directly on CardData is sanitised at render time too: it changes
	// the pixels but never the alt text.
	plain := cardBytes(t, CardData{Grade: tokenhound.GradeA})
	labelled := cardBytes(t, CardData{Grade: tokenhound.GradeA, Label: "xéy"})
	if bytes.Equal(plain, labelled) {
		t.Error("label not drawn")
	}
	if !bytes.Contains(labelled, []byte("Description\x000 live keys")) || bytes.Contains(labelled, []byte("x?y")) {
		t.Error("label leaked into the alt text")
	}
}

func TestCardDataShape(t *testing.T) {
	typ := reflect.TypeFor[CardData]()
	want := []struct {
		name string
		typ  reflect.Type
	}{
		{"LiveCount", reflect.TypeFor[int]()},
		{"DollarsAtRiskPerDay", reflect.TypeFor[tokenhound.USD]()},
		{"Grade", reflect.TypeFor[tokenhound.Grade]()},
		{"Label", reflect.TypeFor[string]()},
	}
	if typ.NumField() != len(want) {
		t.Fatalf("CardData has %d fields, want %d", typ.NumField(), len(want))
	}
	for i, w := range want {
		f := typ.Field(i)
		if f.Name != w.name || f.Type != w.typ || !f.IsExported() {
			t.Errorf("field %d = %s %s, want %s %s", i, f.Name, f.Type, w.name, w.typ)
		}
	}
}

func TestCardAltText(t *testing.T) {
	tests := []struct {
		d    CardData
		want string
	}{
		{CardData{LiveCount: 1, DollarsAtRiskPerDay: 2880, Grade: tokenhound.GradeF}, "1 live key, $2,880 a day at risk, grade F"},
		{CardData{LiveCount: 3, DollarsAtRiskPerDay: 12.5, Grade: tokenhound.GradeC}, "3 live keys, $12.50 a day at risk, grade C"},
		{CardData{LiveCount: -4, DollarsAtRiskPerDay: -1, Grade: tokenhound.GradeA}, "0 live keys, $0 a day at risk, grade A"},
	}
	for _, tt := range tests {
		if got := CardAltText(tt.d); got != tt.want {
			t.Errorf("CardAltText(%+v) = %q, want %q", tt.d, got, tt.want)
		}
	}
	if d := CardDataFrom(nil, "x"); d.LiveCount != 0 || d.Grade != "" || d.Label != "x" {
		t.Errorf("CardDataFrom(nil) = %+v", d)
	}
}

func TestRenderCardThroughRender(t *testing.T) {
	var a, b bytes.Buffer
	if err := Render(&a, FormatCard, liveCardReport()); err != nil {
		t.Fatal(err)
	}
	if err := RenderCard(&b, CardDataFrom(liveCardReport(), "")); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(a.Bytes(), b.Bytes()) {
		t.Error("Render card differs from RenderCard with an empty label")
	}
	if err := RenderCard(failWriter{}, CardData{}); err == nil {
		t.Error("write failure not reported")
	}
	if _, err := withDescription([]byte("short"), "x"); err == nil {
		t.Error("withDescription accepted a non-PNG")
	}
}
