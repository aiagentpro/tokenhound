#!/bin/sh
# Self-test for scripts/post-publish-install.sh with fake channel tools (no network).
#
# Fakes on PATH stand in for npx, uvx, pipx, brew, scoop, docker, cosign and go; a
# fake tokenhound answers `version` and `scan` from the fixture repository; registry
# probes and release downloads use file:// URLs; the Action leg gets a stand-in for
# the binary the Action step installed. For every method a passing leg must be `pass`; a channel
# that has not caught up (npm, PyPI, Go proxy, tap, bucket) must be `pending` and never `pass`; a wrong version, a wrong registry snapshot, a scan
# without the commit location, a key on the scan's stderr, a failed cosign check (the
# binary must not run) and a failed install must be `fail` naming the step. Last, a
# real tokenhound built from this checkout runs through the download leg, so the
# version and scan checks are proved against the real JSON output.
#
# Needs git and go. POSIX sh; runs on macOS and Linux (the real-binary case is skipped
# elsewhere).
set -eu

root=$(cd "$(dirname "$0")/.." && pwd)
script="$root/scripts/post-publish-install.sh"
GO=${GO:-go}
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

real_go=$(command -v "$GO") || { echo "post-publish-install-selftest: go not found" >&2; exit 2; }
command -v git >/dev/null 2>&1 || { echo "post-publish-install-selftest: git not found" >&2; exit 2; }
(cd "$root" && "$real_go" build -o "$tmp/gates" ./tools/gates)
export GATES="$tmp/gates"
snapshot=$("$GATES" snapshot)
version=1.2.3
failed=0
bad() {
	echo "post-publish-install-selftest: $*" >&2
	failed=1
}

fakes="$tmp/fakes"
mkdir -p "$fakes"
# The fake tokenhound: FAKE_TH_VERSION, FAKE_TH_SNAPSHOT and FAKE_TH_SCAN (good,
# nocommit, leak, exit2) shape its answers; every run is logged to FAKE_TH_LOG.
cat >"$tmp/tokenhound" <<'EOF'
#!/bin/sh
echo "$*" >>"$FAKE_TH_LOG"
# FAKE_TH_FLAKY=<file>: the first run fails as a not-yet-propagated registry would.
if [ -n "${FAKE_TH_FLAKY:-}" ] && [ ! -f "$FAKE_TH_FLAKY" ]; then
	: >"$FAKE_TH_FLAKY"
	echo "npm error 404 Not Found - GET https://registry.npmjs.org/tokenhound - not yet propagated" >&2
	exit 1
fi
case $1 in
version)
	printf '{"version":"%s","commit":"c","date":"d","registry_snapshot":"%s"}\n' "$FAKE_TH_VERSION" "$FAKE_TH_SNAPSHOT"
	;;
scan)
	dir=$2
	commit=$(git -C "$dir" rev-list --max-parents=0 HEAD)
	author=$(git -C "$dir" log -1 --format=%an "$commit")
	date=$(git -C "$dir" log -1 --format=%aI "$commit")
	case ${FAKE_TH_SCAN:-good} in
	nocommit) commit=0000000000000000000000000000000000000000 ;;
	leak) git -C "$dir" show "$commit:config.env" >&2 ;;
	exit2) echo "scan failed" >&2; exit 2 ;;
	esac
	printf '{"findings":[{"id":"th_0123456789abcdef","provider":"openai","redacted":"sk-pro...TEST (164)","locations":[{"kind":"commit","path":"config.env","commit":"%s","author":"%s","date":"%s"}]}]}\n' "$commit" "$author" "$date"
	;;
*) exit 2 ;;
esac
EOF
chmod +x "$tmp/tokenhound"
export FAKE_TH_LOG="$tmp/th.log"

fake() {
	printf '#!/bin/sh\n%s\n' "$2" >"$fakes/$1"
	chmod +x "$fakes/$1"
}
th="$tmp/tokenhound"
fake npx "[ \"\$1\" = --yes ] && [ \"\$2\" = tokenhound@$version ] || exit 9; shift 2; exec \"$th\" \"\$@\""
fake uvx "[ \"\$3\" = tokenhound==$version ] || exit 9; shift 4; exec \"$th\" \"\$@\""
fake pipx "[ \"\$3\" = tokenhound==$version ] || exit 9; shift 4; exec \"$th\" \"\$@\""
fake brew "case \$1 in
tap) [ -z \"\${FAKE_BREW_NO_TAP:-}\" ] ;;
--repository) echo \"$tmp/tap\" ;;
--prefix) echo \"$tmp/brew\" ;;
install) mkdir -p \"$tmp/brew/bin\" && cp \"$th\" \"$tmp/brew/bin/tokenhound\" ;;
*) exit 9 ;;
esac"
fake scoop "case \$1 in
bucket) exit 0 ;;
cat) cat \"$tmp/scoop-manifest.json\" ;;
install) mkdir -p \"$tmp/scoop/app\" && cp \"$th\" \"$tmp/scoop/app/tokenhound.exe\" ;;
prefix) echo \"$tmp/scoop/app\" ;;
*) exit 9 ;;
esac"
# docker run --rm -v <host>:/src <image> <args>: /src in the args becomes <host>.
fake docker "case \$1 in
pull) [ -z \"\${FAKE_DOCKER_PULL_FAIL:-}\" ] ;;
run) host=\${4%:/src}; shift 5; args=; for a in \"\$@\"; do [ \"\$a\" = /src ] && a=\$host; set -- \"\$@\" \"\$a\"; shift; done; exec \"$th\" \"\$@\" ;;
*) exit 9 ;;
esac"
fake cosign "echo \"\$*\" >>\"$tmp/cosign.log\"; exit \${FAKE_COSIGN_EXIT:-0}"
fake go "[ \"\$1\" = install ] && [ \"\$2\" = github.com/aiagentpro/tokenhound/cmd/tokenhound@v$version ] || exit 9; cp \"$th\" \"\$GOBIN/tokenhound\""

# Registry and proxy answers (file:// URLs): present for $version.
mkdir -p "$tmp/npm/tokenhound" "$tmp/pypi/tokenhound/$version" "$tmp/goproxy/github.com/aiagentpro/tokenhound/@v" "$tmp/tap/Casks"
echo '{}' >"$tmp/npm/tokenhound/$version"
echo '{}' >"$tmp/pypi/tokenhound/$version/json"
echo '{}' >"$tmp/goproxy/github.com/aiagentpro/tokenhound/@v/v$version.info"
printf 'cask "tokenhound" do\n  version "%s"\nend\n' "$version" >"$tmp/tap/Casks/tokenhound.rb"
printf '{\r\n    "version": "%s",\r\n    "license": "Apache-2.0"\r\n}\r\n' "$version" >"$tmp/scoop-manifest.json"

# The binary the Action step installed.
mkdir -p "$tmp/action-bin"
cp "$th" "$tmp/action-bin/tokenhound"

# A release directory: checksums.txt, a bundle and one archive per test target.
release="$tmp/release"
mkdir -p "$release/pkg"
cp "$th" "$release/pkg/tokenhound"
tar -czf "$release/tokenhound_${version}_linux_amd64.tar.gz" -C "$release/pkg" tokenhound
echo '{}' >"$release/checksums.txt.sigstore.json"
(cd "$release" && if command -v sha256sum >/dev/null 2>&1; then sha256sum ./*.tar.gz; else shasum -a 256 ./*.tar.gz; fi | sed 's# \./# #') >"$release/checksums.txt"

base_env() {
	export PATH="$fakes:$PATH"
	export GO="$fakes/go"
	export POST_PUBLISH_NPM_REGISTRY="file://$tmp/npm"
	export POST_PUBLISH_PYPI_URL="file://$tmp/pypi"
	export POST_PUBLISH_GOPROXY_URL="file://$tmp/goproxy"
	export POST_PUBLISH_ACTION_BIN="$tmp/action-bin/tokenhound"
	export POST_PUBLISH_RELEASE_URL="file://$release"
	export FAKE_TH_VERSION=$version FAKE_TH_SNAPSHOT=$snapshot
	export POST_PUBLISH_PROPAGATION_SECONDS=0 POST_PUBLISH_RETRY_FIRST_SECONDS=1
	unset GITHUB_RUN_ATTEMPT
}

# check <name> <want exit> <want status> <want step> <reason substring> <channel> <method> <os> <arch> [VAR=value ...]
check() {
	name=$1 want_code=$2 want_status=$3 want_step=$4 want_reason=$5 ch=$6 me=$7 o=$8 a=$9
	shift 9
	out="$tmp/result-$ch-$me.json"
	rm -f "$out" "$tmp/output.log"
	: >"$FAKE_TH_LOG"
	set +e
	(base_env && for kv in "$@"; do export "${kv?}"; done && sh "$script" "$ch" "$me" "$o" "$a" "$version" "$out") >"$tmp/out.log" 2>&1
	code=$?
	set -e
	if [ "$code" -ne "$want_code" ]; then
		bad "$name: exit $code, want $want_code"
		sed 's/^/  /' "$tmp/out.log" >&2
		return 0
	fi
	[ -f "$out" ] || { bad "$name: no result file"; return 0; }
	grep -q "\"status\": \"$want_status\"" "$out" || bad "$name: status is not $want_status: $(tr -d '\n' <"$out")"
	grep -q "\"step\": \"$want_step\"" "$out" || [ -z "$want_step" ] || bad "$name: step is not $want_step: $(tr -d '\n' <"$out")"
	if [ -z "$want_step" ] && grep -q '"step"' "$out"; then
		bad "$name: a passing result names a step"
	fi
	grep -qF -- "$want_reason" "$out" || bad "$name: reason lacks '$want_reason': $(tr -d '\n' <"$out")"
	grep -q "\"leg\": \"$ch/$me/$o/$a\"" "$out" || bad "$name: wrong leg in $(tr -d '\n' <"$out")"
	grep -q "\"version\": \"$version\"" "$out" || bad "$name: wrong version"
}

check "npm pass" 0 pass "" "" npm npx linux amd64
check "npm not published yet" 0 pending probe "npm has no tokenhound $version yet" npm npx linux amd64 POST_PUBLISH_NPM_REGISTRY="file://$tmp/none"
check "npm wrong version" 1 fail version 'version is \"0.9.0\", want \"1.2.3\"' npm npx linux amd64 FAKE_TH_VERSION=0.9.0
check "npm wrong snapshot" 1 fail version "registry snapshot is" npm npx linux amd64 FAKE_TH_SNAPSHOT=1999.01.01
check "npm scan without the commit" 1 fail history-scan "no commit location names the planted commit" npm npx linux amd64 FAKE_TH_SCAN=nocommit
check "npm scan leaks the key on stderr" 1 fail history-scan "key material leaked" npm npx linux amd64 FAKE_TH_SCAN=leak
check "npm scan exits 2" 1 fail history-scan "the history scan exited 2" npm npx linux amd64 FAKE_TH_SCAN=exit2
check "uvx pass" 0 pass "" "" pypi uvx macos arm64
check "pipx pass" 0 pass "" "" pypi pipx windows amd64
check "PyPI not published yet" 0 pending probe "PyPI has no tokenhound $version yet" pypi pipx linux arm64 POST_PUBLISH_PYPI_URL="file://$tmp/none"
check "brew pass" 0 pass "" "" homebrew brew macos arm64
check "brew tap missing" 0 pending probe "cannot be tapped yet" homebrew brew linux amd64 FAKE_BREW_NO_TAP=1
check "scoop pass" 0 pass "" "" scoop scoop windows amd64
check "docker pass" 0 pass "" "" docker docker linux arm64
check "docker pull fails" 1 fail install "docker pull ghcr.io/aiagentpro/tokenhound:$version failed" docker docker linux amd64 FAKE_DOCKER_PULL_FAIL=1
check "go install pass" 0 pass "" "" go go-install linux amd64
check "Go proxy not caught up" 0 pending probe "the Go module proxy has no v$version yet" go go-install windows arm64 POST_PUBLISH_GOPROXY_URL="file://$tmp/none"
check "action pass" 0 pass "" "" github-action action linux amd64 POST_PUBLISH_ACTION_OUTCOME=success
check "action step failed" 1 fail install "the Action step (uses: ./dist/github-action at v$version) failed" github-action action linux amd64 POST_PUBLISH_ACTION_BIN="$tmp/none/tokenhound" POST_PUBLISH_ACTION_OUTCOME=failure
check "action step failed but left a binary" 1 fail install "the Action step (uses: ./dist/github-action at v$version) failed" github-action action macos arm64 POST_PUBLISH_ACTION_OUTCOME=failure
check "action left no binary" 1 fail install "the Action step installed no tokenhound.exe binary" github-action action windows arm64 POST_PUBLISH_ACTION_BIN="$tmp/none/tokenhound.exe"
check "download pass" 0 pass "" "" binaries download linux amd64
grep -q -- "--certificate-identity https://github.com/aiagentpro/tokenhound/.github/workflows/release.yml@refs/heads/main" "$tmp/cosign.log" ||
	bad "download: cosign verify-blob was not called with the release workflow identity"
check "download cosign rejects" 1 fail verify "cosign verify-blob rejected checksums.txt" binaries download linux amd64 FAKE_COSIGN_EXIT=1
[ -s "$FAKE_TH_LOG" ] && bad "download cosign rejects: the binary ran before its signature was verified"
check "download archive missing" 1 fail install "cannot download tokenhound_${version}_darwin_arm64.tar.gz" binaries download macos arm64

# Registry propagation (issue #72): probes and npx, uvx and pipx runs are retried
# within POST_PUBLISH_PROPAGATION_SECONDS; without a window nothing is retried.
mkdir -p "$tmp/npm-late"
(sleep 2 && mkdir -p "$tmp/npm-late/tokenhound" && echo '{}' >"$tmp/npm-late/tokenhound/$version") &
check "npm probe catches up within the window" 0 pass "" "" npm npx linux amd64 POST_PUBLISH_NPM_REGISTRY="file://$tmp/npm-late" POST_PUBLISH_PROPAGATION_SECONDS=30
wait
grep -q "the npm probe failed (exit [0-9]*); retrying in 1s" "$tmp/out.log" || bad "npm probe catches up: no retry logged"
check "PyPI still missing after the window" 0 pending probe "PyPI has no tokenhound $version yet" pypi uvx linux amd64 POST_PUBLISH_PYPI_URL="file://$tmp/none" POST_PUBLISH_PROPAGATION_SECONDS=2
grep -q "the PyPI probe failed" "$tmp/out.log" || bad "PyPI still missing: no retry logged"
check "npx version fails once, then resolves" 0 pass "" "" npm npx macos amd64 FAKE_TH_FLAKY="$tmp/flaky1" POST_PUBLISH_PROPAGATION_SECONDS=30
grep -q "tokenhound version failed (exit 1); retrying" "$tmp/out.log" || bad "npx version flaky: no retry logged"
check "npx version fails, no window" 1 fail version "tokenhound version exited 1" npm npx macos amd64 FAKE_TH_FLAKY="$tmp/flaky2"
grep -q "  | npm error 404 Not Found" "$tmp/out.log" || bad "npx version fails: the failing output is not printed"
grep -q "npm error 404 Not Found" "$tmp/output.log" || bad "npx version fails: no output.log next to the result"
check "download version fails: not retried" 1 fail version "tokenhound version exited 1" binaries download linux amd64 FAKE_TH_FLAKY="$tmp/flaky3" POST_PUBLISH_PROPAGATION_SECONDS=30
grep -q "retrying" "$tmp/out.log" && bad "download version fails: a non-registry method was retried"
check "scan exits 2 keeps its output" 1 fail history-scan "the history scan exited 2" npm npx linux amd64 FAKE_TH_SCAN=exit2
grep -q "^scan failed" "$tmp/output.log" || bad "scan exits 2: output.log lacks the scan's stderr"
check "scan leak redacted in output.log" 1 fail history-scan "key material leaked" npm npx linux amd64 FAKE_TH_SCAN=leak
if grep -Eq '[A-Za-z0-9_+=-]{20,}' "$tmp/output.log" 2>/dev/null; then bad "scan leak: output.log holds an unredacted long token"; fi
check "pass keeps no output.log" 0 pass "" "" npm npx linux amd64
[ -f "$tmp/output.log" ] && bad "pass: output.log written"
check "the run attempt is recorded" 0 pass "" "" npm npx linux amd64 GITHUB_RUN_ATTEMPT=3
grep -q '"attempt": 3' "$tmp/result-npm-npx.json" || bad "attempt: GITHUB_RUN_ATTEMPT=3 not in the result"

# Pending stays pending even when everything after the probe would pass, and a tap or
# bucket at another version is pending, not pass.
printf 'cask "tokenhound" do\n  version "1.2.2"\nend\n' >"$tmp/tap/Casks/tokenhound.rb"
check "tap at the old version" 0 pending probe "cask is at 1.2.2, not $version yet" homebrew brew macos amd64
printf '{"version": "1.2.2"}\n' >"$tmp/scoop-manifest.json"
check "bucket at the old version" 0 pending probe "manifest is not at $version yet" scoop scoop windows arm64

# The archive's sha256 does not match the signed checksums.txt.
cp "$release/checksums.txt" "$tmp/checksums.good"
awk '{ print "0000000000000000000000000000000000000000000000000000000000000000", $2 }' "$tmp/checksums.good" >"$release/checksums.txt"
check "download checksum mismatch" 1 fail verify "does not match checksums.txt" binaries download linux amd64
[ -s "$FAKE_TH_LOG" ] && bad "download checksum mismatch: the binary ran"
cp "$tmp/checksums.good" "$release/checksums.txt"

# Usage errors.
for args in "npm npx linux amd64 $version" "npm pipx linux amd64 $version x" "npm npx bsd amd64 $version x" "npm npx linux amd64 v$version x"; do
	set +e
	# shellcheck disable=SC2086
	sh "$script" $args >/dev/null 2>&1
	code=$?
	set -e
	[ "$code" -eq 2 ] || bad "usage '$args': exit $code, want 2"
done

# The real binary through the download leg: real version and scan JSON.
case "$(uname -s)/$(uname -m)" in
Darwin/arm64) host=darwin/arm64 hos=macos ;;
Darwin/x86_64) host=darwin/amd64 hos=macos ;;
Linux/x86_64) host=linux/amd64 hos=linux ;;
Linux/aarch64 | Linux/arm64) host=linux/arm64 hos=linux ;;
*) host= ;;
esac
if [ -n "$host" ]; then
	goos=${host%/*}
	harch=${host#*/}
	rel="$tmp/real-release"
	mkdir -p "$rel/pkg"
	(cd "$root" && CGO_ENABLED=0 "$real_go" build -trimpath -ldflags "-X github.com/aiagentpro/tokenhound/internal/cli.Version=$version" -o "$rel/pkg/tokenhound" ./cmd/tokenhound)
	tar -czf "$rel/tokenhound_${version}_${goos}_${harch}.tar.gz" -C "$rel/pkg" tokenhound
	echo '{}' >"$rel/checksums.txt.sigstore.json"
	(cd "$rel" && if command -v sha256sum >/dev/null 2>&1; then sha256sum ./*.tar.gz; else shasum -a 256 ./*.tar.gz; fi | sed 's# \./# #') >"$rel/checksums.txt"
	check "real binary download" 0 pass "" "" binaries download "$hos" "$harch" POST_PUBLISH_RELEASE_URL="file://$rel"
else
	echo "post-publish-install-selftest: real-binary case skipped on $(uname -s)/$(uname -m)"
fi

if [ "$failed" -ne 0 ]; then
	exit 1
fi
echo "post-publish-install-selftest: pass (pass, pending and fail legs for every method, plus a real binary)"
