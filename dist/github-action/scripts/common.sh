# shellcheck shell=bash
# Helpers shared by the TokenHound Action scripts. Sourced, never run.

# th_out sets a step output. Values are single-line; anything after a line break is
# dropped so an output can never inject another one.
th_out() {
	local v="${2%%$'\n'*}"
	v="${v%%$'\r'*}"
	printf '%s=%s\n' "$1" "$v" >>"${GITHUB_OUTPUT:-/dev/null}"
}

# th_jq is jq writing LF line ends on every OS. A native jq.exe (the one on Windows
# runners) writes CRLF to stdout unless -b (--binary) is given; elsewhere -b changes
# nothing. Every jq call in the scripts goes through it.
th_jq() {
	jq -b "$@"
}

# th_warn prints one workflow warning.
th_warn() {
	printf '::warning title=TokenHound::%s\n' "$1"
}

# th_state is the directory the scripts share between steps (never published).
th_state() {
	printf '%s/tokenhound-action' "${RUNNER_TEMP:?RUNNER_TEMP is not set}"
}

# th_report_dir is where the Report files are written (the report-dir output).
th_report_dir() {
	printf '%s/tokenhound-report' "${RUNNER_TEMP:?RUNNER_TEMP is not set}"
}

# TH_JQ holds the jq definitions that read a JSON Report. Only redacted key forms,
# ids, paths and numbers are ever read from it.
# shellcheck disable=SC2016,SC2034 # jq text, used by the scripts that source this file
TH_JQ='
def asc: tostring | explode | map(if . >= 32 and . < 127 then . else 63 end) | implode;
def cents: if . == null or . < 0 then 0 else (. * 100 | round) end;
def th: tostring | if length <= 3 then . else (.[:-3] | th) + "," + .[-3:] end;
def usd: (. / 100 | floor) as $d | (. - $d * 100) as $c
  | "$" + ($d | th) + (if $c > 0 then "." + (if $c < 10 then "0" else "" end) + ($c | tostring) else "" end);
def plural($one; $many): if . == 1 then "1 " + $one else (th) + " " + $many end;
def visible: [.findings[]? | select(.suppressed | not)];
def isnew: .new_vs_baseline != false;
def live: .status == "live";
def decimal: (. / 100 | floor) as $d | (. - $d * 100) as $c
  | ($d | tostring) + "." + (if $c < 10 then "0" else "" end) + ($c | tostring);
'
