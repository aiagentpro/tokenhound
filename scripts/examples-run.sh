#!/bin/sh
# Runs the Go library example (examples/library) on a fixture generated from
# examples/library/testdata/fixture.env.tmpl with tools/testkeys (synthetic keys with
# the TOKENHOUNDTEST marker, AD-16), offline. It must exit 1 (keys found) and list both
# findings; the fixture lives in a scratch directory and is never committed.
#
# Exit codes: 0 pass, 1 the example misbehaved, 2 setup error.
# POSIX sh, so it runs on macOS, Linux and Windows (Git Bash).
set -eu

root=$(cd "$(dirname "$0")/.." && pwd)
GO=${GO:-go}
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT INT TERM
mkdir "$tmp/project"

cd "$root"
"$GO" run ./tools/testkeys examples/library/testdata/fixture.env.tmpl >"$tmp/project/.env" ||
	{ echo "examples-run: cannot generate the fixture" >&2; exit 2; }
set +e
"$GO" run ./examples/library -offline -include-test-keys "$tmp/project" >"$tmp/out" 2>"$tmp/err"
code=$?
set -e
# The example prints redacted forms only.
cat "$tmp/out"
if [ "$code" -ne 1 ]; then
	cat "$tmp/err" >&2
	echo "examples-run: the library example exited $code, want 1 (keys found)" >&2
	exit 1
fi
for want in "openai.project-key  not-verified" "anthropic.api-key  not-verified" "2 finding(s), grade"; do
	grep -qF -- "$want" "$tmp/out" || { echo "examples-run: output lacks '$want'" >&2; exit 1; }
done
echo "examples-run: pass"
