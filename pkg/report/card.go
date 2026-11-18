package report

import (
	"bytes"
	"embed"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"io"
	"strings"
	"sync"

	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"

	tokenhound "github.com/aiagentpro/tokenhound/pkg/tokenhound"
)

// CardData is everything the share card shows. It holds totals only: no repository,
// path, provider, detector, finding id or key can reach the card, because RenderCard
// takes nothing else.
type CardData struct {
	// LiveCount is the number of non-suppressed live findings.
	LiveCount int
	// DollarsAtRiskPerDay is the summed dollars at risk of those findings.
	DollarsAtRiskPerDay tokenhound.USD
	// Grade is the report grade; anything other than A to F is shown as "?".
	Grade tokenhound.Grade
	// Label is an optional caption drawn under the wordmark (--card-label). It is
	// reduced to printable ASCII and cut to CardLabelMax characters.
	Label string
}

// CardLabelMax is the longest label the card draws, in characters.
const CardLabelMax = 40

// CardDataFrom derives the card totals from r with the terminal tally (non-suppressed
// live findings and their dollars) and adds label.
func CardDataFrom(r *tokenhound.Report, label string) CardData {
	if r == nil {
		return CardData{Label: cardLabel(label)}
	}
	t := tallyOf(r)
	return CardData{
		LiveCount:           t.live,
		DollarsAtRiskPerDay: tokenhound.USD(float64(t.liveCents) / 100),
		Grade:               r.Grade,
		Label:               cardLabel(label),
	}
}

// CardAltText is the card's sentence, also its PNG alt text: "2 live keys, $3,100 a
// day at risk, grade D". It always uses the live form, so it needs nothing but d.
func CardAltText(d CardData) string {
	letter, _ := gradeLook(d.Grade)
	n := max(d.LiveCount, 0)
	keys := " live keys"
	if n == 1 {
		keys = " live key"
	}
	u := d.DollarsAtRiskPerDay
	return thousands(n) + keys + ", " + usd(cents(&u)) + " a day at risk, grade " + letter
}

// cardLabel reduces a label to printable ASCII, trims spaces and cuts it to
// CardLabelMax characters.
func cardLabel(s string) string {
	s = strings.TrimSpace(ascii(s))
	if len(s) > CardLabelMax {
		s = strings.TrimSpace(s[:CardLabelMax])
	}
	return s
}

// Card geometry and colours (DESIGN.md share card).
const (
	CardWidth  = 1200
	CardHeight = 630

	cardMargin    = 64
	cardTileSize  = 280
	cardTileX     = 856
	cardTileY     = 186
	cardTileR     = 10
	cardTextMaxX  = 820
	cardRuleY     = 520
	cardRuleH     = 4
	cardWordmarkY = 92  // wordmark baseline
	cardLabelY    = 132 // label baseline
	cardFooterY   = CardHeight - cardMargin

	cardWordmark = "tokenhound"
	cardFooter   = "Scanned with TokenHound · npx tokenhound"
)

var (
	colorInk   = color.RGBA{0x0E, 0x11, 0x16, 0xFF}
	colorText  = color.RGBA{0xE6, 0xE8, 0xEB, 0xFF}
	colorMuted = color.RGBA{0x9A, 0xA4, 0xB2, 0xFF}
	colorHound = color.RGBA{0xF2, 0xA9, 0x3B, 0xFF}
)

// headlineSizes are the headline font sizes tried in order until the sentence fits in
// cardMaxLines lines.
var headlineSizes = []int{60, 52, 44, 36}

const cardMaxLines = 4

//go:embed fonts/Inter-Regular.ttf fonts/Inter-Bold.ttf fonts/JetBrainsMono-ExtraBold.ttf
var fontFS embed.FS

type cardFonts struct{ regular, bold, mono *opentype.Font }

// errCardFonts: the embedded fonts could not be parsed (a broken build).
var errCardFonts = errors.New("report: embedded card fonts failed to load")

// loadFonts parses the embedded fonts once per process.
var loadFonts = sync.OnceValues(func() (cardFonts, error) {
	parse := func(name string) (*opentype.Font, error) {
		b, err := fontFS.ReadFile("fonts/" + name)
		if err != nil {
			return nil, errCardFonts
		}
		f, err := opentype.Parse(b)
		if err != nil {
			return nil, errCardFonts
		}
		return f, nil
	}
	var (
		fs  cardFonts
		err error
	)
	if fs.regular, err = parse("Inter-Regular.ttf"); err != nil {
		return cardFonts{}, err
	}
	if fs.bold, err = parse("Inter-Bold.ttf"); err != nil {
		return cardFonts{}, err
	}
	if fs.mono, err = parse("JetBrainsMono-ExtraBold.ttf"); err != nil {
		return cardFonts{}, err
	}
	return fs, nil
})

// RenderCard writes d as a 1200x630 PNG share card: the wordmark top left (with the
// label under it when set), the card sentence, the grade tile on the grade colour with
// the letter in ink, a Hound amber accent rule and the footer. Fonts are embedded; the
// PNG carries exactly one text chunk, tEXt "Description" with CardAltText(d). The
// output is a pure function of d.
func RenderCard(w io.Writer, d CardData) error {
	img, err := drawCard(d)
	if err != nil {
		return err
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return fmt.Errorf("%w: %w", ErrWrite, err)
	}
	out, err := withDescription(buf.Bytes(), CardAltText(d))
	if err != nil {
		return err
	}
	if _, err := w.Write(out); err != nil {
		return fmt.Errorf("%w: %w", ErrWrite, err)
	}
	return nil
}

func drawCard(d CardData) (*image.RGBA, error) {
	fs, err := loadFonts()
	if err != nil {
		return nil, err
	}
	face := func(f *opentype.Font, size int) font.Face {
		fc, _ := opentype.NewFace(f, &opentype.FaceOptions{Size: float64(size), DPI: 72, Hinting: font.HintingNone})
		return newIntFace(fc, f, size)
	}
	img := image.NewRGBA(image.Rect(0, 0, CardWidth, CardHeight))
	draw.Draw(img, img.Bounds(), image.NewUniform(colorInk), image.Point{}, draw.Src)

	text(img, face(fs.bold, 36), colorHound, cardMargin, cardWordmarkY, cardWordmark)
	if label := cardLabel(d.Label); label != "" {
		text(img, face(fs.regular, 24), colorMuted, cardMargin, cardLabelY, label)
	}

	// Grade tile, with the letter centred on its ink bounds.
	letter, fill := gradeLook(d.Grade)
	tile := image.Rect(cardTileX, cardTileY, cardTileX+cardTileSize, cardTileY+cardTileSize)
	draw.DrawMask(img, tile, image.NewUniform(fill), image.Point{}, roundedMask(cardTileSize, cardTileSize, cardTileR), image.Point{}, draw.Over)
	mono := face(fs.mono, 200)
	b, _ := font.BoundString(mono, letter)
	lx := cardTileX + (cardTileSize-(b.Max.X-b.Min.X).Round())/2 - b.Min.X.Round()
	ly := cardTileY + (cardTileSize-(b.Max.Y-b.Min.Y).Round())/2 - b.Min.Y.Round()
	text(img, mono, colorInk, lx, ly, letter)

	// Headline, vertically centred on the tile from cap top to last baseline.
	sentence := CardAltText(d)
	var (
		hf    font.Face
		lines []string
		size  int
	)
	for _, size = range headlineSizes {
		hf = face(fs.bold, size)
		lines = wrapText(hf, sentence, cardTextMaxX-cardMargin)
		if len(lines) <= cardMaxLines {
			break
		}
	}
	lineH := (size*11 + 5) / 10
	capH := hf.Metrics().CapHeight.Round()
	block := capH + (len(lines)-1)*lineH
	y := cardTileY + cardTileSize/2 - block/2 + capH
	for _, l := range lines {
		text(img, hf, colorText, cardMargin, y, l)
		y += lineH
	}

	draw.Draw(img, image.Rect(cardMargin, cardRuleY, CardWidth-cardMargin, cardRuleY+cardRuleH),
		image.NewUniform(colorHound), image.Point{}, draw.Src)
	text(img, face(fs.regular, 24), colorMuted, cardMargin, cardFooterY, cardFooter)
	return img, nil
}

// text draws s with its baseline origin at (x, y).
func text(dst draw.Image, f font.Face, c color.Color, x, y int, s string) {
	d := font.Drawer{Dst: dst, Src: image.NewUniform(c), Face: f, Dot: fixed.P(x, y)}
	d.DrawString(s)
}

// wrapText breaks s at spaces into lines no wider than width pixels; a word wider
// than width stays alone on its line.
func wrapText(f font.Face, s string, width int) []string {
	limit := fixed.I(width)
	var lines []string
	cur := ""
	for _, word := range strings.Fields(s) {
		next := word
		if cur != "" {
			next = cur + " " + word
		}
		if cur != "" && font.MeasureString(f, next) > limit {
			lines = append(lines, cur)
			next = word
		}
		cur = next
	}
	return append(lines, cur)
}

// roundedMask is an anti-aliased w x h rounded rectangle with corner radius r. Each
// pixel's coverage is counted on a 4x4 grid in integer eighth-pixel units, so the
// mask is identical on every platform.
func roundedMask(w, h, r int) *image.Alpha {
	m := image.NewAlpha(image.Rect(0, 0, w, h))
	w8, h8, r8 := w*8, h*8, r*8
	edge := func(v, size int) int {
		switch {
		case v < r8:
			return r8 - v
		case v > size-r8:
			return v - (size - r8)
		}
		return 0
	}
	for py := range h {
		for px := range w {
			n := 0
			for sy := 1; sy < 8; sy += 2 {
				dy := edge(py*8+sy, h8)
				for sx := 1; sx < 8; sx += 2 {
					dx := edge(px*8+sx, w8)
					if dx*dx+dy*dy <= r8*r8 {
						n++
					}
				}
			}
			m.Pix[py*m.Stride+px] = uint8((n*255 + 8) / 16)
		}
	}
	return m
}

// pngSignatureLen and pngIHDRLen locate the end of the IHDR chunk, which the PNG
// format requires to come first.
const (
	pngSignatureLen = 8
	pngIHDRLen      = 4 + 4 + 13 + 4
)

// errPNG: the encoder produced a PNG without a leading IHDR chunk.
var errPNG = errors.New("report: unexpected PNG layout")

// withDescription inserts a tEXt chunk with keyword "Description" and the ASCII text
// alt right after the IHDR chunk of p.
func withDescription(p []byte, alt string) ([]byte, error) {
	end := pngSignatureLen + pngIHDRLen
	if len(p) < end || string(p[pngSignatureLen+4:pngSignatureLen+8]) != "IHDR" {
		return nil, errPNG
	}
	data := append([]byte("Description\x00"), ascii(alt)...)
	chunk := make([]byte, 0, 12+len(data))
	chunk = binary.BigEndian.AppendUint32(chunk, uint32(len(data)))
	chunk = append(chunk, "tEXt"...)
	chunk = append(chunk, data...)
	chunk = binary.BigEndian.AppendUint32(chunk, crc32.ChecksumIEEE(chunk[4:]))
	out := make([]byte, 0, len(p)+len(chunk))
	out = append(out, p[:end]...)
	out = append(out, chunk...)
	return append(out, p[end:]...), nil
}
