// Command changelogrelease keeps the hand-written CHANGELOG.md in step with releases.
//
//	cut <version> <date>   renames "## [Unreleased]" to "## [<version>] - <date>" and
//	                       adds a fresh, empty "## [Unreleased]" above it. It fails if
//	                       the Unreleased section is empty or the version already has
//	                       a section. An "[Unreleased]: <url>" link definition is
//	                       turned into a compare link and a "[<version>]" link added.
//	notes <version>        prints the body of that version's section and fails if the
//	                       section is missing or empty.
//
// With -repo, notes prints the full GitHub Release notes (Story 4.19): the CHANGELOG
// section, then "Benchmark" (the -benchmark file: the table `benchsync -notes` renders
// from docs/benchmark/results.json), "Verify this release" (the cosign verify-blob,
// sha256 and container image commands for -repo's release workflow identity),
// "Install" (the -install file: the table `readmegen -install-table` renders from
// docs/data/install-matrix.yaml) and the registry contributor credits (the -credits
// file from tools/releasecredits, appended when not empty). A missing or empty
// -benchmark or -install file, or an unreadable -credits file, fails with exit 1 and
// prints nothing, so the release job stops before it publishes notes.
//
// Both commands take -file to point at a changelog other than ./CHANGELOG.md.
//
// Usage: go run ./tools/changelogrelease cut [-file CHANGELOG.md] 1.2.3 2026-11-17
//
//	go run ./tools/changelogrelease notes [-file CHANGELOG.md] 1.2.3
//	go run ./tools/changelogrelease notes -repo owner/name -benchmark bench.md \
//	    -install install.md -credits credits.md 1.2.3
//
// Exit codes: 0 done, 1 the changelog (or a release notes input) is not in a state the
// command accepts, 2 usage error or the file cannot be read or written.
package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
	"time"
)

const unreleased = "Unreleased"

var (
	semver     = regexp.MustCompile(`^\d+\.\d+\.\d+(-[0-9A-Za-z.-]+)?$`)
	heading    = regexp.MustCompile(`^## \[([^\]]+)\]`)
	linkDef    = regexp.MustCompile(`^\[([^\]]+)\]:\s*(\S+)\s*$`)
	githubRepo = regexp.MustCompile(`^(https://github\.com/[^/\s]+/[^/\s]+)/`)
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		usage(stderr)
		return 2
	}
	cmd := args[0]
	fs := flag.NewFlagSet("changelogrelease "+cmd, flag.ContinueOnError)
	fs.SetOutput(stderr)
	file := fs.String("file", "CHANGELOG.md", "changelog to read and rewrite")
	var rel releaseInputs
	if cmd == "notes" {
		fs.StringVar(&rel.repo, "repo", "", "owner/name: print the full release notes for this repository")
		fs.StringVar(&rel.benchmark, "benchmark", "", "benchmark section (benchsync -notes output); needs -repo")
		fs.StringVar(&rel.install, "install", "", "install matrix table (readmegen -install-table output); needs -repo")
		fs.StringVar(&rel.credits, "credits", "", "registry contributor credits (releasecredits output); needs -repo")
	}
	if err := fs.Parse(args[1:]); err != nil {
		return 2
	}
	rest := fs.Args()
	switch {
	case cmd == "cut" && len(rest) == 2:
		return runCut(*file, rest[0], rest[1], stdout, stderr)
	case cmd == "notes" && len(rest) == 1 && rel.repo != "":
		return runRelease(*file, rest[0], rel, stdout, stderr)
	case cmd == "notes" && len(rest) == 1 && rel == releaseInputs{}:
		return runNotes(*file, rest[0], stdout, stderr)
	}
	usage(stderr)
	return 2
}

func usage(w io.Writer) {
	_, _ = fmt.Fprintln(w, "usage: changelogrelease cut [-file CHANGELOG.md] <version> <YYYY-MM-DD>")
	_, _ = fmt.Fprintln(w, "       changelogrelease notes [-file CHANGELOG.md] <version>")
	_, _ = fmt.Fprintln(w, "       changelogrelease notes [-file CHANGELOG.md] -repo <owner/name> -benchmark <file> -install <file> -credits <file> <version>")
}

func runCut(file, version, date string, stdout, stderr io.Writer) int {
	if !semver.MatchString(version) {
		_, _ = fmt.Fprintf(stderr, "changelogrelease: version %q is not X.Y.Z\n", version)
		return 2
	}
	if _, err := time.Parse(time.DateOnly, date); err != nil {
		_, _ = fmt.Fprintf(stderr, "changelogrelease: date %q is not YYYY-MM-DD\n", date)
		return 2
	}
	data, err := os.ReadFile(file)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "changelogrelease: cannot read %s\n", file)
		return 2
	}
	out, reason := cut(string(data), version, date)
	if reason != "" {
		_, _ = fmt.Fprintf(stderr, "changelogrelease: %s: %s\n", file, reason)
		return 1
	}
	if err := os.WriteFile(file, []byte(out), 0o644); err != nil { //nolint:gosec // CHANGELOG.md is a public, tracked file
		_, _ = fmt.Fprintf(stderr, "changelogrelease: cannot write %s\n", file)
		return 2
	}
	_, _ = fmt.Fprintf(stdout, "changelogrelease: %s cut as %s - %s\n", file, version, date)
	return 0
}

func runNotes(file, version string, stdout, stderr io.Writer) int {
	data, err := os.ReadFile(file)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "changelogrelease: cannot read %s\n", file)
		return 2
	}
	body, reason := notes(string(data), version)
	if reason != "" {
		_, _ = fmt.Fprintf(stderr, "changelogrelease: %s: %s\n", file, reason)
		return 1
	}
	_, _ = fmt.Fprint(stdout, body)
	return 0
}

// section is a "## [name]" heading and the lines up to the next heading or the
// trailing block of link definitions.
type section struct {
	name       string
	start, end int // line index of the heading; end is exclusive
}

// sections returns every "## [name]" section of lines, in order.
func sections(lines []string) []section {
	var out []section
	for i, l := range lines {
		if m := heading.FindStringSubmatch(l); m != nil {
			if n := len(out); n > 0 {
				out[n-1].end = i
			}
			out = append(out, section{name: m[1], start: i, end: len(lines)})
		}
	}
	if n := len(out); n > 0 {
		last := &out[n-1]
		for i := last.start + 1; i < last.end; i++ {
			if linkDef.MatchString(lines[i]) {
				last.end = i
				break
			}
		}
	}
	return out
}

// hasEntries reports whether a section body holds anything but blank lines and
// "###" subheadings.
func hasEntries(body []string) bool {
	for _, l := range body {
		t := strings.TrimSpace(l)
		if t != "" && !strings.HasPrefix(t, "### ") {
			return true
		}
	}
	return false
}

// cut returns the rewritten changelog, or a non-empty reason why it refuses.
func cut(text, version, date string) (string, string) {
	lines := strings.Split(text, "\n")
	secs := sections(lines)
	var unrel *section
	var prev string
	for i := range secs {
		s := &secs[i]
		if s.name == version {
			return "", fmt.Sprintf("version %s already has a section", version)
		}
		if s.name == unreleased && unrel == nil {
			unrel = s
			continue
		}
		if unrel != nil && prev == "" && semver.MatchString(s.name) {
			prev = s.name
		}
	}
	if unrel == nil {
		return "", fmt.Sprintf("no \"## [%s]\" section", unreleased)
	}
	if !hasEntries(lines[unrel.start+1 : unrel.end]) {
		return "", fmt.Sprintf("the %s section is empty; nothing to release", unreleased)
	}

	var out []string
	out = append(out, lines[:unrel.start]...)
	out = append(out, "## ["+unreleased+"]", "", fmt.Sprintf("## [%s] - %s", version, date))
	out = append(out, lines[unrel.start+1:]...)
	return strings.Join(relink(out, version, prev), "\n"), ""
}

// relink points an "[Unreleased]: <github url>" definition at the compare view from
// the new tag and adds a definition for the new version just below it.
func relink(lines []string, version, prev string) []string {
	for i, l := range lines {
		m := linkDef.FindStringSubmatch(l)
		if m == nil || m[1] != unreleased {
			continue
		}
		repo := githubRepo.FindStringSubmatch(m[2])
		if repo == nil {
			return lines
		}
		base := repo[1]
		verLink := fmt.Sprintf("[%s]: %s/releases/tag/v%s", version, base, version)
		if prev != "" {
			verLink = fmt.Sprintf("[%s]: %s/compare/v%s...v%s", version, base, prev, version)
		}
		out := append([]string{}, lines[:i]...)
		out = append(out, fmt.Sprintf("[%s]: %s/compare/v%s...HEAD", unreleased, base, version), verLink)
		return append(out, lines[i+1:]...)
	}
	return lines
}

// notes returns the body of a version's section, or a non-empty reason why not.
func notes(text, version string) (string, string) {
	lines := strings.Split(text, "\n")
	for _, s := range sections(lines) {
		if s.name != version {
			continue
		}
		body := lines[s.start+1 : s.end]
		if !hasEntries(body) {
			return "", fmt.Sprintf("the %s section is empty", version)
		}
		return strings.TrimSpace(strings.Join(body, "\n")) + "\n", ""
	}
	return "", fmt.Sprintf("no \"## [%s]\" section", version)
}
