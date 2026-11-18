#!/bin/sh
# Self-test for scripts/reproducible-build.sh compare: identical digests pass, a
# differing digest fails naming the target, a binary missing from either build fails
# naming the target, a missing digest file fails naming it,
# and a bad argument count is a usage error (exit 2). No goreleaser needed.
#
# POSIX sh, so it runs on macOS, Linux and Windows (Git Bash).
set -eu

root=$(cd "$(dirname "$0")/.." && pwd)
script="$root/scripts/reproducible-build.sh"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

targets="tokenhound_darwin_amd64_v1 tokenhound_darwin_arm64_v8.0 tokenhound_linux_amd64_v1 tokenhound_linux_arm64_v8.0 tokenhound_windows_amd64_v1 tokenhound_windows_arm64_v8.0"
i=0
for t in $targets; do
	i=$((i + 1))
	bin=tokenhound
	case $t in *windows*) bin=tokenhound.exe ;; esac
	printf '%064d  %s/%s\n' "$i" "$t" "$bin" >>"$tmp/a.txt"
done
cp "$tmp/a.txt" "$tmp/same.txt"
sed 's/^0000000000000000000000000000000000000000000000000000000000000003/ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff/' "$tmp/a.txt" >"$tmp/diff.txt"
grep -v windows_arm64 "$tmp/a.txt" >"$tmp/missing.txt"

fail=0
expect() {
	name=$1
	want_code=$2
	want_text=$3
	shift 3
	set +e
	sh "$script" "$@" >"$tmp/out" 2>&1
	code=$?
	set -e
	if [ "$code" -ne "$want_code" ]; then
		echo "reproducible-build-selftest: $name: exit $code, want $want_code" >&2
		cat "$tmp/out" >&2
		fail=1
	elif [ -n "$want_text" ] && ! grep -q "$want_text" "$tmp/out"; then
		echo "reproducible-build-selftest: $name: output lacks '$want_text'" >&2
		cat "$tmp/out" >&2
		fail=1
	fi
}

expect identical 0 "byte-identical" compare "$tmp/a.txt" "$tmp/same.txt"
expect differs 1 "tokenhound_linux_amd64_v1 differs" compare "$tmp/a.txt" "$tmp/diff.txt"
expect missing 1 "tokenhound_windows_arm64_v8.0 is missing" compare "$tmp/a.txt" "$tmp/missing.txt"
expect usage 2 "usage" compare "$tmp/a.txt"
expect "missing first" 1 "tokenhound_windows_arm64_v8.0 is missing from the first build" compare "$tmp/missing.txt" "$tmp/a.txt"
expect "no digest file" 1 "nope.txt not found" compare "$tmp/a.txt" "$tmp/nope.txt"

if [ "$fail" -ne 0 ]; then
	exit 1
fi
echo "reproducible-build-selftest: 6 cases pass"
