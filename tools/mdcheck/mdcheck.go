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

// GitHooksFile documents what the git hooks fail on: fail_on, by default a live key.
const GitHooksFile = "docs/hooks/git.md"

// The blocking claim is an allowlist: only the Claude Code hook blocks live and
// high-confidence keys. git hooks, the GitHub Action and other CI fail on
// fail_on (live keys by default), so a claim that gives them PolicyKeys, or a
// block or prevent verb at all, is an overclaim.
var (
	// gitRE names a git hook, a commit or push, a pull request, a hook manager or
	// CI (matched on lowercased text).
	gitRE = regexp.MustCompile(`\b(git|commits?|committed|committing|push|pushes|pushed|pre-commit|pre-push|pull requests?|prs?|husky|lefthook|github actions?|ci)\b`)
	// actionRE is the GitHub Action by its short name, "the Action" (case
	// sensitive, so "the action" in plain prose is not a mechanism).
	actionRE = regexp.MustCompile(`\bActions?\b`)
	// claudeRE names Claude Code (lowercased text).
	claudeRE = regexp.MustCompile(`\bclaude[ -]code\b`)
	// genericHooksRE is "hooks" with no mechanism named: a generic claim.
	genericHooksRE = regexp.MustCompile(`\bhooks\b`)
	codeSpanRE     = regexp.MustCompile("`[^`]*`")
)

const (
	mechNone = iota
	mechClaude
	mechGit
)

// mechanism returns what a clause names: git (a git hook, commit, push, pull
// request, hook manager, the Action or CI) wins over Claude Code.
func mechanism(c string) int {
	l := strings.ToLower(c)
	switch {
	case gitRE.MatchString(l) || actionRE.MatchString(c):
		return mechGit
	case claudeRE.MatchString(l):
		return mechClaude
	}
	return mechNone
}

// clauses splits a sentence at semicolons, and at ", and " when the part after it
// names a mechanism of its own (so "blocks X, and keeps Y" stays one claim).
func clauses(sentence string) []string {
	var out []string
	for _, part := range strings.Split(sentence, ";") {
		pieces := strings.Split(part, ", and ")
		cur := pieces[0]
		for _, p := range pieces[1:] {
			if mechanism(p) != mechNone {
				out = append(out, cur)
				cur = p
			} else {
				cur += ", and " + p
			}
		}
		out = append(out, cur)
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

// HookClaims checks every clause of page (paragraphs, list items, table cells and
// fenced lines, split into sentences, then at semicolons and at ", and" before
// another mechanism) that says something blocks or prevents keys, unless it is
// negated. Code spans are left out before matching. Such a clause must say
// PolicyKeys and name the Claude Code hook: the subject itself, or for a pronoun
// or "the hook" the last mechanism named before it in the same paragraph or table
// row (a table cell without one takes the row's). Generic "hooks", git hooks,
// commits, pushes, pull requests, husky, lefthook, the GitHub Action and CI fail
// it: they fail on fail_on, live keys by default. skip reports 1-based lines to
// leave out (for example a section that restates the policy and is checked
// against it); nil skips nothing. Messages are "file:line: ...".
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
		text := strings.ReplaceAll(codeSpanRE.ReplaceAllString(u.Text, ""), "**", "")
		cells := []string{text}
		rowMech := mechNone
		if strings.HasPrefix(strings.TrimSpace(text), "|") {
			cells = nil
			for _, c := range strings.Split(text, "|") {
				if c = strings.TrimSpace(c); c != "" && strings.Trim(c, "-: ") != "" {
					cells = append(cells, c)
					if m := mechanism(c); rowMech == mechNone {
						rowMech = m
					}
				}
			}
		}
		last := mechNone
		for _, cell := range cells {
			for _, s := range Sentences(cell) {
				for _, c := range clauses(s) {
					own := mechanism(c)
					m := own
					if m == mechNone {
						m = last
						if m == mechNone {
							m = rowMech
						}
					} else {
						last = own
					}
					plain := strings.ToLower(c)
					if !verbs.MatchString(plain) || negatedRE.MatchString(plain) {
						continue
					}
					quoted := strings.TrimSpace(c)
					switch {
					case m == mechGit:
						if strings.Contains(plain, PolicyKeys) {
							errs = append(errs, fmt.Sprintf("%s:%d: %q gives git hooks or the GitHub Action the Claude Code hook's %q; they fail on fail_on, live keys by default (%s, %s)",
								file, u.Line, quoted, PolicyKeys, PolicyFile, GitHooksFile))
						} else {
							errs = append(errs, fmt.Sprintf("%s:%d: %q claims blocking or prevention for git hooks, the GitHub Action or CI; they fail on fail_on, live keys by default: say fail or fails (%s)",
								file, u.Line, quoted, GitHooksFile))
						}
					case !strings.Contains(plain, PolicyKeys):
						errs = append(errs, fmt.Sprintf("%s:%d: %q claims blocking or prevention without the policy's %q (%s)",
							file, u.Line, quoted, PolicyKeys, PolicyFile))
					case own == mechNone && genericHooksRE.MatchString(plain):
						errs = append(errs, fmt.Sprintf("%s:%d: %q gives generic hooks the policy's %q; name the Claude Code hook (%s)",
							file, u.Line, quoted, PolicyKeys, PolicyFile))
					case m != mechClaude:
						errs = append(errs, fmt.Sprintf("%s:%d: %q says %q without naming the Claude Code hook, the only hook that blocks them (%s)",
							file, u.Line, quoted, PolicyKeys, PolicyFile))
					}
				}
			}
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
