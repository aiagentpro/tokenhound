package main

import (
	"fmt"
	"regexp"
	"strings"
)

// Pitch is the README pitch, shown as the h3 under the logo.
const Pitch = "Find the AI keys your coding agents have spread, see which are live and what they cost, and stop them going public."

// Quickstart is the exact list of quickstart commands.
var Quickstart = []string{
	"npx tokenhound",
	"npx tokenhound fix <finding-id>",
	"npx tokenhound hook install --claude-code",
}

// section is one entry of the README order: a heading ("## Quickstart"), a block
// marker name, or a literal the part starts with.
type section struct {
	name    string
	heading string // "## Title" when the entry is a heading
	marker  string // block name when the entry is a generated block
	literal string // text that identifies the part otherwise
}

// Order is the README order (PRD order with "Why not just ask your agent?" as its
// own section after the demo, PR #9). readme-order fails on any missing, extra or
// moved section.
var Order = []section{
	{name: "logo", literal: `<img alt="TokenHound" src="docs/assets/wordmark-light.svg"`},
	{name: "pitch", literal: `<h3 align="center">` + Pitch + `</h3>`},
	{name: "badges", marker: "badges"},
	{name: "works-with", literal: "<b>Works with</b>"},
	{name: "languages", literal: "<b>English</b>"},
	{name: "intro", literal: "Coding agents copy API keys"},
	{name: "demo", marker: "demo"},
	{name: "Why not just ask your agent?", heading: "## Why not just ask your agent?"},
	{name: "Quickstart", heading: "## Quickstart"},
	{name: "Benchmark", heading: "## Benchmark"},
	{name: "benchmark table", marker: "benchmark"},
	{name: "What it scans", heading: "## What it scans"},
	{name: "surfaces table", marker: "surfaces"},
	{name: "providers table", marker: "providers"},
	{name: "How it is different", heading: "### How it is different"},
	{name: "How verification stays safe", heading: "### How verification stays safe"},
	{name: "Install", heading: "## Install"},
	{name: "install matrix", marker: "install-matrix"},
	{name: "GitHub Action", heading: "### GitHub Action"},
	{name: "Hooks", heading: "### Hooks"},
	{name: "What it prevents and what it does not", heading: "#### What it prevents and what it does not"},
	{name: "MCP server and agent skill", heading: "### MCP server and agent skill"},
	{name: "How it works", heading: "## How it works"},
	{name: "how it works diagram", literal: "```mermaid"},
	{name: "Privacy", heading: "### Privacy"},
	{name: "Fix and rotate", heading: "### Fix and rotate"},
	{name: "Contributing", heading: "## Contributing"},
	{name: "add a provider in 10 minutes", literal: "**Add a provider in 10 minutes:**"},
	{name: "Community", heading: "## Community"},
	{name: "Licence", heading: "## Licence"},
	{name: "Star history", heading: "## Star history"},
}

// mdLines returns the lines of a Markdown page with a flag per line: true when the
// line is inside a fenced code block (the fence lines themselves are false).
func mdLines(page string) ([]string, []bool) {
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

var headingRE = regexp.MustCompile(`^(#{1,6})\s+(.*?)\s*#*\s*$`)

// checkOrder is the readme-order test: every section of Order appears once, in
// order, and the page has no other heading.
func checkOrder(page string) []string {
	lines, inFence := mdLines(page)
	var headings []string
	headingLine := map[string]int{}
	for i, l := range lines {
		if !inFence[i] && headingRE.MatchString(l) {
			h := strings.TrimRight(l, " ")
			headings = append(headings, h)
			if _, ok := headingLine[h]; !ok {
				headingLine[h] = i
			}
		}
	}
	var errs []string
	want := map[string]bool{}
	for _, s := range Order {
		if s.heading != "" {
			want[s.heading] = true
		}
	}
	for _, h := range headings {
		if !want[h] {
			errs = append(errs, fmt.Sprintf("unexpected section %q: add it to the README order in tools/readmegen or remove it", h))
		}
	}
	prev, prevName := -1, "the top"
	for _, s := range Order {
		at, msg := position(page, lines, inFence, headingLine, s)
		if msg != "" {
			errs = append(errs, fmt.Sprintf("section %q %s", s.name, msg))
			continue
		}
		if at <= prev {
			errs = append(errs, fmt.Sprintf("section %q is out of order: it must come after %q", s.name, prevName))
			continue
		}
		prev, prevName = at, s.name
	}
	return errs
}

// position returns the byte offset of a section, or a message.
func position(page string, lines []string, inFence []bool, headingLine map[string]int, s section) (int, string) {
	switch {
	case s.heading != "":
		n := 0
		for i, l := range lines {
			if !inFence[i] && strings.TrimRight(l, " ") == s.heading {
				n++
			}
		}
		if n == 0 {
			return 0, "is missing (heading " + s.heading + ")"
		}
		if n > 1 {
			return 0, "appears more than once"
		}
		return offsetOfLine(lines, headingLine[s.heading]), ""
	case s.marker != "":
		m := "<!-- " + s.marker + ":start -->"
		if strings.Count(page, m) != 1 {
			return 0, "is missing or repeated (" + m + ")"
		}
		return strings.Index(page, m), ""
	}
	if strings.Count(page, s.literal) == 0 {
		return 0, "is missing (" + s.literal + ")"
	}
	return strings.Index(page, s.literal), ""
}

func offsetOfLine(lines []string, n int) int {
	off := 0
	for i := 0; i < n; i++ {
		off += len(lines[i]) + 1
	}
	return off
}

// sectionBody returns the text under a heading up to the next heading of the same
// or a higher level (fenced code included).
func sectionBody(page, heading string) (string, bool) {
	lines, inFence := mdLines(page)
	level := strings.Index(heading, " ")
	start := -1
	for i, l := range lines {
		if inFence[i] {
			continue
		}
		if start < 0 {
			if strings.TrimRight(l, " ") == heading {
				start = i + 1
			}
			continue
		}
		if m := headingRE.FindStringSubmatch(l); m != nil && len(m[1]) <= level {
			return strings.Join(lines[start:i], "\n"), true
		}
	}
	if start < 0 {
		return "", false
	}
	return strings.Join(lines[start:], "\n"), true
}

// checkQuickstart: the Quickstart section has one code block holding exactly the
// three quickstart commands (comments after # are allowed).
func checkQuickstart(page string) []string {
	body, ok := sectionBody(page, "## Quickstart")
	if !ok {
		return []string{"the Quickstart section is missing"}
	}
	lines, inFence := mdLines(body)
	var cmds []string
	for i, l := range lines {
		if !inFence[i] {
			continue
		}
		cmd, _, _ := strings.Cut(l, " #")
		if cmd = strings.TrimSpace(cmd); cmd != "" {
			cmds = append(cmds, cmd)
		}
	}
	if strings.Join(cmds, "\n") != strings.Join(Quickstart, "\n") {
		return []string{fmt.Sprintf("the Quickstart must have exactly the commands %s, in this order; it has %q", strings.Join(Quickstart, ", "), cmds)}
	}
	return nil
}

// Prevention claims. The README section "What it prevents and what it does not"
// may only state what docs/hooks/policy.md's section "What the hook prevents and
// what it does not" states, and must state all of its prevents and does-not-see
// items.
const (
	readmeClaimsHeading = "#### What it prevents and what it does not"
	policyClaimsHeading = "## What the hook prevents and what it does not"
	policyFile          = "docs/hooks/policy.md"
)

var (
	mdLinkRE = regexp.MustCompile(`\[([^\]]*)\]\([^)]*\)`)
	spaceRE  = regexp.MustCompile(`\s+`)
)

// claimSubjects are README subjects that read as the policy's "It".
var claimSubjects = []string{"the claude code hook ", "the hook "}

// stmt is one normalized statement of a section; item is true for a list item.
type stmt struct {
	text string
	item bool
}

// statements splits a Markdown section into normalized statements: the sentences of
// list items and paragraphs, links reduced to their text, lowercased, spaces
// collapsed, trailing punctuation dropped.
func statements(body string) []stmt {
	var out []stmt
	var para []string
	item := false
	flush := func() {
		if len(para) > 0 {
			for _, s := range splitSentences(strings.Join(para, " ")) {
				out = append(out, stmt{s, item})
			}
		}
		para, item = nil, false
	}
	lines, inFence := mdLines(body)
	for i, l := range lines {
		t := strings.TrimSpace(l)
		switch {
		case strings.HasPrefix(t, "```") || strings.HasPrefix(t, "~~~"):
			flush()
		case inFence[i]:
			// A fenced line is a statement of its own, so a claim cannot hide in
			// a code block.
			flush()
			if n := normalize(t); n != "" {
				out = append(out, stmt{n, false})
			}
		case t == "":
			flush()
		case strings.HasPrefix(t, "- ") || strings.HasPrefix(t, "* "):
			flush()
			para, item = []string{strings.TrimSpace(t[2:])}, true
		default:
			para = append(para, t)
		}
	}
	flush()
	return out
}

// splitSentences ends a sentence at a period, semicolon or colon followed by a
// space or the end of the text, outside code spans.
func splitSentences(text string) []string {
	var out []string
	start, inCode := 0, false
	for i := 0; i < len(text); i++ {
		c := text[i]
		if c == '`' {
			inCode = !inCode
			continue
		}
		if inCode || (c != '.' && c != ';' && c != ':') || (i+1 < len(text) && text[i+1] != ' ') {
			continue
		}
		if s := normalize(text[start:i]); s != "" {
			out = append(out, s)
		}
		start = i + 1
	}
	if s := normalize(text[start:]); s != "" {
		out = append(out, s)
	}
	return out
}

func normalize(s string) string {
	s = mdLinkRE.ReplaceAllString(s, "$1")
	s = strings.ToLower(spaceRE.ReplaceAllString(strings.TrimSpace(s), " "))
	for _, subj := range claimSubjects {
		if rest, ok := strings.CutPrefix(s, subj); ok {
			s = "it " + rest
		}
	}
	return strings.TrimRight(s, ".;: ")
}

// readmeLinkStatement is the README's pointer to the full policy; it claims nothing.
var readmeLinkStatement = "full policy"

// checkClaims compares the README section with the policy section.
func checkClaims(readme, policy string) []string {
	rBody, ok := sectionBody(readme, readmeClaimsHeading)
	if !ok {
		return []string{"README.md: section " + readmeClaimsHeading + " is missing"}
	}
	pBody, ok := sectionBody(policy, policyClaimsHeading)
	if !ok {
		return []string{policyFile + ": section " + policyClaimsHeading + " is missing"}
	}
	pStmts := statements(pBody)
	inPolicy := map[string]bool{}
	for _, s := range pStmts {
		inPolicy[s.text] = true
	}
	var errs []string
	inReadme := map[string]bool{}
	for _, s := range statements(rBody) {
		inReadme[s.text] = true
		// The pointer to the policy and a bare reference (a path) claim nothing.
		if s.text == readmeLinkStatement || !strings.Contains(s.text, " ") || inPolicy[s.text] {
			continue
		}
		errs = append(errs, fmt.Sprintf("README.md: %q states %q, which %s does not list (section %q)", readmeClaimsHeading[5:], s.text, policyFile, policyClaimsHeading[3:]))
	}
	// Every prevents statement and every does-not-see item of the policy is in the
	// README: the README may not drop a limit.
	for _, s := range pStmts {
		if (s.item || strings.HasPrefix(s.text, "it prevents ") || s.text == "it does not see") && !inReadme[s.text] {
			errs = append(errs, fmt.Sprintf("README.md: %q leaves out the policy statement %q", readmeClaimsHeading[5:], s.text))
		}
	}
	return errs
}

// Hook claims outside the claims section. Every README sentence (paragraph, list
// item, table row or fenced line) that says something blocks or prevents keys must
// say "live and high-confidence keys", the policy's wording, unless it is negated.
const policyKeys = "live and high-confidence keys"

var (
	claimVerbRE = regexp.MustCompile(`(?i)\b(block|blocks|blocked|blocking|prevent|prevents|prevented|preventing)\b`)
	negatedRE   = regexp.MustCompile(`(?i)\b(does not|do not|doesn't|don't|not|never)\s+(block|prevent)`)
)

// unit is a paragraph, list item, table row or fenced line with its first line.
type unit struct {
	line int
	text string
}

func units(page string) []unit {
	lines, inFence := mdLines(page)
	var out []unit
	var cur []string
	start := 0
	flush := func() {
		if len(cur) > 0 {
			out = append(out, unit{start + 1, strings.Join(cur, " ")})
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
			out = append(out, unit{i + 1, t})
		case t == "" || headingRE.MatchString(t):
			flush()
		case strings.HasPrefix(t, "- ") || strings.HasPrefix(t, "* ") || strings.HasPrefix(t, "|"):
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

// sentences splits text at a period followed by a space or the end, outside code
// spans.
func sentences(text string) []string {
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

// checkHookClaims checks every block or prevent claim outside the claims section.
func checkHookClaims(readme string) []string {
	lines := strings.Split(readme, "\n")
	skipFrom, skipTo := -1, -1
	for i, l := range lines {
		if strings.TrimRight(l, " ") == readmeClaimsHeading {
			skipFrom = i
			body, _ := sectionBody(readme, readmeClaimsHeading)
			skipTo = i + strings.Count(body, "\n") + 1
			break
		}
	}
	var errs []string
	for _, u := range units(readme) {
		if u.line-1 >= skipFrom && u.line-1 <= skipTo && skipFrom >= 0 {
			continue
		}
		for _, s := range sentences(u.text) {
			plain := strings.ToLower(strings.ReplaceAll(s, "**", ""))
			if !claimVerbRE.MatchString(plain) || negatedRE.MatchString(plain) || strings.Contains(plain, policyKeys) {
				continue
			}
			errs = append(errs, fmt.Sprintf("README.md:%d: %q claims blocking or prevention without the policy's %q (%s)",
				u.line, strings.TrimSpace(s), policyKeys, policyFile))
		}
	}
	return errs
}
