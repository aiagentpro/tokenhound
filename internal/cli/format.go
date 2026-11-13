package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/spf13/cobra"
)

// Output formats.
const (
	formatTerminal = "terminal"
	formatJSON     = "json"
)

// formats is the closed AD-10 list of output format names, in documented order.
var formats = []string{
	formatTerminal, formatJSON, "csv", "junit", "sarif", "gha", "gitlab",
	"html", "card", "badge", "slack", "teams", "webhook",
}

// formatsAnnotation is the command annotation listing the formats a verb implements,
// comma-separated. A command without it implements terminal only.
const formatsAnnotation = "tokenhound.formats"

// implementedFormats returns the formats cmd implements.
func implementedFormats(cmd *cobra.Command) []string {
	if v, ok := cmd.Annotations[formatsAnnotation]; ok {
		return strings.Split(v, ",")
	}
	return []string{formatTerminal}
}

// parseFormat checks a --format value against the closed list and the formats the
// verb implements, returning the one format or a usage error.
func parseFormat(value string, implemented []string) (string, error) {
	names := strings.Split(value, ",")
	for _, n := range names {
		if !slices.Contains(formats, n) {
			return "", usageErrorf("unknown format %q (formats: %s)", n, strings.Join(formats, ", "))
		}
	}
	if len(names) > 1 {
		return "", usageErrorf("several formats need -o <dir>, which is not available in this version")
	}
	if !slices.Contains(implemented, value) {
		return "", usageErrorf("format %s is not available in this version", value)
	}
	return value, nil
}

// asciiText replaces every rune outside printable ASCII with '?', keeping newlines
// and tabs, so no non-ASCII byte or escape sequence reaches the terminal.
func asciiText(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch {
		case r == '\n' || r == '\t' || (r >= 0x20 && r < 0x7f):
			b.WriteRune(r)
		default:
			b.WriteByte('?')
		}
	}
	return b.String()
}

// asciiJSON rewrites every non-ASCII rune of encoded JSON as a \uXXXX escape
// (surrogate pairs above the BMP). Raw non-ASCII only occurs inside JSON strings,
// where the escape is equivalent.
func asciiJSON(b []byte) []byte {
	out := make([]byte, 0, len(b))
	for len(b) > 0 {
		r, size := utf8.DecodeRune(b)
		b = b[size:]
		switch {
		case r < utf8.RuneSelf:
			out = append(out, byte(r))
		case r > 0xFFFF:
			r1, r2 := utf16.EncodeRune(r)
			out = fmt.Appendf(out, `\u%04x\u%04x`, r1, r2)
		default:
			out = fmt.Appendf(out, `\u%04x`, r)
		}
	}
	return out
}

// writeJSON writes v as two-space indented, newline-terminated ASCII JSON without
// HTML escaping.
func writeJSON(w io.Writer, v any) error {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return &fatalError{msg: "could not encode output"}
	}
	return writeOut(w, asciiJSON(buf.Bytes()))
}

// writeOut writes b to stdout, turning a write failure into a fatal error.
func writeOut(w io.Writer, b []byte) error {
	if _, err := w.Write(b); err != nil {
		return &fatalError{msg: "could not write output"}
	}
	return nil
}

// asciiWriter keeps log output ASCII: text logs get '?' for non-ASCII runes, JSON
// logs get \uXXXX escapes. slog handlers write one record per Write call.
type asciiWriter struct {
	w    io.Writer
	json bool
}

func (a asciiWriter) Write(p []byte) (int, error) {
	var out []byte
	if a.json {
		out = asciiJSON(p)
	} else {
		out = []byte(asciiText(string(p)))
	}
	if _, err := a.w.Write(out); err != nil {
		return 0, err
	}
	return len(p), nil
}
