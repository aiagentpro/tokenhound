#!/usr/bin/env bash
# Install cosign on a Windows ARM64 runner (Story 4.30).
#
# sigstore/cosign-installer stops with "unsupported architecture ARM64" on
# windows-11-arm, so on that runner the Action (and the self-test jobs) install the
# pinned cosign release themselves. That release has no windows-arm64 build, so this
# downloads cosign-windows-amd64.exe, which Windows 11 on ARM runs under x64
# emulation. The download comes over HTTPS from the sigstore/cosign GitHub release
# only, and its sha256 must equal COSIGN_SHA256 below or nothing is installed.
#
# COSIGN_SHA256 is the cosign-windows-amd64.exe line of
# https://github.com/sigstore/cosign/releases/download/v3.1.4/cosign_checksums.txt
# (fetched 2026-11-29; the GitHub release asset digest says the same). A cosign bump
# changes COSIGN_VERSION and COSIGN_SHA256 together, here and in post-publish.yml.
#
# Inputs (environment): RUNNER_OS, RUNNER_ARCH, RUNNER_TEMP, GITHUB_PATH.
# Any failure is one line "cosign install failed: <reason>" and exit 1.
set -euo pipefail

readonly COSIGN_VERSION='v3.1.4'
readonly COSIGN_ASSET='cosign-windows-amd64.exe'
readonly COSIGN_SHA256='cbe953787074611f1334cbf37dc1cf953995bb8c45398eb4fc7bb781d29c1f2a'

fail() {
	printf 'cosign install failed: %s\n' "$1" >&2
	exit 1
}

[ "${RUNNER_OS:-}" = Windows ] && [ "${RUNNER_ARCH:-}" = ARM64 ] ||
	fail "this script is for Windows ARM64 runners only (cosign-installer covers the others)"

temp="${RUNNER_TEMP:?RUNNER_TEMP is not set}"
dir="$temp/cosign-bin"
part="$temp/cosign-download.part"
rm -rf "$dir" "$part"
mkdir -p "$dir"

url="https://github.com/sigstore/cosign/releases/download/$COSIGN_VERSION/$COSIGN_ASSET"
curl --proto '=https' --tlsv1.2 -fsSL --retry 3 -o "$part" "$url" >/dev/null ||
	fail "could not download $COSIGN_ASSET $COSIGN_VERSION"
[ -s "$part" ] || fail "$COSIGN_ASSET is empty"

# Hash from stdin: with a file argument, sha256sum escapes a path that holds a
# backslash (every Windows RUNNER_TEMP) by prefixing the hash with "\".
if command -v sha256sum >/dev/null 2>&1; then
	got="$(sha256sum <"$part" | awk '{ print tolower($1) }')"
else
	got="$(shasum -a 256 <"$part" | awk '{ print tolower($1) }')"
fi
if [ "$got" != "$COSIGN_SHA256" ]; then
	rm -f "$part"
	fail "the sha256 of $COSIGN_ASSET $COSIGN_VERSION is $got, not the pinned $COSIGN_SHA256"
fi

mv "$part" "$dir/cosign.exe"
chmod +x "$dir/cosign.exe"
"$dir/cosign.exe" version || fail "cosign version did not run"

path_dir="$dir"
if command -v cygpath >/dev/null 2>&1; then
	path_dir="$(cygpath -w "$dir")"
fi
printf '%s\n' "$path_dir" >>"${GITHUB_PATH:?GITHUB_PATH is not set}"
