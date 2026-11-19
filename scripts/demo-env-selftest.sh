#!/bin/sh
# Self-test for scripts/demo-env.sh without real keys: it uses generated test keys
# (tools/testkeys, TOKENHOUNDTEST marker). It proves: a missing or malformed key and
# a non-empty directory exit 2 naming the variable or directory, without printing any
# key; a directory inside this repository or another git work tree exits 2 and is
# removed; a failure after the keys are written removes the sandbox; a good run seeds the sandbox files (0600) with the keys, prints no key, and
# TokenHound run with the sandbox HOME from the sandbox project finds every seeded key.
#
# POSIX sh; needs go and git. Run: sh scripts/demo-env-selftest.sh (make demo-env-selftest).
set -eu

root=$(cd "$(dirname "$0")/.." && pwd)
script="$root/scripts/demo-env.sh"
GO=${GO:-go}
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

fail() {
	echo "demo-env-selftest: FAIL: $*" >&2
	exit 1
}

keys=$(cd "$root" && "$GO" run ./tools/testkeys)
key_of() { printf '%s\n' "$keys" | awk -v id="$1" '$1 == id { print $2 }'; }
openai=$(key_of openai.project-key)
anthropic=$(key_of anthropic.api-key)
groq=$(key_of groq.api-key)
[ -n "$openai" ] && [ -n "$anthropic" ] && [ -n "$groq" ] || fail "test keys not generated"

# no_key FILE: FILE holds none of the three keys.
no_key() {
	for k in "$openai" "$anthropic" "$groq"; do
		if grep -F -q -- "$k" "$1"; then fail "$2 printed a key"; fi
	done
}

# expect_exit CODE TEXT ENV... -- DIR: run the script and check its exit code and output.
expect() {
	want=$1 text=$2 name=$3
	shift 3
	set +e
	env -u DEMO_OPENAI_KEY -u DEMO_ANTHROPIC_KEY -u DEMO_GROQ_KEY "$@" sh "$script" "$tmp/$name" >"$tmp/$name.out" 2>&1
	got=$?
	set -e
	[ "$got" -eq "$want" ] || { cat "$tmp/$name.out" >&2; fail "$name: exit $got, want $want"; }
	grep -F -q -- "$text" "$tmp/$name.out" || { cat "$tmp/$name.out" >&2; fail "$name: output lacks '$text'"; }
	no_key "$tmp/$name.out" "$name"
}

expect 2 "DEMO_OPENAI_KEY is not set" no-keys
expect 2 "DEMO_ANTHROPIC_KEY is not set" no-anthropic DEMO_OPENAI_KEY="$openai"
expect 2 "DEMO_GROQ_KEY holds a character" bad-groq DEMO_OPENAI_KEY="$openai" DEMO_ANTHROPIC_KEY="$anthropic" DEMO_GROQ_KEY="$groq x"
expect 2 "DEMO_OPENAI_KEY holds a character" quote DEMO_OPENAI_KEY="$openai\"" DEMO_ANTHROPIC_KEY="$anthropic"
mkdir -p "$tmp/full" && : >"$tmp/full/file"
expect 2 "is not empty" full DEMO_OPENAI_KEY="$openai" DEMO_ANTHROPIC_KEY="$anthropic"
[ ! -e "$tmp/no-keys" ] || fail "a failed run created the sandbox"
set +e
sh "$script" >"$tmp/usage.out" 2>&1
[ $? -eq 2 ] || fail "no argument: want exit 2"
set -e

# refuse DIR TEXT: a run into DIR (absolute) exits 2 with TEXT and leaves no DIR.
refuse() {
	set +e
	env DEMO_OPENAI_KEY="$openai" DEMO_ANTHROPIC_KEY="$anthropic" sh "$script" "$1" >"$tmp/refuse.out" 2>&1
	got=$?
	set -e
	[ "$got" -eq 2 ] || { cat "$tmp/refuse.out" >&2; fail "$1: exit $got, want 2"; }
	grep -F -q -- "$2" "$tmp/refuse.out" || { cat "$tmp/refuse.out" >&2; fail "$1: output lacks '$2'"; }
	no_key "$tmp/refuse.out" "refuse"
	[ ! -e "$1" ] || fail "$1 was left on disk"
}
inrepo="$root/bin/demo-env-selftest-$$"
refuse "$inrepo" "inside a git work tree"
mkdir "$tmp/other" && git -C "$tmp/other" init -q
refuse "$tmp/other/box" "inside a git work tree"
# Without git on PATH the repository check still refuses this repository.
mkdir "$tmp/nogit"
for t in sh env ls mkdir rm cat printf dirname pwd; do
	p=$(command -v "$t") && ln -s "$p" "$tmp/nogit/$t"
done
set +e
PATH="$tmp/nogit" DEMO_OPENAI_KEY="$openai" DEMO_ANTHROPIC_KEY="$anthropic" "$tmp/nogit/sh" "$script" "$inrepo" >"$tmp/nogit.out" 2>&1
got=$?
set -e
[ "$got" -eq 2 ] && grep -F -q "inside this repository" "$tmp/nogit.out" || { cat "$tmp/nogit.out" >&2; fail "no git: exit $got"; }
[ ! -e "$inrepo" ] || fail "$inrepo was left on disk without git"
# A failure after the keys are written (git init fails) removes the sandbox.
mkdir "$tmp/badgit"
printf '#!/bin/sh\ncase "$*" in *rev-parse*) exit 1 ;; esac\nexit 1\n' >"$tmp/badgit/git"
chmod +x "$tmp/badgit/git"
set +e
PATH="$tmp/badgit:$PATH" DEMO_OPENAI_KEY="$openai" DEMO_ANTHROPIC_KEY="$anthropic" sh "$script" "$tmp/late" >"$tmp/late.out" 2>&1
got=$?
set -e
[ "$got" -ne 0 ] || fail "a failing git init: exit 0"
no_key "$tmp/late.out" "late failure"
[ ! -e "$tmp/late" ] || fail "a failed run left the sandbox and its keys on disk"

expect 0 "sandbox ready" ok DEMO_OPENAI_KEY="$openai" DEMO_ANTHROPIC_KEY="$anthropic" DEMO_GROQ_KEY="$groq"
box="$tmp/ok"
for f in home/.claude/settings.local.json home/.zsh_history project/.env; do
	[ -f "$box/$f" ] || fail "missing $f"
	case $(ls -l "$box/$f") in -rw-------*) ;; *) fail "$f is not 0600" ;; esac
done
grep -F -q -- "$openai" "$box/home/.claude/settings.local.json" || fail "settings.local.json lacks the OpenAI key"
grep -F -q -- "$anthropic" "$box/home/.zsh_history" || fail ".zsh_history lacks the Anthropic key"
grep -F -q -- "$groq" "$box/project/.env" || fail ".env lacks the Groq key"
[ -d "$box/project/.git" ] || fail "the project is not a git repository"

# TokenHound with the sandbox HOME, from the sandbox project, finds the three keys.
(cd "$root" && "$GO" build -o "$tmp/tokenhound" ./cmd/tokenhound)
set +e
(cd "$box/project" && HOME="$box/home" USERPROFILE="$box/home" "$tmp/tokenhound" --no-verify --include-test-keys --format json -o "$tmp/report.json" >/dev/null 2>&1)
set -e
[ -f "$tmp/report.json" ] || fail "tokenhound wrote no report"
for d in openai.project-key anthropic.api-key groq.api-key; do
	grep -q "\"detector\": *\"$d\"" "$tmp/report.json" || fail "tokenhound did not find the seeded $d key"
done
no_key "$tmp/report.json" "tokenhound report"

echo "demo-env-selftest: ok"
