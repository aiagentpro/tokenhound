package report

import (
	"fmt"
	"image/color"
	"io"
	"strconv"
	"strings"

	tokenhound "github.com/aiagentpro/tokenhound"
)

// Grade colours of DESIGN.md, shared by the badge and the share card. An unknown or
// missing grade uses the muted text colour and is shown as "?".
var gradeColors = map[tokenhound.Grade]color.RGBA{
	tokenhound.GradeA: {0x2E, 0xA0, 0x43, 0xFF},
	tokenhound.GradeB: {0x1F, 0x9E, 0x8F, 0xFF},
	tokenhound.GradeC: {0xD4, 0xA7, 0x2C, 0xFF},
	tokenhound.GradeD: {0xE8, 0x77, 0x2E, 0xFF},
	tokenhound.GradeF: {0xE5, 0x48, 0x4D, 0xFF},
}

// gradeUnknownColor is text-on-ink-muted, used for a missing or unknown grade.
var gradeUnknownColor = color.RGBA{0x9A, 0xA4, 0xB2, 0xFF}

// gradeLook returns the letter and colour of g: the grade itself for A to F, "?" on
// the muted colour for anything else.
func gradeLook(g tokenhound.Grade) (string, color.RGBA) {
	if c, ok := gradeColors[g]; ok {
		return string(g), c
	}
	return "?", gradeUnknownColor
}

// hexColor formats c as #RRGGBB.
func hexColor(c color.RGBA) string {
	return fmt.Sprintf("#%02X%02X%02X", c.R, c.G, c.B)
}

// Badge geometry (shields.io flat style).
const (
	badgeHeight  = 20
	badgePadding = 5
	badgeLabel   = "tokenhound"
	badgeLeftHex = "#555"
)

// RenderBadge writes r as a shields.io flat-style SVG README badge, 20px high: the
// left side reads "tokenhound" on grey, the right side "<grade> &#183; <n> live" on
// the grade colour. The <title> is the terminal headline sentence, which carries only
// counts, dollars and the grade. Text widths come from an embedded 11px Verdana table,
// so the output is a pure function of r, ASCII only and free of external references.
func RenderBadge(w io.Writer, r *tokenhound.Report) error {
	if r == nil {
		return ErrNilReport
	}
	if _, err := io.WriteString(w, renderBadge(r)); err != nil {
		return fmt.Errorf("%w: %w", ErrWrite, err)
	}
	return nil
}

func renderBadge(r *tokenhound.Report) string {
	t := tallyOf(r)
	letter, fill := gradeLook(r.Grade)
	// The message is measured with the real middle dot and written as &#183;.
	msgText := letter + " · " + thousands(t.live) + " live"
	msgXML := letter + " &#183; " + thousands(t.live) + " live"
	title := xmlEscape(ascii(headline(r, t, palette{})))

	lw, rw := verdanaWidth(badgeLabel), verdanaWidth(msgText)
	left, right := lw+2*badgePadding, rw+2*badgePadding
	total := left + right
	n := strconv.Itoa

	var b strings.Builder
	b.WriteString(`<svg xmlns="http://www.w3.org/2000/svg" width="` + n(total) + `" height="` + n(badgeHeight) +
		`" role="img" aria-label="` + badgeLabel + `: ` + msgXML + `">`)
	b.WriteString(`<title>` + title + `</title>`)
	b.WriteString(`<linearGradient id="s" x2="0" y2="100%"><stop offset="0" stop-color="#bbb" stop-opacity=".1"/>` +
		`<stop offset="1" stop-opacity=".1"/></linearGradient>`)
	b.WriteString(`<clipPath id="r"><rect width="` + n(total) + `" height="` + n(badgeHeight) + `" rx="4" fill="#fff"/></clipPath>`)
	b.WriteString(`<g clip-path="url(#r)"><rect width="` + n(left) + `" height="` + n(badgeHeight) + `" fill="` + badgeLeftHex + `"/>` +
		`<rect x="` + n(left) + `" width="` + n(right) + `" height="` + n(badgeHeight) + `" fill="` + hexColor(fill) + `"/>` +
		`<rect width="` + n(total) + `" height="` + n(badgeHeight) + `" fill="url(#s)"/></g>`)
	b.WriteString(`<g fill="#fff" text-anchor="middle" font-family="Verdana,Geneva,DejaVu Sans,sans-serif" ` +
		`text-rendering="geometricPrecision" font-size="110">`)
	text := func(x, width int, s string) {
		b.WriteString(`<text aria-hidden="true" x="` + n(x) + `" y="150" fill="#010101" fill-opacity=".3" transform="scale(.1)" textLength="` +
			n(width*10) + `">` + s + `</text>`)
		b.WriteString(`<text x="` + n(x) + `" y="140" transform="scale(.1)" fill="#fff" textLength="` +
			n(width*10) + `">` + s + `</text>`)
	}
	text(5*left, lw, badgeLabel)
	text(10*left+5*right, rw, msgXML)
	b.WriteString("</g></svg>\n")
	return b.String()
}

// thousands formats n with comma thousands separators (1,204).
func thousands(n int) string {
	if n < 0 {
		n = 0
	}
	s := strconv.Itoa(n)
	var b strings.Builder
	for i, ch := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(ch)
	}
	return b.String()
}

// xmlEscape escapes the five XML special characters.
func xmlEscape(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&#39;").Replace(s)
}
