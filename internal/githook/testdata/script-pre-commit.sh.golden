#!/bin/sh
# tokenhound-managed v1
# TokenHound pre-commit hook. Remove it with: tokenhound hook uninstall --pre-commit
# An existing hook moved to pre-commit.tokenhound-chained runs first, with the same arguments.
chained="$0.tokenhound-chained"
if [ -f "$chained" ] && [ -x "$chained" ]; then
	"$chained" "$@" || exit $?
fi
if ! command -v tokenhound >/dev/null 2>&1; then
	echo 'tokenhound not found on PATH: pre-commit scan skipped' >&2
	exit 0
fi
exec tokenhound scan --staged
