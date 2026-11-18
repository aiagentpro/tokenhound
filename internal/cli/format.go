package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"path"
	"slices"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/spf13/cobra"

	"github.com/aiagentpro/tokenhound/pkg/report"
)

// Output formats.
const (
	formatTerminal = "terminal"
	formatJSON     = "json"
	formatSARIF    = "sarif"
	formatGHA      = "gha"
)

// formats is the closed AD-10 list of output format names, in documented order.
var formats = []string{
	formatTerminal, formatJSON, "csv", "junit", formatSARIF, formatGHA, "gitlab",
	"html", "card", "badge", "slack", "teams", "webhook",
}

// reportFormats is the formatsAnnotation of the verbs that render a Report (the bare
// command, scan, agents and report): every format the report registry implements, so
// a newly registered format works on all of them without a CLI change.
var reportFormats = strings.Join(report.Formats(), ",")

// formatInfo describes a registered Report format: its -o <dir> file name and whether
// it is binary. It is a variable so tests can stub a binary format.
var formatInfo = report.Lookup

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

// outputFlag is the name of the -o flag of verbs that can write several formats.
const outputFlag = "output"

// parseFormat checks a --format value against the closed list and the formats cmd
// implements, returning the formats in the order given; a format listed twice is a
// usage error. Several
// formats are accepted only by a verb with -o, and only when -o is set.
func parseFormat(cmd *cobra.Command, value string) ([]string, error) {
	var names []string
	for _, n := range strings.Split(value, ",") {
		if !slices.Contains(formats, n) {
			return nil, usageErrorf("unknown format %q (formats: %s)", n, strings.Join(formats, ", "))
		}
		if slices.Contains(names, n) {
			return nil, usageErrorf("format %q listed twice", n)
		}
		names = append(names, n)
	}
	if len(names) > 1 {
		out := cmd.Flags().Lookup(outputFlag)
		if out == nil {
			return nil, usageErrorf("several formats need -o <dir>, which is not available in this version")
		}
		if out.Value.String() == "" {
			return nil, &usageError{
				msg:  "several formats need -o <dir>",
				form: cmd.CommandPath() + " [path|-] --format " + value + " -o <dir>",
			}
		}
	}
	implemented := implementedFormats(cmd)
	for _, n := range names {
		if !slices.Contains(implemented, n) {
			return nil, usageErrorf("format %s is not available in this version", n)
		}
	}
	return names, nil
}

// checkBinaryOutput rejects a binary format (for example card, a PNG) as the only
// format of a verb with -o when -o is not set and stdout is a terminal: binary bytes
// never go to a TTY. A redirect or -o writes them.
func (a *app) checkBinaryOutput(cmd *cobra.Command) error {
	if len(a.formats) != 1 {
		return nil
	}
	out := cmd.Flags().Lookup(outputFlag)
	if out == nil || out.Value.String() != "" {
		return nil
	}
	info, ok := formatInfo(a.format)
	if !ok || !info.Binary || a.deps.isTTY == nil || !a.deps.isTTY(a.stdout) {
		return nil
	}
	kind := strings.ToUpper(strings.TrimPrefix(path.Ext(info.File), "."))
	if kind == "" {
		kind = strings.ToUpper(info.Name)
	}
	return usageErrorf("%s output needs -o <dir> or a redirect", kind)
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
