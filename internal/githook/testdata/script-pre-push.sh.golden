#!/bin/sh
# tokenhound-managed v1
# TokenHound pre-push hook. Remove it with: tokenhound hook uninstall --pre-push
# An existing hook moved to pre-push.tokenhound-chained runs first, with the same arguments.
chained="$0.tokenhound-chained"
# git writes the pushed refs to stdin once: keep them for both hooks.
input=$(cat; echo x)
input=${input%x}
if [ -f "$chained" ] && [ -x "$chained" ]; then
	printf '%s' "$input" | "$chained" "$@" || exit $?
fi
if ! command -v tokenhound >/dev/null 2>&1; then
	echo 'tokenhound not found on PATH: pre-push scan skipped' >&2
	exit 0
fi
printf '%s' "$input" | tokenhound scan --pre-push
