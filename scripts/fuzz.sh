#!/bin/sh
# Runs fuzz targets for FUZZTIME (default 30s) each. POSIX sh (works in Git Bash).
#
#   sh scripts/fuzz.sh                 run every fuzz target in the module, one by one
#   sh scripts/fuzz.sh --list          print every target as "<package dir> <FuzzName>"
#   sh scripts/fuzz.sh --matrix        print the targets as a JSON array of
#                                      {"dir","name"} objects (the CI fuzz-short matrix)
#   sh scripts/fuzz.sh <dir> <name>    run one target (dir as --list prints it)
#
# Exits 0 with a note when no fuzz targets exist. GO selects the go command (default:
# go). A crasher fails the run and is written under the package's testdata/fuzz/.
set -eu

go_cmd=${GO:-go}
fuzztime=${FUZZTIME:-30s}
usage="usage: sh scripts/fuzz.sh [--list | --matrix | <dir> <FuzzName>]"
cd "$(dirname "$0")/.."

list=$(mktemp)
targets=$(mktemp)
out=$(mktemp)
rc=$(mktemp)
trap 'rm -f "$list" "$targets" "$out" "$rc"' EXIT
trap 'exit 130' INT TERM

# Fuzz targets live in *_test.go files outside any testdata directory. One path per
# line; paths with spaces are handled by the read loop below.
git ls-files --cached --others --exclude-standard -- '*_test.go' |
	grep -E -v '(^|/)testdata/' >"$list" || true

while IFS= read -r f; do
	[ -n "$f" ] || continue
	dir=./$(dirname "$f")
	for name in $(sed -n 's/^func \(Fuzz[A-Za-z0-9_]*\)(.*/\1/p' "$f"); do
		echo "$dir $name"
	done
done <"$list" | LC_ALL=C sort >"$targets"

# run fuzzes one target. It fails when go test does not see the target as a fuzz
# test (a build tag excludes its file, or its signature is wrong): go test would
# otherwise pass with "no fuzz tests to fuzz" without fuzzing anything.
run() {
	echo "fuzz: $1 $2 for $fuzztime"
	if ! "$go_cmd" test -list="^$2\$" "$1" | grep -qxF "$2"; then
		echo "fuzz: $2 in $1 is not a fuzz test go test can run" >&2
		exit 1
	fi
	# POSIX sh has no pipefail: the go test status travels through a file.
	{
		"$go_cmd" test -run='^$' -fuzz="^$2\$" -fuzztime="$fuzztime" "$1" 2>&1
		echo $? >"$rc"
	} | tee "$out"
	status=$(cat "$rc")
	if grep -q 'no fuzz tests to fuzz' "$out"; then
		echo "fuzz: $2 in $1 was not fuzzed" >&2
		status=1
	fi
	[ "$status" -eq 0 ] || exit 1
}

case "${1:-}" in
--list)
	cat "$targets"
	exit 0
	;;
--matrix)
	sep=
	printf '['
	while read -r dir name; do
		printf '%s{"dir":"%s","name":"%s"}' "$sep" "$dir" "$name"
		sep=,
	done <"$targets"
	printf ']\n'
	exit 0
	;;
-*)
	echo "$usage" >&2
	exit 2
	;;
esac

case $# in
0) ;;
2)
	if ! grep -qxF "$1 $2" "$targets"; then
		echo "fuzz: no target $2 in $1 (see sh scripts/fuzz.sh --list)" >&2
		exit 2
	fi
	run "$1" "$2"
	exit 0
	;;
*)
	echo "$usage" >&2
	exit 2
	;;
esac

if [ ! -s "$targets" ]; then
	echo "fuzz: no fuzz targets found"
	exit 0
fi
while read -r dir name; do
	run "$dir" "$name"
done <"$targets"
