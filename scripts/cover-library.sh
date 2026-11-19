#!/bin/sh
# Library coverage gate: statement coverage of the public library package
# (github.com/aiagentpro/tokenhound/pkg/tokenhound), counted over its own tests and the black-box
# tests in tests/api, must be at least COVER_MIN percent (default 85).
#
# POSIX sh, so it runs on macOS, Linux and Windows (Git Bash). The profile is written
# to a temporary file and removed; nothing is left in the tree. With COVER_TOTAL_OUT
# set, the total percent is also written to that file (the release gates read it).
set -eu

go=${GO:-go}
min=${COVER_MIN:-85}
pkg=github.com/aiagentpro/tokenhound/pkg/tokenhound

root=$(cd "$(dirname "$0")/.." && pwd)
profile=$(mktemp)
trap 'rm -f "$profile"' EXIT
trap 'exit 130' INT TERM

cd "$root"
"$go" test -count=1 -coverpkg="$pkg" -coverprofile="$profile" ./pkg/tokenhound ./tests/api/... >/dev/null || {
	echo "cover-library: tests failed; coverage is not gated" >&2
	exit 2
}
total=$("$go" tool cover -func="$profile" | awk '$1 == "total:" { sub("%", "", $NF); print $NF }')
if [ -z "$total" ]; then
	echo "cover-library: no total in the coverage profile" >&2
	exit 2
fi
if [ -n "${COVER_TOTAL_OUT:-}" ]; then
	printf '%s\n' "$total" >"$COVER_TOTAL_OUT"
fi
if awk -v t="$total" -v m="$min" 'BEGIN { exit !(t + 0 >= m + 0) }'; then
	echo "cover-library: library package coverage $total% (minimum $min%)"
else
	echo "cover-library: library package coverage $total% is below $min%" >&2
	exit 1
fi
