package report

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"

	tokenhound "github.com/aiagentpro/tokenhound/pkg/tokenhound"
)

// Output formats Render implements.
const (
	// FormatTerminal is the plain-ASCII human summary.
	FormatTerminal = "terminal"
	// FormatJSON is the canonical JSON Report (docs/schema/report.v1.json).
	FormatJSON = "json"
	// FormatSARIF is SARIF 2.1.0 for code scanning, one run per target.
	FormatSARIF = "sarif"
	// FormatCard is the 1200x630 PNG share card (RenderCard); through Render it has
	// no label.
	FormatCard = "card"
	// FormatBadge is the shields.io flat-style SVG README badge (RenderBadge).
	FormatBadge = "badge"
)

// Errors returned by Render.
var (
	// ErrUnknownFormat: the format is not one Render implements.
	ErrUnknownFormat = errors.New("report: unknown format")
	// ErrNilReport: Render was given no Report.
	ErrNilReport = errors.New("report: nil report")
	// ErrWrite: the writer failed.
	ErrWrite = errors.New("report: write failed")
)

// Render writes r to w in format, one of Formats(). It is the only output path for a
// Report, and every reporter is a pure function of r: the same Report always renders
// the same bytes. Output is ASCII only, except the card, which is a PNG image.
func Render(w io.Writer, format string, r *tokenhound.Report) error {
	return RenderWith(w, format, r, TerminalOptions{})
}

// RenderWith is Render with the options of the terminal format; the machine formats
// ignore them. The output is a pure function of r and opts.
func RenderWith(w io.Writer, format string, r *tokenhound.Report, opts TerminalOptions) error {
	if r == nil {
		return ErrNilReport
	}
	f, ok := lookup(format)
	if !ok {
		return fmt.Errorf("%w: %q", ErrUnknownFormat, ascii(format))
	}
	var buf bytes.Buffer
	if err := f.render(&buf, r, opts); err != nil {
		return err
	}
	if _, err := w.Write(buf.Bytes()); err != nil {
		return fmt.Errorf("%w: %w", ErrWrite, err)
	}
	return nil
}

// ascii replaces every rune outside printable ASCII (including tabs, newlines and
// escape sequences) with '?', so no control byte reaches a terminal.
func ascii(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if r >= 0x20 && r < 0x7f {
			b.WriteRune(r)
		} else {
			b.WriteByte('?')
		}
	}
	return b.String()
}
