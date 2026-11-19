package main

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/aiagentpro/tokenhound/tools/mdcheck"
)

// BiasStatement is the benchmark's by-construction bias, stated by every launch file
// that cites benchmark results (the README benchmark block says the same).
const BiasStatement = "The corpus is generated from TokenHound's own registry patterns, which favours TokenHound's recall"

// ShowHNTitle is the exact Show HN title.
const ShowHNTitle = "TokenHound: find leaked AI keys in your repos and in the files your coding agents write"

// Drafts are the post drafts under docs/launch/posts/ (without .md); each has a
// template docs/launch/templates/posts/<name>.md.tmpl.
var Drafts = []string{
	"show-hn", "x-thread", "linkedin", "devto",
	"email-tldr-sec", "email-tldr-ai", "email-latent-space", "email-changelog",
	"pr-awesome-security", "pr-awesome-devsecops", "pr-awesome-claude-code", "pr-mcp-server-lists",
}

// Rules of the unsourced-number check. A literal number in launch prose must come
// from a placeholder. Excepted by rule: fenced code, code spans, HTML comments, URLs
// and link targets, ISO dates (YYYY-MM-DD), versions (v1.2 or 1.2.3), list
// numbering and digits inside an identifier (a letter or underscore before them, or
// a letter and a hyphen, as in sha256, x86 or Apache-2.0).
var (
	codeSpanRE    = regexp.MustCompile("`[^`]*`")
	linkTargetRE  = regexp.MustCompile(`\]\([^)]*\)`)
	autolinkRE    = regexp.MustCompile(`<https?://[^>]*>`)
	urlRE         = regexp.MustCompile(`https?://[^\s)>\]]+`)
	attrRE        = regexp.MustCompile(`\b(?:src|href)="[^"]*"`)
	isoDateRE     = regexp.MustCompile(`\b[0-9]{4}-[0-9]{2}-[0-9]{2}\b`)
	versionRE     = regexp.MustCompile(`\bv[0-9]+(?:\.[0-9]+)*\b|\b[0-9]+\.[0-9]+\.[0-9]+\b`)
	listNumberRE  = regexp.MustCompile(`^\s*[0-9]+[.)]\s`)
	numberRE      = regexp.MustCompile(`[0-9][0-9,.]*%?`)
	htmlCommentRE = regexp.MustCompile(`<!--.*?-->`)
)

// unsourcedNumbers reports every literal number of text that no rule excepts, as
// "file:line: ...". For a template, pass the text with its placeholders removed.
func unsourcedNumbers(file, text string) []string {
	lines, inFence := mdcheck.Lines(text)
	var errs []string
	inComment := false
	for i, l := range lines {
		if inFence[i] {
			continue
		}
		if inComment {
			end := strings.Index(l, "-->")
			if end < 0 {
				continue
			}
			l, inComment = l[end+3:], false
		}
		l = htmlCommentRE.ReplaceAllString(l, "")
		if start := strings.Index(l, "<!--"); start >= 0 {
			l, inComment = l[:start], true
		}
		t := strings.TrimSpace(l)
		if strings.HasPrefix(t, "```") || strings.HasPrefix(t, "~~~") {
			continue
		}
		for _, re := range []*regexp.Regexp{codeSpanRE, linkTargetRE, autolinkRE, urlRE, attrRE, isoDateRE, versionRE} {
			l = re.ReplaceAllString(l, " ")
		}
		l = listNumberRE.ReplaceAllString(l, " ")
		for _, m := range numberRE.FindAllStringIndex(l, -1) {
			if m[0] > 0 && (isIdent(l[m[0]-1]) || (l[m[0]-1] == '-' && m[0] > 1 && isIdent(l[m[0]-2]))) {
				// Part of an identifier: sha256, x86, Apache-2.0, SHA-256.
				continue
			}
			num := strings.TrimRight(l[m[0]:m[1]], ".,")
			errs = append(errs, fmt.Sprintf("%s:%d: number %q is not produced by a placeholder; take it from %s with {{bench...}} (or the registry, card or video namespaces) or rephrase",
				file, i+1, num, resultsFile))
		}
	}
	return errs
}

func isIdent(c byte) bool {
	return c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

// claimInCodeRE: a percentage, a dollar amount or a multiplier ("3x"), which reads
// as a claim even inside code.
var claimInCodeRE = regexp.MustCompile(`\$[0-9][0-9,.]*|[0-9][0-9,.]*%|\b[0-9][0-9,.]*x\b`)

// codeNumbers checks the code spans and fenced lines of a post or the write-up for
// percentages, dollar amounts and multipliers that no placeholder produced: the
// unsourced-number rules except code, but a claim does not hide in a code span.
func codeNumbers(file, text string) []string {
	lines, inFence := mdcheck.Lines(text)
	var errs []string
	for i, l := range lines {
		code := []string{l}
		if !inFence[i] {
			code = codeSpanRE.FindAllString(l, -1)
		}
		for _, c := range code {
			for _, m := range claimInCodeRE.FindAllString(c, -1) {
				errs = append(errs, fmt.Sprintf("%s:%d: number %q in code is not produced by a placeholder; a percentage, dollar amount or multiplier must come from %s",
					file, i+1, strings.TrimRight(m, ".,"), resultsFile))
			}
		}
	}
	return errs
}

// stripPlaceholders removes every placeholder, so only typed text is checked.
func stripPlaceholders(tmpl string) string {
	return placeholderRE.ReplaceAllString(tmpl, "")
}

// Overclaims: absolute claims no launch file may make, whatever the policy says.
var (
	overclaimRE = regexp.MustCompile(`(?i)\b(stop|stops|stopped|block|blocks|blocked|prevent|prevents|prevented|catch|catches|caught|find|finds|found|protect|protects|protected|deny|denies|denied)\s+(?:[a-z]+\s+from\s+)?(every|all|any)\s+(?:[a-z0-9-]+\s+)?(leak|leaks|key|keys|secret|secrets)\b` +
		`|(?i)\bnever\s+leak|\bleak[- ]?proof\b|\bzero\s+leaks\b|\bevery\s+(agent\s+)?leak\s+(is\s+)?(stopped|blocked|prevented)`)
	// negationRE: a negation that directly governs the claim verb ("does not stop
	// every leak"); a negation elsewhere in the sentence does not count.
	negationRE = regexp.MustCompile(`(?i)\b(not|never|cannot|can't|doesn't|don't)\s+$`)
	// policyTitles are the names of the policy section; quoting one claims nothing.
	policyTitles = []string{"What the hook prevents and what it does not", "What it prevents and what it does not"}
	// hookMessageRE is the hook's own block message, quoted in a fenced block (the
	// form docs/hooks/policy.md documents); it is output, not a claim.
	hookMessageRE = regexp.MustCompile(`^Blocked: this (Bash command|file write|file edit|MCP call) contains `)
)

// claimsCheck runs the README hook-claims check (mdcheck.HookClaims: block and
// prevent claims must say the policy's "live and high-confidence keys") and the
// overclaim check over a launch file.
func claimsCheck(file, text string) []string {
	for _, t := range policyTitles {
		text = strings.ReplaceAll(text, t, "the policy section")
	}
	lines, inFence := mdcheck.Lines(text)
	errs := mdcheck.HookClaimsWith(mdcheck.LaunchClaimVerbRE, file, text, func(line int) bool {
		return inFence[line-1] && hookMessageRE.MatchString(strings.TrimSpace(lines[line-1]))
	})
	for _, u := range mdcheck.Units(text) {
		for _, s := range mdcheck.Sentences(u.Text) {
			plain := strings.ReplaceAll(s, "**", "")
			for _, m := range overclaimRE.FindAllStringIndex(plain, -1) {
				if negationRE.MatchString(plain[:m[0]]) {
					continue
				}
				errs = append(errs, fmt.Sprintf("%s:%d: %q overclaims; no launch file may claim TokenHound stops every leak (%s, %q)",
					file, u.Line, strings.TrimSpace(s), mdcheck.PolicyFile, "What the hook prevents and what it does not"))
			}
		}
	}
	return errs
}

// asciiCheck: launch text is printable ASCII (no em or en dash, ellipsis or emoji).
func asciiCheck(file string, data []byte) []string {
	var errs []string
	line := 1
	for _, c := range data {
		switch {
		case c == '\n':
			line++
		case c == '\t' || c == '\r':
		case c < 0x20 || c > 0x7e:
			errs = append(errs, fmt.Sprintf("%s:%d: non-ASCII or control byte 0x%02x; launch text is plain ASCII (no em or en dash, ellipsis or emoji)", file, line, c))
			return errs
		}
	}
	return errs
}

var (
	reInventRE  = regexp.MustCompile(`(?i)\bre:?\s?invent\b`)
	monthDayRE  = regexp.MustCompile(`(?i)\b(january|february|march|april|may|june|july|august|september|october|november|december|jan|feb|mar|apr|jun|jul|aug|sep|sept|oct|nov|dec)\.?\s+[0-9]{1,2}\b`)
	metadataRE  = regexp.MustCompile(`^\*\*[A-Za-z][A-Za-z ,()-]*:\*\*`)
	bulletRE    = regexp.MustCompile(`^(?:[-*]|[0-9]+[.)])\s+`)
	numericLead = regexp.MustCompile(`^[$]?[0-9]`)
)

// eventCheck: no launch file names AWS re:Invent; a post template holds no literal
// date (the maintainer dates posts at posting time; run dates come from
// placeholders).
func eventCheck(file, text string, post bool) []string {
	var errs []string
	for i, l := range strings.Split(text, "\n") {
		if reInventRE.MatchString(l) {
			errs = append(errs, fmt.Sprintf("%s:%d: names re:Invent; launch files name no event or launch date", file, i+1))
		}
		if post && (isoDateRE.MatchString(l) || monthDayRE.MatchString(l)) {
			errs = append(errs, fmt.Sprintf("%s:%d: a literal date; the maintainer dates posts at posting time (run dates come from {{bench.run_date}})", file, i+1))
		}
	}
	return errs
}

// leadUnit returns the first prose unit of a post template: after front matter,
// headings, HTML comments, metadata lines (**Title:** ...) and images, with a list
// marker removed.
func leadUnit(tmpl string) (mdcheck.Unit, bool) {
	body := tmpl
	if strings.HasPrefix(body, "---\n") {
		if end := strings.Index(body[4:], "\n---\n"); end >= 0 {
			// Keep the line count: blank out the front matter.
			fm := body[:4+end+5]
			body = strings.Repeat("\n", strings.Count(fm, "\n")) + body[len(fm):]
		}
	}
	for _, u := range mdcheck.Units(body) {
		t := strings.TrimSpace(u.Text)
		if strings.HasPrefix(t, "<!--") || metadataRE.MatchString(t) || strings.HasPrefix(t, "![") {
			continue
		}
		u.Text = bulletRE.ReplaceAllString(t, "")
		return u, true
	}
	return mdcheck.Unit{}, false
}

// headlineCheck: a post leads with the headline-sentence style, numbers first: its
// first prose unit starts with a placeholder that renders a number.
func headlineCheck(file, tmpl string, v *Values) []string {
	u, ok := leadUnit(tmpl)
	if !ok {
		return []string{file + ": no body; a draft leads with a numbers-first headline sentence"}
	}
	loc := placeholderRE.FindStringSubmatchIndex(u.Text)
	if loc == nil || loc[0] != 0 {
		return []string{fmt.Sprintf("%s:%d: the draft must lead with a number from a placeholder (headline-sentence style, numbers first)", file, u.Line)}
	}
	m := placeholderRE.FindStringSubmatch(u.Text)
	val, ok := v.lookup(m[1])
	out, msg := format(val, m[2])
	if !ok || msg != "" || !numericLead.MatchString(out) {
		return []string{fmt.Sprintf("%s:%d: the lead placeholder {{%s}} does not render a number", file, u.Line, m[1])}
	}
	return nil
}

func normalizeProse(s string) string {
	s = strings.ReplaceAll(s, "*", "")
	return strings.ToLower(strings.Join(strings.Fields(s), " "))
}

// BiasShort is the short form of BiasStatement, for posts with a length limit (a
// tweet).
const BiasShort = "corpus built from TokenHound's own patterns, which favours its recall"

// biasCheck: a template that cites benchmark results states the by-construction
// bias in the unit (paragraph, list item) of its first bench placeholder or the
// unit right after it.
func biasCheck(file, tmpl string) []string {
	units := mdcheck.Units(tmpl)
	for i, u := range units {
		if !strings.Contains(u.Text, "{{bench.") && !strings.Contains(u.Text, "{{ bench.") {
			continue
		}
		for _, w := range units[i:min(i+2, len(units))] {
			t := normalizeProse(w.Text)
			if strings.Contains(t, normalizeProse(BiasStatement)) || strings.Contains(t, normalizeProse(BiasShort)) {
				return nil
			}
		}
		return []string{fmt.Sprintf("%s:%d: cites benchmark results but does not state the benchmark's bias in the same paragraph or the next one: %q",
			file, u.Line, BiasStatement)}
	}
	return nil
}

// cardCheck: a post carries the share card and its alt text.
func cardCheck(file, tmpl string) []string {
	var errs []string
	if !strings.Contains(tmpl, "{{card.alt}}") {
		errs = append(errs, file+": the share card alt text {{card.alt}} is missing")
	}
	if !strings.Contains(tmpl, "share-card.png") {
		errs = append(errs, file+": the share card image share-card.png is not referenced")
	}
	return errs
}

// titleCheck: the Show HN draft has the exact title.
func titleCheck(file, tmpl string) []string {
	for _, l := range strings.Split(tmpl, "\n") {
		if strings.TrimSpace(l) == "**Title:** "+ShowHNTitle {
			return nil
		}
	}
	return []string{fmt.Sprintf("%s: the title line must be exactly **Title:** %s", file, ShowHNTitle)}
}
