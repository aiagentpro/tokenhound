#!/bin/sh
# npm packaging end-to-end check (Story 4.5, AD-17).
#
#   sh scripts/npm-e2e.sh [dist-dir]       (make npm-install-test)
#
# Builds the seven npm packages from a GoReleaser bin/release/ (default: bin/release, from
# `make snapshot` or `goreleaser release --snapshot --clean --skip=publish,sign`),
# packs them, checks the main package has no lifecycle scripts, then installs this
# host's platform tarball plus the main tarball into a temporary project and runs
# `npx --no-install tokenhound version` (must print the dist version) and a stdin scan
# (must exit 0). Unpublished optional dependencies cannot be resolved by
# `npx ./tokenhound-X.Y.Z.tgz`, so the platform tarball is installed explicitly.
#
# Exit codes: 0 pass, 1 a check failed, 2 usage error or missing tools.
set -eu

dist=${1:-bin/release}
root=$(pwd)
out="$root/bin/npm"
tgz="$root/bin/npm-tgz"

fail() {
	echo "npm-e2e: $*" >&2
	exit 1
}

command -v node >/dev/null 2>&1 || { echo "npm-e2e: node not found" >&2; exit 2; }
command -v npm >/dev/null 2>&1 || { echo "npm-e2e: npm not found" >&2; exit 2; }
[ -f "$dist/metadata.json" ] || { echo "npm-e2e: $dist/metadata.json not found; build a snapshot first" >&2; exit 2; }

version=$(node -p "require(require('path').resolve(process.argv[1])).version" "$dist/metadata.json")
platform=$(node -p "process.platform + '-' + process.arch")
echo "npm-e2e: version $version on $platform"

rm -rf "$out"
node dist/npm/build.mjs --dist "$dist" --version "$version" --out "$out"

rm -rf "$tgz"
mkdir -p "$tgz"
# Platform packages are scoped (@tokenhound/<os>-<arch>) and sit in $out/@tokenhound/;
# npm packs @tokenhound/<os>-<arch> as tokenhound-<os>-<arch>-<version>.tgz.
for d in "$out"/@tokenhound/*/ "$out"/tokenhound/; do
	(cd "$d" && npm pack --silent --pack-destination "$tgz" >/dev/null)
done
n=0
for f in "$tgz"/*.tgz; do
	[ -e "$f" ] && n=$((n + 1))
done
[ "$n" -eq 7 ] || fail "packed $n tarballs, want 7"

scripts=$(node -p "Object.keys(require(require('path').resolve(process.argv[1])).scripts || {}).join(' ')" "$out/tokenhound/package.json")
[ -z "$scripts" ] || fail "main package has scripts: $scripts"

main_tgz=
for f in "$tgz"/tokenhound-[0-9]*.tgz; do
	[ -e "$f" ] && main_tgz=$f
done
[ -n "$main_tgz" ] || fail "no main package tarball"
plat_tgz=
for f in "$tgz"/tokenhound-"$platform"-*.tgz; do
	[ -e "$f" ] && plat_tgz=$f
done
if [ -z "$plat_tgz" ]; then
	echo "npm-e2e: no package for $platform" >&2
	exit 2
fi

proj=$(mktemp -d)
trap 'rm -rf "$proj"' EXIT
cp "$main_tgz" "$plat_tgz" "$proj/"
cd "$proj"
npm init -y >/dev/null
npm install --no-audit --no-fund "./$(basename "$plat_tgz")" "./$(basename "$main_tgz")"

npx --no-install tokenhound version >version.txt
cat version.txt
first=$(head -n 1 version.txt | tr -d '\r')
[ "$first" = "tokenhound $version" ] || fail "version printed '$first', want 'tokenhound $version'"

# The binary must come from the scoped platform package, never an unscoped name.
[ -f "node_modules/@tokenhound/$platform/package.json" ] || fail "node_modules/@tokenhound/$platform not installed"
name=$(node -p "require(require('path').resolve(process.argv[1])).name" "node_modules/@tokenhound/$platform/package.json")
[ "$name" = "@tokenhound/$platform" ] || fail "platform package is named '$name', want '@tokenhound/$platform'"
[ ! -e "node_modules/tokenhound-$platform" ] || fail "unscoped tokenhound-$platform installed"

echo x | npx --no-install tokenhound scan - --no-verify || fail "scan - exited $?, want 0"
echo "npm-e2e: pass"
