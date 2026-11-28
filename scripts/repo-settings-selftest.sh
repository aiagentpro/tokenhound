#!/bin/sh
# Self-test for scripts/repo-settings.sh with a fake, stateful `gh` (no network, no
# token). The fake keeps has_discussions, the topics and the discussion categories in
# files and logs every write. It proves: not logged in exits 2; --dry-run writes
# nothing; a first run enables Discussions and sets exactly the 20 topics, and exits 1
# naming the category GitHub cannot create by API; once that category exists the run
# exits 0; a second run writes nothing; usage errors exit 2.
#
# POSIX sh, so it runs on macOS, Linux and Windows (Git Bash).
set -eu

root=$(cd "$(dirname "$0")/.." && pwd)
script="$root/scripts/repo-settings.sh"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

state="$tmp/state"
mkdir "$state"
cat >"$tmp/gh" <<'EOF'
#!/bin/sh
s=$FAKE_GH_STATE
case "$1 $2" in
"auth status") [ -f "$s/logged-in" ] && exit 0; echo "You are not logged into any GitHub hosts." >&2; exit 1 ;;
esac
[ "$1" = api ] || { echo "fake gh: unexpected $*" >&2; exit 3; }
shift
case "$1 $2" in
"repos/o/r --jq") cat "$s/has_discussions"; exit 0 ;;
"repos/o/r/topics --jq") cat "$s/topics"; exit 0 ;;
"repos/o/r/actions/permissions/workflow --jq") cat "$s/workflow"; exit 0 ;;
"-X PATCH")
	[ "$3 $4 $5" = "repos/o/r -F has_discussions=true" ] || { echo "fake gh: bad PATCH $*" >&2; exit 3; }
	echo true >"$s/has_discussions"
	echo "PATCH has_discussions" >>"$s/writes"
	exit 0 ;;
"-X PUT")
	if [ "$3" = repos/o/r/actions/permissions/workflow ]; then
		[ "$4 $5 $6 $7" = "-f default_workflow_permissions=read -F can_approve_pull_request_reviews=true" ] || { echo "fake gh: bad workflow PUT $*" >&2; exit 3; }
		echo "read true" >"$s/workflow"
		echo "PUT workflow" >>"$s/writes"
		exit 0
	fi
	[ "$3" = repos/o/r/topics ] || { echo "fake gh: bad PUT $*" >&2; exit 3; }
	shift 3
	: >"$s/topics"
	while [ $# -gt 0 ]; do
		[ "$1" = -f ] || { echo "fake gh: bad PUT field $1" >&2; exit 3; }
		printf '%s\n' "${2#names[]=}" >>"$s/topics"
		shift 2
	done
	echo "PUT topics" >>"$s/writes"
	exit 0 ;;
"graphql -f")
	[ "$(cat "$s/has_discussions")" = true ] || { echo "fake gh: discussions are disabled" >&2; exit 1; }
	cat "$s/categories"; exit 0 ;;
esac
echo "fake gh: unexpected api $*" >&2
exit 3
EOF
chmod +x "$tmp/gh"
export REPO_SETTINGS_GH="$tmp/gh" FAKE_GH_STATE="$state"
unset GH_REPO

echo false >"$state/has_discussions"
printf 'go\nsecurity\nold-topic\n' >"$state/topics"
# A new repository: read token, Actions may not create pull requests.
echo "read false" >"$state/workflow"
# The categories GitHub creates when Discussions are enabled.
printf 'Announcements\nGeneral\nIdeas\nPolls\nQ&A\nShow and tell\n' >"$state/categories"
: >"$state/writes"

fail=0
# expect <name> <want exit> <output substring> <args...>
expect() {
	name=$1
	want=$2
	needle=$3
	shift 3
	set +e
	sh "$script" "$@" >"$tmp/out" 2>&1
	got=$?
	set -e
	if [ "$got" -ne "$want" ]; then
		echo "repo-settings-selftest: $name: exit $got, want $want" >&2
		cat "$tmp/out" >&2
		fail=1
		return
	fi
	if ! grep -qF -- "$needle" "$tmp/out"; then
		echo "repo-settings-selftest: $name: output lacks '$needle'" >&2
		cat "$tmp/out" >&2
		fail=1
	fi
}
writes() { wc -l <"$state/writes" | tr -d ' '; }

expect "not logged in" 2 "not logged in" o/r
touch "$state/logged-in"
expect "usage: three arguments" 2 "usage:" --dry-run o/r extra
expect "usage: bad repository" 2 "usage:" "not a repo"
expect "usage: two arguments without --dry-run" 2 "usage:" o/r o/r

expect "dry run" 0 "would add: ai-agents ai-security anthropic api-keys" --dry-run o/r
grep -q "would remove: go old-topic$" "$tmp/out" || { echo "repo-settings-selftest: dry run does not list the topics to remove" >&2; fail=1; }
grep -qF "discussions: would enable" "$tmp/out" || { echo "repo-settings-selftest: dry run does not report discussions" >&2; fail=1; }
grep -qF "actions: would allow creating pull requests" "$tmp/out" || { echo "repo-settings-selftest: dry run does not report the Actions setting" >&2; fail=1; }
[ "$(writes)" -eq 0 ] || { echo "repo-settings-selftest: dry run wrote $(writes) setting(s)" >&2; fail=1; }

expect "first run, Registry category missing" 1 "discussion category 'Registry': missing; create it by hand at https://github.com/o/r/discussions/categories/new" o/r
[ "$(writes)" -eq 3 ] || { echo "repo-settings-selftest: first run made $(writes) write(s), want 3" >&2; fail=1; }
[ "$(cat "$state/workflow")" = "read true" ] || { echo "repo-settings-selftest: Actions not allowed to create pull requests" >&2; fail=1; }
[ "$(cat "$state/has_discussions")" = true ] || { echo "repo-settings-selftest: discussions not enabled" >&2; fail=1; }
n=$(wc -l <"$state/topics" | tr -d ' ')
[ "$n" -eq 20 ] || { echo "repo-settings-selftest: $n topics set, want exactly 20" >&2; fail=1; }
for t in security golang ai-agents codex cursor leaked-secrets mcp-server claude-code pre-commit; do
	grep -qxF "$t" "$state/topics" || { echo "repo-settings-selftest: topic $t not set" >&2; fail=1; }
done
if grep -qxF old-topic "$state/topics"; then echo "repo-settings-selftest: old-topic kept" >&2; fail=1; fi
for t in llmjacking llm sast cli secrets; do
	if grep -qxF "$t" "$state/topics"; then echo "repo-settings-selftest: dropped topic $t set" >&2; fail=1; fi
done

echo Registry >>"$state/categories"
expect "after the category is created" 0 "done: 0 change(s)" o/r
expect "second run" 0 "topics: the 20 topics are set (unchanged)" o/r
grep -qF "discussion category 'Q&A': present (unchanged)" "$tmp/out" || { echo "repo-settings-selftest: Q&A not checked" >&2; fail=1; }
grep -qF "actions: may create pull requests, default token read (unchanged)" "$tmp/out" || { echo "repo-settings-selftest: second run does not report the Actions setting unchanged" >&2; fail=1; }
[ "$(writes)" -eq 3 ] || { echo "repo-settings-selftest: later runs wrote again ($(writes) writes in all)" >&2; fail=1; }
GH_REPO=o/r expect "GH_REPO and dry run with nothing to do" 0 "dry run: 0 change(s) pending" --dry-run

if [ "$fail" -ne 0 ]; then
	echo "repo-settings-selftest: FAIL" >&2
	exit 1
fi
echo "repo-settings-selftest: ok"
