package main

import (
	"bytes"
	"fmt"
	"html"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/goccy/go-yaml"

	"github.com/aiagentpro/tokenhound/internal/registry"
)

// Repository paths of the data files, relative to the repository root.
const (
	badgesFile        = "docs/data/badges.yaml"
	installMatrixFile = "docs/data/install-matrix.yaml"
	demoGIF           = "docs/media/demo.gif"
	demoLog           = "docs/media/demo.txt"
)

// Blocks are the README blocks this tool generates, in README order. The benchmark
// block belongs to tools/benchsync and is never touched here.
var Blocks = []string{"badges", "demo", "surfaces", "providers", "install-matrix"}

// Inputs is everything the blocks are generated from.
type Inputs struct {
	Reg     *registry.Registry
	Badges  []Badge
	Install []Channel
	// Headline is the headline sentence of the recorded demo (from the tape output
	// log); empty when no GIF is recorded yet.
	Headline string
	HasGIF   bool
}

// Badge is one entry of docs/data/badges.yaml.
type Badge struct {
	ID        string  `yaml:"id"`
	Name      string  `yaml:"name"`
	ProjectID *string `yaml:"project_id"`
	Status    string  `yaml:"status"`
	URL       *string `yaml:"url"`
	Link      *string `yaml:"link"`
}

// Channel is one row of docs/data/install-matrix.yaml.
type Channel struct {
	ID       string   `yaml:"id"`
	Name     string   `yaml:"name"`
	Commands []string `yaml:"commands"`
	Join     string   `yaml:"join"`
	Text     string   `yaml:"text"`
	OS       []string `yaml:"os"`
	Arch     []string `yaml:"arch"`
	Scope    string   `yaml:"scope"`
}

// V10Channels are the install channels v1.0 ships (Story 4.16 scope line); the
// matrix must list each of them.
var V10Channels = []string{"npm", "pypi", "homebrew", "scoop", "docker", "go", "github-action", "binaries"}

// fixedBadge is a badge of the fixed row; ext names a badges.yaml entry instead.
type fixedBadge struct {
	alt, src, link, ext string
}

// badgeRow is the README badge row in order. The two OpenSSF badges come from
// docs/data/badges.yaml and are shown only when their status is not pending.
var badgeRow = []fixedBadge{
	{alt: "Release", src: "https://img.shields.io/github/v/release/aiagentpro/tokenhound?sort=semver", link: "https://github.com/aiagentpro/tokenhound/releases/latest"},
	{alt: "CI", src: "https://github.com/aiagentpro/tokenhound/actions/workflows/ci.yml/badge.svg", link: "https://github.com/aiagentpro/tokenhound/actions/workflows/ci.yml"},
	{ext: "openssf-scorecard"},
	{ext: "openssf-best-practices"},
	{alt: "Licence: Apache-2.0", src: "https://img.shields.io/badge/licence-Apache--2.0-blue.svg", link: "LICENSE"},
	{alt: "npm downloads", src: "https://img.shields.io/npm/dm/tokenhound?label=npm", link: "https://www.npmjs.com/package/tokenhound"},
	{alt: "PyPI version", src: "https://img.shields.io/pypi/v/tokenhound?label=PyPI", link: "https://pypi.org/project/tokenhound/"},
	{alt: "Go Reference", src: "https://pkg.go.dev/badge/github.com/aiagentpro/tokenhound/pkg/tokenhound.svg", link: "https://pkg.go.dev/github.com/aiagentpro/tokenhound/pkg/tokenhound"},
	{alt: "Discussions", src: "https://img.shields.io/github/discussions/aiagentpro/tokenhound", link: "https://github.com/aiagentpro/tokenhound/discussions"},
	{alt: "Glama MCP server score", src: "https://glama.ai/mcp/servers/aiagentpro/tokenhound/badges/score.svg", link: "https://glama.ai/mcp/servers/aiagentpro/tokenhound"},
}

// badgeStatuses are the statuses badges.yaml may use; only pending hides a badge.
var badgeStatuses = []string{"pending", "passing", "published"}

// syntheticDemo is the demo block shown until docs/media/demo.gif is recorded.
const syntheticDemo = "```text\n" +
	"$ npx tokenhound\n" +
	"\n" +
	"  2 live keys, $29,227.68 a day at risk, grade F\n" +
	"\n" +
	"  LIVE  OpenAI     sk-pro...TEST (56)   $28,800/day  .env:1\n" +
	"  LIVE  Groq       gsk_m3...TEST (56)   $427.68/day  app.py:2\n" +
	"  DEAD  Anthropic  sk-ant...H-AA (108)           $0  .env:2\n" +
	"\n" +
	"  Why F: In repo app: 2 live keys, $29,227.68 a day at risk, at or over the $500.00 threshold.\n" +
	"  Next:  tokenhound fix th_676a05fa4d1c9bb1\n" +
	"```\n" +
	"<sub>Example output on synthetic test keys. Keys are only ever shown redacted.</sub>\n"

// headlineRE matches the headline sentence of a scan with live keys.
var headlineRE = regexp.MustCompile(`\b\d[\d,]* live keys?, \$[\d,]+(?:\.\d\d)? a day at risk, grade [A-F]\b`)

var (
	idRE    = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)
	osNames = map[string]string{"macos": "macOS", "linux": "Linux", "windows": "Windows"}
	osOrder = []string{"macos", "linux", "windows"}
	archs   = []string{"amd64", "arm64"}
)

// loadInputs reads the data files under root. Messages name the file and field,
// never error text (AD-3).
func loadInputs(root string) (*Inputs, string) {
	reg, _, err := registry.Default()
	if err != nil {
		return nil, "the embedded registry is invalid; run make registry-test"
	}
	in := &Inputs{Reg: reg}
	var msg string
	if in.Badges, msg = loadBadges(filepath.Join(root, badgesFile)); msg != "" {
		return nil, msg
	}
	if in.Install, msg = loadInstall(filepath.Join(root, installMatrixFile)); msg != "" {
		return nil, msg
	}
	if _, err := os.Stat(filepath.Join(root, demoGIF)); err == nil {
		in.HasGIF = true
		data, err := os.ReadFile(filepath.Join(root, demoLog))
		if err != nil {
			return nil, demoGIF + " exists but its tape output log " + demoLog + " cannot be read; record both (docs/media/README-recording.md)"
		}
		if in.Headline, msg = lastHeadline(data); msg != "" {
			return nil, demoLog + ": " + msg
		}
	}
	return in, ""
}

// lastHeadline returns the last headline sentence of the tape output log: the GIF
// ends on it.
func lastHeadline(log []byte) (string, string) {
	all := headlineRE.FindAll(log, -1)
	if len(all) == 0 {
		return "", `no headline sentence "N live keys, $X a day at risk, grade G"; the GIF must end on it`
	}
	return string(all[len(all)-1]), ""
}

func loadBadges(path string) ([]Badge, string) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, "cannot read " + badgesFile
	}
	var doc struct {
		Badges []Badge `yaml:"badges"`
	}
	if yaml.UnmarshalWithOptions(data, &doc, yaml.DisallowUnknownField()) != nil {
		return nil, badgesFile + ": not valid YAML with a badges list of id, name, project_id, status, url, link"
	}
	known := map[string]bool{}
	for _, b := range badgeRow {
		if b.ext != "" {
			known[b.ext] = true
		}
	}
	seen := map[string]bool{}
	for i, b := range doc.Badges {
		where := fmt.Sprintf("%s: badges[%d]", badgesFile, i)
		switch {
		case !known[b.ID]:
			return nil, fmt.Sprintf("%s: id %q has no place in the README badge row (tools/readmegen badgeRow)", where, b.ID)
		case seen[b.ID]:
			return nil, fmt.Sprintf("%s: id %q is listed twice", where, b.ID)
		case b.Name == "":
			return nil, where + ": name is empty"
		case !slices.Contains(badgeStatuses, b.Status):
			return nil, fmt.Sprintf("%s: status %q is not one of %s", where, b.Status, strings.Join(badgeStatuses, ", "))
		case b.Status != "pending" && (b.URL == nil || !strings.HasPrefix(*b.URL, "https://") || b.Link == nil || !strings.HasPrefix(*b.Link, "https://")):
			return nil, fmt.Sprintf("%s: status %s needs an https url and link", where, b.Status)
		}
		seen[b.ID] = true
	}
	return doc.Badges, ""
}

func loadInstall(path string) ([]Channel, string) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, "cannot read " + installMatrixFile
	}
	var doc struct {
		Channels []Channel `yaml:"channels"`
	}
	if yaml.UnmarshalWithOptions(data, &doc, yaml.DisallowUnknownField()) != nil {
		return nil, installMatrixFile + ": not valid YAML with a channels list of id, name, commands, join, text, os, arch, scope"
	}
	seen := map[string]bool{}
	for i, c := range doc.Channels {
		where := fmt.Sprintf("%s: channels[%d]", installMatrixFile, i)
		if msg := checkChannel(c, seen); msg != "" {
			return nil, where + ": " + msg
		}
		seen[c.ID] = true
	}
	for _, id := range V10Channels {
		if !seen[id] {
			return nil, fmt.Sprintf("%s: the v1.0 channel %q is missing", installMatrixFile, id)
		}
	}
	return doc.Channels, ""
}

func checkChannel(c Channel, seen map[string]bool) string {
	switch {
	case !idRE.MatchString(c.ID):
		return fmt.Sprintf("id %q must be lowercase letters, digits and hyphens", c.ID)
	case seen[c.ID]:
		return fmt.Sprintf("id %q is listed twice", c.ID)
	case c.Name == "" || strings.Contains(c.Name, "|"):
		return "name is empty or holds a |"
	case len(c.Commands) == 0 && c.Text == "":
		return "needs commands or text"
	case len(c.Commands) > 0 && c.Text != "":
		return "has both commands and text"
	case strings.Contains(c.Text, "|"):
		return "text holds a |"
	case c.Join != "" && c.Join != "or" && c.Join != "then":
		return fmt.Sprintf("join %q is not or or then", c.Join)
	case c.Scope != "v1.0" && c.Scope != "v1.x":
		return fmt.Sprintf("scope %q is not v1.0 or v1.x", c.Scope)
	case len(c.OS) == 0 || len(c.Arch) == 0:
		return "os and arch must not be empty"
	}
	for _, cmd := range c.Commands {
		if strings.TrimSpace(cmd) == "" || strings.ContainsAny(cmd, "|`\n") {
			return "a command is empty or holds |, a backtick or a newline"
		}
	}
	for _, o := range c.OS {
		if osNames[o] == "" {
			return fmt.Sprintf("os %q is not macos, linux or windows", o)
		}
	}
	for _, a := range c.Arch {
		if !slices.Contains(archs, a) {
			return fmt.Sprintf("arch %q is not amd64 or arm64", a)
		}
	}
	return ""
}

// Render returns the content of each generated block (without its markers).
func Render(in *Inputs) map[string]string {
	return map[string]string{
		"badges":         renderBadges(in.Badges),
		"demo":           renderDemo(in),
		"surfaces":       renderSurfaces(in.Reg),
		"providers":      renderProviders(in.Reg),
		"install-matrix": renderInstall(in.Install),
	}
}

func renderBadges(badges []Badge) string {
	byID := map[string]Badge{}
	for _, b := range badges {
		byID[b.ID] = b
	}
	var b strings.Builder
	b.WriteString("<p align=\"center\">\n")
	for _, f := range badgeRow {
		alt, src, link := f.alt, f.src, f.link
		if f.ext != "" {
			e, ok := byID[f.ext]
			if !ok || e.Status == "pending" {
				continue
			}
			alt, src, link = e.Name, *e.URL, *e.Link
		}
		fmt.Fprintf(&b, "  <a href=\"%s\"><img alt=\"%s\" src=\"%s\"></a>\n", html.EscapeString(link), html.EscapeString(alt), html.EscapeString(src))
	}
	b.WriteString("</p>\n")
	return b.String()
}

func renderDemo(in *Inputs) string {
	if !in.HasGIF {
		return syntheticDemo
	}
	alt := "TokenHound scanning a sandboxed home with npx tokenhound, ending on: " + in.Headline
	return "<p align=\"center\">\n  <img alt=\"" + html.EscapeString(alt) + "\" src=\"" + demoGIF + "\" width=\"800\">\n</p>\n" +
		"<sub>Recorded with disposable keys that were revoked right after recording. Keys are only ever shown redacted.</sub>\n"
}

// renderSurfaces lists the agent surfaces by name, in surface id order, with their
// macOS file patterns (Linux and Windows paths: tokenhound providers --surfaces).
func renderSurfaces(reg *registry.Registry) string {
	var names []string
	paths := map[string][]string{}
	for _, s := range reg.Surfaces() {
		if _, ok := paths[s.Name]; !ok {
			names = append(names, s.Name)
			paths[s.Name] = nil
		}
		for _, p := range s.Paths.MacOS {
			if !slices.Contains(paths[s.Name], p) {
				paths[s.Name] = append(paths[s.Name], p)
			}
		}
	}
	var b strings.Builder
	b.WriteString("| Agent surface | Files read (macOS paths) |\n| --- | --- |\n")
	for _, n := range names {
		cells := make([]string, len(paths[n]))
		for i, p := range paths[n] {
			cells[i] = "`" + p + "`"
		}
		fmt.Fprintf(&b, "| %s | %s |\n", n, strings.Join(cells, ", "))
	}
	b.WriteString("\nmacOS paths shown; Linux and Windows: `tokenhound providers --surfaces` and\n[docs/surfaces.md](docs/surfaces.md).\n")
	return b.String()
}

// renderProviders splits the providers into those with a registry verify block (on
// the provider or any pattern) and those only detected, each sorted by name.
func renderProviders(reg *registry.Registry) string {
	verified, detected := splitProviders(reg)
	return fmt.Sprintf("| Verified live or dead (%d) | Detected (%d) |\n| --- | --- |\n| %s | %s |\n",
		len(verified), len(detected), strings.Join(verified, ", "), strings.Join(detected, ", "))
}

// splitProviders returns the names of the providers that are verified (a registry
// verify block) and those only detected, deprecated ones left out, sorted.
func splitProviders(reg *registry.Registry) (verified, detected []string) {
	for _, p := range reg.Providers() {
		if p.Deprecated {
			continue
		}
		v := p.Verify != nil
		for _, pat := range p.Patterns {
			v = v || pat.Verify != nil
		}
		if v {
			verified = append(verified, p.Name)
		} else {
			detected = append(detected, p.Name)
		}
	}
	byName := func(a, b string) int { return strings.Compare(strings.ToLower(a), strings.ToLower(b)) }
	slices.SortFunc(verified, byName)
	slices.SortFunc(detected, byName)
	return verified, detected
}

func renderInstall(channels []Channel) string {
	var b strings.Builder
	b.WriteString("| Channel | Command | Platforms |\n| --- | --- | --- |\n")
	for _, c := range channels {
		if c.Scope != "v1.0" {
			continue
		}
		cell := c.Text
		if len(c.Commands) > 0 {
			cmds := make([]string, len(c.Commands))
			for i, cmd := range c.Commands {
				cmds[i] = "`" + cmd + "`"
			}
			if c.Join == "then" {
				cell = strings.Join(cmds, " then ")
			} else {
				cell = joinOr(cmds)
			}
		}
		fmt.Fprintf(&b, "| %s | %s | %s |\n", c.Name, cell, platforms(c))
	}
	return b.String()
}

// joinOr renders "a", "a or b", "a, b or c".
func joinOr(s []string) string {
	if len(s) == 1 {
		return s[0]
	}
	return strings.Join(s[:len(s)-1], ", ") + " or " + s[len(s)-1]
}

func platforms(c Channel) string {
	var oses []string
	for _, o := range osOrder {
		if slices.Contains(c.OS, o) {
			oses = append(oses, osNames[o])
		}
	}
	var as []string
	for _, a := range archs {
		if slices.Contains(c.Arch, a) {
			as = append(as, a)
		}
	}
	return joinAnd(oses) + "; " + joinAnd(as)
}

func joinAnd(s []string) string {
	if len(s) == 1 {
		return s[0]
	}
	return strings.Join(s[:len(s)-1], ", ") + " and " + s[len(s)-1]
}

// block returns the content between <!-- name:start --> and <!-- name:end -->, or a
// message when the markers are missing, repeated, out of order or not on their own
// lines.
func block(page []byte, name string) (start, end int, msg string) {
	sm, em := "<!-- "+name+":start -->", "<!-- "+name+":end -->"
	if bytes.Count(page, []byte(sm)) != 1 || bytes.Count(page, []byte(em)) != 1 {
		return 0, 0, fmt.Sprintf("needs exactly one %s and one %s", sm, em)
	}
	i := bytes.Index(page, []byte(sm)) + len(sm)
	j := bytes.Index(page, []byte(em))
	if j < i {
		return 0, 0, fmt.Sprintf("%s comes before %s", em, sm)
	}
	lineStart := i - len(sm)
	if (lineStart > 0 && page[lineStart-1] != '\n') || !bytes.HasPrefix(page[i:], []byte("\n")) || page[j-1] != '\n' ||
		(j+len(em) < len(page) && page[j+len(em)] != '\n') {
		return 0, 0, "the " + name + " markers must each be on their own line"
	}
	return i + 1, j, ""
}

// replaceBlocks swaps every generated block of page. It returns the new page and
// the names of the blocks that changed.
func replaceBlocks(page []byte, blocks map[string]string) ([]byte, []string, string) {
	out := page
	var changed []string
	for _, name := range Blocks {
		i, j, msg := block(out, name)
		if msg != "" {
			return nil, nil, msg
		}
		if string(out[i:j]) == blocks[name] {
			continue
		}
		changed = append(changed, name)
		next := make([]byte, 0, len(out)+len(blocks[name]))
		next = append(next, out[:i]...)
		next = append(next, blocks[name]...)
		next = append(next, out[j:]...)
		out = next
	}
	return out, changed, ""
}
