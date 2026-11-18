package githook

import (
	"strings"
)

// Marker is the exact second line of every hook script TokenHound writes.
const Marker = "# tokenhound-managed v1"

// ChainedSuffix is appended to a hook's name when an existing hook is chained.
const ChainedSuffix = ".tokenhound-chained"

// Target is a git hook TokenHound installs.
type Target string

// The targets.
const (
	PreCommit Target = "pre-commit"
	PrePush   Target = "pre-push"
)

// Targets lists every target in install order.
var Targets = []Target{PreCommit, PrePush}

// Flag is the command-line flag that selects t ("--pre-commit").
func (t Target) Flag() string { return "--" + string(t) }

// Command is the TokenHound command the hook runs.
func (t Target) Command() string {
	if t == PrePush {
		return "tokenhound scan --pre-push"
	}
	return "tokenhound scan --staged"
}

// event names what the hook runs before ("commit", "push").
func (t Target) event() string {
	if t == PrePush {
		return "push"
	}
	return "commit"
}

// Script returns the hook script of t: POSIX sh, LF line endings, Marker on its
// second line, and no timestamp, path or version, so a reinstall compares bytes.
func Script(t Target) []byte {
	var b strings.Builder
	w := func(lines ...string) {
		for _, l := range lines {
			b.WriteString(l)
			b.WriteByte('\n')
		}
	}
	w("#!/bin/sh",
		Marker,
		"# TokenHound "+string(t)+" hook. Remove it with: tokenhound hook uninstall "+t.Flag(),
		"# An existing hook moved to "+string(t)+ChainedSuffix+" runs first, with the same arguments.",
		`chained="$0`+ChainedSuffix+`"`)
	if t == PrePush {
		w("# git writes the pushed refs to stdin once: keep them for both hooks.",
			"input=$(cat; echo x)",
			"input=${input%x}",
			`if [ -f "$chained" ] && [ -x "$chained" ]; then`,
			`	printf '%s' "$input" | "$chained" "$@" || exit $?`,
			"fi")
	} else {
		w(`if [ -f "$chained" ] && [ -x "$chained" ]; then`,
			`	"$chained" "$@" || exit $?`,
			"fi")
	}
	w("if ! command -v tokenhound >/dev/null 2>&1; then",
		"	echo 'tokenhound not found on PATH: "+string(t)+" scan skipped' >&2",
		"	exit 0",
		"fi")
	if t == PrePush {
		w(`printf '%s' "$input" | ` + t.Command())
	} else {
		w("exec " + t.Command())
	}
	return []byte(b.String())
}

// managed reports whether data is a hook script TokenHound wrote (any version of
// it): its second line is Marker.
func managed(data []byte) bool {
	_, rest, ok := strings.Cut(string(data), "\n")
	if !ok {
		return false
	}
	second, _, _ := strings.Cut(rest, "\n")
	return strings.TrimSuffix(second, "\r") == Marker
}
