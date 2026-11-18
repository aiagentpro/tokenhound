#!/bin/sh
# Self-test for scripts/tag-signature.sh with a fake `gh` (no network, no token).
# The fake serves GitHub-shaped JSON fixtures (ref, annotated tag object, commit with
# `verification`) and applies the script's --jq expression with jq, as gh does.
# A lightweight or annotated tag that resolves to the expected, verified commit
# passes; an unverified commit, a verified commit or verified annotated tag that is
# not the expected commit, a missing tag, a failing API call and a malformed answer
# fail with exit 1 and a message naming the tag; bad tag, repository or sha arguments
# are usage errors (exit 2).
#
# Needs jq (preinstalled on GitHub's ubuntu and macOS runners).
# POSIX sh, so it runs on macOS, Linux and Windows (Git Bash).
set -eu

if ! command -v jq >/dev/null 2>&1; then
	echo "tag-signature-selftest: jq not found; install jq to run this self-test" >&2
	exit 2
fi

root=$(cd "$(dirname "$0")/.." && pwd)
script="$root/scripts/tag-signature.sh"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

# `gh api repos/o/r/<path> --jq <expr>` answers from $FAKE_GH_DIR/<path with / as _>.
cat >"$tmp/gh" <<'EOF'
#!/bin/sh
[ "$1" = api ] && [ "$3" = --jq ] || { echo "fake gh: unexpected arguments" >&2; exit 3; }
f="$FAKE_GH_DIR/$(printf '%s' "${2#repos/o/r/}" | tr / _)"
[ -f "$f" ] || { echo "gh: Not Found (HTTP 404)" >&2; exit 1; }
jq -r "$4" "$f"
EOF
chmod +x "$tmp/gh"
export TAG_SIGNATURE_GH="$tmp/gh"
export FAKE_GH_DIR="$tmp/api"
mkdir -p "$FAKE_GH_DIR"

head=1111111111111111111111111111111111111111   # the expected commit ($GITHUB_SHA)
other=2222222222222222222222222222222222222222  # verified, but not the release commit
unsigned=7777777777777777777777777777777777777777
tagobj=3333333333333333333333333333333333333333
tagobj2=4444444444444444444444444444444444444444
put() { printf '%s\n' "$2" >"$FAKE_GH_DIR/$(printf '%s' "$1" | tr / _)"; }
ref() { put "git/ref/tags/$1" "{\"ref\":\"refs/tags/$1\",\"node_id\":\"x\",\"object\":{\"type\":\"$2\",\"sha\":\"$3\",\"url\":\"https://api.github.com/x\"}}"; }
tagobject() { put "git/tags/$1" "{\"sha\":\"$1\",\"tag\":\"t\",\"object\":{\"type\":\"$2\",\"sha\":\"$3\"},\"verification\":{\"verified\":$4,\"reason\":\"$5\",\"signature\":null,\"payload\":null}}"; }
commit() { put "git/commits/$1" "{\"sha\":\"$1\",\"message\":\"m\",\"verification\":{\"verified\":$2,\"reason\":\"$3\",\"signature\":null,\"payload\":null,\"verified_at\":null}}"; }

commit "$head" true valid
commit "$other" true valid
commit "$unsigned" false unsigned
ref v1.0.0 commit "$head"
ref v1.0.1 commit "$other"
ref v1.0.2 commit "$unsigned"
ref v1.1.0 tag "$tagobj"
tagobject "$tagobj" commit "$head" false unsigned
ref v1.2.0 tag "$tagobj2"
tagobject "$tagobj2" commit "$other" true valid
ref v1.4.0 commit not-a-sha
ref v1.5.0 tree "$head"
ref v1.6.0 commit 6666666666666666666666666666666666666666
printf 'not json\n' >"$FAKE_GH_DIR/git_ref_tags_v1.7.0"

fail=0
# expect <name> <want exit> <output substring> <args...>
expect() {
	name=$1
	want=$2
	needle=$3
	shift 3
	set +e
	sh "$script" "$@" >"$tmp/out" 2>"$tmp/err"
	got=$?
	set -e
	if [ "$got" -ne "$want" ]; then
		echo "tag-signature-selftest: $name: exit $got, want $want" >&2
		cat "$tmp/out" "$tmp/err" >&2
		fail=1
		return
	fi
	if ! grep -qF -- "$needle" "$tmp/out" "$tmp/err"; then
		echo "tag-signature-selftest: $name: output lacks '$needle'" >&2
		cat "$tmp/out" "$tmp/err" >&2
		fail=1
	fi
}

expect "lightweight tag on the verified release commit" 0 "v1.0.0 verified (commit $head, reason valid)" o/r v1.0.0 "$head"
expect "verified commit that is not the release commit" 1 "release tag v1.0.1 fails the signature check: it resolves to commit $other, not $head" o/r v1.0.1 "$head"
expect "unverified release commit" 1 "release tag v1.0.2 fails the signature check: commit $unsigned has verification.verified false (reason unsigned)" o/r v1.0.2 "$unsigned"
expect "annotated tag on the verified release commit" 0 "v1.1.0 verified (commit $head" o/r v1.1.0 "$head"
expect "verified annotated tag pointing elsewhere" 1 "release tag v1.2.0 fails the signature check: it resolves to commit $other, not $head" o/r v1.2.0 "$head"
expect "missing tag" 1 "release tag v9.9.9 fails the signature check: GitHub API lookup git/ref/tags/v9.9.9 failed: gh: Not Found (HTTP 404)" o/r v9.9.9 "$head"
expect "malformed answer" 1 "release tag v1.4.0 fails the signature check: unexpected answer" o/r v1.4.0 "$head"
expect "tag naming a tree" 1 "release tag v1.5.0 fails the signature check: refs/tags/v1.5.0 names a tree, not a commit" o/r v1.5.0 "$head"
expect "commit lookup fails" 1 "GitHub API lookup git/commits/6666666666666666666666666666666666666666 failed: gh: Not Found" o/r v1.6.0 6666666666666666666666666666666666666666
expect "API answer is not JSON" 1 "release tag v1.7.0 fails the signature check: GitHub API lookup git/ref/tags/v1.7.0 failed: jq:" o/r v1.7.0 "$head"
expect "prerelease tag accepted as a name" 1 "release tag v2.0.0-rc.1 fails the signature check" o/r v2.0.0-rc.1 "$head"
expect "tag with a path" 2 "is not a release tag" o/r "v1.0.0/../x" "$head"
expect "tag without v" 2 "is not a release tag" o/r 1.0.0 "$head"
expect "repository with three segments" 2 "usage:" o/r/x v1.0.0 "$head"
expect "repository without owner" 2 "usage:" r v1.0.0 "$head"
expect "repository named .." 2 "usage:" o/.. v1.0.0 "$head"
expect "owner named ." 2 "usage:" ./r v1.0.0 "$head"
expect "short expected sha" 2 "usage:" o/r v1.0.0 1111
expect "expected sha not hex" 2 "usage:" o/r v1.0.0 HEAD
expect "argument count" 2 "usage:" o/r v1.0.0

if [ "$fail" -ne 0 ]; then
	exit 1
fi
echo "tag-signature-selftest: pass"
