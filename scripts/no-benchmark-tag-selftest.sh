#!/bin/sh
# Self-test for scripts/no-benchmark-tag.sh: builds a default binary (passes), a
# benchmark binary (fails on the tag, the sentinel symbol and the sentinel string), a
# stripped benchmark binary (fails on the tag and the sentinel string, as release
# ldflags -s -w would leave it), a default binary carrying the sentinel string (fails
# on the string alone), a file without Go build info, an empty directory, a bad
# argument count (exit 2), and GoReleaser-style dirs with checksums.txt: six clean
# archives pass, a benchmark binary inside one archive fails naming it, five archives
# fail the count and archives without checksums.txt fail. Each failure must name the
# binary.
#
# Usage: sh scripts/no-benchmark-tag-selftest.sh
#
# POSIX sh, so it runs on macOS, Linux and Windows (Git Bash).
set -eu

GO=${GO:-go}
root=$(cd "$(dirname "$0")/.." && pwd)
script="$root/scripts/no-benchmark-tag.sh"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
exe=$("$GO" env GOEXE)

build() {
	out=$1
	shift
	mkdir -p "$(dirname "$out")"
	(cd "$root" && CGO_ENABLED=0 "$GO" build -trimpath "$@" -o "$out" ./cmd/tokenhound)
}
build "$tmp/default/tokenhound$exe"
build "$tmp/tagged/tokenhound$exe" -tags benchmark
build "$tmp/stripped/tokenhound$exe" -tags benchmark -ldflags "-s -w"
mkdir -p "$tmp/planted" "$tmp/notgo" "$tmp/empty" "$tmp/mixed/a" "$tmp/mixed/b"
cp "$tmp/default/tokenhound$exe" "$tmp/planted/tokenhound$exe"
printf 'tokenhound-benchmark-responder-sentinel-4d9e' >>"$tmp/planted/tokenhound$exe"
printf 'not a binary\n' >"$tmp/notgo/tokenhound"
cp "$tmp/default/tokenhound$exe" "$tmp/mixed/a/tokenhound$exe"
cp "$tmp/stripped/tokenhound$exe" "$tmp/mixed/b/tokenhound$exe"

# archives <dir> <tagged-target or ""> <count>: a dist-like dir with <count> tar.gz
# archives (one binary each, the tagged binary for the named target) and checksums.txt.
archives() {
	adir=$1
	tagged=$2
	count=$3
	mkdir -p "$adir"
	: >"$adir/checksums.txt"
	k=0
	for target in darwin_amd64 darwin_arm64 linux_amd64 linux_arm64 windows_amd64 windows_arm64; do
		k=$((k + 1))
		[ "$k" -le "$count" ] || break
		stage="$tmp/stage/$target"
		mkdir -p "$stage"
		src="$tmp/default/tokenhound$exe"
		[ "$target" = "$tagged" ] && src="$tmp/tagged/tokenhound$exe"
		cp "$src" "$stage/tokenhound"
		name="tokenhound_0.0.0_$target.tar.gz"
		(cd "$stage" && tar -czf "$adir/$name" tokenhound)
		printf '%064d  %s\n' "$k" "$name" >>"$adir/checksums.txt"
	done
}
archives "$tmp/dist-clean" "" 6
archives "$tmp/dist-tagged" linux_arm64 6
archives "$tmp/dist-five" "" 5
archives "$tmp/dist-nosums" "" 1
rm "$tmp/dist-nosums/checksums.txt"
cp "$tmp/default/tokenhound$exe" "$tmp/dist-nosums/tokenhound$exe"

fail=0
expect() {
	name=$1
	want_code=$2
	shift 2
	set +e
	GO="$GO" sh "$script" "$@" >"$tmp/out" 2>&1
	code=$?
	set -e
	if [ "$code" -ne "$want_code" ]; then
		echo "no-benchmark-tag-selftest: $name: exit $code, want $want_code" >&2
		cat "$tmp/out" >&2
		fail=1
	fi
}
has() {
	name=$1
	text=$2
	if ! grep -qF -e "$text" "$tmp/out"; then
		echo "no-benchmark-tag-selftest: $name: output lacks '$text'" >&2
		cat "$tmp/out" >&2
		fail=1
	fi
}
lacks() {
	name=$1
	text=$2
	if grep -qF -e "$text" "$tmp/out"; then
		echo "no-benchmark-tag-selftest: $name: output has '$text'" >&2
		cat "$tmp/out" >&2
		fail=1
	fi
}

expect default 0 "$tmp/default"
has default "1 binaries and 0 archived binaries pass"

expect tagged 1 "$tmp/tagged"
has tagged "$tmp/tagged/tokenhound$exe: built with -tags benchmark"
has tagged "$tmp/tagged/tokenhound$exe: holds the sentinel symbol BenchmarkResponderSentinel"
has tagged "$tmp/tagged/tokenhound$exe: holds the sentinel string"

expect stripped 1 "$tmp/stripped"
has stripped "$tmp/stripped/tokenhound$exe: built with -tags benchmark"
has stripped "$tmp/stripped/tokenhound$exe: holds the sentinel string"

expect planted 1 "$tmp/planted"
has planted "$tmp/planted/tokenhound$exe: holds the sentinel string"
lacks planted "built with -tags benchmark"

expect "not go" 1 "$tmp/notgo"
has "not go" "$tmp/notgo/tokenhound: no Go build info"

expect mixed 1 "$tmp/mixed"
has mixed "$tmp/mixed/b/tokenhound$exe: built with -tags benchmark"
lacks mixed "$tmp/mixed/a/"

expect empty 1 "$tmp/empty"
has empty "no tokenhound binaries"

expect "clean archives" 0 "$tmp/dist-clean"
has "clean archives" "0 binaries and 6 archived binaries pass"

expect "tagged archive" 1 "$tmp/dist-tagged"
has "tagged archive" "$tmp/dist-tagged/tokenhound_0.0.0_linux_arm64.tar.gz!/tokenhound: built with -tags benchmark"
lacks "tagged archive" "linux_amd64.tar.gz!/"

expect "five archives" 1 "$tmp/dist-five"
has "five archives" "checked 5 archived binaries, want 6"

expect "no checksums" 1 "$tmp/dist-nosums"
has "no checksums" "holds archives but no checksums.txt"

expect usage 2
expect "not a dir" 2 "$tmp/nope"

if [ "$fail" -ne 0 ]; then
	exit 1
fi
echo "no-benchmark-tag-selftest: 13 cases pass"
