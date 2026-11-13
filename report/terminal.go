package report

import (
	"strconv"
	"strings"

	tokenhound "github.com/aiagentpro/tokenhound"
)

// statusWords are the fixed status words of terminal rows.
var statusWords = map[tokenhound.Status]string{
	tokenhound.StatusLive:        "LIVE",
	tokenhound.StatusDead:        "DEAD",
	tokenhound.StatusUnknown:     "UNKNOWN",
	tokenhound.StatusRateLimited: "RATE-LTD",
	tokenhound.StatusNotVerified: "UNVER",
}

// statusWidth is the padded width of the status column.
const statusWidth = 8

// renderTerminal is the minimal summary: a meta line, a count line (or the clean
// line), one row per finding in Report order and a warnings footer.
func renderTerminal(r *tokenhound.Report) string {
	var b strings.Builder
	b.WriteString(metaLine(r) + "\n")
	if len(r.Findings) == 0 {
		b.WriteString("No AI keys found in " + plural(r.Meta.FilesScanned, "file", "files") + ".\n")
	} else {
		b.WriteString(countLine(r) + "\n")
		for _, row := range rows(r) {
			b.WriteString(row + "\n")
		}
	}
	if n := len(r.Warnings); n > 0 {
		b.WriteString(plural(n, "warning", "warnings") + "; see --format json.\n")
	}
	return b.String()
}

func metaLine(r *tokenhound.Report) string {
	ids := make([]string, 0, len(r.Targets))
	for _, t := range r.Targets {
		if t.Kind == tokenhound.TargetStdin {
			ids = append(ids, "stdin")
			continue
		}
		ids = append(ids, ascii(t.ID))
	}
	scanned := strings.Join(ids, ", ")
	if scanned == "" {
		scanned = "nothing"
	}
	tenths := (max(r.Meta.DurationMS, 0) + 50) / 100 // round half up to 0.1s
	secs := strconv.FormatInt(tenths/10, 10) + "." + strconv.FormatInt(tenths%10, 10)
	return "TokenHound " + ascii(r.Meta.ToolVersion) + "  registry " + ascii(r.Meta.RegistrySnapshot) +
		"  scanned " + scanned + " (" + plural(r.Meta.FilesScanned, "file", "files") + ") in " + secs + "s"
}

func countLine(r *tokenhound.Report) string {
	var live, unver, dead, suppressed int
	for _, f := range r.Findings {
		if f.Suppressed {
			suppressed++
			continue
		}
		switch f.Status.Class() {
		case tokenhound.ClassLive:
			live++
		case tokenhound.ClassDead:
			dead++
		default:
			unver++
		}
	}
	return "Found " + plural(len(r.Findings), "AI key", "AI keys") + ": " +
		strconv.Itoa(live) + " live, " + strconv.Itoa(unver) + " not verified, " +
		strconv.Itoa(dead) + " dead, " + strconv.Itoa(suppressed) + " suppressed."
}

// rows renders one line per finding, with the provider and key columns padded to
// their widest cell.
func rows(r *tokenhound.Report) []string {
	type cells struct{ status, provider, key, rest string }
	all := make([]cells, 0, len(r.Findings))
	provW, keyW := 0, 0
	for _, f := range r.Findings {
		c := cells{status: statusWord(f.Status), provider: providerName(r, f.Provider), key: ascii(f.Redacted)}
		c.rest = firstLocation(f)
		if f.Suppressed {
			c.rest += "  (suppressed: " + ascii(f.SuppressionReason) + ")"
		}
		provW, keyW = max(provW, len(c.provider)), max(keyW, len(c.key))
		all = append(all, c)
	}
	out := make([]string, 0, len(all))
	for _, c := range all {
		out = append(out, pad(c.status, statusWidth)+"  "+pad(c.provider, provW)+"  "+pad(c.key, keyW)+"  "+c.rest)
	}
	return out
}

func statusWord(s tokenhound.Status) string {
	if w, ok := statusWords[s]; ok {
		return w
	}
	return strings.ToUpper(ascii(string(s)))
}

func providerName(r *tokenhound.Report, id string) string {
	if p, ok := r.Providers[id]; ok && p.Name != "" {
		return ascii(p.Name)
	}
	return ascii(id)
}

// firstLocation is "path:line" of the first location plus " +N more".
func firstLocation(f tokenhound.Finding) string {
	if len(f.Locations) == 0 {
		return "-"
	}
	l := f.Locations[0]
	s := ascii(l.Path)
	if l.Kind == tokenhound.LocationStdin && l.Path == "-" {
		s = "stdin"
	}
	if l.Line > 0 {
		s += ":" + strconv.Itoa(l.Line)
	}
	if n := len(f.Locations) - 1; n > 0 {
		s += " +" + strconv.Itoa(n) + " more"
	}
	return s
}

func pad(s string, w int) string {
	if len(s) >= w {
		return s
	}
	return s + strings.Repeat(" ", w-len(s))
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return strconv.Itoa(n) + " " + many
}
