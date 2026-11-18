package report

import (
	"bytes"
	"encoding/json"
	"fmt"
	"unicode/utf16"
	"unicode/utf8"

	tokenhound "github.com/aiagentpro/tokenhound/pkg/tokenhound"
)

// renderJSON encodes r as two-space indented, newline-terminated JSON without HTML
// escaping, with every non-ASCII rune written as a \uXXXX escape.
func renderJSON(r *tokenhound.Report) ([]byte, error) { return encodeJSON(r) }

// encodeJSON is the one JSON pipeline of the machine formats: two-space indent, a
// trailing newline, no HTML escaping and every non-ASCII rune as a \uXXXX escape.
func encodeJSON(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return nil, fmt.Errorf("report: encode json: %w", err)
	}
	return asciiJSON(unescapeHTML(buf.Bytes())), nil
}

// htmlEscapes are the escapes encoding/json writes for <, > and & even when HTML
// escaping is off, because the model's MarshalJSON methods call json.Marshal.
var htmlEscapes = map[string]byte{`\u003c`: '<', `\u003e`: '>', `\u0026`: '&'}

// unescapeHTML turns the \u003c, \u003e and \u0026 escapes of encoded JSON back into
// their characters. It steps over every escape sequence whole, so an escaped
// backslash followed by "u003c" is left alone.
func unescapeHTML(b []byte) []byte {
	out := make([]byte, 0, len(b))
	for i := 0; i < len(b); i++ {
		if b[i] != '\\' || i+1 >= len(b) {
			out = append(out, b[i])
			continue
		}
		if i+6 <= len(b) {
			if c, ok := htmlEscapes[string(b[i:i+6])]; ok {
				out = append(out, c)
				i += 5
				continue
			}
		}
		out = append(out, b[i], b[i+1])
		i++
	}
	return out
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
