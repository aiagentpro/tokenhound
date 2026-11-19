// Package mdcheck holds the Markdown checks that tools/readmegen (the README) and
// tools/launchrender (the launch files under docs/launch/) share: line and fence
// splitting, the hook-claims check against docs/hooks/policy.md wording, and the
// AD-3 leak check. Messages name a file, a line and a detector, never key text.
package mdcheck

import (
	"bytes"
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/aiagentpro/tokenhound/pkg/tokenhound"
)

// PolicyFile is the hook policy every prevention claim must stay within.
const PolicyFile = "docs/hooks/policy.md"

// PolicyKeys is the policy's wording of what the hook blocks. A sentence that says
// something blocks or prevents keys must say it, unless it is negated.
const PolicyKeys = "live and high-confidence keys"

// HeadingRE matches an ATX heading line.
var HeadingRE = regexp.MustCompile(`^(#{1,6})\s+(.*?)\s*#*\s*$`)

// Lines returns the lines of a Markdown page with a flag per line: true when the
// line is inside a fenced code block (the fence lines themselves are false).
func Lines(page string) ([]string, []bool) {
	lines := strings.Split(page, "\n")
	inFence := make([]bool, len(lines))
	fence := ""
	for i, l := range lines {
		t := strings.TrimSpace(l)
		switch {
		case fence == "" && (strings.HasPrefix(t, "```") || strings.HasPrefix(t, "~~~")):
			fence = t[:3]
		case fence != "" && strings.HasPrefix(t, fence):
			fence = ""
		case fence != "":
			inFence[i] = true
		}
	}
	return lines, inFence
}

// Unit is a paragraph, list item, table row or fenced line with its first line
// (1-based).
type Unit struct {
	Line int
	Text string
}

// Units splits a page into paragraphs, list items (bulleted or numbered), table rows
// and fenced lines. Headings and blank lines end a unit.
func Units(page string) []Unit {
	lines, inFence := Lines(page)
	var out []Unit
	var cur []string
	start := 0
	flush := func() {
		if len(cur) > 0 {
			out = append(out, Unit{start + 1, strings.Join(cur, " ")})
		}
		cur = nil
	}
	for i, l := range lines {
		t := strings.TrimSpace(l)
		switch {
		case strings.HasPrefix(t, "```") || strings.HasPrefix(t, "~~~"):
			flush()
		case inFence[i]:
			flush()
			out = append(out, Unit{i + 1, t})
		case t == "" || HeadingRE.MatchString(t):
			flush()
		case strings.HasPrefix(t, "- ") || strings.HasPrefix(t, "* ") || strings.HasPrefix(t, "|") || orderedRE.MatchString(t):
			flush()
			cur, start = []string{t}, i
		default:
			if len(cur) == 0 {
				start = i
			}
			cur = append(cur, t)
			if strings.HasPrefix(cur[0], "|") {
				flush()
			}
		}
	}
	flush()
	return out
}

var orderedRE = regexp.MustCompile(`^\d+[.)] `)

// Sentences splits text at a period followed by a space or the end, outside code
// spans.
func Sentences(text string) []string {
	var out []string
	start, inCode := 0, false
	for i := 0; i < len(text); i++ {
		switch {
		case text[i] == '`':
			inCode = !inCode
		case !inCode && text[i] == '.' && (i+1 == len(text) || text[i+1] == ' '):
			out = append(out, text[start:i+1])
			start = i + 1
		}
	}
	if strings.TrimSpace(text[start:]) != "" {
		out = append(out, text[start:])
	}
	return out
}

var (
	claimVerbRE = regexp.MustCompile(`(?i)\b(block|blocks|blocked|blocking|prevent|prevents|prevented|preventing)\b`)
	negatedRE   = regexp.MustCompile(`(?i)\b(does not|do not|doesn't|don't|not|never)\s+(block|prevent|stop|deny|protect)`)
)

// LaunchClaimVerbRE is the wider verb set of launch copy (tools/launchrender): the
// README's block and prevent plus stop, deny and protect. The README keeps the
// narrower set, since its pitch says the tool helps "stop them going public".
var LaunchClaimVerbRE = regexp.MustCompile(`(?i)\b(block|blocks|blocked|blocking|prevent|prevents|prevented|preventing|stop|stops|deny|denies|protect|protects)\b`)

// HookClaims checks every sentence of page (paragraphs, list items, table rows and
// fenced lines) that says something blocks or prevents keys: it must say
// PolicyKeys, unless it is negated. skip reports 1-based lines to leave out (for
// example a section that restates the policy and is checked against it); nil skips
// nothing. Messages are "file:line: ...".
func HookClaims(file, page string, skip func(line int) bool) []string {
	return HookClaimsWith(claimVerbRE, file, page, skip)
}

// HookClaimsWith is HookClaims with another set of claim verbs.
func HookClaimsWith(verbs *regexp.Regexp, file, page string, skip func(line int) bool) []string {
	var errs []string
	for _, u := range Units(page) {
		if skip != nil && skip(u.Line) {
			continue
		}
		for _, s := range Sentences(u.Text) {
			plain := strings.ToLower(strings.ReplaceAll(s, "**", ""))
			if !verbs.MatchString(plain) || negatedRE.MatchString(plain) || strings.Contains(plain, PolicyKeys) {
				continue
			}
			errs = append(errs, fmt.Sprintf("%s:%d: %q claims blocking or prevention without the policy's %q (%s)",
				file, u.Line, strings.TrimSpace(s), PolicyKeys, PolicyFile))
		}
	}
	return errs
}

// Leaks is the AD-3 leak check: it scans each file with the embedded registry,
// verification off, test keys and inline allow markers included, and reports every
// key-shaped match by file, line and detector, never by its text. Only redacted
// forms such as "sk-pro...a1b2 (51)" may appear, and the registry patterns never
// match those. Messages are sorted.
func Leaks(files map[string][]byte) []string {
	names := make([]string, 0, len(files))
	for n := range files {
		names = append(names, n)
	}
	slices.Sort(names)
	var errs []string
	for _, n := range names {
		res, err := tokenhound.Scan(context.Background(), tokenhound.Options{
			Sources:         []tokenhound.Source{tokenhound.Reader(n, bytes.NewReader(files[n]))},
			IncludeTestKeys: true,
			NoInlineAllow:   true,
			Deterministic:   true,
			Verify:          tokenhound.VerifyOptions{Disabled: true},
		})
		if err != nil {
			errs = append(errs, n+": leak check: the scan could not start")
			continue
		}
		for f := range res.Findings {
			for _, loc := range f.Locations {
				errs = append(errs, fmt.Sprintf("%s:%d: key-shaped string (%s); only the redacted form may appear", n, loc.Line, f.Detector))
			}
		}
	}
	slices.Sort(errs)
	return errs
}
