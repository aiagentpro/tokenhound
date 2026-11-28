#!/bin/sh
# The ci-nightly issue of .github/workflows/nightly.yml (Story 4.29).
#
#   RESULTS='<toJSON(needs)>' RUN_URL=<run url> GITHUB_REPOSITORY=<owner/name> \
#     sh scripts/nightly-issue.sh
#
# When a job failed (result failure or cancelled), it comments on the open issue
# labelled ci-nightly, or opens one when none is open, listing the failed job ids and
# the run. When no job failed, it closes the open issue, if any, with a comment naming
# the passing run. Skipped jobs (behind a failed job) are not listed. Needs gh and jq;
# GH_TOKEN must allow issues: write.
#
# Exit codes: 0 done, 1 a gh call failed, 2 usage error or missing tools.
set -eu

LABEL=ci-nightly
TITLE="Nightly CI failed"

: "${RESULTS:?RESULTS (toJSON(needs)) is required}"
: "${RUN_URL:?RUN_URL is required}"
: "${GITHUB_REPOSITORY:?GITHUB_REPOSITORY is required}"
command -v gh >/dev/null 2>&1 || { echo "nightly-issue: gh not found" >&2; exit 2; }
command -v jq >/dev/null 2>&1 || { echo "nightly-issue: jq not found" >&2; exit 2; }

failed=$(printf '%s' "$RESULTS" | jq -r 'to_entries[] | select(.value.result == "failure" or .value.result == "cancelled") | "\(.key) (\(.value.result))"') ||
	{ echo "nightly-issue: RESULTS is not the needs JSON" >&2; exit 2; }
issue=$(gh issue list --repo "$GITHUB_REPOSITORY" --label "$LABEL" --state open --limit 1 --json number --jq '.[0].number // empty') || exit 1

body=$(mktemp)
trap 'rm -f "$body"' EXIT

if [ -z "$failed" ]; then
	echo "nightly-issue: every job passed"
	if [ -n "$issue" ]; then
		gh issue close "$issue" --repo "$GITHUB_REPOSITORY" --comment "The nightly run passed: $RUN_URL" || exit 1
		echo "nightly-issue: closed #$issue"
	fi
	exit 0
fi

{
	echo "The nightly run failed: $RUN_URL"
	echo
	echo "Failed jobs:"
	echo
	printf '%s\n' "$failed" | sed 's/^/- /'
} >"$body"
cat "$body"

if [ -n "$issue" ]; then
	gh issue comment "$issue" --repo "$GITHUB_REPOSITORY" --body-file "$body" || exit 1
	echo "nightly-issue: commented on #$issue"
else
	{
		echo
		echo "This issue is updated by every failing nightly run and closed by the next passing one (.github/workflows/nightly.yml)."
	} >>"$body"
	gh issue create --repo "$GITHUB_REPOSITORY" --label "$LABEL" --title "$TITLE" --body-file "$body" || exit 1
	echo "nightly-issue: opened a $LABEL issue"
fi
