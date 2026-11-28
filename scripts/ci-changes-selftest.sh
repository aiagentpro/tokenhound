#!/bin/sh
# Self-test of scripts/ci-changes.sh, the docs-only path filter of the fast CI tier:
# which path lists are docs-only, and the github mode on a scratch repository for a
# pull request merge commit, a push, a new branch push and a manual run. POSIX sh.
set -eu

here=$(cd "$(dirname "$0")" && pwd)
script="$here/ci-changes.sh"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
trap 'exit 130' INT TERM

fails=0
check() {
	if [ "$2" = "$3" ]; then
		echo "ok: $1"
	else
		echo "FAIL: $1: got $2, want $3" >&2
		fails=$((fails + 1))
	fi
}

classify() { printf '%b' "$1" | sh "$script" classify; }

check "root Markdown" "$(classify 'README.md\nCHANGELOG.md\n')" docs
check "docs Markdown" "$(classify 'docs/releasing.md\ndocs/adr/0001-x.md\n')" docs
check "no trailing newline" "$(classify 'docs/cli.md')" docs
check "Go file" "$(classify 'README.md\ninternal/engine/engine.go\n')" code
check "docs/hooks page" "$(classify 'docs/hooks/policy.md\n')" code
check "docs schema" "$(classify 'docs/schema/report.v1.json\n')" code
check "docs data" "$(classify 'docs/release/v1-checklist.md\ndocs/data/badges.yaml\n')" code
check "Markdown outside docs" "$(classify 'skills/tokenhound/SKILL.md\n')" code
check "workflow" "$(classify '.github/workflows/ci.yml\n')" code
check "empty list" "$(classify '')" code

# github mode on a scratch repository.
repo="$tmp/repo"
git init -q "$repo"
g() { git -C "$repo" -c user.name=t -c user.email=t@example.com -c commit.gpgsign=false "$@"; }
g checkout -q -b main
echo a >"$repo/main.go"
g add main.go
g commit -q -m base
base=$(g rev-parse HEAD)
g checkout -q -b docs
echo x >"$repo/README.md"
g add README.md
g commit -q -m docs
g checkout -q -b code main
echo b >"$repo/main.go"
g commit -q -am code

github() {
	out="$tmp/out"
	: >"$out"
	(cd "$repo" && GITHUB_EVENT_NAME=$1 BEFORE=${2:-} GITHUB_OUTPUT=$out sh "$script" github >/dev/null)
	cat "$out"
}

g checkout -q main
g merge -q --no-ff -m merge docs
check "pull request, docs only" "$(github pull_request)" code=false
g reset -q --hard "$base"
g merge -q --no-ff -m merge code
check "pull request, code" "$(github pull_request)" code=true
g reset -q --hard "$base"
g merge -q --ff-only docs
check "push, docs only" "$(github push "$base")" code=false
check "push, new branch (zero before)" "$(github push 0000000000000000000000000000000000000000)" code=true
check "push, unknown before" "$(github push 1111111111111111111111111111111111111111)" code=true
check "manual run" "$(github workflow_dispatch)" code=true

if [ "$fails" -ne 0 ]; then
	echo "ci-changes-selftest: $fails failure(s)" >&2
	exit 1
fi
echo "ci-changes-selftest: pass"
