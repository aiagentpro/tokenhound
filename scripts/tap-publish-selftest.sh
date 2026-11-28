#!/bin/sh
# Self-test for scripts/tap-publish.sh with local git repositories (no network, no
# token): `latest` is true only for the highest stable v* tag (a backport and any
# pre-release are false; no tags or a failing git exit 1), `push` commits the file as github-actions[bot]
# with "tokenhound <version>", an unchanged file makes no commit, a push failure
# exits 1, and a bad argument count is a usage error (exit 2).
#
# The deploy-key path (Story 4.28) runs against the same kind of local bare repo
# through a fake `ssh` on PATH that checks what the real one would (the -i key file is
# mode 600, IdentitiesOnly=yes, StrictHostKeyChecking=yes, UserKnownHostsFile is
# scripts/github-known-hosts and pins github.com) and then serves git locally. It
# covers a clone and push over SSH, a missing or malformed key, a key file that is not
# private, a host key that is not pinned (strict checking fails; the message says to
# update the pinned file), and a failure whose output would hold the key (masked).
# Needs ssh-keygen to make a throwaway key.
#
# POSIX sh, so it runs on macOS, Linux and Windows (Git Bash).
set -eu

root=$(cd "$(dirname "$0")/.." && pwd)
script="$root/scripts/tap-publish.sh"
tmp=$(mktemp -d)
unset DEPLOY_KEY TOKEN || true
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
check "https base without DEPLOY_KEY or TOKEN exits 1" "$?" 1
grep -q "neither DEPLOY_KEY nor TOKEN is set" "$tmp/err" || {
	echo "tap-publish-selftest: DEPLOY_KEY and TOKEN message missing" >&2
	fail=1
}
DEPLOY_KEY= sh "$script" push aiagentpro/homebrew-tap Casks/x.rb "$tmp/tokenhound.rb" 1.2.3 >"$tmp/out" 2>"$tmp/err"
check "empty DEPLOY_KEY and no TOKEN exits 1" "$?" 1
grep -q "neither DEPLOY_KEY nor TOKEN is set" "$tmp/err" || {
	echo "tap-publish-selftest: empty DEPLOY_KEY is not treated as missing" >&2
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
# push over SSH with a deploy key, through a fake ssh that serves the bare repos above.
fakebin="$tmp/fakebin"
mkdir -p "$fakebin"
cat >"$fakebin/ssh" <<'FAKE'
#!/bin/sh
# Fake ssh for tap-publish-selftest.sh: checks the options the real ssh would get,
# then runs git's upload-pack or receive-pack against $FAKE_SSH_BASE.
printf '%s\n' "$*" >>"$FAKE_SSH_LOG"
key= khf= strict= ido=
while [ $# -gt 0 ]; do
	case $1 in
	-i) key=$2; shift 2 ;;
	-o)
		case $2 in
		UserKnownHostsFile=*) khf=${2#*=} ;;
		StrictHostKeyChecking=*) strict=${2#*=} ;;
		IdentitiesOnly=*) ido=${2#*=} ;;
		esac
		shift 2
		;;
	-p | -l | -F) shift 2 ;;
	-*) shift ;;
	*) break ;;
	esac
done
host=$1
shift
die() { echo "fake ssh: $*" >&2; exit 255; }
[ "$host" = "git@github.com" ] || die "host $host"
[ -f "$key" ] || die "no key file"
[ "$(ls -ld "$key" | cut -c1-10)" = "-rw-------" ] || die "Permissions for '$key' are too open."
[ "$ido" = yes ] || die "IdentitiesOnly=$ido"
[ "$strict" = yes ] || die "StrictHostKeyChecking=$strict"
[ "$khf" = "$FAKE_SSH_PINNED" ] || die "UserKnownHostsFile=$khf"
grep -q '^github.com ssh-ed25519 ' "$khf" || die "github.com not pinned"
case ${FAKE_SSH_MODE:-ok} in
hostkey)
	echo "No ED25519 host key is known for github.com and you have requested strict checking." >&2
	echo "Host key verification failed." >&2
	exit 255
	;;
leak)
	cat "$key" >&2
	exit 255
	;;
esac
cmd=$*
cd "$FAKE_SSH_BASE" || die "no base"
eval "exec git ${cmd#git-}"
FAKE
chmod +x "$fakebin/ssh"
ssh-keygen -q -t ed25519 -N '' -C tap-publish-selftest -f "$tmp/deploy" >/dev/null
deploy_key=$(cat "$tmp/deploy")
# A line from the middle of the key, to look for in any output.
key_line=$(sed -n 3p "$tmp/deploy")
export FAKE_SSH_LOG="$tmp/ssh.log" FAKE_SSH_BASE="$tmp/base" FAKE_SSH_PINNED="$root/scripts/github-known-hosts"
no_key_in() {
	if grep -F -q -e "$key_line" "$@"; then
		echo "tap-publish-selftest: $what: the deploy key appears in the output" >&2
		fail=1
	fi
}
sshpush() {
	PATH="$fakebin:$PATH" DEPLOY_KEY=$deploy_key TOKEN=unused GIT_BASE=https://127.0.0.1:9 RUNNER_TEMP="$tmp/runner" \
		sh "$script" push aiagentpro/homebrew-tap Casks/tokenhound.rb "$tmp/tokenhound.rb" "$1" >"$tmp/out" 2>"$tmp/err"
}
mkdir -p "$tmp/runner"
: >"$FAKE_SSH_LOG"
echo 'cask "tokenhound" do # 1.2.4' >"$tmp/tokenhound.rb"
sshpush 1.2.4
check "push over ssh exits 0" "$?" 0
check "ssh commit message" "$(git -C "$bare" log -1 --format=%s)" "tokenhound 1.2.4"
check "ssh file content" "$(git -C "$bare" show HEAD:Casks/tokenhound.rb)" 'cask "tokenhound" do # 1.2.4'
check "ssh used for clone and push" "$(grep -c "git@github.com" "$FAKE_SSH_LOG")" 2
grep -q "UserKnownHostsFile=$root/scripts/github-known-hosts" "$FAKE_SSH_LOG" || {
	echo "tap-publish-selftest: the pinned host keys file is not passed to ssh" >&2
	fail=1
}
grep -q "GlobalKnownHostsFile=/dev/null" "$FAKE_SSH_LOG" || {
	echo "tap-publish-selftest: the global known_hosts file is not disabled" >&2
	fail=1
}
check "key file removed after the run" "$(ls -A "$tmp/runner")" ""
what="push over ssh"
no_key_in "$tmp/out" "$tmp/err"
sshpush 1.2.4
check "ssh unchanged file exits 0" "$?" 0
grep -q "already has Casks/tokenhound.rb" "$tmp/out" || {
	echo "tap-publish-selftest: ssh no-op log line missing" >&2
	fail=1
}

FAKE_SSH_MODE=hostkey sshpush 1.2.5
check "host key not pinned exits 1" "$?" 1
grep -q "update that file from https://api.github.com/meta" "$tmp/err" || {
	echo "tap-publish-selftest: host key message does not say to update the pinned file" >&2
	fail=1
}
check "host key failure leaves no key file" "$(ls -A "$tmp/runner")" ""

echo 'cask "tokenhound" do # 1.2.6' >"$tmp/tokenhound.rb"
FAKE_SSH_MODE=leak sshpush 1.2.6
check "ssh failure exits 1" "$?" 1
grep -q "clone of aiagentpro/homebrew-tap failed" "$tmp/err" || {
	echo "tap-publish-selftest: ssh clone failure reason missing" >&2
	fail=1
}
grep -q '\*\*\*' "$tmp/err" || {
	echo "tap-publish-selftest: key lines in git's output are not masked" >&2
	fail=1
}
what="ssh failure that prints the key"
no_key_in "$tmp/out" "$tmp/err"

PATH="$fakebin:$PATH" DEPLOY_KEY="not a key $key_line" sh "$script" push aiagentpro/homebrew-tap Casks/x.rb "$tmp/tokenhound.rb" 1.2.3 >"$tmp/out" 2>"$tmp/err"
check "malformed DEPLOY_KEY exits 1" "$?" 1
grep -q "DEPLOY_KEY is not an OpenSSH private key" "$tmp/err" || {
	echo "tap-publish-selftest: malformed key message missing" >&2
	fail=1
}
what="malformed key"
no_key_in "$tmp/out" "$tmp/err"

# A filesystem that ignores the umask: a fake ls reports the key file as world-readable.
lsbin="$tmp/lsbin"
mkdir -p "$lsbin"
printf '#!/bin/sh\necho "-rw-r--r--  1 u g 0 Nov 28 00:00 $2"\n' >"$lsbin/ls"
chmod +x "$lsbin/ls"
ssh_calls=$(wc -l <"$FAKE_SSH_LOG" | tr -d " ")
PATH="$lsbin:$fakebin:$PATH" DEPLOY_KEY=$deploy_key RUNNER_TEMP="$tmp/runner" \
	sh "$script" push aiagentpro/homebrew-tap Casks/x.rb "$tmp/tokenhound.rb" 1.2.3 >"$tmp/out" 2>"$tmp/err"
check "key file not private exits 1" "$?" 1
grep -q "has mode -rw-r--r--, not -rw-------" "$tmp/err" || {
	echo "tap-publish-selftest: key file mode message missing" >&2
	fail=1
}
check "bad key mode leaves no key file" "$(ls -A "$tmp/runner")" ""
what="bad key file mode"
no_key_in "$tmp/out" "$tmp/err"
check "bad key mode never reaches ssh" "$(wc -l <"$FAKE_SSH_LOG" | tr -d " ")" "$ssh_calls"

sh "$script" push only-two args >/dev/null 2>&1
check "usage exits 2" "$?" 2
sh "$script" latest >/dev/null 2>&1
check "latest usage exits 2" "$?" 2
set -e

if [ "$fail" -ne 0 ]; then
	exit 1
fi
echo "tap-publish-selftest: pass"
