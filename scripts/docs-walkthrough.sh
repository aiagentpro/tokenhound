#!/bin/sh
# Runs the "Add a provider in 10 minutes" guide of CONTRIBUTING.md for a throwaway
# provider id and fails if it stops working or takes longer than 10 minutes (Story 4.14).
#
# Every line of every ```sh block between <!-- docs-walkthrough:start --> and
# <!-- docs-walkthrough:end --> is one command. The commands run in order, in one
# shell, in a copy of the working tree (tracked files plus untracked files that are
# not ignored), so this repository is never changed. The commands run as written,
# except the guide's ID= line, which names the throwaway provider. After the guide, the copy's
# provider file gets a deliberate schema error and `make registry-test` must fail
# with a `file:line: field: message` line naming it.
#
# Environment: DOCS_WALKTHROUGH_ID (lowercase kebab-case; default acmecloudx, 10+
# characters so long ids stay covered), DOCS_WALKTHROUGH_LIMIT (seconds, default 600), DOCS_WALKTHROUGH_GUIDE
# (default CONTRIBUTING.md), GO and MAKE.
#
# Exit codes: 0 the guide passed in time, 1 a command failed (the message names it),
# the error check failed or the time limit was exceeded, 2 usage or setup error.
#
# POSIX sh (macOS, Linux, Windows Git Bash). Needs git, tar, make and Go.
set -eu

root=$(cd "$(dirname "$0")/.." && pwd)
guide=${DOCS_WALKTHROUGH_GUIDE:-$root/CONTRIBUTING.md}
id=${DOCS_WALKTHROUGH_ID:-acmecloudx}
limit=${DOCS_WALKTHROUGH_LIMIT:-600}
MAKE=${MAKE:-make}
GO=${GO:-go}
export GO

say() { printf 'docs-walkthrough: %s\n' "$*"; }
die() {
	printf 'docs-walkthrough: %s\n' "$2" >&2
	exit "$1"
}

printf '%s\n' "$id" | grep -Eqx '[a-z0-9]+(-[a-z0-9]+)*' || die 2 "DOCS_WALKTHROUGH_ID '$id' must be lowercase kebab-case"
printf '%s\n' "$limit" | grep -Eqx '[1-9][0-9]*' || die 2 "DOCS_WALKTHROUGH_LIMIT '$limit' must be a positive number of seconds"
[ -f "$guide" ] || die 2 "guide $guide not found"
for tool in git tar "$MAKE" "$GO"; do
	command -v "$tool" >/dev/null 2>&1 || die 2 "$tool not found"
done

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT INT TERM
copy=$tmp/repo
mkdir "$copy"

# The commands of the guide: lines inside ```sh fences between the markers.
awk '
	/<!-- docs-walkthrough:start -->/ { on = 1; next }
	/<!-- docs-walkthrough:end -->/ { on = 0; next }
	on && /^```sh[[:space:]]*$/ { fence = 1; next }
	on && fence && /^```[[:space:]]*$/ { fence = 0; next }
	on && fence { print }
' "$guide" | tr -d '\r' >"$tmp/guide.sh"

awk -v id="$id" '
	/^[[:space:]]*(#|$)/ { next }
	/^ID=/ { print "ID=" id; next }
	{ print }
' "$tmp/guide.sh" >"$tmp/commands"

# Guard against a guide that lost its steps: the walkthrough must cover them all.
for want in '^ID=' '^NAME=' '^KEYVAR=' 'registry/providers/_template.yaml' 'registry/spend/_template.yaml' '{{key ' 'snapshot_version' ' -update' '^make registry-test$'; do
	grep -Eq -- "$want" "$tmp/commands" || die 1 "the guide has no command matching '$want' between the docs-walkthrough markers of $guide"
done

say "copying the working tree to a scratch directory"
(cd "$root" && git ls-files -co --exclude-standard) >"$tmp/files.all"
: >"$tmp/files"
while IFS= read -r f; do
	if [ -f "$root/$f" ]; then printf '%s\n' "$f" >>"$tmp/files"; fi
done <"$tmp/files.all"
(cd "$root" && tar -cf - -T "$tmp/files") | (cd "$copy" && tar -xf -)
# A contributor works in a git clone; tools such as linkcheck list tracked files.
(cd "$copy" && git init -q && git add -A && git -c user.name=walkthrough -c user.email=walkthrough@example.invalid commit -q -m copy) ||
	die 2 "could not make the scratch copy a git repository"

start=$(date +%s)
cd "$copy"
n=0
while IFS= read -r cmd <&3; do
	n=$((n + 1))
	say "[$n] $cmd"
	if ! eval "$cmd" </dev/null; then
		die 1 "command $n of the guide failed: $cmd"
	fi
done 3<"$tmp/commands"
[ "$n" -gt 0 ] || die 1 "no commands found between the docs-walkthrough markers of $guide"

# A schema error is reported as file:line: field: message.
say "checking that a schema error names the file, line and field"
file=registry/providers/$id.yaml
[ -f "$file" ] || die 1 "the guide did not create $file"
cp "$file" "$tmp/provider.yaml"
sed 's/^\([[:space:]]*\)confidence: .*/\1confidence: certain/' "$tmp/provider.yaml" >"$file"
set +e
"$MAKE" registry-test >"$tmp/broken.log" 2>&1
code=$?
set -e
cp "$tmp/provider.yaml" "$file"
if [ "$code" -eq 0 ]; then
	die 1 "make registry-test passed with confidence: certain in $file; want a schema error"
fi
if ! grep -Eq "$file:[0-9]+: patterns\[0\]\.confidence: " "$tmp/broken.log"; then
	cat "$tmp/broken.log" >&2
	die 1 "make registry-test failed without a '$file:<line>: patterns[0].confidence: <message>' line"
fi

elapsed=$(($(date +%s) - start))
if [ "$elapsed" -gt "$limit" ]; then
	die 1 "the guide took ${elapsed}s, over the limit of ${limit}s"
fi
say "pass: $n commands for provider $id in ${elapsed}s (limit ${limit}s)"
