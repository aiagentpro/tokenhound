#!/bin/sh
# Self-test for scripts/docker-smoke.sh without Docker, Go or a network (Story 4.7):
#   - tags: the newest stable release gets X.Y.Z, X.Y, X and latest; a backport X.Y.Z
#     and X.Y; a pre-release X.Y.Z only; a version with build metadata is refused;
#   - context: verified archives give linux_amd64/ and linux_arm64/ binaries and the
#     gitconfig; a sha256 mismatch, an archive missing from checksums.txt or from the
#     directory fails naming the archive and leaves the old context alone;
#   - check, against a fake docker: a good image passes; a missing or wrong label, a
#     root user, a wrong entrypoint or version, a scan that prints the full key, a scan
#     with no commit location, a scan that fails with HOME overridden, and a control run that also passes (no dubious-ownership
#     check) each fail and are named.
#
# POSIX sh.
set -eu

root=$(cd "$(dirname "$0")/.." && pwd)
script="$root/scripts/docker-smoke.sh"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

fail=0
check() {
	if [ "$2" != "$3" ]; then
		echo "docker-smoke-selftest: $1: got '$2', want '$3'" >&2
		fail=1
	fi
}
contains() {
	if ! grep -qF -- "$2" "$3"; then
		echo "docker-smoke-selftest: $1: '$2' not in $(cat "$3")" >&2
		fail=1
	fi
}

nl='
'
img=ghcr.io/aiagentpro/tokenhound
check "newest stable" "$(sh "$script" tags 1.2.3 true "$img")" "$img:1.2.3$nl$img:1.2$nl$img:1$nl$img:latest"
check "backport" "$(sh "$script" tags 1.1.4 false "$img")" "$img:1.1.4$nl$img:1.1"
check "pre-release" "$(sh "$script" tags 1.3.0-rc.1 false "$img")" "$img:1.3.0-rc.1"
check "pre-release never moves latest" "$(sh "$script" tags 1.3.0-rc.1 true "$img")" "$img:1.3.0-rc.1"
set +e
sh "$script" tags 1.2.3+abc true "$img" >/dev/null 2>&1
check "build metadata refused" "$?" 2
sh "$script" tags v1.2.3 true "$img" >/dev/null 2>&1
check "leading v refused" "$?" 2
sh "$script" tags 1.2.3 maybe "$img" >/dev/null 2>&1
check "latest must be true or false" "$?" 2
set -e

# context
sha() {
	if command -v sha256sum >/dev/null 2>&1; then sha256sum <"$1" | awk '{ print $1 }'; else shasum -a 256 <"$1" | awk '{ print $1 }'; fi
}
arch_dir="$tmp/archives"
mkdir -p "$arch_dir"
: >"$arch_dir/checksums.txt"
for a in amd64 arm64; do
	d="$tmp/src-$a"
	mkdir -p "$d"
	echo "binary $a" >"$d/tokenhound"
	echo license >"$d/LICENSE"
	name="tokenhound_1.2.3_linux_$a.tar.gz"
	(cd "$d" && tar -czf "$arch_dir/$name" tokenhound LICENSE)
	echo "$(sha "$arch_dir/$name")  $name" >>"$arch_dir/checksums.txt"
done
out="$tmp/ctx"
sh "$script" context "$arch_dir" 1.2.3 "$out" >/dev/null
check "amd64 binary" "$(cat "$out/linux_amd64/tokenhound")" "binary amd64"
check "arm64 binary" "$(cat "$out/linux_arm64/tokenhound")" "binary arm64"
cmp -s "$out/gitconfig" "$root/dist/docker/gitconfig" || { echo "docker-smoke-selftest: gitconfig not copied" >&2; fail=1; }
[ -x "$out/linux_amd64/tokenhound" ] || { echo "docker-smoke-selftest: binary not executable" >&2; fail=1; }

set +e
cp "$arch_dir/checksums.txt" "$tmp/good-sums"
sed 's/^[0-9a-f]\{8\}/00000000/' "$tmp/good-sums" >"$arch_dir/checksums.txt"
sh "$script" context "$arch_dir" 1.2.3 "$out" >/dev/null 2>"$tmp/err"
check "checksum mismatch exits 1" "$?" 1
contains "mismatch names the archive" "tokenhound_1.2.3_linux_amd64.tar.gz sha256 does not match" "$tmp/err"
check "old context kept" "$(cat "$out/linux_amd64/tokenhound")" "binary amd64"
grep -v linux_arm64 "$tmp/good-sums" >"$arch_dir/checksums.txt"
sh "$script" context "$arch_dir" 1.2.3 "$out" >/dev/null 2>"$tmp/err"
check "archive missing from checksums.txt exits 1" "$?" 1
contains "names the unlisted archive" "tokenhound_1.2.3_linux_arm64.tar.gz is not in checksums.txt" "$tmp/err"
cp "$tmp/good-sums" "$arch_dir/checksums.txt"
sh "$script" context "$arch_dir" 1.2.4 "$out" >/dev/null 2>"$tmp/err"
check "missing archive exits 1" "$?" 1
contains "names the missing archive" "tokenhound_1.2.4_linux_amd64.tar.gz not found" "$tmp/err"
set -e

# check, with a fake docker and a fake go (the key generator).
command -v jq >/dev/null 2>&1 || { echo "docker-smoke-selftest: jq not found" >&2; exit 2; }
fake="$tmp/fake"
mkdir -p "$fake"
cat >"$fake/go" <<'EOF'
#!/bin/sh
# Fake `go run ./tools/testkeys <template>`: a TOKENHOUNDTEST-marked key.
echo "OPENAI_API_KEY=fake-fixture-key-selftestTOKENHOUNDTEST"
EOF
cat >"$fake/docker" <<'EOF'
#!/bin/sh
# Fake docker for docker-smoke-selftest.sh; behaviour comes from FAKE_* variables.
labels() {
	cat <<L
org.opencontainers.image.source=https://github.com/aiagentpro/tokenhound
org.opencontainers.image.version=1.2.3
org.opencontainers.image.revision=abc123
org.opencontainers.image.licenses=Apache-2.0
io.modelcontextprotocol.server.name=io.github.aiagentpro/tokenhound
L
}
finding='{"findings":[{"redacted":"sk-pro...TEST (60)","locations":[{"kind":"commit","path":"config.env","commit":"c0ffee","author":"Fixture","date":"2026-01-01T00:00:00Z"}]}]}'
case "$1 $2" in
"image inspect")
	shift 2
	[ "$1" = --format ] || exit 0
	fmt=$2
	case $fmt in
	*Labels*)
		k=$(printf '%s' "$fmt" | sed 's/.*Labels "\([^"]*\)".*/\1/')
		v=$(labels | grep -v "^${FAKE_DROP_LABEL:-none}=" | awk -F= -v k="$k" '$1 == k { sub(/^[^=]*=/, ""); print }')
		if [ "$k" = "${FAKE_BAD_LABEL:-none}" ]; then v=wrong; fi
		printf '%s\n' "$v"
		;;
	*User*) echo "${FAKE_USER-65532:65532}" ;;
	*Entrypoint*) echo "${FAKE_ENTRY:-[\"/usr/bin/tokenhound\"]}" ;;
	esac
	exit 0
	;;
"buildx imagetools")
	labels | grep -v "^${FAKE_DROP_LABEL:-none}=" | jq -R 'split("=") | {(.[0]): (.[1:] | join("="))}' | jq -s -c \
		--arg u "${FAKE_USER-65532:65532}" '{config: {Labels: add, User: $u, Entrypoint: ["/usr/bin/tokenhound"]}}'
	exit 0
	;;
"volume create" | "volume rm") exit 0 ;;
"cp "* | "rm "*) exit 0 ;;
"create "*) echo fakecontainer; exit 0 ;;
esac
[ "$1" = run ] || exit 9
shift
control=false
home=false
src=
while [ $# -gt 0 ]; do
	case $1 in
	--rm) shift ;;
	-e)
		[ "$2" = GIT_CONFIG_GLOBAL=/dev/null ] && control=true
		[ "$2" = HOME=/github/home ] && home=true
		shift 2
		;;
	-v) src=${2%:/src}; shift 2 ;;
	*) break ;;
	esac
done
shift
case $1 in
version) echo "tokenhound ${FAKE_VERSION:-1.2.3}"; echo "commit abc123"; exit 0 ;;
scan)
	if [ "$control" = true ] && [ -z "${FAKE_CONTROL_PASSES:-}" ]; then
		echo "Error: not a git repository: /src" >&2
		exit 2
	fi
	if [ "$home" = true ] && [ -n "${FAKE_HOME_FAILS:-}" ]; then
		echo "Error: not a git repository: /src" >&2
		exit 2
	fi
	if [ -n "${FAKE_LEAK:-}" ] && [ -f "$src/config.env" ]; then
		git -C "$src" show HEAD~1:config.env >&2
	fi
	if [ -n "${FAKE_NO_COMMIT:-}" ]; then
		echo '{"findings":[{"redacted":"sk-pro...TEST (60)","locations":[{"kind":"file","path":"config.env"}]}]}'
	else
		echo "$finding"
	fi
	exit 0
	;;
esac
exit 9
EOF
chmod +x "$fake/go" "$fake/docker"

run_check() {
	DOCKER="$fake/docker" GO="$fake/go" sh "$script" check tokenhound:test 1.2.3 abc123 >"$tmp/out" 2>"$tmp/err"
}
set +e
run_check
check "good image passes" "$?" 0
contains "pass line" "docker-smoke: pass" "$tmp/out"
contains "bind mount used" "bind mount" "$tmp/out"

(FAKE_DROP_LABEL=io.modelcontextprotocol.server.name run_check)
check "missing label fails" "$?" 1
contains "missing label is named" "label io.modelcontextprotocol.server.name is missing" "$tmp/err"
(FAKE_DROP_LABEL=org.opencontainers.image.licenses run_check)
check "missing licenses label fails" "$?" 1
contains "missing licenses label is named" "label org.opencontainers.image.licenses is missing" "$tmp/err"
(FAKE_BAD_LABEL=org.opencontainers.image.revision run_check)
check "wrong revision label fails" "$?" 1
contains "wrong label is named" "label org.opencontainers.image.revision is 'wrong', want 'abc123'" "$tmp/err"
(FAKE_USER= run_check)
check "unset user fails" "$?" 1
contains "root user named" "(root)" "$tmp/err"
(FAKE_USER=0:0 run_check)
check "root user fails" "$?" 1
(FAKE_ENTRY='["/usr/bin/git"]' run_check)
check "wrong entrypoint fails" "$?" 1
contains "entrypoint named" "entrypoint is" "$tmp/err"
(FAKE_VERSION=1.2.2 run_check)
check "wrong version fails" "$?" 1
contains "version named" "version printed 'tokenhound 1.2.2', want 'tokenhound 1.2.3'" "$tmp/err"
(FAKE_LEAK=1 run_check)
check "full key in output fails" "$?" 1
contains "leak named" "the full fixture key appears" "$tmp/err"
if grep -q "selftestTOKENHOUNDTEST" "$tmp/err" "$tmp/out"; then
	echo "docker-smoke-selftest: the smoke printed the key" >&2
	fail=1
fi
(FAKE_NO_COMMIT=1 run_check)
check "no commit location fails" "$?" 1
contains "commit location named" "no location with commit, author and date" "$tmp/err"
(FAKE_HOME_FAILS=1 run_check)
check "scan with HOME overridden that fails fails" "$?" 1
contains "HOME override named" "bind-home scan exited 2, want 0" "$tmp/err"
(FAKE_CONTROL_PASSES=1 run_check)
check "control run that passes fails" "$?" 1
contains "volume fallback tried" "repeating on a root-owned volume" "$tmp/out"
contains "ownership check named" "dubious-ownership check never ran" "$tmp/err"

remote() {
	DOCKER="$fake/docker" sh "$script" remote-config "$img@sha256:0" linux/arm64 1.2.3 abc123 >"$tmp/out" 2>"$tmp/err"
}
remote
check "remote arm64 config passes" "$?" 0
(FAKE_DROP_LABEL=org.opencontainers.image.source remote)
check "remote missing label fails" "$?" 1
contains "remote missing label named" "label org.opencontainers.image.source is missing" "$tmp/err"
(FAKE_USER=root remote)
check "remote root user fails" "$?" 1
set -e

if [ "$fail" -ne 0 ]; then
	exit 1
fi
echo "docker-smoke-selftest: pass"
