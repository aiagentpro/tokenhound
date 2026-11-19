#!/usr/bin/env bash
# The pull request comment of the TokenHound Action.
#
#   comment.sh render --report <tokenhound.json> --headline <text> [--changed <file>]
#                     [--server <url>] [--repo <owner/name>] [--pr <n>]
#     Prints the comment markdown. Pure: it reads only the JSON Report and its flags.
#     --headline is the binary's --quiet headline for the whole scan, shown verbatim;
#     --changed is a file listing the config files the pull request changed.
#
#   comment.sh upsert --repo <owner/name> --pr <n> --body <file>
#     Updates the comment that starts with the marker, or creates it, through gh api.
#     Exit 0 on success, 3 when the token lacks permission, 1 on any other failure.
set -uo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck disable=SC1091 # sourced from the same directory
. "$here/common.sh"

readonly MARKER='<!-- tokenhound-action:summary -->'
readonly MAX_ROWS=50
readonly DOCS='https://github.com/aiagentpro/tokenhound/blob/main'

usage() {
	printf 'usage: comment.sh render|upsert [flags]\n' >&2
	exit 2
}

render() {
	local report="" headline="" changed="" server="" repo="" pr=""
	while [ $# -gt 0 ]; do
		[ $# -ge 2 ] || usage
		case "$1" in
		--report) report="$2" ;;
		--headline) headline="$2" ;;
		--changed) changed="$2" ;;
		--server) server="$2" ;;
		--repo) repo="$2" ;;
		--pr) pr="$2" ;;
		*) usage ;;
		esac
		shift 2
	done
	[ -f "$report" ] || usage
	local changed_text=""
	[ -n "$changed" ] && [ -f "$changed" ] && changed_text="$(cat "$changed")"
	# shellcheck disable=SC2016 # jq text, not shell expansions
	th_jq -r \
		--arg marker "$MARKER" \
		--arg headline "$headline" \
		--arg changed "$changed_text" \
		--arg server "$server" \
		--arg repo "$repo" \
		--arg pr "$pr" \
		--arg docs "$DOCS" \
		--argjson max "$MAX_ROWS" \
		"$TH_JQ"'
def cell: asc | gsub("\\|"; "\\|") | gsub("`"; "'"'"'");
def code: "`" + (asc | gsub("`"; "'"'"'") | gsub("\\|"; "\\|")) + "`";
def statusname: if .status == "live" then "Live" elif .status == "dead" then "Dead" else "Unverified" end;
def money:
  if .status == "live" then (.dollars_at_risk_per_day | cents | usd)
  elif .status != "dead" and .potential_dollars_at_risk_per_day != null
  then "potential " + (.potential_dollars_at_risk_per_day | cents | usd)
  else "-" end;
def join_prefix($p): if $p == "" or . == "" then . else $p + "/" + . end;
def where($p):
  (.path // "") as $path
  | (if .kind == "file" or .kind == "notebook" then ($path | join_prefix($p)) else $path end) as $repo_path
  | ($repo_path + (if (.line // 0) > 0 then ":" + (.line | tostring) else "" end)) as $at
  | if .kind == "commit" then "commit " + ((.commit // "")[:12]) + " " + $at
    elif .kind == "surface" then "surface " + (.surface_id // "") + " " + $at
    else $at end;
(.meta.path_prefix // "") as $prefix
| visible as $vis
| [$vis[] | select(isnew)] as $new
| [$new[] | select(live)] as $newlive
| ([$vis[] | select(isnew | not)] | length) as $baselined
| ($newlive | map(.dollars_at_risk_per_day | cents) | add // 0) as $newcents
| (if ($new | length) == 0 then "No new AI keys in this PR."
   elif ($newlive | length) > 0 then
     ($newlive | length | plural("new live key"; "new live keys")) + ", " + ($newcents | usd) + " a day at risk"
     + (($new | length) - ($newlive | length) | if . > 0 then ", plus " + plural("other new key"; "other new keys") else "" end)
   else ($new | length | plural("new AI key"; "new AI keys")) + ", none live."
   end) as $title
| [
    $marker,
    "### " + $title,
    "",
    ($headline | asc),
    "",
    (if ($new | length) > 0 then
       "| Status | Provider | Key | $/day | First location | Fix |",
       "| --- | --- | --- | --- | --- | --- |",
       ($new[:$max][] as $f
        | "| " + ($f | statusname) + " | " + ((.providers[$f.provider].name // $f.provider) | cell)
          + " | " + ($f.redacted | code) + " | " + ($f | money | cell)
          + " | " + (if ($f.locations | length) > 0 then ($f.locations[0] | where($prefix) | code) else "-" end)
          + " | " + ("tokenhound fix " + $f.id | code) + " |"),
       (if ($new | length) > $max then "", ((($new | length) - $max) | plural("more new finding"; "more new findings")) + " not listed; see the code scanning results." else empty end),
       ""
     else empty end),
    (if $baselined > 0 then
       "<details><summary>" + ($baselined | plural("existing finding"; "existing findings")) + " in the baseline</summary>",
       "",
       "These keys are in the base branch baseline file, so they are not new in this PR. They are still in the code scanning results.",
       "",
       "</details>",
       ""
     else empty end),
    ($changed | split("\n")[] | select(length > 0) | (asc) + " changed in this PR; the base branch version was used.", ""),
    ([
       (if $server != "" and $repo != "" then
          "[Code scanning results](" + $server + "/" + $repo + "/security/code-scanning?query=tool%3ATokenHound"
          + (if $pr != "" then "+pr%3A" + $pr else "" end) + ")"
        else empty end),
       "[Allow a test key](" + $docs + "/docs/schema/ignore.v1.md)",
       "[Baseline existing keys](" + $docs + "/README.md#usage)"
     ] | join(" | "))
  ] | join("\n")
' "$report"
}

upsert() {
	local repo="" pr="" body=""
	while [ $# -gt 0 ]; do
		[ $# -ge 2 ] || usage
		case "$1" in
		--repo) repo="$2" ;;
		--pr) pr="$2" ;;
		--body) body="$2" ;;
		*) usage ;;
		esac
		shift 2
	done
	[ -n "$repo" ] && [[ "$pr" =~ ^[0-9]+$ ]] && [ -f "$body" ] || usage
	local tmp err pages id
	tmp="$(mktemp -d)"
	err="$tmp/err"
	pages="$tmp/pages"
	if ! gh api --paginate "repos/$repo/issues/$pr/comments?per_page=100" >"$pages" 2>"$err"; then
		gh_failed "$err" "$tmp"
		return $?
	fi
	# shellcheck disable=SC2016 # jq text, not shell expansions
	id="$(th_jq -r --arg m "$MARKER" '.[]? | select((.body // "") | startswith($m)) | .id' "$pages" 2>/dev/null | head -n 1)"
	th_jq -Rs '{body: .}' <"$body" >"$tmp/payload"
	if [[ "$id" =~ ^[0-9]+$ ]]; then
		gh api -X PATCH "repos/$repo/issues/comments/$id" --input "$tmp/payload" >/dev/null 2>"$err" || {
			gh_failed "$err" "$tmp"
			return $?
		}
	else
		gh api -X POST "repos/$repo/issues/$pr/comments" --input "$tmp/payload" >/dev/null 2>"$err" || {
			gh_failed "$err" "$tmp"
			return $?
		}
	fi
	rm -rf "$tmp"
	return 0
}

# gh_failed maps a gh api failure to exit 3 (no permission) or 1. gh's own error
# text is never printed.
gh_failed() {
	local code=1
	if grep -Eq 'HTTP 403|HTTP 404|Resource not accessible' "$1" 2>/dev/null; then
		code=3
	fi
	rm -rf "$2"
	return "$code"
}

[ $# -ge 1 ] || usage
cmd="$1"
shift
case "$cmd" in
render) render "$@" ;;
upsert) upsert "$@" ;;
*) usage ;;
esac
