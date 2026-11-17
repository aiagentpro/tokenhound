package cli

import (
	"io"
	"strconv"
	"strings"

	"github.com/aiagentpro/tokenhound/report"
)

// termOpts decides the terminal summary options for the writer w (nil for a file):
// plain style with --plain or GITHUB_ACTIONS=true; colour only on a TTY with neither
// NO_COLOR, TERM=dumb, --no-color nor plain style; the width from COLUMNS on a TTY
// (80 otherwise or when unset). The reporter itself reads no environment.
func (a *app) termOpts(w io.Writer) report.TerminalOptions {
	o := report.TerminalOptions{
		Width:      report.DefaultWidth,
		All:        a.scan.all,
		Quiet:      a.flags.quiet,
		Plain:      a.flags.plain || a.githubActions(),
		NotScanned: a.notScanned,
		NewOnly:    a.opts.FailOn.NewOnly,
	}
	if w == nil || a.deps.isTTY == nil || !a.deps.isTTY(w) {
		return o
	}
	if v, ok := a.deps.lookupEnv("COLUMNS"); ok {
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && n > 0 {
			o.Width = n
		}
	}
	noColorEnv, _ := a.deps.lookupEnv("NO_COLOR")
	term, _ := a.deps.lookupEnv("TERM")
	o.Color = !a.flags.noColor && !o.Plain && noColorEnv == "" && term != "dumb"
	return o
}

// githubActions reports whether the run is a GitHub Actions job: GITHUB_ACTIONS is
// exactly "true".
func (a *app) githubActions() bool {
	if a.deps.lookupEnv == nil {
		return false
	}
	v, ok := a.deps.lookupEnv("GITHUB_ACTIONS")
	return ok && v == "true"
}

// progressLine is the single updating "scanning..." line on stderr.
type progressLine struct {
	w     io.Writer
	width int
}

// newProgress returns the progress line when stderr is a TTY, CI is not "true" and
// --quiet is not set; otherwise nil. It never writes to stdout.
func (a *app) newProgress() *progressLine {
	if a.flags.quiet || a.deps.scanProgress == nil || a.deps.isTTY == nil || !a.deps.isTTY(a.stderr) {
		return nil
	}
	if v, _ := a.deps.lookupEnv("CI"); isCI(v) {
		return nil
	}
	return &progressLine{w: a.stderr}
}

// isCI reports whether a CI value means a CI run: any non-empty value other than
// "false" or "0", ignoring case.
func isCI(v string) bool {
	v = strings.ToLower(strings.TrimSpace(v))
	return v != "" && v != "false" && v != "0"
}

// update rewrites the line with the counts so far.
func (p *progressLine) update(files, commits int) {
	line := "scanning... " + count(files, "file", "files") + ", " + count(commits, "commit", "commits")
	pad := ""
	if len(line) < p.width {
		pad = strings.Repeat(" ", p.width-len(line))
	}
	p.width = max(p.width, len(line))
	_, _ = io.WriteString(p.w, "\r"+line+pad) // stderr write errors cannot be reported
}

// clear erases the line, if one was written.
func (p *progressLine) clear() {
	if p.width == 0 {
		return
	}
	_, _ = io.WriteString(p.w, "\r"+strings.Repeat(" ", p.width)+"\r")
}

// count is "1 file" or "2,301 files".
func count(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return thousands(n) + " " + many
}

// thousands formats n with comma separators, for example 2,301.
func thousands(n int) string {
	s := strconv.Itoa(max(n, 0))
	var b strings.Builder
	for i, c := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(c)
	}
	return b.String()
}
