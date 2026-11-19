#!/bin/sh
# Builds the sandbox the README demo GIF is recorded in (docs/media/demo.tape,
# checklist: docs/media/README-recording.md). It seeds a throwaway HOME and a
# throwaway git project with disposable real keys read from the environment at
# record time only, so no key is ever written into the tape or the repository.
#
# Usage: sh scripts/demo-env.sh <dir>
#
#   <dir> must not exist or be empty, and must not be inside this repository or any
#   other git work tree (for example "$(mktemp -d)/th-demo"). If the script fails
#   after creating it, it deletes it, so no key is left on disk.
#
# Environment (each key is read from here only, never from an argument):
#   DEMO_OPENAI_KEY     required  an OpenAI key created for the recording
#   DEMO_ANTHROPIC_KEY  required  an Anthropic key created for the recording
#   DEMO_GROQ_KEY       optional  a Groq key created for the recording
#
# It writes (files 0600, directories 0700):
#   <dir>/home/.claude/settings.local.json  a "don't ask again" curl with the OpenAI key
#   <dir>/home/.zsh_history                 an export of the Anthropic key
#   <dir>/project/.env                      the OpenAI key (and the Groq key, if set)
#   <dir>/project                           a git repository with no commits
#
# It prints only paths and the line the tape runs: never a key.
#
# Exit codes: 0 sandbox ready, 2 usage error, a missing or malformed key, <dir> not
# empty, or <dir> inside a git work tree.
set -eu

usage() {
	echo "usage: sh scripts/demo-env.sh <dir>   (keys come from DEMO_OPENAI_KEY, DEMO_ANTHROPIC_KEY, optional DEMO_GROQ_KEY)" >&2
	exit 2
}

[ $# -eq 1 ] || usage
dir=$1
[ -n "$dir" ] || usage

# check_key NAME VALUE: a key is one token of printable ASCII without quotes or
# backslashes, so it can be written into JSON, dotenv and shell files unescaped.
# Messages name the variable, never its value.
check_key() {
	if [ -z "$2" ]; then
		echo "demo-env: $1 is not set; create a disposable key for the recording and export it" >&2
		exit 2
	fi
	case $2 in
	*[!A-Za-z0-9_.:+/=-]*)
		echo "demo-env: $1 holds a character a key does not have (space, quote, backslash or non-ASCII)" >&2
		exit 2
		;;
	esac
}

openai=${DEMO_OPENAI_KEY:-}
anthropic=${DEMO_ANTHROPIC_KEY:-}
groq=${DEMO_GROQ_KEY:-}
check_key DEMO_OPENAI_KEY "$openai"
check_key DEMO_ANTHROPIC_KEY "$anthropic"
[ -z "$groq" ] || check_key DEMO_GROQ_KEY "$groq"

if [ -e "$dir" ] && [ -n "$(ls -A "$dir" 2>/dev/null)" ]; then
	echo "demo-env: $dir is not empty; pass a new or empty directory" >&2
	exit 2
fi

umask 077
mkdir -p "$dir"
dir=$(cd "$dir" && pwd)
# From here on, any failure deletes the sandbox, keys included.
ok=0
trap '[ "$ok" -eq 1 ] || rm -rf "$dir"' EXIT
trap 'exit 2' HUP INT TERM

# Real keys must never land in a repository (this one or any other).
if command -v git >/dev/null 2>&1 && git -C "$dir" rev-parse --is-inside-work-tree >/dev/null 2>&1; then
	echo "demo-env: $dir is inside a git work tree; pass a directory outside any repository" >&2
	exit 2
fi
case $dir/ in
"$(cd "$(dirname "$0")/.." && pwd)"/*)
	echo "demo-env: $dir is inside this repository; pass a directory outside it" >&2
	exit 2
	;;
esac
mkdir -p "$dir/home/.claude" "$dir/project"

cat >"$dir/home/.claude/settings.local.json" <<EOF
{
  "permissions": {
    "allow": [
      "Bash(curl -s https://api.openai.com/v1/models -H \"Authorization: Bearer $openai\")"
    ]
  }
}
EOF

printf ': 1763500000:0;export ANTHROPIC_API_KEY=%s\n: 1763500100:0;git status\n' "$anthropic" >"$dir/home/.zsh_history"

{
	printf 'OPENAI_API_KEY=%s\n' "$openai"
	[ -z "$groq" ] || printf 'GROQ_API_KEY=%s\n' "$groq"
} >"$dir/project/.env"

if command -v git >/dev/null 2>&1; then
	git -C "$dir/project" init -q
fi
ok=1

echo "demo-env: sandbox ready in $dir"
echo "demo-env: record with: TH_DEMO_DIR=$dir vhs docs/media/demo.tape"
echo "demo-env: the tape runs: export HOME=\"\$TH_DEMO_DIR/home\"; cd \"\$TH_DEMO_DIR/project\""
echo "demo-env: delete $dir and revoke the keys right after recording (docs/media/README-recording.md)"
