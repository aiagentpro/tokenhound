#!/bin/sh
# Helpers for the tap-publish job in .github/workflows/release.yml (Story 4.4).
#
#   tap-publish.sh latest <tag>
#     Prints "true" when <tag> is a stable release and the highest v* tag of this
#     repository (pre-releases sort before their release), else "false" and a log line
#     on stderr. A pre-release (any "-" suffix) is never published to the stable tap or
#     bucket, and Homebrew and Scoop never move to an older release line. A failing
#     `git tag` or an empty tag list exits 1.
#
#   tap-publish.sh push <owner/repo> <path-in-repo> <source-file> <version>
#     Clones <owner/repo>, writes <source-file> to <path-in-repo>, and commits it as
#     github-actions[bot] with the message "tokenhound <version>", then pushes. Nothing
#     is committed when the file is unchanged. The token comes from $TOKEN only, is
#     used in the clone and push URLs and is never stored in .git/config.
#     $GIT_BASE (default https://github.com) lets the self-test use a local bare repo.
#
# Exit codes: 0 done, 1 a git step failed (a push failure fails the job; git's
# message is printed with the token replaced by ***) or TOKEN is missing, 2 usage.
#
# POSIX sh, so it runs on macOS, Linux and Windows (Git Bash).
set -eu

usage() {
	echo "usage: tap-publish.sh latest <tag> | push <owner/repo> <path-in-repo> <source-file> <version>" >&2
	exit 2
}

[ $# -ge 1 ] || usage
cmd=$1
shift

case $cmd in
latest)
	[ $# -eq 1 ] || usage
	tag=$1
	case $tag in
	*-*)
		echo "pre-release: $tag is not published to the Homebrew tap and Scoop bucket" >&2
		echo false
		exit 0
		;;
	esac
	if ! tags=$(git -c versionsort.suffix=- tag -l 'v*' --sort=-v:refname); then
		echo "tap-publish: git tag failed; cannot tell whether $tag is the newest release" >&2
		exit 1
	fi
	if [ -z "$tags" ]; then
		echo "tap-publish: no v* tags found; cannot tell whether $tag is the newest release" >&2
		exit 1
	fi
	highest=$(printf '%s\n' "$tags" | head -n 1)
	if [ "$highest" = "$tag" ]; then
		echo true
	else
		echo "backport: $tag is not the highest v* tag ($highest); skipping the Homebrew tap and Scoop bucket" >&2
		echo false
	fi
	;;
push)
	[ $# -eq 4 ] || usage
	repo=$1
	dest=$2
	src=$3
	version=$4
	[ -f "$src" ] || { echo "tap-publish: $src does not exist" >&2; exit 1; }
	base=${GIT_BASE:-https://github.com}
	url="$base/$repo.git"
	auth_url=$url
	token=
	case $base in
	https://*)
		if [ -z "${TOKEN:-}" ]; then
			echo "tap-publish: TOKEN is not set" >&2
			exit 1
		fi
		token=$TOKEN
		auth_url="https://x-access-token:${token}@${base#https://}/$repo.git"
		;;
	esac
	work=$(mktemp -d)
	trap 'rm -rf "$work"' EXIT
	# Runs git with stderr captured; on failure prints why, with the token masked.
	git_or_fail() {
		what=$1
		shift
		if ! git "$@" 2>"$work/git.err"; then
			echo "tap-publish: $what failed:" >&2
			if [ -n "$token" ]; then
				awk -v t="$token" '{ while ((i = index($0, t)) > 0) $0 = substr($0, 1, i - 1) "***" substr($0, i + length(t)); print }' "$work/git.err" >&2
			else
				cat "$work/git.err" >&2
			fi
			exit 1
		fi
	}
	git_or_fail "clone of $repo" clone --quiet --depth 1 "$auth_url" "$work/repo"
	git -C "$work/repo" remote set-url origin "$url"
	mkdir -p "$work/repo/$(dirname "$dest")"
	cp "$src" "$work/repo/$dest"
	git -C "$work/repo" add -- "$dest"
	if git -C "$work/repo" diff --cached --quiet; then
		echo "tap-publish: $repo already has $dest for $version"
		exit 0
	fi
	git -C "$work/repo" -c user.name="github-actions[bot]" \
		-c user.email="41898282+github-actions[bot]@users.noreply.github.com" \
		commit --quiet -m "tokenhound $version"
	git_or_fail "push to $repo" -C "$work/repo" push --quiet "$auth_url" HEAD
	echo "tap-publish: committed $dest to $repo (tokenhound $version)"
	;;
*)
	usage
	;;
esac
