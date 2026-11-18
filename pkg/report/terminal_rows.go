package report

import (
	"sort"
	"strconv"
	"strings"

	tokenhound "github.com/aiagentpro/tokenhound/pkg/tokenhound"
)

// palette adds the DESIGN.md 16-colour mapping when on.
type palette struct{ on bool }

const ansiReset = "\x1b[0m"

func (p palette) wrap(code, s string) string {
	if !p.on || s == "" {
		return s
	}
	return "\x1b[" + code + "m" + s + ansiReset
}

// status colours a status word: live red, dead bright black, unknown yellow,
// rate-limited magenta, not-verified dim.
func (p palette) status(s tokenhound.Status, word string) string {
	switch s {
	case tokenhound.StatusLive:
		return p.wrap("31", word)
	case tokenhound.StatusDead:
		return p.wrap("90", word)
	case tokenhound.StatusUnknown:
		return p.wrap("33", word)
	case tokenhound.StatusRateLimited:
		return p.wrap("35", word)
	case tokenhound.StatusNotVerified:
		return p.wrap("2", word)
	}
	return word
}

// grade colours a grade letter: A and B green, C yellow, D yellow bold, F red bold.
func (p palette) grade(g tokenhound.Grade) string {
	l := ascii(string(g))
	switch g {
	case tokenhound.GradeA, tokenhound.GradeB:
		return p.wrap("32", l)
	case tokenhound.GradeC:
		return p.wrap("33", l)
	case tokenhound.GradeD:
		return p.wrap("33;1", l)
	case tokenhound.GradeF:
		return p.wrap("31;1", l)
	}
	return l
}

// row is one finding row; every string is ASCII.
type row struct {
	status            tokenhound.Status
	word              string
	provider, key     string
	dollars, location string
}

// visibleFindings are the non-suppressed findings in Report order.
func visibleFindings(r *tokenhound.Report) []tokenhound.Finding {
	out := make([]tokenhound.Finding, 0, len(r.Findings))
	for _, f := range r.Findings {
		if !f.Suppressed {
			out = append(out, f)
		}
	}
	return out
}

func buildRows(r *tokenhound.Report, fs []tokenhound.Finding) []row {
	out := make([]row, 0, len(fs))
	for _, f := range fs {
		out = append(out, row{
			status: f.Status, word: statusWord(f.Status),
			provider: cut(providerName(r, f.Provider), providerWidth),
			key:      ascii(f.Redacted), dollars: dollarsCell(f), location: firstLocation(f),
		})
	}
	return out
}

// dollarsCell is $2,880/day for live, $0 for dead and potential $95/day for the rest.
func dollarsCell(f tokenhound.Finding) string {
	switch f.Status.Class() {
	case tokenhound.ClassLive:
		return usd(cents(f.DollarsAtRiskPerDay)) + "/day"
	case tokenhound.ClassDead:
		return "$0"
	}
	if f.PotentialDollarsAtRiskPerDay != nil {
		return "potential " + usd(cents(f.PotentialDollarsAtRiskPerDay)) + "/day"
	}
	return "-"
}

// tableRows pads status, provider and key to their widest cell and right-aligns the
// dollars; the location is last and unpadded. The key is never cut.
func tableRows(rows []row, c palette) []string {
	var sw, pw, kw, dw int
	for _, x := range rows {
		sw, pw, kw, dw = max(sw, len(x.word)), max(pw, len(x.provider)), max(kw, len(x.key)), max(dw, len(x.dollars))
	}
	out := make([]string, 0, len(rows))
	for _, x := range rows {
		out = append(out, c.status(x.status, x.word)+spaces(sw-len(x.word))+"  "+
			pad(x.provider, pw)+"  "+pad(x.key, kw)+"  "+spaces(dw-len(x.dollars))+x.dollars+"  "+x.location)
	}
	return out
}

// stacked is the plain and narrow form of a row.
func (x row) stacked(c palette) []string {
	return []string{
		"status: " + c.status(x.status, x.word),
		"provider: " + x.provider,
		"key: " + x.key,
		"dollars: " + x.dollars,
		"location: " + x.location,
	}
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
	s := locationText(f.Locations[0])
	if n := len(f.Locations) - 1; n > 0 {
		s += " +" + thousands(n) + " more"
	}
	return s
}

// locationText is "path:line" of l ("stdin" for standard input), ASCII only.
func locationText(l tokenhound.Location) string {
	s := ascii(l.Path)
	if l.Kind == tokenhound.LocationStdin && l.Path == "-" {
		s = "stdin"
	}
	if l.Line > 0 {
		s += ":" + strconv.Itoa(l.Line)
	}
	return s
}

// codeSurfaceFail is the agent surface parse warning (not exported by the public
// package); it counts as a skipped file.
const codeSurfaceFail = "surface_parse_failed"

// skippedCodes are the warnings of files that were not scanned. notebook_parse_failed
// is not one of them: that notebook was scanned as plain text, so it is counted with
// the other warnings.
var skippedCodes = map[string]bool{
	tokenhound.CodeFileUnreadable: true, tokenhound.CodeFileTooLarge: true,
	tokenhound.CodeReadFailed: true, codeSurfaceFail: true,
}

// warnTally counts the warnings that have their own wording. git_not_found
// (tokenhound.CodeGitNotFound) is a scan root walked without git, so .gitignore was
// not applied; it gets its own note.
type warnTally struct {
	timeouts, gitMissing, skipped, other int
}

func newWarnTally(r *tokenhound.Report) warnTally {
	var w warnTally
	for _, x := range r.Warnings {
		switch {
		case x.Code == tokenhound.CodeTimeout:
			w.timeouts++
		case x.Code == tokenhound.CodeGitNotFound:
			w.gitMissing++
		case skippedCodes[x.Code]:
			w.skipped++
		default:
			w.other++
		}
	}
	return w
}

// notes are the footer lines after the rows: rate limits, suppressed findings,
// baselined findings under --new-only and source problems.
func notes(r *tokenhound.Report, t tally, w warnTally, newOnly bool) []string {
	var out []string
	byProvider := map[string]int{}
	for _, f := range r.Findings {
		if !f.Suppressed && f.Status == tokenhound.StatusRateLimited {
			byProvider[providerName(r, f.Provider)]++
		}
	}
	names := make([]string, 0, len(byProvider))
	for n := range byProvider {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		out = append(out, plural(byProvider[n], "key", "keys")+" rate-limited by "+n+"; rerun later.")
	}
	if t.suppressed > 0 {
		out = append(out, thousands(t.suppressed)+" suppressed (see --format json)")
	}
	if newOnly && t.baselined > 0 {
		out = append(out, plural(t.baselined, "baselined finding", "baselined findings")+" not counted for failure (--new-only)")
	}
	if w.gitMissing > 0 {
		out = append(out, "git not found: .gitignore not applied")
	}
	if w.skipped > 0 {
		out = append(out, plural(w.skipped, "file", "files")+" skipped, see warnings")
	}
	if w.other > 0 {
		out = append(out, plural(w.other, "warning", "warnings")+"; see --format json.")
	}
	return out
}

func cut(s string, w int) string {
	if len(s) <= w {
		return s
	}
	return s[:w]
}

func spaces(n int) string {
	if n <= 0 {
		return ""
	}
	return strings.Repeat(" ", n)
}

func pad(s string, w int) string { return s + spaces(w-len(s)) }

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return thousands(n) + " " + many
}

func pluralWord(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}
