#!/bin/sh
# Docs-only path filter of the fast CI tier (.github/workflows/ci.yml, Story 4.29).
#
#   sh scripts/ci-changes.sh classify < paths     prints docs or code
#   sh scripts/ci-changes.sh github               appends code=true|false to GITHUB_OUTPUT
#
# A change is docs-only when every changed path is a Markdown file at the repository
# root or under docs/, except docs/hooks/ (internal/githook tests read those pages).
# Anything else, an empty list, or a range that cannot be computed counts as code, so
# the filter can only ever run more tests, never fewer. On a docs-only change the
# `test` job runs the tools tests (the repository content checkers) instead of the
# whole race suite; lint, the leak test and the self-scan always run.
#
# github mode reads GITHUB_EVENT_NAME and BEFORE (github.event.before on a push):
#   pull_request  diff of the checked out merge commit against its first parent (base),
#                 which needs actions/checkout with fetch-depth: 2;
#   push          diff from BEFORE to HEAD (BEFORE is fetched when missing);
#   anything else code.
#
# Exit codes: 0 done, 2 usage error.
set -eu

classify() {
	n=0
	while IFS= read -r p || [ -n "$p" ]; do
		[ -n "$p" ] || continue
		n=$((n + 1))
		case $p in
		docs/hooks/*) echo code; return 0 ;;
		docs/*.md) ;;
		*/*) echo code; return 0 ;;
		*.md) ;;
		*) echo code; return 0 ;;
		esac
	done
	if [ "$n" -eq 0 ]; then
		echo code
	else
		echo docs
	fi
}

changed() {
	case ${GITHUB_EVENT_NAME:-} in
	pull_request)
		git diff --name-only HEAD^1 HEAD
		;;
	push)
		before=${BEFORE:-}
		case $before in
		'' | *[!0]*) ;;
		*) return 1 ;;
		esac
		[ -n "$before" ] || return 1
		if ! git cat-file -e "$before^{commit}" 2>/dev/null; then
			git fetch --no-tags --quiet --depth=1 origin "$before" >/dev/null 2>&1 || return 1
		fi
		git diff --name-only "$before" HEAD
		;;
	*)
		return 1
		;;
	esac
}

case ${1:-} in
classify)
	classify
	;;
github)
	if list=$(changed 2>/dev/null); then
		kind=$(printf '%s\n' "$list" | classify)
	else
		kind=code
	fi
	echo "ci-changes: ${GITHUB_EVENT_NAME:-no event}: $kind"
	if [ "$kind" = docs ]; then code=false; else code=true; fi
	echo "code=$code" >>"${GITHUB_OUTPUT:-/dev/stdout}"
	;;
*)
	echo "usage: ci-changes.sh classify|github" >&2
	exit 2
	;;
esac
