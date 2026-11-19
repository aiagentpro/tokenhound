// Command linkcheck checks the relative links and #anchors of Markdown files offline:
// every relative link must name a file or directory that exists, and every anchor
// into a Markdown file must match one of its headings (GitHub's slug rules,
// including the -1, -2 suffixes of repeated headings) or an explicit
// <a name> or id. External URLs (any scheme, or //host) are out of scope.
//
// Links are read from inline links and images, reference definitions and the href,
// src and srcset attributes of HTML, outside fenced code blocks and code spans.
//
// Usage:
//
//	go run ./tools/linkcheck              every tracked Markdown file except testdata
//	go run ./tools/linkcheck FILE.md ...  the named files
//
// Exit codes: 0 every link resolves, 1 a broken link or anchor (each printed as
// "file:line: ..."), 2 usage error or an unreadable file.
package main

import (
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

func main() {
	os.Exit(run(os.Args[1:], ".", os.Stdout, os.Stderr))
}

func run(args []string, root string, stdout, stderr io.Writer) int {
	files := args
	if len(files) == 0 {
		var err error
		if files, err = trackedMarkdown(root); err != nil {
			_, _ = fmt.Fprintln(stderr, "linkcheck: cannot list tracked files with git; pass the files to check")
			return 2
		}
	}
	c := &checker{root: root, anchors: map[string]map[string]bool{}}
	var broken []string
	for _, f := range files {
		f = filepath.ToSlash(f)
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(f)))
		if err != nil {
			_, _ = fmt.Fprintf(stderr, "linkcheck: cannot read %s\n", f)
			return 2
		}
		broken = append(broken, c.check(f, string(data))...)
	}
	for _, b := range broken {
		_, _ = fmt.Fprintln(stdout, b)
	}
	if len(broken) > 0 {
		_, _ = fmt.Fprintf(stdout, "linkcheck: %d broken links in %d files\n", len(broken), len(files))
		return 1
	}
	_, _ = fmt.Fprintf(stdout, "linkcheck: every relative link and anchor in %d files resolves\n", len(files))
	return 0
}

// trackedMarkdown lists the tracked .md files, leaving out test fixtures.
func trackedMarkdown(root string) ([]string, error) {
	cmd := exec.Command("git", "ls-files", "-z", "--", "*.md")
	cmd.Dir = root
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	var files []string
	for _, f := range strings.Split(string(out), "\x00") {
		if f != "" && !strings.Contains("/"+f, "/testdata/") {
			files = append(files, f)
		}
	}
	return files, nil
}

type checker struct {
	root    string
	anchors map[string]map[string]bool // file -> anchors, cached
}

var (
	inlineRE  = regexp.MustCompile(`\]\(\s*(<[^>]*>|[^)\s]+)(?:\s+(?:"[^"]*"|'[^']*'))?\s*\)`)
	refDefRE  = regexp.MustCompile(`^\s{0,3}\[[^\]]+\]:\s*(<[^>]*>|\S+)`)
	attrRE    = regexp.MustCompile(`\b(?:href|src)\s*=\s*"([^"]*)"`)
	srcsetRE  = regexp.MustCompile(`\bsrcset\s*=\s*"([^"]*)"`)
	schemeRE  = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]*:`)
	headingRE = regexp.MustCompile(`^\s{0,3}(#{1,6})\s+(.*?)\s*#*\s*$`)
	nameRE    = regexp.MustCompile(`<a\s[^>]*\b(?:name|id)\s*=\s*"([^"]+)"`)
)

// links returns each link target of a Markdown page with its 1-based line.
func links(page string) []struct {
	line   int
	target string
} {
	var out []struct {
		line   int
		target string
	}
	fence := ""
	for i, l := range strings.Split(page, "\n") {
		t := strings.TrimSpace(l)
		if fence == "" && (strings.HasPrefix(t, "```") || strings.HasPrefix(t, "~~~")) {
			fence = t[:3]
			continue
		}
		if fence != "" {
			if strings.HasPrefix(t, fence) {
				fence = ""
			}
			continue
		}
		l = stripCode(l)
		add := func(s string) {
			s = strings.TrimSuffix(strings.TrimPrefix(s, "<"), ">")
			out = append(out, struct {
				line   int
				target string
			}{i + 1, s})
		}
		for _, m := range inlineRE.FindAllStringSubmatch(l, -1) {
			add(m[1])
		}
		if m := refDefRE.FindStringSubmatch(l); m != nil {
			add(m[1])
		}
		for _, m := range attrRE.FindAllStringSubmatch(l, -1) {
			add(m[1])
		}
		for _, m := range srcsetRE.FindAllStringSubmatch(l, -1) {
			for _, part := range strings.Split(m[1], ",") {
				if f := strings.Fields(part); len(f) > 0 {
					add(f[0])
				}
			}
		}
	}
	return out
}

// stripCode removes the code spans of a line: a run of n backticks up to the next
// run of exactly n backticks. An unmatched run is kept as text.
func stripCode(l string) string {
	var b strings.Builder
	for i := 0; i < len(l); {
		if l[i] != '`' {
			b.WriteByte(l[i])
			i++
			continue
		}
		n := 0
		for i+n < len(l) && l[i+n] == '`' {
			n++
		}
		closeAt := -1
		for j := i + n; j < len(l); {
			if l[j] != '`' {
				j++
				continue
			}
			m := 0
			for j+m < len(l) && l[j+m] == '`' {
				m++
			}
			if m == n {
				closeAt = j
				break
			}
			j += m
		}
		if closeAt < 0 {
			b.WriteString(l[i : i+n])
			i += n
			continue
		}
		i = closeAt + n
	}
	return b.String()
}

// check returns the broken links of one file.
func (c *checker) check(file, page string) []string {
	var broken []string
	for _, l := range links(page) {
		if msg := c.resolve(file, page, l.target); msg != "" {
			broken = append(broken, fmt.Sprintf("%s:%d: %s", file, l.line, msg))
		}
	}
	return broken
}

func (c *checker) resolve(file, page, target string) string {
	if target == "" {
		return "empty link target"
	}
	if schemeRE.MatchString(target) || strings.HasPrefix(target, "//") {
		return ""
	}
	p, frag, _ := strings.Cut(target, "#")
	if q := strings.IndexByte(p, '?'); q >= 0 {
		p = p[:q]
	}
	dec, err := url.PathUnescape(p)
	if err != nil {
		return fmt.Sprintf("link %q is not a valid path", target)
	}
	dest := file
	if dec != "" {
		if strings.HasPrefix(dec, "/") {
			dest = path.Clean(strings.TrimPrefix(dec, "/"))
		} else {
			dest = path.Clean(path.Join(path.Dir(file), dec))
		}
		if dest == ".." || strings.HasPrefix(dest, "../") {
			return fmt.Sprintf("link %q leaves the repository", target)
		}
		if _, err := os.Stat(filepath.Join(c.root, filepath.FromSlash(dest))); err != nil {
			return fmt.Sprintf("link %q: %s does not exist", target, dest)
		}
	}
	if frag == "" || !strings.HasSuffix(strings.ToLower(dest), ".md") {
		return ""
	}
	anchors, ok := c.anchors[dest]
	if !ok {
		text := page
		if dest != file {
			data, err := os.ReadFile(filepath.Join(c.root, filepath.FromSlash(dest)))
			if err != nil {
				return fmt.Sprintf("link %q: cannot read %s", target, dest)
			}
			text = string(data)
		}
		anchors = Anchors(text)
		c.anchors[dest] = anchors
	}
	f, err := url.PathUnescape(frag)
	if err != nil {
		f = frag
	}
	if !anchors[strings.ToLower(f)] {
		return fmt.Sprintf("link %q: %s has no heading or anchor #%s", target, dest, frag)
	}
	return ""
}

// Anchors returns the anchors of a Markdown page: GitHub heading slugs (a repeated
// slug gets -1, -2, ...) and explicit <a name> and id attributes, lowercased.
func Anchors(page string) map[string]bool {
	out := map[string]bool{}
	count := map[string]int{}
	fence := ""
	for _, l := range strings.Split(page, "\n") {
		t := strings.TrimSpace(l)
		if fence == "" && (strings.HasPrefix(t, "```") || strings.HasPrefix(t, "~~~")) {
			fence = t[:3]
			continue
		}
		if fence != "" {
			if strings.HasPrefix(t, fence) {
				fence = ""
			}
			continue
		}
		for _, m := range nameRE.FindAllStringSubmatch(l, -1) {
			out[strings.ToLower(m[1])] = true
		}
		m := headingRE.FindStringSubmatch(l)
		if m == nil {
			continue
		}
		s := Slug(m[2])
		if n := count[s]; n > 0 {
			out[fmt.Sprintf("%s-%d", s, n)] = true
		} else {
			out[s] = true
		}
		count[s]++
	}
	return out
}

var (
	mdLinkRE = regexp.MustCompile(`!?\[([^\]]*)\]\([^)]*\)`)
	tagRE    = regexp.MustCompile(`<[^>]+>`)
)

// Slug is GitHub's heading anchor: the heading's text (links reduced to their text,
// HTML tags, backticks and emphasis markers dropped), lowercased, every character
// that is not a letter, digit, mark, space, hyphen or underscore removed, and each
// space turned into a hyphen.
func Slug(heading string) string {
	// HTML tags are dropped outside code spans only: `<id>` is text.
	parts := strings.Split(heading, "`")
	for i := 0; i < len(parts); i += 2 {
		parts[i] = tagRE.ReplaceAllString(mdLinkRE.ReplaceAllString(parts[i], "$1"), "")
		parts[i] = strings.ReplaceAll(parts[i], "*", "")
	}
	s := strings.Join(parts, "")
	s = strings.ToLower(strings.TrimSpace(s))
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == ' ':
			b.WriteByte('-')
		case r == '-' || r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.Is(unicode.M, r):
			b.WriteRune(r)
		}
	}
	return b.String()
}

// sortedKeys is used by tests.
func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}
