#!/usr/bin/env bash
# Scan the pull request with the verified binary and set the step outputs.
#
# The project config, ignore file and baseline come from the base commit (git show
# into the state directory), never from the pull request, so a pull request cannot
# silence its own leak. A file the base commit lacks gets an empty stand-in (the
# baseline stand-in is a path that does not exist: no baseline).
#
# Inputs (environment): TH_BIN, TH_PATH, TH_NEW_ONLY, GITHUB_EVENT_PATH, RUNNER_TEMP,
# GITHUB_OUTPUT. Outputs: scan-exit, report-dir, grade, live-count, new-count,
# dollars-at-risk-per-day, fork, pr. The step itself always exits 0; finish.sh exits
# by the scan.
set -uo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck disable=SC1091 # sourced from the same directory
. "$here/common.sh"

bin="${TH_BIN:?TH_BIN is not set}"
path="${TH_PATH:-.}"
new_only="${TH_NEW_ONLY:-false}"
state="$(th_state)"
report="$(th_report_dir)"
rm -rf "$state" "$report"
mkdir -p "$state" "$report"
th_out report-dir "$report"

# could_not_run records a run failure for finish.sh and ends this step.
could_not_run() {
	local c="${1:-}"
	[[ "$c" =~ ^[a-z0-9_]+$ ]] || c=run_failed
	printf '%s\n' "$c" >"$state/error-code"
	th_out scan-exit 2
	exit 0
}

# Pull request facts from the event payload.
event="${GITHUB_EVENT_PATH:-}"
base=
from_push=false
pr=
fork=false
if [ -n "$event" ] && [ -f "$event" ]; then
	base="$(th_jq -r '.pull_request.base.sha // empty' "$event" 2>/dev/null)"
	pr="$(th_jq -r '.pull_request.number // empty' "$event" 2>/dev/null)"
	if [ -n "$pr" ]; then
		head_repo="$(th_jq -r '.pull_request.head.repo.full_name // empty' "$event" 2>/dev/null)"
		base_repo="$(th_jq -r '.pull_request.base.repo.full_name // empty' "$event" 2>/dev/null)"
		[ "$head_repo" = "$base_repo" ] || fork=true
	elif [ -z "$base" ]; then
		before="$(th_jq -r '.before // empty' "$event" 2>/dev/null)"
		if ! [[ "$before" =~ ^0+$ ]]; then
			base="$before"
			from_push=true
		fi
	fi
fi
[[ "$pr" =~ ^[0-9]+$ ]] || pr=
th_out pr "$pr"
th_out fork "$fork"
printf '%s\n' "$pr" >"$state/pr"
printf '%s\n' "$fork" >"$state/fork"

[ -e "$path" ] || could_not_run path_not_found
dir="$path"
[ -d "$dir" ] || dir="$(dirname "$path")"
git -C "$dir" rev-parse --is-inside-work-tree >/dev/null 2>&1 || could_not_run not_git_repo
prefix="$(git -C "$dir" rev-parse --show-prefix 2>/dev/null)" || could_not_run not_git_repo

# Without a pull request or push base, the checked out commit is the base: its config
# is used and no history is scanned.
if [ -z "$base" ]; then
	base="$(git -C "$dir" rev-parse HEAD 2>/dev/null)" || could_not_run invalid_ref
fi
[[ "$base" =~ ^[0-9a-f]{40}([0-9a-f]{24})?$ ]] || could_not_run invalid_ref
if [ "$(git -C "$dir" rev-parse --is-shallow-repository 2>/dev/null)" = true ]; then
	git -C "$dir" fetch --no-tags --quiet --unshallow origin >/dev/null 2>&1 ||
		th_warn "The checkout is shallow and could not be deepened; use actions/checkout with fetch-depth: 0 so history since the base commit is scanned."
fi
if ! git -C "$dir" cat-file -e "$base^{commit}" 2>/dev/null; then
	if ! git -C "$dir" fetch --no-tags --quiet origin "$base" >/dev/null 2>&1; then
		# A force push leaves .before unreachable: scan from the checked out commit.
		[ "$from_push" = true ] || could_not_run invalid_ref
		th_warn "The push base commit cannot be fetched (force push?); the checked out commit was used as the base."
		base="$(git -C "$dir" rev-parse HEAD 2>/dev/null)" || could_not_run invalid_ref
	fi
fi

# Workflow commands from base_scalar, which runs in a command substitution, reach
# the real stdout through fd 3.
exec 3>&1

# base_scalar prints the top-level scalar key of the base config, unquoted, when it
# is a relative path that stays inside the root; else nothing (a rejected value gets
# one warning naming the key).
base_scalar() {
	local v
	v="$(tr -d '\r' <"$state/tokenhound.yaml" | sed -n "s/^$1:[[:space:]]*//p" | head -n 1)"
	v="$(printf '%s' "$v" | sed -e 's/[[:space:]]#.*$//' -e 's/[[:space:]]*$//')"
	case "$v" in
	\"*\") v="${v#\"}" v="${v%\"}" ;;
	\'*\') v="${v#\'}" v="${v%\'}" ;;
	esac
	v="${v#./}"
	case "$v" in
	"") return 0 ;;
	/* | *..* | *\\* | [A-Za-z]:*)
		th_warn "$1 in the base tokenhound.yaml is not a relative path inside the scan root; the default file was used." >&3
		return 0
		;;
	esac
	printf '%s' "$v"
}

config_rel=tokenhound.yaml
git -C "$dir" show "$base:$prefix$config_rel" >"$state/tokenhound.yaml" 2>/dev/null || : >"$state/tokenhound.yaml"
ignore_rel="$(base_scalar ignore_file)"
ignore_rel="${ignore_rel:-.tokenhound-ignore}"
baseline_rel="$(base_scalar baseline)"
baseline_rel="${baseline_rel:-.tokenhound-baseline.json}"
git -C "$dir" show "$base:$prefix$ignore_rel" >"$state/ignore" 2>/dev/null || : >"$state/ignore"
baseline_file="$state/baseline.json"
git -C "$dir" show "$base:$prefix$baseline_rel" >"$baseline_file" 2>/dev/null || rm -f "$baseline_file"

# Which of the three files the pull request changed (named in the comment).
: >"$state/changed"
for rel in "$config_rel" "$ignore_rel" "$baseline_rel"; do
	git -C "$dir" diff --quiet "$base" HEAD -- ":(top)$prefix$rel" >/dev/null 2>&1
	[ $? -eq 1 ] && printf '%s\n' "$prefix$rel" >>"$state/changed"
done

# The trusted flags every binary call takes.
trusted=(--project-config "$state/tokenhound.yaml" --ignore-file "$state/ignore" --baseline "$baseline_file")
extra=()
[ "$new_only" = true ] && extra+=(--new-only)
printf '%s\n' "$new_only" >"$state/new-only"

"$bin" scan "$path" --since "$base" --format sarif,json -o "$report" "${trusted[@]}" ${extra[@]+"${extra[@]}"}
code=$?
json="$report/tokenhound.json"
case "$code" in
0 | 1) ;;
*)
	could_not_run "$(th_jq -r '.warnings[0].code // empty' "$json" 2>/dev/null | head -n 1)"
	;;
esac
[ -f "$json" ] || could_not_run run_failed

# Annotations: workflow commands on stdout, at most 10 per level (the binary caps).
"$bin" report --from "$json" --format gha --quiet "${trusted[@]}" ${extra[@]+"${extra[@]}"} || true

th_out scan-exit "$code"
th_out grade "$(th_jq -r '.grade // ""' "$json")"
th_out live-count "$(th_jq -r "$TH_JQ"' visible | map(select(live)) | length' "$json")"
th_out new-count "$(th_jq -r "$TH_JQ"' visible | map(select(isnew)) | length' "$json")"
th_out dollars-at-risk-per-day "$(th_jq -r "$TH_JQ"' visible | map(select(live) | .dollars_at_risk_per_day | cents) | add // 0 | decimal' "$json")"
exit 0
