package cli

import (
	"path/filepath"
	"slices"

	tokenhound "github.com/aiagentpro/tokenhound"
	"github.com/aiagentpro/tokenhound/report"

	"github.com/spf13/cobra"
)

// Image formats of `scan`.
const (
	formatCard  = "card"
	formatBadge = "badge"

	// flagCardLabel is the optional caption of the share card.
	flagCardLabel = "card-label"
)

// formatFileExt is the file extension of a format written into an -o directory
// (tokenhound.<ext>); a format not listed uses its own name.
var formatFileExt = map[string]string{
	formatCard:  "png",
	formatBadge: "svg",
}

// formatFileName is the file name of format inside an -o directory.
func formatFileName(format string) string {
	if ext, ok := formatFileExt[format]; ok {
		return "tokenhound." + ext
	}
	return "tokenhound." + format
}

// checkCardFlags rejects, before anything is scanned, --card-label without the card
// format and the card format bound for a terminal (a PNG needs -o or a pipe).
func (a *app) checkCardFlags(cmd *cobra.Command) error {
	card := slices.Contains(a.formats, formatCard)
	if cmd.Flags().Changed(flagCardLabel) && !card {
		return &usageError{
			msg:  "--" + flagCardLabel + " applies only to --format card",
			form: cmd.CommandPath() + " [path|-] --format card -o <file> --" + flagCardLabel + " <text>",
		}
	}
	if card && a.scan.output == "" && a.deps.isTTY != nil && a.deps.isTTY(a.stdout) {
		return &usageError{
			msg:  "the card format is a PNG image: write it with -o <file>",
			form: cmd.CommandPath() + " [path|-] --format card -o <file>",
		}
	}
	return nil
}

// writeCardAlt prints the card's alt text and an <img> snippet for it on stderr. src
// is the bare file name, never a directory path.
func (a *app) writeCardAlt(rep *tokenhound.Report, src string) {
	alt := report.CardAltText(report.CardDataFrom(rep, a.scan.cardLabel))
	src = asciiText(filepath.Base(filepath.ToSlash(src)))
	writeLine(a.stderr, "Alt text: "+alt)
	writeLine(a.stderr, `<img src="`+htmlAttr(src)+`" alt="`+htmlAttr(alt)+`">`)
}

// htmlAttr escapes s for a double-quoted HTML attribute.
func htmlAttr(s string) string {
	out := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		switch c := s[i]; c {
		case '&':
			out = append(out, "&amp;"...)
		case '"':
			out = append(out, "&quot;"...)
		case '<':
			out = append(out, "&lt;"...)
		case '>':
			out = append(out, "&gt;"...)
		default:
			out = append(out, c)
		}
	}
	return string(out)
}
