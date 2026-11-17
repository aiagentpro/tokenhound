package report

import (
	"math"
	"strconv"
	"strings"

	tokenhound "github.com/aiagentpro/tokenhound"
)

// TerminalOptions are the render options of the terminal summary. The CLI decides
// every one of them (TTY, width, NO_COLOR, --no-color, --plain, --quiet, --all); the
// reporter reads nothing but the Report and these options. The zero value renders an
// 80 column table without colour and shows at most 20 rows.
type TerminalOptions struct {
	// Width is the terminal width in columns; 0 means 80. Under 80 the rows are
	// stacked as "key: value" lines, like Plain.
	Width int
	// Color adds ANSI colour codes to status words and grade letters. The text is the
	// same with or without them.
	Color bool
	// All shows every row instead of the first MaxRows.
	All bool
	// Quiet prints only the headline sentence.
	Quiet bool
	// Plain stacks every row as "key: value" lines.
	Plain bool
	// MaxRows caps the rows shown without All; 0 means DefaultMaxRows.
	MaxRows int
	// NotScanned lists things the CLI chose not to scan, for example "repo not
	// scanned"; each is added to the meta line. It is a CLI decision the Report cannot
	// derive, so it is not part of the Report.
	NotScanned []string
	// NewOnly says the run's fail_on leaves baselined findings out (--new-only); the
	// notes then count the findings whose new_vs_baseline is false.
	NewOnly bool
}

// Terminal defaults.
const (
	// DefaultWidth is the terminal width assumed when TerminalOptions.Width is 0.
	DefaultWidth = 80
	// DefaultMaxRows is the number of rows shown without --all.
	DefaultMaxRows = 20
)

// providerWidth caps the provider column; longer names are cut.
const providerWidth = 24

// statusWords are the fixed status words of terminal rows.
var statusWords = map[tokenhound.Status]string{
	tokenhound.StatusLive:        "LIVE",
	tokenhound.StatusDead:        "DEAD",
	tokenhound.StatusUnknown:     "UNKNOWN",
	tokenhound.StatusRateLimited: "RATE-LTD",
	tokenhound.StatusNotVerified: "UNVER",
}

// statusWordOffline replaces UNVER on a run with verification off.
const statusWordOffline = "NOT VERIFIED"

// tally counts the non-suppressed findings of a Report.
type tally struct {
	live, dead, unverified, suppressed int
	// baselined counts unsuppressed findings in the loaded baseline.
	baselined                 int
	liveCents, potentialCents int64
}

func (t tally) visible() int { return t.live + t.dead + t.unverified }

func tallyOf(r *tokenhound.Report) tally {
	var t tally
	for _, f := range r.Findings {
		if f.Suppressed {
			t.suppressed++
			continue
		}
		if f.NewVsBaseline != nil && !*f.NewVsBaseline {
			t.baselined++
		}
		switch f.Status.Class() {
		case tokenhound.ClassLive:
			t.live++
			t.liveCents += cents(f.DollarsAtRiskPerDay)
		case tokenhound.ClassDead:
			t.dead++
		default:
			t.unverified++
			t.potentialCents += cents(f.PotentialDollarsAtRiskPerDay)
		}
	}
	return t
}

func cents(u *tokenhound.USD) int64 {
	if u == nil || math.IsNaN(float64(*u)) || math.IsInf(float64(*u), 0) || *u < 0 {
		return 0
	}
	return int64(math.Round(float64(*u) * 100))
}

// renderTerminal renders the summary: meta line, state banners, the headline, ranked
// rows, notes, Why and exactly one Next line. It is a pure function of r and o.
func renderTerminal(r *tokenhound.Report, o TerminalOptions) string {
	width := o.Width
	if width <= 0 {
		width = DefaultWidth
	}
	c := palette{on: o.Color}
	t := tallyOf(r)
	head := headline(r, t, c)
	if o.Quiet {
		return head + "\n"
	}
	var b strings.Builder
	line := func(s string) { b.WriteString(s + "\n") }
	for _, l := range wrapParts(metaParts(r, o), width) {
		line(l)
	}
	w := newWarnTally(r)
	if w.timeouts > 0 {
		line("Partial results: scan stopped at " + strconv.FormatInt((max(r.Meta.DurationMS, 0)+500)/1000, 10) +
			"s. " + plural(w.timeouts, "source", "sources") + " incomplete.")
	}
	line(head)

	stacked := o.Plain || width < DefaultWidth
	shown := visibleFindings(r)
	limit := o.MaxRows
	if limit <= 0 {
		limit = DefaultMaxRows
	}
	hidden := 0
	if !o.All && len(shown) > limit {
		hidden = len(shown) - limit
		shown = shown[:limit]
	}
	offline := r.Meta.Verification == tokenhound.VerificationOff
	if stacked {
		for i, row := range buildRows(r, shown, offline) {
			if i > 0 {
				line("")
			}
			for _, l := range row.stacked(c) {
				line(l)
			}
		}
	} else {
		for _, l := range tableRows(buildRows(r, shown, offline), c) {
			line(l)
		}
	}
	if hidden > 0 {
		line("+" + strconv.Itoa(hidden) + " more " + pluralWord(hidden, "finding", "findings") + " (see --format json)")
	}
	for _, n := range notes(r, t, w, o.NewOnly) {
		line(n)
	}
	if t.visible() > 0 {
		for i, reason := range reasonTexts(r.GradeReasons) {
			if i == 0 {
				line("Why " + c.grade(r.Grade) + ": " + reason)
			} else {
				line(strings.Repeat(" ", len("Why "+string(r.Grade)+": ")) + reason)
			}
		}
	}
	line(nextLine(r, t))
	return b.String()
}

// metaParts are the pieces of the meta line, in order.
func metaParts(r *tokenhound.Report, o TerminalOptions) []string {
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
	counts := plural(r.Meta.FilesScanned, "file", "files")
	if r.Meta.HistoryScanned {
		counts += ", " + plural(r.Meta.CommitsScanned, "commit", "commits")
	}
	tenths := (max(r.Meta.DurationMS, 0) + 50) / 100 // round half up to 0.1s
	secs := strconv.FormatInt(tenths/10, 10) + "." + strconv.FormatInt(tenths%10, 10)
	parts := []string{
		"TokenHound " + ascii(r.Meta.ToolVersion),
		"registry " + ascii(r.Meta.RegistrySnapshot),
		"scanned " + scanned + " (" + counts + ") in " + secs + "s",
	}
	if r.Meta.BinarySkipped > 0 {
		parts = append(parts, plural(r.Meta.BinarySkipped, "binary file", "binary files")+" skipped")
	}
	if r.Meta.Verification == tokenhound.VerificationOff {
		parts = append(parts, "verification off")
	}
	if historyRelevant(r) && !r.Meta.HistoryScanned {
		parts = append(parts, "history not scanned: add --history")
	}
	for _, n := range o.NotScanned {
		parts = append(parts, ascii(n))
	}
	return parts
}

// historyRelevant reports whether git history applies to what was scanned: a stdin or
// machine-only scan has none.
func historyRelevant(r *tokenhound.Report) bool {
	for _, t := range r.Targets {
		if t.Kind == tokenhound.TargetRepo || t.Kind == tokenhound.TargetOrgRepo {
			return true
		}
	}
	return false
}

// wrapParts joins parts with two spaces, starting a new line (indented two spaces)
// when the next part would pass width.
func wrapParts(parts []string, width int) []string {
	var lines []string
	cur := ""
	for _, p := range parts {
		switch {
		case cur == "":
			cur = p
		case len(cur)+2+len(p) > width:
			lines = append(lines, cur)
			cur = "  " + p
		default:
			cur += "  " + p
		}
	}
	return append(lines, cur)
}

// headline is the sentence that opens the summary.
func headline(r *tokenhound.Report, t tally, c palette) string {
	g := c.grade(r.Grade)
	if r.Grade == "" {
		g = "?"
	}
	switch {
	case t.visible() == 0:
		return "No AI keys found in " + plural(r.Meta.FilesScanned, "file", "files") + " and " +
			plural(r.Meta.CommitsScanned, "commit", "commits") + ". Grade " + g + "."
	case t.live > 0:
		return plural(t.live, "live key", "live keys") + ", " + usd(t.liveCents) + " a day at risk, grade " + g
	case t.unverified == 0:
		return "No live keys. " + plural(t.dead, "dead key", "dead keys") + " still in history, grade " + g + "."
	}
	s := "No live keys confirmed. " + plural(t.unverified, "key", "keys") + " not verified"
	if t.potentialCents > 0 {
		s += ", potential " + usd(t.potentialCents) + " a day at risk"
	}
	return s + ", grade " + g + "."
}

// usd formats cents as $3,100 or, when there are cents, $3,100.50.
func usd(c int64) string {
	whole := strconv.FormatInt(c/100, 10)
	var b strings.Builder
	for i, ch := range whole {
		if i > 0 && (len(whole)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(ch)
	}
	if f := c % 100; f != 0 {
		b.WriteString("." + pad2(f))
	}
	return "$" + b.String()
}

func pad2(n int64) string {
	if n < 10 {
		return "0" + strconv.FormatInt(n, 10)
	}
	return strconv.FormatInt(n, 10)
}

// reasonTexts drops the "code: " prefix of each reason.
func reasonTexts(reasons []string) []string {
	out := make([]string, 0, len(reasons))
	for _, s := range reasons {
		s = ascii(s)
		if i := strings.Index(s, ": "); i > 0 && strings.Trim(s[:i], "abcdefghijklmnopqrstuvwxyz_") == "" {
			s = s[i+2:]
		}
		out = append(out, s)
	}
	return out
}

// nextRule is one row of the ordered Next table: the first rule whose when is true
// supplies the one Next line. Later epics insert rules here.
type nextRule struct {
	when func(r *tokenhound.Report, t tally) bool
	text string
}

var nextRules = []nextRule{
	{func(r *tokenhound.Report, t tally) bool {
		return r.Meta.Verification == tokenhound.VerificationOff && t.visible() > 0
	}, "rerun without --no-verify to check which keys are live"},
	{func(r *tokenhound.Report, _ tally) bool { return historyRelevant(r) && !r.Meta.HistoryScanned },
		"tokenhound scan --history"},
	{func(_ *tokenhound.Report, t tally) bool { return t.live > 0 },
		"review the rows above and rotate live keys at the provider"},
	{func(_ *tokenhound.Report, t tally) bool { return t.unverified > 0 },
		"rerun later, or check the unverified keys at the provider"},
	{func(*tokenhound.Report, tally) bool { return true },
		"nothing to fix; rescan after you change keys or config"},
}

func nextLine(r *tokenhound.Report, t tally) string {
	for _, rule := range nextRules {
		if rule.when(r, t) {
			return "Next: " + rule.text
		}
	}
	return "Next: nothing to fix"
}
