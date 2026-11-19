#!/bin/sh
# no-benchmark-tag (Story 4.9): fails if any tokenhound binary under <dir> is a
# benchmark build (go build -tags benchmark), whose verify transport answers from
# ground truth instead of the providers. A release must never ship one.
#
# It checks every file named tokenhound or tokenhound.exe under <dir> and, when
# <dir>/checksums.txt exists (a GoReleaser bin/release/), the binary inside every .tar.gz and
# .zip archive it lists: exactly 6 archived binaries must be checked, and archives
# without a checksums.txt fail. For each binary:
#   - `go version -m`: the binary has Go build info and its build tags hold no
#     `benchmark`;
#   - `go tool nm`: no symbol named BenchmarkResponderSentinel (skipped when the
#     binary is stripped, as release builds are with -s -w);
#   - the bytes: no copy of the sentinel string, which survives stripping.
# Every problem is printed as "no-benchmark-tag: <binary>: <reason>"; an archived
# binary is named <archive>!/<path inside>.
#
# Usage: sh scripts/no-benchmark-tag.sh <dir>
# Exit codes: 0 every binary passes, 1 a binary fails or none was found, 2 usage.
#
# POSIX sh, so it runs on macOS, Linux and Windows (Git Bash).
set -eu

GO=${GO:-go}
# Keep in sync with internal/netx/transport_benchmark.go (a benchmark test checks it).
sentinel_symbol=BenchmarkResponderSentinel
sentinel_text=tokenhound-benchmark-responder-sentinel-4d9e

if [ "$#" -ne 1 ]; then
	echo "usage: sh scripts/no-benchmark-tag.sh <dir>" >&2
	exit 2
fi
dir=$1
if [ ! -d "$dir" ]; then
	echo "no-benchmark-tag: $dir is not a directory" >&2
	exit 2
fi

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

# want_archived is the number of release archives (six targets).
want_archived=6
fail=0

# check <label> <binary>: report every benchmark trace in one binary.
check() {
	label=$1
	bin=$2
	if ! "$GO" version -m "$bin" >"$tmp/info" 2>/dev/null; then
		echo "no-benchmark-tag: $label: no Go build info (go version -m failed)" >&2
		fail=1
		return 0
	fi
	tags=$(awk '$1 == "build" && index($2, "-tags=") == 1 { print substr($2, 7) }' "$tmp/info")
	if printf '%s\n' "$tags" | tr ',' '\n' | grep -qx benchmark; then
		echo "no-benchmark-tag: $label: built with -tags benchmark" >&2
		fail=1
	fi
	if "$GO" tool nm "$bin" >"$tmp/nm" 2>/dev/null && grep -q "$sentinel_symbol" "$tmp/nm"; then
		echo "no-benchmark-tag: $label: holds the sentinel symbol $sentinel_symbol" >&2
		fail=1
	fi
	if LC_ALL=C grep -q -a -F -e "$sentinel_text" "$bin"; then
		echo "no-benchmark-tag: $label: holds the sentinel string of the benchmark responder" >&2
		fail=1
	fi
}

find "$dir" -type f \( -name tokenhound -o -name tokenhound.exe \) | LC_ALL=C sort >"$tmp/bins"
n=$(wc -l <"$tmp/bins" | tr -d ' ')
while IFS= read -r bin; do
	check "$bin" "$bin"
done <"$tmp/bins"

archived=0
if [ -f "$dir/checksums.txt" ]; then
	awk '$2 ~ /\.(tar\.gz|zip)$/ { print $2 }' "$dir/checksums.txt" | LC_ALL=C sort >"$tmp/archives"
	i=0
	while IFS= read -r name; do
		i=$((i + 1))
		archive="$dir/$name"
		out="$tmp/x$i"
		mkdir -p "$out"
		if [ ! -f "$archive" ]; then
			echo "no-benchmark-tag: $archive: listed in checksums.txt but missing" >&2
			fail=1
			continue
		fi
		case $name in
		*.tar.gz) ok=0; tar -xzf "$archive" -C "$out" 2>/dev/null || ok=1 ;;
		*.zip)
			ok=0
			if command -v unzip >/dev/null 2>&1; then
				unzip -q -o "$archive" -d "$out" >/dev/null 2>&1 || ok=1
			else
				tar -xf "$archive" -C "$out" 2>/dev/null || ok=1
			fi
			;;
		esac
		if [ "$ok" -ne 0 ]; then
			echo "no-benchmark-tag: $archive: cannot be extracted" >&2
			fail=1
			continue
		fi
		found=0
		for bin in $(cd "$out" && find . -type f \( -name tokenhound -o -name tokenhound.exe \) | LC_ALL=C sort); do
			found=1
			archived=$((archived + 1))
			check "$archive!/${bin#./}" "$out/${bin#./}"
		done
		if [ "$found" -eq 0 ]; then
			echo "no-benchmark-tag: $archive: holds no tokenhound binary" >&2
			fail=1
		fi
	done <"$tmp/archives"
	if [ "$archived" -ne "$want_archived" ]; then
		echo "no-benchmark-tag: $dir: checked $archived archived binaries, want $want_archived" >&2
		fail=1
	fi
elif find "$dir" -type f \( -name '*.tar.gz' -o -name '*.zip' \) | grep -q .; then
	echo "no-benchmark-tag: $dir holds archives but no checksums.txt" >&2
	fail=1
fi

if [ "$n" -eq 0 ] && [ "$archived" -eq 0 ]; then
	echo "no-benchmark-tag: no tokenhound binaries under $dir" >&2
	exit 1
fi
if [ "$fail" -ne 0 ]; then
	exit 1
fi
echo "no-benchmark-tag: $n binaries and $archived archived binaries pass (no benchmark tag, no sentinel)"
