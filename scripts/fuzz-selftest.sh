#!/bin/sh
# Self-test of scripts/fuzz.sh: in a scratch module, a real fuzz target runs and
# passes, while a target excluded by a build tag or with the wrong signature fails
# instead of passing with "no fuzz tests to fuzz". POSIX sh (works in Git Bash).
# GO selects the go command (default: go).
set -eu

go_cmd=${GO:-go}
here=$(cd "$(dirname "$0")" && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
trap 'exit 130' INT TERM

mkdir -p "$tmp/scripts" "$tmp/p" "$tmp/r"
cp "$here/fuzz.sh" "$tmp/scripts/fuzz.sh"
cat >"$tmp/go.mod" <<'MOD'
module example.com/fuzzselftest

go 1.22
MOD
cat >"$tmp/p/ok_test.go" <<'SRC'
package p

import "testing"

func FuzzOK(f *testing.F) { f.Fuzz(func(t *testing.T, b []byte) {}) }
SRC
cat >"$tmp/p/tagged_test.go" <<'SRC'
//go:build never

package p

import "testing"

func FuzzTagged(f *testing.F) { f.Fuzz(func(t *testing.T, b []byte) {}) }
SRC
cat >"$tmp/r/bad_test.go" <<'SRC'
package r

import "testing"

func FuzzBad(t *testing.T) {}
SRC
(cd "$tmp" && git init -q . && git add -A)

fail=0
check() { # expected-status expected-output-or-empty description args...
	want=$1
	reason=$2
	what=$3
	shift 3
	if (cd "$tmp" && GO="$go_cmd" GOWORK=off FUZZTIME=1s sh scripts/fuzz.sh "$@") >"$tmp/log" 2>&1; then
		got=0
	else
		got=1
	fi
	if [ "$got" -ne "$want" ] || { [ -n "$reason" ] && ! grep -qF "$reason" "$tmp/log"; }; then
		echo "fuzz-selftest: $what: exit $got, want $want with \"$reason\"" >&2
		cat "$tmp/log" >&2
		fail=1
	else
		echo "fuzz-selftest: $what: ok"
	fi
}
check 0 "" "real target runs" ./p FuzzOK
check 1 "is not a fuzz test go test can run" "target behind a build tag fails" ./p FuzzTagged
check 1 "is not a fuzz test go test can run" "target with the wrong signature fails" ./r FuzzBad
check 1 "no target FuzzMissing" "unknown target fails" ./p FuzzMissing
exit "$fail"
