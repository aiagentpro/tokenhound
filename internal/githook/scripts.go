package githook

import (
	"slices"
	"strings"
)

// Marker is the exact second line of every hook script TokenHound writes. v2 hooks
// fail closed when tokenhound is not found.
const Marker = "# tokenhound-managed v2"

// legacyMarkers are the second lines of hooks earlier releases wrote: still
// TokenHound's (install rewrites them, uninstall removes them), but outdated. v1
// let the commit or push through when tokenhound was not on PATH.
var legacyMarkers = []string{"# tokenhound-managed v1"}

// MissingEnv and MissingAllow are the opt-out of the fail-closed hook: with
// TOKENHOUND_HOOK_MISSING=allow a hook whose tokenhound is not on PATH lets the commit
// or push through with a warning instead of blocking it.
const (
	MissingEnv   = "TOKENHOUND_HOOK_MISSING"
	MissingAllow = "allow"
)

// InstallURL is where the blocked-hook message sends the user to install TokenHound.
const InstallURL = "https://github.com/aiagentpro/tokenhound#install"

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

// Script returns the hook script of t without a recorded program (see ScriptFor).
func Script(t Target) []byte { return ScriptFor(t, "") }

// ScriptFor returns the hook script of t: POSIX sh, LF line endings, Marker on its
// second line, and no timestamp or version, so a reinstall compares bytes. program,
// when set, is the absolute path of the tokenhound that installed the hook: the hook
// runs it when tokenhound is not on PATH (a GUI git client often has a short PATH).
// Without either it fails closed, unless TOKENHOUND_HOOK_MISSING=allow.
func ScriptFor(t Target, program string) []byte {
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
	// tokenhound on PATH first, then the binary that installed the hook; without
	// either the commit or push stops, unless TOKENHOUND_HOOK_MISSING=allow lets it
	// through with a warning.
	w("tokenhound=tokenhound",
		"if ! command -v tokenhound >/dev/null 2>&1; then")
	indent := "	"
	if program != "" {
		w("	# The tokenhound that ran hook install, for a PATH without it.",
			"	tokenhound="+shSingleQuote(program),
			`	if [ ! -f "$tokenhound" ] || [ ! -x "$tokenhound" ]; then`)
		indent = "		"
	}
	w(indent+`if [ "${`+MissingEnv+`:-}" = `+MissingAllow+` ]; then`,
		indent+"	echo 'Warning: tokenhound not found on PATH: "+string(t)+" scan skipped ("+MissingEnv+"="+MissingAllow+").' >&2",
		indent+"	exit 0",
		indent+"fi",
		indent+"echo 'tokenhound not found on PATH: "+t.event()+" blocked, no "+string(t)+" scan ran.' >&2",
		indent+"echo 'Install TokenHound ("+InstallURL+"), or skip the hook once with git "+t.event()+" --no-verify.' >&2",
		indent+"exit 1")
	if program != "" {
		w("	fi")
	}
	w("fi")
	args := strings.TrimPrefix(t.Command(), "tokenhound ")
	if t == PrePush {
		w(`printf '%s' "$input" | "$tokenhound" ` + args)
	} else {
		w(`exec "$tokenhound" ` + args)
	}
	return []byte(b.String())
}

// shSingleQuote quotes s for sh: inside single quotes, with each ' written as '\”.
func shSingleQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// managed reports whether data is a hook script TokenHound wrote (any version of
// it): its second line is Marker or a legacy marker.
func managed(data []byte) bool {
	_, rest, ok := strings.Cut(string(data), "\n")
	if !ok {
		return false
	}
	second, _, _ := strings.Cut(rest, "\n")
	second = strings.TrimSuffix(second, "\r")
	return second == Marker || slices.Contains(legacyMarkers, second)
}

// currentVersion reports whether data, a managed hook, carries the current Marker.
func currentVersion(data []byte) bool {
	_, rest, _ := strings.Cut(string(data), "\n")
	second, _, _ := strings.Cut(rest, "\n")
	return strings.TrimSuffix(second, "\r") == Marker
}
