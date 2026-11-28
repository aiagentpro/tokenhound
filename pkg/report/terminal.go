package report

import (
	"math"
	"strconv"
	"strings"

	tokenhound "github.com/aiagentpro/tokenhound/pkg/tokenhound"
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
	// SessionKeys is how many keys the last Claude Code session-end scans found that
	// are still present; when positive the meta line adds "N new keys found after your
	// last Claude Code session". It is CLI state, not part of the Report.
	SessionKeys int
	// Rerun is the command that reruns this scan with verification on, for example
	// "tokenhound scan ./repo". The Next line names it when unverified findings are
	// shown; when empty it names "tokenhound scan".
	Rerun string
	// RerunVerify is Rerun with --verify, for example "tokenhound scan ./repo
	// --verify". After a scan with verification off the Next line names it with the
	// reason; when empty it names "tokenhound scan --verify".
	RerunVerify string

	// verificationOff is set by nextCommand from the Report.
	verificationOff bool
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

// renderTerminal renders the summary in sections separated by one blank line: the
// partial banner and meta line, the headline, the ranked rows with the cap line and
// notes, then Why and exactly one Next line. Wide output indents the sections after
// the meta line by two spaces; stacked output (Plain or under 80 columns) does not.
// It is a pure function of r and o.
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
	stacked := o.Plain || width < DefaultWidth
	indent := "  "
	if stacked {
		indent = ""
	}
	w := newWarnTally(r)

	var top []string
	if w.timeouts > 0 {
		top = append(top, "Partial results: scan stopped at "+thousands64((max(r.Meta.DurationMS, 0)+500)/1000)+
			"s. "+plural(w.timeouts, "source", "sources")+" incomplete.")
	}
	top = append(top, wrapParts(metaParts(r, o), width, indent)...)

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
	var body []string
	if stacked {
		for i, x := range buildRows(r, shown) {
			if i > 0 {
				body = append(body, "")
			}
			body = append(body, x.stacked(c)...)
		}
	} else {
		body = tableRows(buildRows(r, shown), c)
	}
	var extra []string
	if hidden > 0 {
		extra = append(extra, "+"+thousands(hidden)+" more "+pluralWord(hidden, "finding", "findings")+" (see --format json)")
	}
	extra = append(extra, notes(r, t, w, o.NewOnly)...)
	if stacked && len(body) > 0 && len(extra) > 0 {
		body = append(body, "") // the cap line and notes are one more stacked block
	}
	body = append(body, extra...)

	var tail []string
	if t.visible() > 0 {
		for i, reason := range reasonTexts(r.GradeReasons) {
			switch {
			case i == 0:
				tail = append(tail, "Why "+c.grade(r.Grade)+": "+reason)
			case stacked:
				tail = append(tail, reason)
			default:
				tail = append(tail, spaces(len("Why "+ascii(string(r.Grade))+": "))+reason)
			}
		}
	}
	next := "Next:  "
	if stacked {
		next = "Next: "
	}
	tail = append(tail, next+nextCommand(r, o))

	var b strings.Builder
	for i, section := range [][]string{top, {head}, body, tail} {
		if len(section) == 0 {
			continue
		}
		if i > 0 {
			b.WriteString("\n")
		}
		for _, l := range section {
			if i > 0 && l != "" {
				l = indent + l
			}
			b.WriteString(l + "\n")
		}
	}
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
	secs := thousands64(tenths/10) + "." + strconv.FormatInt(tenths%10, 10)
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
	if o.SessionKeys > 0 {
		parts = append(parts, plural(o.SessionKeys, "new key", "new keys")+" found after your last Claude Code session")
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

// wrapParts joins parts with two spaces, starting a new line (prefixed with indent)
// when the next part would pass width.
func wrapParts(parts []string, width int, indent string) []string {
	var lines []string
	cur := ""
	for _, p := range parts {
		switch {
		case cur == "":
			cur = p
		case len(cur)+2+len(p) > width:
			lines = append(lines, cur)
			cur = indent + p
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
		s := "No AI keys found in " + plural(r.Meta.FilesScanned, "file", "files")
		if r.Meta.HistoryScanned {
			s += " and " + plural(r.Meta.CommitsScanned, "commit", "commits")
		}
		return s + ". Grade " + g + "."
	case t.live > 0:
		return plural(t.live, "live key", "live keys") + ", " + usd(t.liveCents) + " a day at risk, grade " + g
	case t.unverified == 0:
		return "No live keys. " + plural(t.dead, "dead key", "dead keys") + " " + deadWhere(r) + ", grade " + g + "."
	}
	s := "No live keys confirmed. " + plural(t.unverified, "key", "keys") + " not verified"
	if t.potentialCents > 0 {
		s += ", potential " + usd(t.potentialCents) + " a day at risk"
	}
	return s + ", grade " + g + "."
}

// deadWhere says where the dead keys of r are, by the source that found them: "still
// in history" when one is in a commit, "staged" when every one is only staged, "in
// the working tree" when every one is in a repository's files, else "found".
func deadWhere(r *tokenhound.Report) string {
	staged, tree, other := 0, 0, 0
	for _, f := range r.Findings {
		if f.Suppressed || f.Status.Class() != tokenhound.ClassDead {
			continue
		}
		for _, l := range f.Locations {
			switch l.Kind {
			case tokenhound.LocationCommit:
				return "still in history"
			case tokenhound.LocationStaged:
				staged++
			case tokenhound.LocationFile, tokenhound.LocationNotebook, tokenhound.LocationArchive:
				if l.Target.Kind == tokenhound.TargetRepo || l.Target.Kind == tokenhound.TargetOrgRepo {
					tree++
				} else {
					other++
				}
			default:
				other++
			}
		}
	}
	switch {
	case staged > 0 && tree == 0 && other == 0:
		return "staged"
	case tree > 0 && staged == 0 && other == 0:
		return "in the working tree"
	}
	return "found"
}

// usd formats cents as $3,100 or, when there are cents, $3,100.50.
func usd(c int64) string {
	s := "$" + thousands64(c/100)
	if f := c % 100; f != 0 {
		s += "." + pad2(f)
	}
	return s
}

// thousands is n with comma separators, for example 4,812. Every count and dollar
// figure of the terminal summary goes through it.
func thousands(n int) string { return thousands64(int64(n)) }

func thousands64(n int64) string { return thousandsInt(n) }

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

// nextRule is one row of the ordered Next table: the first rule that returns ok
// supplies the one Next line, and every text is one runnable command. Later epics
// insert rules here.
type nextRule func(fs []tokenhound.Finding, o TerminalOptions) (cmd string, ok bool)

var nextRules = []nextRule{
	// A live key: open its fix plan.
	func(fs []tokenhound.Finding, _ TerminalOptions) (string, bool) {
		for _, f := range fs {
			if f.Status.Class() == tokenhound.ClassLive {
				return fixCommand(f), true
			}
		}
		return "", false
	},
	// An unverified key (not verified, unknown or rate-limited): rerun the scan with
	// verification on. When verification was off the command adds --verify and says
	// why first, so the command ends the line with nothing after it (a pasted "#"
	// comment is not a comment in zsh without interactivecomments, nor in cmd.exe).
	func(fs []tokenhound.Finding, o TerminalOptions) (string, bool) {
		for _, f := range fs {
			if f.Status.Class() != tokenhound.ClassUnverified {
				continue
			}
			if o.verificationOff {
				cmd := "tokenhound scan --verify"
				if o.RerunVerify != "" {
					cmd = ascii(o.RerunVerify)
				}
				return verifyOffReason + cmd, true
			}
			if o.Rerun == "" {
				return "tokenhound scan", true
			}
			return ascii(o.Rerun), true
		}
		return "", false
	},
	// Only dead keys: the fix plan of one still in history (purge), else the first.
	func(fs []tokenhound.Finding, _ TerminalOptions) (string, bool) {
		var first *tokenhound.Finding
		for i, f := range fs {
			if f.Status.Class() != tokenhound.ClassDead {
				continue
			}
			for _, l := range f.Locations {
				if l.Kind == tokenhound.LocationCommit {
					return fixCommand(f), true
				}
			}
			if first == nil {
				first = &fs[i]
			}
		}
		if first == nil {
			return "", false
		}
		return fixCommand(*first), true
	},
	// Clean, or everything suppressed: keep it clean.
	func([]tokenhound.Finding, TerminalOptions) (string, bool) { return "tokenhound hook install", true },
}

func fixCommand(f tokenhound.Finding) string { return "tokenhound fix " + ascii(f.ID) }

// verifyOffReason opens the Next line after a scan with verification off; the
// command follows it and ends the line.
const verifyOffReason = "verification was off; to check which keys are live run: "

// nextCommand is the command of the first matching rule over the visible findings.
func nextCommand(r *tokenhound.Report, o TerminalOptions) string {
	o.verificationOff = r.Meta.Verification == tokenhound.VerificationOff
	fs := visibleFindings(r)
	for _, rule := range nextRules {
		if cmd, ok := rule(fs, o); ok {
			return cmd
		}
	}
	return "tokenhound hook install"
}
