#!/usr/bin/env bash
# Download the pinned TokenHound release, verify it and unpack the binary (AD-17).
#
# Order: checksums.txt, its Sigstore bundle and the archive are downloaded; cosign
# verifies checksums.txt against the release workflow identity; the archive's sha256
# must match its checksums.txt line; only then is the binary unpacked. Any failure is
# one line "TokenHound binary verification failed: <reason>" and exit 1, and the
# binary is never run here.
#
# Inputs (environment): TH_VERSION, TH_SIGNER_IDENTITY (test only), RUNNER_OS,
# RUNNER_ARCH, RUNNER_TEMP, GITHUB_OUTPUT. TOKENHOUND_TEST_RELEASE_URL replaces the
# release download URL for the Action's own self-test; the signature check still runs.
set -euo pipefail

readonly PROD_IDENTITY='https://github.com/aiagentpro/tokenhound/.github/workflows/release.yml@refs/heads/main'
readonly OIDC_ISSUER='https://token.actions.githubusercontent.com'

fail() {
	printf 'TokenHound binary verification failed: %s\n' "$1" >&2
	exit 1
}

version="${TH_VERSION:-}"
version="${version#v}"
[[ "$version" =~ ^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.]+)?$ ]] || fail "invalid version input"
identity="${TH_SIGNER_IDENTITY:-$PROD_IDENTITY}"
[ -n "$identity" ] || identity="$PROD_IDENTITY"
base_url="${TOKENHOUND_TEST_RELEASE_URL:-https://github.com/aiagentpro/tokenhound/releases/download/v$version}"

case "${RUNNER_OS:-}" in
Linux) os=linux ;;
macOS) os=darwin ;;
Windows) os=windows ;;
*) fail "unsupported runner OS" ;;
esac
case "${RUNNER_ARCH:-}" in
X64) arch=amd64 ;;
ARM64) arch=arm64 ;;
*) fail "unsupported runner architecture" ;;
esac
ext=tar.gz
exe=
if [ "$os" = windows ]; then
	ext=zip
	exe=.exe
fi
archive="tokenhound_${version}_${os}_${arch}.${ext}"

command -v cosign >/dev/null 2>&1 || fail "cosign not found"
temp="${RUNNER_TEMP:?RUNNER_TEMP is not set}"
work="$temp/tokenhound-download"
dest="$temp/tokenhound-bin/$version"
rm -rf "$work" "$dest"
mkdir -p "$work" "$dest"

for f in checksums.txt checksums.txt.sigstore.json "$archive"; do
	curl -fsSL --retry 3 -o "$work/$f" "$base_url/$f" >/dev/null 2>&1 || fail "could not download $f"
	[ -s "$work/$f" ] || fail "$f is empty"
done

cosign verify-blob \
	--bundle "$work/checksums.txt.sigstore.json" \
	--certificate-identity "$identity" \
	--certificate-oidc-issuer "$OIDC_ISSUER" \
	"$work/checksums.txt" >/dev/null 2>&1 ||
	fail "the checksums.txt signature does not match the release workflow identity"

want="$(tr -d '\r' <"$work/checksums.txt" | awk -v n="$archive" '$2 == n || $2 == "*" n { print tolower($1); exit }')"
[[ "$want" =~ ^[0-9a-f]{64}$ ]] || fail "$archive is not listed in checksums.txt"
# Hash from stdin: with a file argument, sha256sum escapes a path that holds a
# backslash (every Windows RUNNER_TEMP) by prefixing the hash with "\".
if command -v sha256sum >/dev/null 2>&1; then
	got="$(sha256sum <"$work/$archive" | awk '{ print tolower($1) }')"
else
	got="$(shasum -a 256 <"$work/$archive" | awk '{ print tolower($1) }')"
fi
[ "$got" = "$want" ] || fail "the sha256 of $archive does not match checksums.txt"

bin="$dest/tokenhound$exe"
if [ "$ext" = tar.gz ]; then
	# No path reaches GNU tar: it reads an archive name with a colon before its first
	# slash (C:/Users/... under Git Bash) as host:path, and it unquotes escapes such
	# as \n in a -C directory. The archive comes on stdin and bash changes directory.
	(cd "$dest" && tar -xzf - "tokenhound$exe") <"$work/$archive" >/dev/null 2>&1 || fail "could not unpack $archive"
elif command -v unzip >/dev/null 2>&1; then
	unzip -o -q "$work/$archive" "tokenhound$exe" -d "$dest" >/dev/null 2>&1 || fail "could not unpack $archive"
else
	src="$work/$archive"
	out="$dest"
	if command -v cygpath >/dev/null 2>&1; then
		src="$(cygpath -w "$src")"
		out="$(cygpath -w "$out")"
	fi
	powershell -NoProfile -NonInteractive -Command \
		"Expand-Archive -LiteralPath '$src' -DestinationPath '$out' -Force" >/dev/null 2>&1 ||
		fail "could not unpack $archive"
fi
[ -f "$bin" ] || fail "$archive holds no tokenhound$exe"
chmod +x "$bin"
rm -rf "$work"
printf 'bin=%s\n' "$bin" >>"${GITHUB_OUTPUT:-/dev/null}"
