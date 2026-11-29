#!/bin/sh
# Post-publish install check of one install matrix leg (Story 4.18, AD-17).
#
# Usage: sh scripts/post-publish-install.sh <channel> <method> <os> <arch> <version> <result.json>
#
# Installs exactly <version> (X.Y.Z) of TokenHound from one channel of
# docs/data/install-matrix.yaml with one method, then:
#   1. `tokenhound version --format json` must print <version> and the registry
#      snapshot the release embeds (`gates check-version`);
#   2. a history scan of a generated fixture repository (`gates fixture`: an AD-16
#      TOKENHOUNDTEST key committed by a fixed author at a fixed date, then removed),
#      `scan <repo> --history --no-verify --include-test-keys --format json`, must exit
#      0 with exactly the planted key, with commit, author and date (`gates check-scan`,
#      which also fails if any output holds more of the key than its redacted form).
#
# Methods: npm npx; pypi uvx and pipx (`pipx run`); homebrew brew; scoop scoop; docker
# docker (linux); go go-install; github-action action (the binary the Action
# installed: post-publish.yml runs `uses: ./dist/github-action` from the release tag
# checkout with `version: X.Y.Z` first, and the Action verifies the release with cosign
# and sha256 before unpacking it to $RUNNER_TEMP/tokenhound-bin/X.Y.Z/);
# binaries download (checksums.txt, its Sigstore bundle and the archive from the
# GitHub Release: `cosign verify-blob` against the release workflow identity and the
# archive's sha256 are checked before the binary is unpacked or run).
#
# A channel that has not caught up yet is `pending`, never `pass`: npm, PyPI or the Go
# module proxy without the version, or a tap or bucket manifest at another version.
# Any other problem is `fail`, naming the step:
# probe, install, verify, version or history-scan.
#
# Right after a release, npm, PyPI and the Go module proxy can answer some runners
# before others. The registry probes, and for npx, uvx and pipx the version and scan
# runs (each resolves the package again), are retried with backoff (first delay
# POST_PUBLISH_RETRY_FIRST_SECONDS, default 15, doubling up to 120) until
# POST_PUBLISH_PROPAGATION_SECONDS have passed since the script started (default 0: no
# retry; post-publish.yml sets it). Only then is a missing version `pending` and a
# failing run `fail` (issue #72).
#
# The result is written with `gates result` to <result.json> (channel, method, os,
# arch, version, status, step, reason, and the run attempt from GITHUB_RUN_ATTEMPT, so
# the report keeps each leg's latest attempt; never key material) and printed as one
# line. On a failure the failing step's output, with every run of 20 or more key-like
# characters redacted, is kept in output.log next to <result.json> and its last lines
# are printed to stderr.
# Exit codes: 0 pass or pending, 1 fail, 2 usage error or the gates tool could not be
# built (no result written).
#
# Environment: GO (default go), GATES (a built tools/gates binary; built from this
# checkout when unset), TOKENHOUND_REPO (default aiagentpro/tokenhound). For the
# self-test (scripts/post-publish-install-selftest.sh) and mirrors:
# POST_PUBLISH_RELEASE_URL, POST_PUBLISH_NPM_REGISTRY, POST_PUBLISH_PYPI_URL,
# POST_PUBLISH_GOPROXY_URL, POST_PUBLISH_ACTION_BIN (the binary the Action step
# installed; default $RUNNER_TEMP/tokenhound-bin/<version>/tokenhound),
# POST_PUBLISH_ACTION_OUTCOME (the Action step's outcome), POST_PUBLISH_IMAGE, POST_PUBLISH_SNAPSHOT (expected registry snapshot; default:
# the one the gates tool embeds, from the tag checkout).
#
# POSIX sh, so it runs on macOS, Linux and Windows (Git Bash).
set -eu

usage() {
	echo "usage: sh scripts/post-publish-install.sh <channel> <method> <os> <arch> <version> <result.json>" >&2
	exit 2
}

[ "$#" -eq 6 ] || usage
channel=$1
method=$2
os=$3
arch=$4
version=$5
result=$6

case "$channel/$method" in
npm/npx | pypi/uvx | pypi/pipx | homebrew/brew | scoop/scoop | docker/docker | go/go-install | github-action/action | binaries/download) ;;
*) echo "post-publish-install: unknown channel and method $channel/$method" >&2; usage ;;
esac
case "$os" in macos | linux | windows) ;; *) usage ;; esac
case "$arch" in amd64 | arm64) ;; *) usage ;; esac
if ! printf '%s\n' "$version" | grep -Eq '^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.]+)?$'; then
	echo "post-publish-install: version must be X.Y.Z without v" >&2
	usage
fi

GO=${GO:-go}
repo=${TOKENHOUND_REPO:-aiagentpro/tokenhound}
release_url=${POST_PUBLISH_RELEASE_URL:-https://github.com/$repo/releases/download/v$version}
npm_registry=${POST_PUBLISH_NPM_REGISTRY:-https://registry.npmjs.org}
pypi_url=${POST_PUBLISH_PYPI_URL:-https://pypi.org/pypi}
goproxy_url=${POST_PUBLISH_GOPROXY_URL:-https://proxy.golang.org}
image=${POST_PUBLISH_IMAGE:-ghcr.io/aiagentpro/tokenhound}
identity="https://github.com/$repo/.github/workflows/release.yml@refs/heads/main"
issuer=https://token.actions.githubusercontent.com
module=github.com/aiagentpro/tokenhound
propagation=${POST_PUBLISH_PROPAGATION_SECONDS:-0}
first_delay=${POST_PUBLISH_RETRY_FIRST_SECONDS:-15}
max_delay=120
attempt=${GITHUB_RUN_ATTEMPT:-0}
for n in "$propagation" "$first_delay" "$attempt"; do
	case $n in '' | *[!0-9]*)
		echo "post-publish-install: POST_PUBLISH_PROPAGATION_SECONDS, POST_PUBLISH_RETRY_FIRST_SECONDS and GITHUB_RUN_ATTEMPT must be whole numbers" >&2
		usage
		;;
	esac
done
start=$(date +%s)

root=$(cd "$(dirname "$0")/.." && pwd)
exe=
goos=$os
[ "$os" = windows ] && exe=.exe
[ "$os" = macos ] && goos=darwin

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
trap 'exit 130' INT TERM

if [ -z "${GATES:-}" ]; then
	GATES="$work/gates$exe"
	(cd "$root" && "$GO" build -o "$GATES" ./tools/gates) || {
		echo "post-publish-install: cannot build tools/gates" >&2
		exit 2
	}
fi

# finish <status> <step> <reason>: write the result and print it.
finish() {
	"$GATES" result -o "$result" -channel "$channel" -method "$method" -os "$os" -arch "$arch" \
		-version "$version" -status "$1" -step "$2" -reason "$3" -attempt "$attempt" || exit 2
	echo "post-publish-install: $channel $method $os/$arch $version: $1${2:+ at $2}${3:+: $3}"
}

# detail is the output file of the step running now; a failure keeps it (redacted).
detail=
keep_detail() {
	[ -n "$detail" ] && [ -s "$detail" ] || return 0
	log="$(dirname "$result")/output.log"
	mkdir -p "$(dirname "$result")"
	sed -E 's/[A-Za-z0-9_+=-]{20,}/[redacted]/g' "$detail" | tail -n 200 >"$log"
	echo "post-publish-install: last lines of the failing step's output (long tokens redacted; output.log in the leg's artifact):" >&2
	tail -n 20 "$log" | sed 's/^/  | /' >&2
}
pass() { finish pass "" ""; exit 0; }
pending() { finish pending "$1" "$2"; exit 0; }
fail() { keep_detail; finish fail "$1" "$2"; exit 1; }

# retry <what> <command...>: run the command until it succeeds or the propagation
# window is over, with doubling delays; returns the last exit code.
retry() {
	what=$1
	shift
	delay=$first_delay
	[ "$delay" -ge 1 ] || delay=1
	while :; do
		"$@" && return 0
		rc=$?
		if [ $(($(date +%s) - start + delay)) -gt "$propagation" ]; then
			return "$rc"
		fi
		echo "post-publish-install: $what failed (exit $rc); retrying in ${delay}s while the release propagates" >&2
		sleep "$delay"
		delay=$((delay * 2))
		[ "$delay" -le "$max_delay" ] || delay=$max_delay
	done
}

# url_ok <url>: the URL answers 2xx (file:// for the self-test).
url_ok() { curl -fsSL --retry 2 -o /dev/null "$1" >/dev/null 2>&1; }

# oneline <file>: the file as one line, for a reason.
oneline() { tr '\r\n' '  ' <"$1" | cut -c1-240; }

sha256() {
	if command -v sha256sum >/dev/null 2>&1; then
		sha256sum <"$1" | awk '{ print tolower($1) }'
	else
		shasum -a 256 <"$1" | awk '{ print tolower($1) }'
	fi
}

bin=
# Install, or for npx, uvx and pipx (which install on first run) check the version is
# published. Sets bin for methods that leave a binary.
case $method in
npx)
	command -v npx >/dev/null 2>&1 || fail install "npx not found"
	retry "the npm probe" url_ok "$npm_registry/tokenhound/$version" || pending probe "npm has no tokenhound $version yet"
	;;
uvx | pipx)
	command -v "$method" >/dev/null 2>&1 || fail install "$method not found"
	retry "the PyPI probe" url_ok "$pypi_url/tokenhound/$version/json" || pending probe "PyPI has no tokenhound $version yet"
	;;
brew)
	command -v brew >/dev/null 2>&1 || fail install "brew not found"
	brew tap aiagentpro/tap >/dev/null 2>&1 || pending probe "the aiagentpro/tap tap cannot be tapped yet"
	cask="$(brew --repository aiagentpro/tap)/Casks/tokenhound.rb"
	[ -f "$cask" ] || pending probe "the aiagentpro/tap tap has no tokenhound cask yet"
	have=$(sed -n 's/^[[:space:]]*version "\([^"]*\)".*/\1/p' "$cask" | head -n 1)
	[ "$have" = "$version" ] || pending probe "the aiagentpro/tap cask is at ${have:-no version}, not $version yet"
	detail="$work/install.log"
	brew install aiagentpro/tap/tokenhound >"$work/install.log" 2>&1 || fail install "brew install aiagentpro/tap/tokenhound failed"
	bin="$(brew --prefix)/bin/tokenhound"
	;;
scoop)
	command -v scoop >/dev/null 2>&1 || fail install "scoop not found"
	scoop bucket add aiagentpro https://github.com/aiagentpro/scoop-bucket >/dev/null 2>&1 || true
	scoop cat aiagentpro/tokenhound >"$work/manifest.json" 2>/dev/null || pending probe "the aiagentpro scoop bucket has no tokenhound manifest yet"
	tr -d '\r' <"$work/manifest.json" | grep -Eq "\"version\"[[:space:]]*:[[:space:]]*\"$version\"" ||
		pending probe "the aiagentpro scoop bucket manifest is not at $version yet"
	detail="$work/install.log"
	scoop install aiagentpro/tokenhound >"$work/install.log" 2>&1 || fail install "scoop install aiagentpro/tokenhound failed"
	prefix=$(scoop prefix tokenhound | tr -d '\r')
	if command -v cygpath >/dev/null 2>&1; then
		prefix=$(cygpath -u "$prefix")
	fi
	bin="$prefix/tokenhound$exe"
	;;
docker)
	command -v docker >/dev/null 2>&1 || fail install "docker not found"
	detail="$work/install.log"
	docker pull "$image:$version" >"$work/install.log" 2>&1 || fail install "docker pull $image:$version failed"
	;;
go-install)
	retry "the Go proxy probe" url_ok "$goproxy_url/$module/@v/v$version.info" || pending probe "the Go module proxy has no v$version yet"
	mkdir -p "$work/gobin"
	detail="$work/install.log"
	GOBIN="$work/gobin" GOFLAGS= "$GO" install "$module/cmd/tokenhound@v$version" >"$work/install.log" 2>&1 ||
		fail install "go install $module/cmd/tokenhound@v$version failed"
	bin="$work/gobin/tokenhound$exe"
	;;
action)
	# The Action step ran before this script; a failed step is an install failure
	# (its log names the reason), even when it left a binary behind.
	if [ "${POST_PUBLISH_ACTION_OUTCOME:-}" = failure ]; then
		fail install "the Action step (uses: ./dist/github-action at v$version) failed"
	fi
	bin=${POST_PUBLISH_ACTION_BIN:-${RUNNER_TEMP:-/nonexistent}/tokenhound-bin/$version/tokenhound$exe}
	[ -f "$bin" ] || fail install "the Action step installed no tokenhound$exe binary"
	;;
download)
	ext=tar.gz
	[ "$os" = windows ] && ext=zip
	archive="tokenhound_${version}_${goos}_${arch}.$ext"
	for f in checksums.txt checksums.txt.sigstore.json "$archive"; do
		curl -fsSL --retry 3 -o "$work/$f" "$release_url/$f" >/dev/null 2>&1 || fail install "cannot download $f from the release"
	done
	command -v cosign >/dev/null 2>&1 || fail verify "cosign not found"
	detail="$work/verify.log"
	cosign verify-blob --bundle "$work/checksums.txt.sigstore.json" --certificate-identity "$identity" \
		--certificate-oidc-issuer "$issuer" "$work/checksums.txt" >"$work/verify.log" 2>&1 ||
		fail verify "cosign verify-blob rejected checksums.txt (not signed by the release workflow)"
	want=$(tr -d '\r' <"$work/checksums.txt" | awk -v n="$archive" '$2 == n || $2 == "*" n { print tolower($1); exit }')
	[ -n "$want" ] || fail verify "$archive is not listed in checksums.txt"
	[ "$(sha256 "$work/$archive")" = "$want" ] || fail verify "the sha256 of $archive does not match checksums.txt"
	mkdir -p "$work/bin"
	if [ "$ext" = tar.gz ]; then
		tar -xzf "$work/$archive" -C "$work/bin" "tokenhound$exe" >/dev/null 2>&1 || fail install "cannot unpack $archive"
	elif command -v unzip >/dev/null 2>&1; then
		unzip -o -q "$work/$archive" "tokenhound$exe" -d "$work/bin" >/dev/null 2>&1 || fail install "cannot unpack $archive"
	else
		src="$work/$archive"
		out="$work/bin"
		if command -v cygpath >/dev/null 2>&1; then
			src=$(cygpath -w "$src")
			out=$(cygpath -w "$out")
		fi
		powershell -NoProfile -NonInteractive -Command "Expand-Archive -LiteralPath '$src' -DestinationPath '$out' -Force" >/dev/null 2>&1 ||
			fail install "cannot unpack $archive"
	fi
	bin="$work/bin/tokenhound$exe"
	chmod +x "$bin" 2>/dev/null || true
	;;
esac
if [ -n "$bin" ] && [ ! -f "$bin" ]; then
	fail install "the install left no tokenhound$exe binary"
fi

# th <args...>: run the installed TokenHound.
th() {
	case $method in
	npx) npx --yes "tokenhound@$version" "$@" ;;
	uvx) uvx --refresh --from "tokenhound==$version" tokenhound "$@" ;;
	pipx) pipx run --spec "tokenhound==$version" tokenhound "$@" ;;
	docker) docker run --rm -v "$work/fixture:/src" "$image:$version" "$@" ;;
	*) "$bin" "$@" ;;
	esac
}

# The version and scan runs; npx, uvx and pipx resolve the package from npm or PyPI on
# every run, so for them a failing run is retried while the release propagates.
run_version() { th version --format json >"$work/version.json" 2>"$work/version.err"; }
run_scan() { th scan "$target" --history --no-verify --include-test-keys --format json >"$work/scan.json" 2>"$work/scan.err"; }

# 1. Version and registry snapshot.
mkdir -p "$work/fixture"
detail="$work/version.err"
set +e
case $method in
npx | uvx | pipx) retry "tokenhound version" run_version ;;
*) run_version ;;
esac
code=$?
set -e
[ "$code" -eq 0 ] || fail version "tokenhound version exited $code"
detail="$work/check.err"
if ! "$GATES" check-version -version "$version" ${POST_PUBLISH_SNAPSHOT:+-snapshot "$POST_PUBLISH_SNAPSHOT"} "$work/version.json" >/dev/null 2>"$work/check.err"; then
	fail version "$(oneline "$work/check.err")"
fi

# 2. History scan of the fixture repository. The scan's stderr is checked for key
# material and never printed.
rmdir "$work/fixture"
"$GATES" fixture -dir "$work/fixture" -o "$work/fixture.json" >/dev/null 2>"$work/check.err" ||
	fail history-scan "cannot create the fixture repository: $(oneline "$work/check.err")"
target="$work/fixture"
if [ "$method" = docker ]; then
	# The image runs as a nonroot user that does not own the fixture (its gitconfig
	# trusts mounted repositories); it must be able to read it.
	chmod -R a+rX "$work"
	target=/src
fi
detail="$work/scan.err"
set +e
case $method in
npx | uvx | pipx) retry "the history scan" run_scan ;;
*) run_scan ;;
esac
code=$?
set -e
[ "$code" -eq 0 ] || fail history-scan "the history scan exited $code, want 0"
detail="$work/check.err"
if ! "$GATES" check-scan -fixture "$work/fixture.json" -stderr "$work/scan.err" "$work/scan.json" >/dev/null 2>"$work/check.err"; then
	fail history-scan "$(oneline "$work/check.err")"
fi
pass
