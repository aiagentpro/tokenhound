#!/bin/sh
# PyPI packaging end-to-end check (Story 4.6, AD-17).
#
#   sh scripts/pypi-e2e.sh [dist-dir]       (make pypi-install-test)
#
# Builds the eight wheels from a GoReleaser bin/release/ (default: bin/release, from `make snapshot`
# or `goreleaser release --snapshot --clean --skip=publish,sign`) and checks that a
# second build is byte-identical, then runs the pinned `twine check --strict` and
# `check-wheel-contents` on them. In a fresh venv it installs this host's wheel with
# pip from the built wheels only (pip picks the matching platform tag) and checks
# that `tokenhound version` and `python -m tokenhound version` print the dist version
# and that `echo x | tokenhound scan - --no-verify` exits 0; then the same version
# check through `uvx --from <wheel>` and, when pipx exists, `pipx run --spec <wheel>`.
# A snapshot version such as 0.0.1-snapshot+abc1234 is not PEP 440, so the wheels
# get 0.0.1.dev0+abc1234; the binary still prints the dist version.
#
# Exit codes: 0 pass, 1 a check failed, 2 usage error or missing tools.
set -eu

# Pins come from dist/pypi/requirements-tools.txt through scripts/tool-pins.sh
# (updated by Dependabot, also read by release.yml); TWINE_VERSION and
# CHECK_WHEEL_CONTENTS_VERSION override them.
pins="$(cd "$(dirname "$0")" && pwd)/tool-pins.sh"
if [ -z "${TWINE_VERSION:-}" ]; then
	TWINE_VERSION=$(sh "$pins" twine) || exit 2
fi
if [ -z "${CHECK_WHEEL_CONTENTS_VERSION:-}" ]; then
	CHECK_WHEEL_CONTENTS_VERSION=$(sh "$pins" check-wheel-contents) || exit 2
fi

# A relative dist-dir is taken from the caller's directory; everything else runs
# from the repository root.
dist=${1:-bin/release}
case $dist in
/*) ;;
*) dist=$(pwd)/$dist ;;
esac
cd "$(dirname "$0")/.."
out=bin/pypi
venv=
trap 'rm -rf "$out" "$out-again" ${venv:+"$venv"}' EXIT

fail() {
	echo "pypi-e2e: $*" >&2
	exit 1
}

PYTHON=${PYTHON:-python3}
command -v "$PYTHON" >/dev/null 2>&1 || PYTHON=python
command -v "$PYTHON" >/dev/null 2>&1 || { echo "pypi-e2e: python3 not found" >&2; exit 2; }
command -v uvx >/dev/null 2>&1 || { echo "pypi-e2e: uvx not found (install uv)" >&2; exit 2; }
[ -f "$dist/metadata.json" ] || { echo "pypi-e2e: $dist/metadata.json not found; build a snapshot first" >&2; exit 2; }

archive_version=$("$PYTHON" -c 'import json, sys; print(json.load(open(sys.argv[1]))["version"])' "$dist/metadata.json")
case $archive_version in
*-snapshot+*)
	base=${archive_version%%-*}
	sha=$(printf '%s' "${archive_version##*+}" | tr 'A-Z' 'a-z')
	version="$base.dev0+$sha"
	;;
*-* | *+*)
	echo "pypi-e2e: no PEP 440 mapping for $archive_version" >&2
	exit 2
	;;
*)
	version=$archive_version
	;;
esac
SOURCE_DATE_EPOCH=$(git log -1 --format=%ct 2>/dev/null || echo 315532800)
export SOURCE_DATE_EPOCH
echo "pypi-e2e: archive version $archive_version, wheel version $version"

rm -rf "$out" "$out-again"
"$PYTHON" dist/pypi/build_wheels.py --dist "$dist" --archive-version "$archive_version" --version "$version" --out "$out"
"$PYTHON" dist/pypi/build_wheels.py --dist "$dist" --archive-version "$archive_version" --version "$version" --out "$out-again" >/dev/null
names=$(cd "$out" && ls)
names_again=$(cd "$out-again" && ls)
[ "$names" = "$names_again" ] || fail "the two builds wrote different files"
n=0
for f in $names; do
	case $f in *.whl) ;; *) fail "unexpected file $f in $out" ;; esac
	n=$((n + 1))
	cmp -s "$out/$f" "$out-again/$f" || fail "$f differs between two builds"
done
[ "$n" -eq 8 ] || fail "built $n wheels, want 8"
rm -rf "$out-again"
echo "pypi-e2e: 8 wheels, byte-identical across two builds"

uvx --from "twine==$TWINE_VERSION" twine check --strict "$out"/*.whl
uvx --from "check-wheel-contents==$CHECK_WHEEL_CONTENTS_VERSION" check-wheel-contents "$out"

venv=$(mktemp -d)
"$PYTHON" -m venv "$venv"
if [ -d "$venv/Scripts" ]; then
	bindir=$venv/Scripts
	exe=.exe
else
	bindir=$venv/bin
	exe=
fi
vpy=$bindir/python$exe
"$vpy" -m pip install --disable-pip-version-check --quiet --no-index --find-links "$out" "tokenhound==$version"

check_version() {
	label=$1
	shift
	"$@" version >"$venv/version.txt" || fail "$label version exited $?"
	first=$(head -n 1 "$venv/version.txt" | tr -d '\r')
	[ "$first" = "tokenhound $archive_version" ] || fail "$label printed '$first', want 'tokenhound $archive_version'"
	echo "pypi-e2e: $label: $first"
}

[ -f "$bindir/tokenhound$exe" ] || fail "the wheel did not install $bindir/tokenhound$exe"
check_version "tokenhound script" "$bindir/tokenhound$exe"
check_version "python -m tokenhound" "$vpy" -m tokenhound
echo x | "$bindir/tokenhound$exe" scan - --no-verify || fail "scan - exited $?, want 0"
echo x | "$vpy" -m tokenhound scan - --no-verify || fail "python -m tokenhound scan - exited $?, want 0"

# The wheel pip chose: its first WHEEL tag starts its file name's platform tag.
tag=$("$vpy" -c 'import importlib.metadata as m; print([l[5:] for l in m.distribution("tokenhound").read_text("WHEEL").splitlines() if l.startswith("Tag: ")][0])')
wheel=
for f in "$out"/tokenhound-*-"$tag"*.whl; do
	[ -e "$f" ] && wheel=$f
done
[ -n "$wheel" ] || fail "no wheel for installed tag $tag"
echo "pypi-e2e: host wheel $(basename "$wheel")"

check_version "uvx --from wheel" uvx --isolated --from "$wheel" tokenhound
if command -v pipx >/dev/null 2>&1; then
	check_version "pipx run --spec wheel" pipx run --spec "$wheel" tokenhound
else
	echo "pypi-e2e: pipx run skipped: pipx not found"
fi
echo "pypi-e2e: pass"
