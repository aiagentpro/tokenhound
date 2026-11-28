#!/bin/sh
# Self-test of scripts/nightly-issue.sh with a fake `gh` that logs every call (no
# network, no token). It proves: a failure with no open ci-nightly issue opens one
# naming the failed and cancelled jobs, not the skipped or passing ones; a failure with
# an open issue comments on it; a passing run closes the open issue; a passing run
# with no open issue makes no write; bad RESULTS exits 2. POSIX sh.
set -eu

root=$(cd "$(dirname "$0")/.." && pwd)
script="$root/scripts/nightly-issue.sh"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
command -v jq >/dev/null 2>&1 || { echo "nightly-issue-selftest: jq not found" >&2; exit 2; }

cat >"$tmp/gh" <<'EOF'
#!/bin/sh
log=$FAKE_GH_LOG
case "$1 $2" in
"issue list")
	echo "list $*" >>"$log"
	cat "$FAKE_GH_OPEN"
	exit 0 ;;
"issue create" | "issue comment" | "issue close")
	echo "$1 $2 $*" >>"$log"
	while [ $# -gt 0 ]; do
		if [ "$1" = --body-file ]; then cat "$2" >>"$log"; fi
		shift
	done
	exit 0 ;;
esac
echo "fake gh: unexpected $*" >&2
exit 3
EOF
chmod +x "$tmp/gh"

fails=0
fail() {
	echo "FAIL: $*" >&2
	fails=$((fails + 1))
}

failing='{"test":{"result":"failure","outputs":{}},"fuzz-short":{"result":"cancelled","outputs":{}},"npm":{"result":"skipped","outputs":{}},"lint":{"result":"success","outputs":{}}}'
passing='{"test":{"result":"success","outputs":{}},"npm":{"result":"success","outputs":{}}}'

run() {
	log="$tmp/log"
	: >"$log"
	printf '%s' "$2" >"$tmp/open"
	set +e
	PATH="$tmp:$PATH" FAKE_GH_LOG="$log" FAKE_GH_OPEN="$tmp/open" RESULTS=$1 \
		RUN_URL=https://example.invalid/run/1 GITHUB_REPOSITORY=o/r sh "$script" >"$tmp/out" 2>&1
	code=$?
	set -e
}

run "$failing" ""
[ "$code" -eq 0 ] || fail "failure, no issue: exit $code"
grep -q '^issue create .*--label ci-nightly' "$tmp/log" || fail "failure, no issue: no labelled issue created"
grep -q '^- test (failure)$' "$tmp/log" || fail "failure, no issue: failed job not listed"
grep -q '^- fuzz-short (cancelled)$' "$tmp/log" || fail "failure, no issue: cancelled job not listed"
if grep -q 'npm\|lint' "$tmp/log"; then fail "failure, no issue: skipped or passing job listed"; fi
grep -q 'https://example.invalid/run/1' "$tmp/log" || fail "failure, no issue: run url missing"

run "$failing" "42"
[ "$code" -eq 0 ] || fail "failure, open issue: exit $code"
grep -q '^issue comment .*42' "$tmp/log" || fail "failure, open issue: no comment on #42"
if grep -q '^issue create' "$tmp/log"; then fail "failure, open issue: opened a second issue"; fi

run "$passing" "42"
[ "$code" -eq 0 ] || fail "pass, open issue: exit $code"
grep -q '^issue close .*42' "$tmp/log" || fail "pass, open issue: #42 not closed"

run "$passing" ""
[ "$code" -eq 0 ] || fail "pass, no issue: exit $code"
if grep -q '^issue \(create\|comment\|close\)' "$tmp/log"; then fail "pass, no issue: wrote something"; fi

run "not json" ""
[ "$code" -eq 2 ] || fail "bad RESULTS: exit $code, want 2"

if [ "$fails" -ne 0 ]; then
	echo "nightly-issue-selftest: $fails failure(s)" >&2
	exit 1
fi
echo "nightly-issue-selftest: pass"
