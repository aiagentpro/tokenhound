#!/bin/sh
# Prints one pinned release-tool version (Story 4.12). Dependabot updates the pin
# files; release.yml, npm-bootstrap.yml and scripts/pypi-e2e.sh read them only here.
#
#   tool-pins.sh npm                    devDependencies.npm of dist/npm/package.json:
#                                       must be an exact X.Y.Z, 11.5.1 or later (trusted
#                                       publishing needs it); needs node
#   tool-pins.sh twine                  the version from the one line `twine==X.Y.Z`,
#   tool-pins.sh check-wheel-contents   `check-wheel-contents==X.Y.Z` or
#   tool-pins.sh cffconvert             `cffconvert==X.Y.Z` of
#                                       dist/pypi/requirements-tools.txt (cffconvert
#                                       validates CITATION.cff in CI, Story 4.14)
#
# In the requirements file CRLF line endings, trailing whitespace, blank lines and
# `#` comment lines are tolerated; any other line naming the tool (another specifier,
# extras, spaces around ==, a second line) fails, as does a missing line.
# $TOOL_PINS_NPM_JSON and $TOOL_PINS_REQUIREMENTS override the files (self-test).
#
# Exit codes: 0 printed, 1 the pin is missing or malformed, 2 usage or node missing.
#
# POSIX sh, so it runs on macOS, Linux and Windows (Git Bash).
set -eu

root=$(cd "$(dirname "$0")/.." && pwd)
npm_json=${TOOL_PINS_NPM_JSON:-$root/dist/npm/package.json}
reqs=${TOOL_PINS_REQUIREMENTS:-$root/dist/pypi/requirements-tools.txt}

usage() {
	echo "usage: tool-pins.sh npm | twine | check-wheel-contents | cffconvert" >&2
	exit 2
}

fail() {
	echo "tool-pins: $1" >&2
	exit 1
}

is_xyz() {
	printf '%s\n' "$1" | grep -Eqx '(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)'
}

[ $# -eq 1 ] || usage

case $1 in
npm)
	command -v node >/dev/null 2>&1 || { echo "tool-pins: node not found; it reads $npm_json" >&2; exit 2; }
	[ -f "$npm_json" ] || fail "$npm_json does not exist"
	if ! v=$(node -e '
		const p = JSON.parse(require("fs").readFileSync(process.argv[1], "utf8"));
		const v = p && p.devDependencies && p.devDependencies.npm;
		if (typeof v !== "string") process.exit(3);
		process.stdout.write(v);
	' "$npm_json" 2>/dev/null); then
		fail "$npm_json has no string devDependencies.npm (or is not valid JSON)"
	fi
	is_xyz "$v" || fail "devDependencies.npm in $npm_json is '$v'; want an exact version X.Y.Z"
	major=${v%%.*}
	rest=${v#*.}
	minor=${rest%%.*}
	patch=${rest#*.}
	if [ "$major" -lt 11 ] || { [ "$major" -eq 11 ] && { [ "$minor" -lt 5 ] || { [ "$minor" -eq 5 ] && [ "$patch" -lt 1 ]; }; }; }; then
		fail "devDependencies.npm in $npm_json is $v; trusted publishing needs npm 11.5.1 or later"
	fi
	printf '%s\n' "$v"
	;;
twine | check-wheel-contents | cffconvert)
	tool=$1
	[ -f "$reqs" ] || fail "$reqs does not exist"
	# Lines naming the tool, CR and trailing whitespace removed, comments and blanks skipped.
	lines=$(tr -d '\r' <"$reqs" | sed 's/[[:space:]]*$//' | awk -v t="$tool" '
		/^[[:space:]]*(#|$)/ { next }
		{ name = tolower($0); sub(/^[[:space:]]+/, "", name); sub(/[^a-z0-9._-].*$/, "", name)
		  if (name == t) print }')
	n=$(printf '%s' "$lines" | awk 'END { print NR }')
	[ -n "$lines" ] || fail "$reqs has no $tool==X.Y.Z line"
	[ "$n" -eq 1 ] || fail "$reqs names $tool on $n lines; want exactly one $tool==X.Y.Z"
	v=${lines#"$tool=="}
	if [ "$v" = "$lines" ] || ! is_xyz "$v"; then
		fail "$reqs has '$lines'; want exactly $tool==X.Y.Z"
	fi
	printf '%s\n' "$v"
	;;
*)
	usage
	;;
esac
