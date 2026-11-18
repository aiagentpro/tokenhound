#!/bin/sh
# go install check (Story 4.4): installs ./cmd/tokenhound from this checkout with the
# Go toolchain only (no ldflags), runs `tokenhound version` and fails if the version,
# commit or date fell back to dev, none or unknown, if the version keeps a leading v,
# if the commit is not this checkout's HEAD, or if the registry snapshot is missing.
# Needs a git checkout with history so Go stamps a VCS-derived version.
#
# Usage: sh scripts/go-install-check.sh
#
# POSIX sh, so it runs on macOS, Linux and Windows (Git Bash).
set -eu

GO=${GO:-go}
root=$(cd "$(dirname "$0")/.." && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

(cd "$root" && GOBIN="$tmp/bin" "$GO" install ./cmd/tokenhound)
exe=$("$GO" env GOEXE)
"$tmp/bin/tokenhound$exe" version >"$tmp/version.txt"
cat "$tmp/version.txt"

fail=0
field() { sed -n "s/^$1 //p" "$tmp/version.txt" | head -n 1; }
version=$(field tokenhound)
commit=$(field commit)
date=$(field date)
registry=$(field registry)
head=$(git -C "$root" rev-parse HEAD)

case $version in
"" | dev | v*)
	echo "go-install-check: version is '$version'; want the module version without a leading v" >&2
	fail=1
	;;
esac
case $commit in
"" | none)
	echo "go-install-check: commit is '$commit'" >&2
	fail=1
	;;
esac
if [ "$commit" != "$head" ]; then
	echo "go-install-check: commit $commit is not HEAD $head" >&2
	fail=1
fi
case $date in
"" | unknown)
	echo "go-install-check: date is '$date'" >&2
	fail=1
	;;
esac
if [ -z "$registry" ]; then
	echo "go-install-check: no registry snapshot line" >&2
	fail=1
fi
if [ "$fail" -ne 0 ]; then
	exit 1
fi
echo "go-install-check: tokenhound $version, commit $commit, date $date, registry $registry"
