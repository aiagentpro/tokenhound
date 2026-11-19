#!/bin/sh
# Self-test for scripts/tool-pins.sh: the real pin files parse, and malformed,
# missing, duplicate or too-old pins fail. Needs node for the npm cases.
#
# POSIX sh, so it runs on macOS, Linux and Windows (Git Bash).
set -eu

root=$(cd "$(dirname "$0")/.." && pwd)
script="$root/scripts/tool-pins.sh"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

if ! command -v node >/dev/null 2>&1; then
	echo "tool-pins-selftest: node not found; the npm pin is read with node" >&2
	exit 2
fi

fail=0
# expect <name> <want exit> <want stdout, or output substring when exit is not 0> <args...>
expect() {
	name=$1
	want=$2
	needle=$3
	shift 3
	set +e
	sh "$script" "$@" >"$tmp/out" 2>"$tmp/err"
	got=$?
	set -e
	if [ "$got" -ne "$want" ]; then
		echo "tool-pins-selftest: $name: exit $got, want $want" >&2
		cat "$tmp/out" "$tmp/err" >&2
		fail=1
		return
	fi
	if [ "$want" -eq 0 ]; then
		if [ "$(cat "$tmp/out")" != "$needle" ]; then
			echo "tool-pins-selftest: $name: printed '$(cat "$tmp/out")', want '$needle'" >&2
			fail=1
		fi
	elif ! grep -qF -- "$needle" "$tmp/err"; then
		echo "tool-pins-selftest: $name: stderr lacks '$needle'" >&2
		cat "$tmp/err" >&2
		fail=1
	fi
}

# The real files parse to exact versions.
for tool in npm twine check-wheel-contents cffconvert; do
	set +e
	v=$(sh "$script" "$tool")
	code=$?
	set -e
	if [ "$code" -ne 0 ] || ! printf '%s\n' "$v" | grep -Eqx '[0-9]+\.[0-9]+\.[0-9]+'; then
		echo "tool-pins-selftest: real pin for $tool: exit $code, printed '$v'" >&2
		fail=1
	fi
done

npm_case() {
	printf '%s\n' "$2" >"$tmp/package.json"
	name=$1
	shift 2
	TOOL_PINS_NPM_JSON="$tmp/package.json"
	export TOOL_PINS_NPM_JSON
	expect "npm: $name" "$@" npm
	unset TOOL_PINS_NPM_JSON
}
npm_case "exact" '{"devDependencies":{"npm":"11.21.2"}}' 0 11.21.2
npm_case "minimum" '{"devDependencies":{"npm":"11.5.1"}}' 0 11.5.1
npm_case "next major" '{"devDependencies":{"npm":"12.0.0"}}' 0 12.0.0
npm_case "too old patch" '{"devDependencies":{"npm":"11.5.0"}}' 1 "trusted publishing needs npm 11.5.1 or later"
npm_case "too old minor" '{"devDependencies":{"npm":"11.4.9"}}' 1 "11.5.1 or later"
npm_case "too old major" '{"devDependencies":{"npm":"10.99.99"}}' 1 "11.5.1 or later"
npm_case "range" '{"devDependencies":{"npm":"^11.21.2"}}' 1 "want an exact version X.Y.Z"
npm_case "prerelease" '{"devDependencies":{"npm":"11.21.2-pre"}}' 1 "want an exact version X.Y.Z"
npm_case "missing" '{"devDependencies":{}}' 1 "no string devDependencies.npm"
npm_case "not a string" '{"devDependencies":{"npm":11}}' 1 "no string devDependencies.npm"
npm_case "not JSON" 'npm=11.21.2' 1 "not valid JSON"
export TOOL_PINS_NPM_JSON="$tmp/none.json"
expect "npm: no file" 1 "does not exist" npm
unset TOOL_PINS_NPM_JSON

req_case() {
	printf '%b' "$2" >"$tmp/req.txt"
	name=$1
	shift 2
	TOOL_PINS_REQUIREMENTS="$tmp/req.txt"
	export TOOL_PINS_REQUIREMENTS
	expect "requirements: $name" "$@"
	unset TOOL_PINS_REQUIREMENTS
}
req_case "plain" '# c\ntwine==7.0.0\ncheck-wheel-contents==0.6.3\n' 0 7.0.0 twine
req_case "other tool" '# c\ntwine==7.0.0\ncheck-wheel-contents==0.6.3\n' 0 0.6.3 check-wheel-contents
req_case "cffconvert" 'twine==7.0.0\ncffconvert==2.0.0\n' 0 2.0.0 cffconvert
req_case "CRLF and trailing space" 'twine==7.0.0 \r\n\r\ncheck-wheel-contents==0.6.3\t\r\n' 0 7.0.0 twine
req_case "similar name only" 'twine-extra==1.0.0\n' 1 "has no twine==X.Y.Z line" twine
req_case "missing" 'check-wheel-contents==0.6.3\n' 1 "has no twine==X.Y.Z line" twine
req_case "duplicate" 'twine==7.0.0\ntwine==7.0.1\n' 1 "names twine on 2 lines" twine
req_case "range" 'twine>=7.0.0\n' 1 "want exactly twine==X.Y.Z" twine
req_case "spaces around ==" 'twine == 7.0.0\n' 1 "want exactly twine==X.Y.Z" twine
req_case "two-part version" 'twine==7.0\n' 1 "want exactly twine==X.Y.Z" twine
req_case "extras" 'twine[keyring]==7.0.0\n' 1 "want exactly twine==X.Y.Z" twine
req_case "trailing comment" 'twine==7.0.0 # pin\n' 1 "want exactly twine==X.Y.Z" twine
req_case "upper case" 'Twine==7.0.0\n' 1 "want exactly twine==X.Y.Z" twine
export TOOL_PINS_REQUIREMENTS="$tmp/none.txt"
expect "requirements: no file" 1 "does not exist" twine
unset TOOL_PINS_REQUIREMENTS

expect "unknown tool" 2 "usage:" pip
expect "no argument" 2 "usage:"

if [ "$fail" -ne 0 ]; then
	exit 1
fi
echo "tool-pins-selftest: pass"
