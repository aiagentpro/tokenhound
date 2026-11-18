#!/bin/sh
# Reproducible-build check for the six release binaries (AD-17).
#
#   sh scripts/reproducible-build.sh digests <out>     write "sha256  target/binary" for
#                                                      every bin/release/*/tokenhound* binary
#   sh scripts/reproducible-build.sh compare <a> <b>   fail naming every target whose
#                                                      digest differs or is missing
#   sh scripts/reproducible-build.sh local             build twice with goreleaser and
#                                                      compare (needs goreleaser)
#
# CI runs `digests` in two independent jobs and `compare` in a third; `make
# release-check` runs `local`. Exit codes: 0 identical, 1 a digest differs or a
# binary is missing, 2 usage error.
set -eu

WANT=6
GORELEASER=${GORELEASER:-goreleaser}

sha256() {
	if command -v sha256sum >/dev/null 2>&1; then
		sha256sum "$@"
	else
		shasum -a 256 "$@"
	fi
}

digests() {
	out=$1
	(cd bin/release && sha256 */tokenhound*) | LC_ALL=C sort -k2 >"$out"
	n=$(wc -l <"$out" | tr -d ' ')
	if [ "$n" -ne "$WANT" ]; then
		echo "reproducible-build: bin/release/ holds $n binaries, want $WANT" >&2
		exit 1
	fi
}

compare() {
	a=$1
	b=$2
	fail=0
	for f in "$a" "$b"; do
		if [ ! -f "$f" ]; then
			echo "reproducible-build: digest file $f not found" >&2
			exit 1
		fi
	done
	for f in "$a" "$b"; do
		n=$(wc -l <"$f" | tr -d ' ')
		if [ "$n" -ne "$WANT" ]; then
			echo "reproducible-build: $f lists $n binaries, want $WANT" >&2
			fail=1
		fi
	done
	while read -r sum path; do
		target=${path%%/*}
		other=$(awk -v p="$path" '$2 == p { print $1 }' "$b")
		if [ -z "$other" ]; then
			echo "reproducible-build: $target is missing from the second build" >&2
			fail=1
		elif [ "$sum" != "$other" ]; then
			echo "reproducible-build: $target differs ($sum != $other)" >&2
			fail=1
		fi
	done <"$a"
	while read -r sum path; do
		target=${path%%/*}
		if ! awk -v p="$path" '$2 == p { found = 1 } END { exit !found }' "$a"; then
			echo "reproducible-build: $target is missing from the first build" >&2
			fail=1
		fi
	done <"$b"
	if [ "$fail" -ne 0 ]; then
		exit 1
	fi
	echo "reproducible-build: all $WANT binaries are byte-identical"
}

local_check() {
	tmp=$(mktemp -d)
	trap 'rm -rf "$tmp"' EXIT
	TZ=UTC "$GORELEASER" release --snapshot --clean --skip=publish,sign,sbom >"$tmp/build-a.log" 2>&1 || { cat "$tmp/build-a.log" >&2; exit 1; }
	digests "$tmp/a.txt"
	TZ=Asia/Tokyo "$GORELEASER" release --snapshot --clean --skip=publish,sign,sbom >"$tmp/build-b.log" 2>&1 || { cat "$tmp/build-b.log" >&2; exit 1; }
	digests "$tmp/b.txt"
	compare "$tmp/a.txt" "$tmp/b.txt"
}

case "${1:-}" in
digests)
	[ $# -eq 2 ] || { echo "usage: reproducible-build.sh digests <out>" >&2; exit 2; }
	digests "$2"
	;;
compare)
	[ $# -eq 3 ] || { echo "usage: reproducible-build.sh compare <a> <b>" >&2; exit 2; }
	compare "$2" "$3"
	;;
local)
	local_check
	;;
*)
	echo "usage: reproducible-build.sh digests <out> | compare <a> <b> | local" >&2
	exit 2
	;;
esac
