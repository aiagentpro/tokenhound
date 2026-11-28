#!/bin/sh
# Helpers for the tap-publish job in .github/workflows/release.yml (Stories 4.4, 4.28).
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
#     is committed when the file is unchanged. Credentials, in this order (Story 4.28):
#       - $DEPLOY_KEY, an OpenSSH private key (a write deploy key of that one repo):
#         clone and push over SSH to git@github.com:<owner/repo>.git. The key is
#         written with umask 077 to a file in a fresh directory under $RUNNER_TEMP
#         (else $TMPDIR, else /tmp), removed on exit, and used only through
#         GIT_SSH_COMMAND (-i <key>, IdentitiesOnly, no agent, StrictHostKeyChecking=yes,
#         UserKnownHostsFile=scripts/github-known-hosts, no global known_hosts), never
#         through .git/config.
#       - else $TOKEN (a fine-grained token): HTTPS, the token only in the clone and
#         push URLs, never stored in .git/config. $GIT_BASE (default
#         https://github.com) lets the self-test use a local bare repo.
#
# Exit codes: 0 done, 1 a git step failed (a push failure fails the job; git's
# message is printed with the token and every line of the key replaced by ***; a
# host key that is not pinned says to update scripts/github-known-hosts), the key is
# not an OpenSSH private key or its file is not private, or neither DEPLOY_KEY nor
# TOKEN is set; 2 usage.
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
	here=$(cd "$(dirname "$0")" && pwd)
	known_hosts="$here/github-known-hosts"
	token=
	key=
	if [ -n "${DEPLOY_KEY:-}" ]; then
		case $DEPLOY_KEY in
		*"-----BEGIN OPENSSH PRIVATE KEY-----"*"-----END OPENSSH PRIVATE KEY-----"*) ;;
		*)
			echo "tap-publish: DEPLOY_KEY is not an OpenSSH private key (no BEGIN/END OPENSSH PRIVATE KEY lines)" >&2
			exit 1
			;;
		esac
		[ -f "$known_hosts" ] || { echo "tap-publish: pinned GitHub host keys $known_hosts are missing" >&2; exit 1; }
		case $known_hosts in
		*"'"*) echo "tap-publish: the path $known_hosts contains a single quote" >&2; exit 1 ;;
		esac
		url="git@github.com:$repo.git"
		auth_url=$url
	else
		base=${GIT_BASE:-https://github.com}
		url="$base/$repo.git"
		auth_url=$url
		case $base in
		https://*)
			if [ -z "${TOKEN:-}" ]; then
				echo "tap-publish: neither DEPLOY_KEY nor TOKEN is set" >&2
				exit 1
			fi
			token=$TOKEN
			auth_url="https://x-access-token:${token}@${base#https://}/$repo.git"
			;;
		esac
	fi
	work=$(mktemp -d "${RUNNER_TEMP:-${TMPDIR:-/tmp}}/tap-publish.XXXXXX")
	trap 'rm -rf "$work"' EXIT
	trap 'exit 1' HUP INT TERM
	# Strings masked in git's error output: the token and every line of the key.
	: >"$work/masks"
	[ -z "$token" ] || printf '%s\n' "$token" >>"$work/masks"
	if [ -n "${DEPLOY_KEY:-}" ]; then
		printf '%s\n' "$DEPLOY_KEY" | tr -d '\r' | grep -v -e '-----' >>"$work/masks" || true
		key="$work/deploy_key"
		(umask 077 && printf '%s\n' "$DEPLOY_KEY" | tr -d '\r' >"$key")
		perms=$(ls -ld "$key" | cut -c1-10)
		if [ "$perms" != "-rw-------" ]; then
			echo "tap-publish: the deploy key file has mode $perms, not -rw-------; ssh refuses a key others can read" >&2
			exit 1
		fi
		case $key in
		*"'"*) echo "tap-publish: the temp path $key contains a single quote" >&2; exit 1 ;;
		esac
		GIT_SSH_COMMAND="ssh -i '$key' -o IdentitiesOnly=yes -o IdentityAgent=none -o StrictHostKeyChecking=yes -o UserKnownHostsFile='$known_hosts' -o GlobalKnownHostsFile=/dev/null -o BatchMode=yes -o ConnectTimeout=30"
		export GIT_SSH_COMMAND
		unset SSH_AUTH_SOCK
	fi
	# Runs git with stderr captured; on failure prints why, with secrets masked.
	git_or_fail() {
		what=$1
		shift
		if ! git "$@" 2>"$work/git.err"; then
			echo "tap-publish: $what failed:" >&2
			awk -v masks="$work/masks" '
				FILENAME == masks { if (length($0) > 0) m[++n] = $0; next }
				{
					for (k = 1; k <= n; k++)
						while ((i = index($0, m[k])) > 0)
							$0 = substr($0, 1, i - 1) "***" substr($0, i + length(m[k]))
					print
				}' "$work/masks" "$work/git.err" >&2
			if [ -n "$key" ] && grep -q -i -e 'host key verification failed' -e 'host identification has changed' -e 'host key is known' "$work/git.err"; then
				echo "tap-publish: github.com's SSH host key is not in scripts/github-known-hosts; if GitHub rotated it, update that file from https://api.github.com/meta (ssh_keys) and check the fingerprints against GitHub's documentation" >&2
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
