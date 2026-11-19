#!/usr/bin/env bash
# Post the pull request comment (or the job summary), print the permission warnings
# and exit by the scan: 0 nothing matched fail_on, 1 something did, 2 could not run.
#
# Inputs (environment): TH_BIN, TH_SCAN_EXIT, TH_COMMENT, TH_UPLOAD_SARIF,
# TH_SARIF_OUTCOME, GH_TOKEN, GITHUB_REPOSITORY, GITHUB_SERVER_URL, RUNNER_TEMP,
# GITHUB_STEP_SUMMARY. Everything shown is computed from tokenhound.json.
set -uo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck disable=SC1091 # sourced from the same directory
. "$here/common.sh"

bin="${TH_BIN:-}"
state="$(th_state)"
report="$(th_report_dir)"
json="$report/tokenhound.json"
scan_exit="${TH_SCAN_EXIT:-2}"
pr="$(cat "$state/pr" 2>/dev/null)"
fork="$(cat "$state/fork" 2>/dev/null)"
new_only="$(cat "$state/new-only" 2>/dev/null)"

summary() {
	[ -n "${GITHUB_STEP_SUMMARY:-}" ] && cat "$1" >>"$GITHUB_STEP_SUMMARY"
	return 0
}

if [ "$scan_exit" != 0 ] && [ "$scan_exit" != 1 ]; then
	code="$(cat "$state/error-code" 2>/dev/null)"
	[[ "$code" =~ ^[a-z0-9_]+$ ]] || code=run_failed
	line="TokenHound could not run: $code"
	printf '%s\n' "$line"
	[ -n "${GITHUB_STEP_SUMMARY:-}" ] && printf '%s\n' "$line" >>"$GITHUB_STEP_SUMMARY"
	exit 2
fi

# The binary's own --quiet headline for the whole scan, byte for byte. The trusted
# base-ref files keep a pull request's config out of this call too.
flags=(--project-config "$state/tokenhound.yaml" --ignore-file "$state/ignore" --baseline "$state/baseline.json")
[ "$new_only" = true ] && flags+=(--new-only)
headline="$("$bin" report --from "$json" --format terminal --quiet --no-color --plain "${flags[@]}" 2>/dev/null | head -n 1)"

body="$state/comment.md"
bash "$here/comment.sh" render --report "$json" --headline "$headline" --changed "$state/changed" \
	--server "${GITHUB_SERVER_URL:-https://github.com}" --repo "${GITHUB_REPOSITORY:-}" --pr "$pr" >"$body" ||
	printf '%s\n' "$headline" >"$body"

if [ "$fork" = true ]; then
	summary "$body"
	th_warn "Pull request from a fork: the PR comment and SARIF upload were skipped because the token cannot get pull-requests: write or security-events: write. The summary is in the job summary."
else
	if [ "${TH_UPLOAD_SARIF:-true}" = true ] && [ "${TH_SARIF_OUTCOME:-}" = failure ]; then
		th_warn "SARIF upload failed; grant the job security-events: write (results are in $report/tokenhound.sarif)."
	fi
	if [ "${TH_COMMENT:-true}" != true ] || [ -z "$pr" ]; then
		summary "$body"
	else
		bash "$here/comment.sh" upsert --repo "${GITHUB_REPOSITORY:-}" --pr "$pr" --body "$body"
		case $? in
		0) ;;
		3)
			summary "$body"
			th_warn "Could not comment on the pull request; grant the job pull-requests: write. The summary is in the job summary."
			;;
		*)
			summary "$body"
			th_warn "Could not comment on the pull request (GitHub API error). The summary is in the job summary."
			;;
		esac
	fi
fi
exit "$scan_exit"
