#!/bin/sh
# Self-test for scripts/tap-publish.sh with local git repositories (no network, no
# token): `latest` is true only for the highest stable v* tag (a backport and any
# pre-release are false; no tags or a failing git exit 1), `push` commits the file as github-actions[bot]
# with "tokenhound <version>", an unchanged file makes no commit, a push failure
# exits 1, and a bad argument count is a usage error (exit 2).
#
# POSIX sh, so it runs on macOS, Linux and Windows (Git Bash).
set -eu

root=$(cd "$(dirname "$0")/.." && pwd)
script="$root/scripts/tap-publish.sh"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

fail=0
check() {
	if [ "$2" != "$3" ]; then
		echo "tap-publish-selftest: $1: got '$2', want '$3'" >&2
		fail=1
	fi
}

# latest: a repository with v1.1.0, v1.2.0-rc.1, v1.2.0 and the backport v1.1.1.
src="$tmp/src"
git init --quiet "$src"
git -C "$src" -c user.name=t -c user.email=t@example.test commit --quiet --allow-empty -m init
for t in v1.1.0 v1.2.0-rc.1 v1.2.0 v1.1.1; do
	git -C "$src" tag "$t"
done
latest() { (cd "$src" && sh "$script" latest "$1" 2>"$tmp/latest.err"); }
check "highest tag" "$(latest v1.2.0)" true
check "backport" "$(latest v1.1.1)" false
grep -q "backport: v1.1.1 is not the highest v\* tag (v1.2.0)" "$tmp/latest.err" || {
	echo "tap-publish-selftest: backport log line missing" >&2
	fail=1
}
check "pre-release of a released version" "$(latest v1.2.0-rc.1)" false
git -C "$src" tag v1.3.0-rc.1
check "pre-release above the latest release" "$(latest v1.3.0-rc.1)" false
grep -q "pre-release: v1.3.0-rc.1 is not published" "$tmp/latest.err" || {
	echo "tap-publish-selftest: pre-release log line missing" >&2
	fail=1
}
notags="$tmp/notags"
git init --quiet "$notags"
set +e
(cd "$notags" && sh "$script" latest v1.0.0 >"$tmp/out" 2>"$tmp/err")
check "no tags exits 1" "$?" 1
check "no tags prints nothing on stdout" "$(cat "$tmp/out")" ""
(cd "$tmp" && GIT_DIR="$tmp/not-a-repo" sh "$script" latest v1.0.0 >"$tmp/out" 2>"$tmp/err")
check "failing git tag exits 1" "$?" 1
grep -q "git tag failed" "$tmp/err" || {
	echo "tap-publish-selftest: git failure message missing" >&2
	fail=1
}
set -e

# push: into a local bare repository with one commit (as the maintainer creates it).
mkdir -p "$tmp/base/aiagentpro"
bare="$tmp/base/aiagentpro/homebrew-tap.git"
git init --quiet --bare "$bare"
seed="$tmp/seed"
git clone --quiet "$bare" "$seed" 2>/dev/null
echo "# tap" >"$seed/README.md"
git -C "$seed" add README.md
git -C "$seed" -c user.name=m -c user.email=m@example.test commit --quiet -m init
git -C "$seed" push --quiet origin HEAD 2>/dev/null

echo 'cask "tokenhound" do' >"$tmp/tokenhound.rb"
push() { GIT_BASE="$tmp/base" sh "$script" push aiagentpro/homebrew-tap Casks/tokenhound.rb "$tmp/tokenhound.rb" "$1"; }
push 1.2.3 >/dev/null
check "commit message" "$(git -C "$bare" log -1 --format=%s)" "tokenhound 1.2.3"
check "commit author" "$(git -C "$bare" log -1 --format=%an)" "github-actions[bot]"
check "file content" "$(git -C "$bare" show HEAD:Casks/tokenhound.rb)" 'cask "tokenhound" do'
push 1.2.3 >"$tmp/out"
check "unchanged file makes no commit" "$(git -C "$bare" rev-list --count HEAD)" 2
grep -q "already has Casks/tokenhound.rb" "$tmp/out" || {
	echo "tap-publish-selftest: no-op log line missing" >&2
	fail=1
}

set +e
GIT_BASE="$tmp/base" sh "$script" push aiagentpro/missing Casks/x.rb "$tmp/tokenhound.rb" 1.2.3 >/dev/null 2>&1
check "missing repository exits 1" "$?" 1
unset TOKEN || true
sh "$script" push aiagentpro/homebrew-tap Casks/x.rb "$tmp/tokenhound.rb" 1.2.3 >"$tmp/out" 2>"$tmp/err"
check "https base without TOKEN exits 1" "$?" 1
grep -q "TOKEN is not set" "$tmp/err" || {
	echo "tap-publish-selftest: TOKEN message missing" >&2
	fail=1
}
# Built at run time so no key-shaped literal is committed (AD-16).
secret="tapcheck$$x$(date +%s)"
TOKEN=$secret GIT_BASE=https://127.0.0.1:9 sh "$script" push aiagentpro/homebrew-tap Casks/x.rb "$tmp/tokenhound.rb" 1.2.3 >"$tmp/out" 2>"$tmp/err"
check "unreachable https base exits 1" "$?" 1
if grep -q "$secret" "$tmp/out" "$tmp/err"; then
	echo "tap-publish-selftest: token appears in the output" >&2
	fail=1
fi
grep -q "clone of aiagentpro/homebrew-tap failed" "$tmp/err" || {
	echo "tap-publish-selftest: clone failure reason missing" >&2
	fail=1
}
sh "$script" push only-two args >/dev/null 2>&1
check "usage exits 2" "$?" 2
sh "$script" latest >/dev/null 2>&1
check "latest usage exits 2" "$?" 2
set -e

if [ "$fail" -ne 0 ]; then
	exit 1
fi
echo "tap-publish-selftest: pass"
