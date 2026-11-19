#!/bin/sh
# Lint self-test: proves every forbidigo and depguard rule in .golangci.yml is active.
#
# Runs golangci-lint with the repo config over the fixture module in
# internal/lintcheck/testdata/src and checks the hits against
# internal/lintcheck/testdata/expect.txt. Fails if any expected hit is missing or if
# any unexpected hit appears (for example in a fixture that is allowed to break a rule).
#
# POSIX sh, so it runs on macOS, Linux and Windows (Git Bash).
set -eu

root=$(cd "$(dirname "$0")/.." && pwd)
fixtures="$root/internal/lintcheck/testdata"
lint=${GOLANGCI_LINT:-golangci-lint}

if ! command -v "$lint" >/dev/null 2>&1; then
	echo "lint-selftest: $lint not found; run 'make tools'" >&2
	exit 2
fi

out=$(mktemp)
norm="$out.n"
trap 'rm -f "$out" "$norm"' EXIT
trap 'exit 130' INT TERM

# golangci-lint exits 1 when it finds issues, which is the expected outcome here.
status=0
(
	cd "$fixtures/src"
	"$lint" run \
		--config "$root/.golangci.yml" \
		--enable-only forbidigo,depguard \
		--output.text.path stdout \
		--output.text.print-issued-lines=false \
		--output.text.colors=false \
		--show-stats=false \
		--uniq-by-line=false \
		./...
) >"$out" 2>&1 || status=$?

# --uniq-by-line=false keeps every hit, so a fixture line that breaks two rules
# proves both.

# Normalize Windows path separators and CRLF line endings.
tr '\\' '/' <"$out" | tr -d '\r' >"$norm" && mv "$norm" "$out"

if [ "$status" -ne 1 ]; then
	echo "lint-selftest: golangci-lint exited $status, want 1 (issues found)" >&2
	cat "$out" >&2
	exit 1
fi

fail=0
want_total=0
while IFS= read -r line; do
	case "$line" in '' | '#'*) continue ;; esac
	file=${line%% *}
	rest=${line#* }
	count=${rest%% *}
	needle=${rest#* }
	case "$count" in
	'' | *[!0-9]*)
		echo "lint-selftest: expect.txt: bad count \"$count\" in line: $line" >&2
		exit 2
		;;
	esac
	want_total=$((want_total + count))
	# Count hits whose line starts with "<file>:" (exact prefix, not a substring).
	got=$(awk -v p="$file:" -v n="$needle" 'index($0, p) == 1 && index($0, n) > 0 { c++ } END { print c + 0 }' "$out")
	if [ "$got" -ne "$count" ]; then
		echo "FAIL $file: want $count hit(s) containing \"$needle\", got $got" >&2
		fail=1
	else
		echo "ok   $file: $count x $needle"
	fi
done <"$fixtures/expect.txt"

got_total=$(grep -E -c '\((forbidigo|depguard)\)$' "$out" || true)
if [ "$got_total" -ne "$want_total" ]; then
	echo "FAIL total: want $want_total forbidigo/depguard hits, got $got_total" >&2
	fail=1
fi

if [ "$fail" -ne 0 ]; then
	echo "--- golangci-lint output ---" >&2
	cat "$out" >&2
	exit 1
fi
echo "lint-selftest: all $want_total expected hits found, no unexpected hits"
