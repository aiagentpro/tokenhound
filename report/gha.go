package report

import (
	"fmt"
	"io"
	"strconv"
	"strings"

	tokenhound "github.com/aiagentpro/tokenhound"
)

// FormatGHA is GitHub Actions workflow commands: one ::error, ::warning or ::notice
// line per location of every non-suppressed finding.
const FormatGHA = "gha"

// GHAOptions are the options of the gha format.
type GHAOptions struct {
	// NewOnly lowers every baselined finding (NewVsBaseline set and false) to
	// ::notice, so only new findings fail a pull request check.
	NewOnly bool
}

// GHA writes r to w as GitHub Actions workflow commands: one line per location of
// every non-suppressed finding, in Report finding order then location order (a
// finding without locations gets one line without file and line). The level is
// ::error for a live key, ::warning for an unverified high-confidence key and
// ::notice otherwise. File and staged locations carry file, line and col properties;
// every other kind names the location in the message. Text is escaped per GitHub's
// workflow command rules and reduced to printable ASCII; only redacted key forms are
// printed. An empty or all-suppressed Report renders zero bytes. The output is a pure
// function of r and opts.
func GHA(w io.Writer, r *tokenhound.Report, opts GHAOptions) error {
	if r == nil {
		return ErrNilReport
	}
	if _, err := w.Write([]byte(renderGHA(r, opts))); err != nil {
		return fmt.Errorf("%w: %w", ErrWrite, err)
	}
	return nil
}

func renderGHA(r *tokenhound.Report, opts GHAOptions) string {
	var b strings.Builder
	for _, f := range r.Findings {
		if f.Suppressed {
			continue
		}
		level := ghaLevel(f, opts)
		title := ghaTitle(r, f)
		if len(f.Locations) == 0 {
			ghaLine(&b, level, nil, title, ghaMessage(f, nil))
			continue
		}
		for i := range f.Locations {
			l := &f.Locations[i]
			ghaLine(&b, level, l, title, ghaMessage(f, l))
		}
	}
	return b.String()
}

// ghaLine writes one workflow command. l carries file, line and col only for file
// and staged locations.
func ghaLine(b *strings.Builder, level string, l *tokenhound.Location, title, msg string) {
	b.WriteString("::" + level + " ")
	if l != nil && ghaFileKind(l.Kind) {
		b.WriteString("file=" + ghaProperty(l.Path) + ",")
		if l.Line > 0 {
			b.WriteString("line=" + strconv.Itoa(l.Line) + ",")
			if l.Column > 0 {
				b.WriteString("col=" + strconv.Itoa(l.Column) + ",")
			}
		}
	}
	b.WriteString("title=" + ghaProperty(title) + "::" + ghaData(msg) + "\n")
}

func ghaFileKind(k tokenhound.LocationKind) bool {
	return k == tokenhound.LocationFile || k == tokenhound.LocationStaged
}

// ghaLevel is error for live, warning for unverified high confidence, notice
// otherwise; with opts.NewOnly a baselined finding is always notice.
func ghaLevel(f tokenhound.Finding, opts GHAOptions) string {
	if opts.NewOnly && f.NewVsBaseline != nil && !*f.NewVsBaseline {
		return "notice"
	}
	switch f.Status.Class() {
	case tokenhound.ClassLive:
		return "error"
	case tokenhound.ClassUnverified:
		if f.Confidence == tokenhound.ConfidenceHigh {
			return "warning"
		}
	}
	return "notice"
}

// ghaTitle is "Live OpenAI key ($2,880/day at risk)", "Unverified Groq key (potential
// $95/day)" or "Dead OpenAI key" (a status outside the classes gets no word); the
// parenthesis is omitted without a figure.
func ghaTitle(r *tokenhound.Report, f tokenhound.Finding) string {
	name := providerName(r, f.Provider)
	switch f.Status.Class() {
	case tokenhound.ClassLive:
		s := "Live " + name + " key"
		if f.DollarsAtRiskPerDay != nil {
			s += " (" + usd(cents(f.DollarsAtRiskPerDay)) + "/day at risk)"
		}
		return s
	case tokenhound.ClassUnverified:
		s := "Unverified " + name + " key"
		if f.PotentialDollarsAtRiskPerDay != nil {
			s += " (potential " + usd(cents(f.PotentialDollarsAtRiskPerDay)) + "/day)"
		}
		return s
	case tokenhound.ClassDead:
		return "Dead " + name + " key"
	default:
		return name + " key"
	}
}

// ghaMessage is "<redacted>[ in <where>][. Fix: <first step title>]." where the
// location part is present only for a location that is not a file or staged one.
func ghaMessage(f tokenhound.Finding, l *tokenhound.Location) string {
	s := f.Redacted
	if l != nil && !ghaFileKind(l.Kind) {
		if where := ghaWhere(*l); where != "" {
			s += " in " + where
		}
	}
	if f.FixPlan != nil && len(f.FixPlan.Steps) > 0 {
		s += ". Fix: " + f.FixPlan.Steps[0].Title
	}
	return s + "."
}

// ghaWhere names a location that has no file property.
func ghaWhere(l tokenhound.Location) string {
	var parts []string
	add := func(s ...string) {
		for _, p := range s {
			if p != "" {
				parts = append(parts, p)
			}
		}
	}
	switch l.Kind {
	case tokenhound.LocationCommit:
		c := ascii(l.Commit)
		if len(c) > 12 {
			c = c[:12]
		}
		add("commit", c, locationText(l))
	case tokenhound.LocationSurface:
		add("surface", ascii(l.SurfaceID), ascii(l.Path))
	case tokenhound.LocationImage:
		add("image")
		if l.Layer != "" {
			add("layer", ascii(l.Layer))
		}
		add(ascii(l.Path))
	default:
		add(locationText(l))
	}
	return strings.Join(parts, " ")
}

// ghaData escapes workflow command data (%, CR, LF) and reduces the rest to
// printable ASCII.
func ghaData(s string) string {
	return ascii(strings.NewReplacer("%", "%25", "\r", "%0D", "\n", "%0A").Replace(s))
}

// ghaProperty escapes a workflow command property value: data escaping plus ':' and
// ','.
func ghaProperty(s string) string {
	return ascii(strings.NewReplacer("%", "%25", "\r", "%0D", "\n", "%0A", ":", "%3A", ",", "%2C").Replace(s))
}
