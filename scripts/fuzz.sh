#!/bin/sh
# Runs every fuzz target in the module for FUZZTIME (default 30s) each.
# Exits 0 with a note when no fuzz targets exist. POSIX sh (works in Git Bash).
# GO selects the go command (default: go).
set -eu

go_cmd=${GO:-go}
fuzztime=${FUZZTIME:-30s}
cd "$(dirname "$0")/.."

list=$(mktemp)
trap 'rm -f "$list"' EXIT
trap 'exit 130' INT TERM

# Fuzz targets live in *_test.go files outside any testdata directory. One path per
# line; paths with spaces are handled by the read loop below.
git ls-files --cached --others --exclude-standard -- '*_test.go' |
	grep -E -v '(^|/)testdata/' >"$list" || true

found=0
while IFS= read -r f; do
	[ -n "$f" ] || continue
	dir=./$(dirname "$f")
	for name in $(sed -n 's/^func \(Fuzz[A-Za-z0-9_]*\)(.*/\1/p' "$f"); do
		found=$((found + 1))
		echo "fuzz: $dir $name for $fuzztime"
		"$go_cmd" test -run='^$' -fuzz="^${name}\$" -fuzztime="$fuzztime" "$dir"
	done
done <"$list"

if [ "$found" -eq 0 ]; then
	echo "fuzz: no fuzz targets found"
fi
