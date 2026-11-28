#!/bin/sh
# Applies the repository settings of Story 4.14 with gh. Idempotent: it reads each
# setting first and writes only what differs, so a second run changes nothing.
#
#   - Discussions enabled, with the categories Q&A, Ideas, Show and tell and Registry.
#     GitHub has no API to create a discussion category, so a missing one is printed
#     as a manual step (with its settings URL) and the run exits 1.
#   - Exactly these 20 topics (TOPICS below), in any order; extra topics are removed.
#   - GitHub Actions may create pull requests (Settings, Actions, General, Workflow
#     permissions), which release-please needs to open the release pull request. The
#     default workflow token permission stays read; jobs ask for more themselves.
#
# The maintainer runs it by hand after the repository is public (docs/releasing.md);
# CI never does. --dry-run reads everything and prints what it would change, writing
# nothing. The repository is the argument, else $GH_REPO, else aiagentpro/tokenhound.
#
# Usage: sh scripts/repo-settings.sh [--dry-run] [owner/repo]
#
# Exit codes: 0 every setting matches (or, with --dry-run, nothing else is needed),
# 1 a gh call failed or a discussion category must be created by hand, 2 usage
# error, gh missing or not logged in.
#
# $REPO_SETTINGS_GH overrides the gh binary (scripts/repo-settings-selftest.sh).
# POSIX sh, so it runs on macOS, Linux and Windows (Git Bash).
set -eu

TOPICS='ai-agents ai-security anthropic api-keys claude-code codex coding-agents cursor devsecops github-actions golang leaked-secrets llm-security mcp mcp-server openai pre-commit secret-scanning secrets-detection security'
CATEGORIES='Q&A|Ideas|Show and tell|Registry'

gh=${REPO_SETTINGS_GH:-gh}

usage() {
	echo "usage: repo-settings.sh [--dry-run] [owner/repo]" >&2
	exit 2
}

dry=0
repo=${GH_REPO:-aiagentpro/tokenhound}
case $# in
0) ;;
1)
	if [ "$1" = --dry-run ]; then dry=1; else repo=$1; fi
	;;
2)
	[ "$1" = --dry-run ] || usage
	dry=1
	repo=$2
	;;
*) usage ;;
esac
printf '%s\n' "$repo" | grep -Eqx '[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+' || usage
owner=${repo%%/*}
name=${repo#*/}

command -v "$gh" >/dev/null 2>&1 || { echo "repo-settings: gh not found (https://cli.github.com)" >&2; exit 2; }
if ! "$gh" auth status >/dev/null 2>&1; then
	echo "repo-settings: gh is not logged in; run 'gh auth login' first" >&2
	exit 2
fi

say() { printf 'repo-settings: %s\n' "$*"; }
fail() {
	echo "repo-settings: $*" >&2
	exit 1
}

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT INT TERM
changes=0
manual=0

# 1. Discussions.
has=$("$gh" api "repos/$repo" --jq .has_discussions) || fail "cannot read $repo"
if [ "$has" = true ]; then
	say "discussions: enabled (unchanged)"
elif [ "$dry" -eq 1 ]; then
	say "discussions: would enable"
	changes=$((changes + 1))
else
	"$gh" api -X PATCH "repos/$repo" -F has_discussions=true >/dev/null || fail "cannot enable discussions on $repo"
	say "discussions: enabled"
	changes=$((changes + 1))
	has=true
fi

# 2. Topics: exactly TOPICS.
printf '%s\n' $TOPICS | LC_ALL=C sort >"$tmp/want"
"$gh" api "repos/$repo/topics" --jq '.names[]' >"$tmp/have.raw" || fail "cannot read the topics of $repo"
LC_ALL=C sort "$tmp/have.raw" >"$tmp/have"
if cmp -s "$tmp/want" "$tmp/have"; then
	say "topics: the $(wc -l <"$tmp/want" | tr -d ' ') topics are set (unchanged)"
else
	add=$(LC_ALL=C comm -23 "$tmp/want" "$tmp/have" | tr '\n' ' ' | sed 's/ $//')
	remove=$(LC_ALL=C comm -13 "$tmp/want" "$tmp/have" | tr '\n' ' ' | sed 's/ $//')
	if [ "$dry" -eq 1 ]; then
		say "topics: would add: ${add:-none}; would remove: ${remove:-none}"
	else
		set --
		for t in $TOPICS; do set -- "$@" -f "names[]=$t"; done
		"$gh" api -X PUT "repos/$repo/topics" "$@" >/dev/null || fail "cannot set the topics of $repo"
		say "topics: added: ${add:-none}; removed: ${remove:-none}"
	fi
	changes=$((changes + 1))
fi

# 3. GitHub Actions may create pull requests (release-please opens the release PR).
wf=$("$gh" api "repos/$repo/actions/permissions/workflow" --jq '.default_workflow_permissions + " " + (.can_approve_pull_request_reviews|tostring)') ||
	fail "cannot read the Actions workflow permissions of $repo"
if [ "$wf" = "read true" ]; then
	say "actions: may create pull requests, default token read (unchanged)"
elif [ "$dry" -eq 1 ]; then
	say "actions: would allow creating pull requests (default token read)"
	changes=$((changes + 1))
else
	"$gh" api -X PUT "repos/$repo/actions/permissions/workflow" -f default_workflow_permissions=read -F can_approve_pull_request_reviews=true >/dev/null ||
		fail "cannot allow GitHub Actions to create pull requests on $repo"
	say "actions: allowed to create pull requests (default token read)"
	changes=$((changes + 1))
fi

# 4. Discussion categories (only readable once discussions are enabled).
if [ "$has" = true ]; then
	# shellcheck disable=SC2016 # GraphQL variables, not shell expansions.
	query='query($owner: String!, $name: String!) { repository(owner: $owner, name: $name) { discussionCategories(first: 50) { nodes { name } } } }'
	"$gh" api graphql -f "query=$query" -f "owner=$owner" -f "name=$name" --jq '.data.repository.discussionCategories.nodes[].name' >"$tmp/cats" ||
		fail "cannot read the discussion categories of $repo"
	old_ifs=$IFS
	IFS='|'
	for c in $CATEGORIES; do
		if grep -qxF -- "$c" "$tmp/cats"; then
			say "discussion category '$c': present (unchanged)"
		else
			say "discussion category '$c': missing; create it by hand at https://github.com/$repo/discussions/categories/new (GitHub has no API for it)"
			manual=$((manual + 1))
		fi
	done
	IFS=$old_ifs
else
	say "discussion categories: checked after discussions are enabled"
fi

if [ "$manual" -gt 0 ]; then
	echo "repo-settings: $manual discussion categor$([ "$manual" -eq 1 ] && echo y || echo ies) to create by hand, then run again" >&2
	exit 1
fi
if [ "$dry" -eq 1 ]; then
	say "dry run: $changes change(s) pending, nothing written"
else
	say "done: $changes change(s)"
fi
