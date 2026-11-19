package cli

import (
	"path/filepath"
	"slices"

	"github.com/aiagentpro/tokenhound/pkg/report"
	tokenhound "github.com/aiagentpro/tokenhound/pkg/tokenhound"

	"github.com/spf13/cobra"
)

// Image formats.
const (
	formatCard  = "card"
	formatBadge = "badge"

	// flagCardLabel is the optional caption of the share card.
	flagCardLabel = "card-label"
)

// checkCardFlags rejects, before anything is scanned, --card-label without the card
// format. A card bound for a terminal is refused in preRun by checkBinaryOutput, as
// for every binary format.
func (a *app) checkCardFlags(cmd *cobra.Command) error {
	if cmd.Flags().Changed(flagCardLabel) && !slices.Contains(a.formats, formatCard) {
		return &usageError{
			msg:  "--" + flagCardLabel + " applies only to --format card",
			form: cmd.CommandPath() + " [path|-] --format card -o <file> --" + flagCardLabel + " <text>",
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
