#!/bin/sh
# Release tag signature check for the tag-signature job in .github/workflows/release.yml
# (Story 4.12). Runs before anything is built or published.
#
#   tag-signature.sh <owner/repo> <tag> <expected commit sha>
#
# The tag passes only when the commit it resolves to (directly for a lightweight tag,
# through the tag object for an annotated tag) is <expected commit sha>, the commit
# of the push that triggered the release run ($GITHUB_SHA: release-please tags that
# commit, the merge of the reviewed release PR), and that commit has
# `verification.verified: true` in the GitHub API (the web-flow signature GitHub puts
# on the merge). A verified commit or annotated tag that points anywhere else fails.
# Every failure names the tag and what failed.
#
# It reads the GitHub REST API through `gh api` (GH_TOKEN from the job, contents
# read). $TAG_SIGNATURE_GH (default gh) lets the self-test use a fake.
#
# Exit codes: 0 verified, 1 not verified or the API lookup failed, 2 usage.
#
# POSIX sh, so it runs on macOS, Linux and Windows (Git Bash).
set -euf

usage() {
	echo "usage: tag-signature.sh <owner/repo> <tag> <expected commit sha>" >&2
	exit 2
}

[ $# -eq 3 ] || usage
repo=$1
tag=$2
want=$3
gh=${TAG_SIGNATURE_GH:-gh}

# The values go into API paths and comparisons: allow only plain names.
case $repo in
*/*/* | *[!A-Za-z0-9._/-]*) usage ;;
*/*) ;;
*) usage ;;
esac
for seg in "${repo%%/*}" "${repo#*/}"; do
	case $seg in
	'' | . | ..) usage ;;
	esac
done
case $tag in
v[0-9]*) ;;
*) echo "tag-signature: $tag is not a release tag (want vX.Y.Z)" >&2; exit 2 ;;
esac
case $tag in
*[!A-Za-z0-9.+-]*) echo "tag-signature: $tag is not a release tag (want vX.Y.Z)" >&2; exit 2 ;;
esac

is_sha() {
	case $1 in
	'' | *[!0-9a-f]*) return 1 ;;
	esac
	[ ${#1} -eq 40 ]
}
is_sha "$want" || usage

fail() {
	echo "tag-signature: release tag $tag fails the signature check: $1" >&2
	exit 1
}

errfile=$(mktemp)
trap 'rm -f "$errfile"' EXIT

# api <path> <jq> prints the one-line answer, or fails naming the lookup and the
# first line gh wrote to stderr.
api() {
	if ! out=$("$gh" api "repos/$repo/$1" --jq "$2" 2>"$errfile"); then
		reason=$(head -n 1 "$errfile" | tr -d '\r')
		fail "GitHub API lookup $1 failed: ${reason:-no error output}"
	fi
	printf '%s\n' "$out" | head -n 1
}

# The ref names a commit (lightweight tag) or a tag object (annotated tag).
line=$(api "git/ref/tags/$tag" '.object.type + " " + .object.sha')
type=${line%% *}
sha=${line#* }
is_sha "$sha" || fail "unexpected answer for refs/tags/$tag"

depth=0
while [ "$type" = tag ]; do
	depth=$((depth + 1))
	[ "$depth" -le 5 ] || fail "more than 5 nested tag objects"
	line=$(api "git/tags/$sha" '.object.type + " " + .object.sha')
	type=${line%% *}
	sha=${line#* }
	is_sha "$sha" || fail "unexpected answer for a tag object"
done

[ "$type" = commit ] || fail "refs/tags/$tag names a $type, not a commit"
[ "$sha" = "$want" ] || fail "it resolves to commit $sha, not $want, the commit that triggered this release run"

line=$(api "git/commits/$sha" '(.verification.verified | tostring) + " " + (.verification.reason // "none")')
# shellcheck disable=SC2086 # split the one-line answer into fields (set -f is on)
set -- $line
[ $# -eq 2 ] || fail "unexpected answer for commit $sha"
if [ "$1" = true ]; then
	echo "tag-signature: $tag verified (commit $sha, reason $2)"
	exit 0
fi
fail "commit $sha has verification.verified $1 (reason $2); release commits must carry a GitHub-verified signature"
