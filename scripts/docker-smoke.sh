#!/bin/sh
# Container image build helpers and smoke test (Story 4.7, AD-17).
#
#   docker-smoke.sh context <archives-dir> <version> <out-dir>
#     Checks the sha256 of tokenhound_<version>_linux_amd64.tar.gz and _linux_arm64.tar.gz
#     in <archives-dir> against <archives-dir>/checksums.txt (verify that file's cosign
#     bundle first), then writes the build context for dist/docker/Dockerfile to
#     <out-dir>: linux_amd64/tokenhound and linux_arm64/tokenhound taken unchanged
#     from the verified archives, plus dist/docker/gitconfig. <out-dir> is replaced.
#
#   docker-smoke.sh build <context-dir> <version> <revision> <image>
#     Builds dist/docker/Dockerfile from <context-dir> for this Docker host's
#     architecture (DOCKER_SMOKE_ARCH overrides: amd64 or arm64) and loads it as <image>.
#
#   docker-smoke.sh check <image> <version> <revision>
#     The image checks: the OCI labels org.opencontainers.image.source, .version,
#     .revision, .licenses=Apache-2.0 and io.modelcontextprotocol.server.name; a
#     nonroot user; entrypoint /usr/bin/tokenhound; `version` prints
#     "tokenhound <version>"; and a history scan of a fixture repository generated now
#     (AD-16: a TOKENHOUNDTEST key from tools/testkeys in an earlier commit, removed in
#     a later one) owned by a uid other than the container user's, mounted at /src:
#     `scan /src --history --no-verify --include-test-keys --format json` must exit 0
#     with exactly one finding whose commit location has commit, author and date, and
#     the full key must appear nowhere in stdout or stderr. The same must hold with
#     HOME overridden (-e HOME=/github/home, as GitHub Actions container jobs do). A
#     control run with GIT_CONFIG_GLOBAL=/dev/null must not pass, which proves git's
#     dubious-ownership check was in play and the image's GIT_CONFIG_GLOBAL file
#     satisfied it. On a
#     Docker host that shows bind mounts as owned by the container user (Docker
#     Desktop), the control run passes, so the scan is repeated on a volume filled
#     with `docker cp` (owned by root), where it must hold. Every failing check is
#     named; nothing prints the key.
#
#   docker-smoke.sh remote-config <image@digest> <platform> <version> <revision>
#     The label, nonroot user and entrypoint checks of `check` for one platform of a
#     pushed multi-arch index, read with `docker buildx imagetools inspect` (the
#     linux/arm64 image, which the amd64 release runner does not run).
#
#   docker-smoke.sh tags <version> <latest> <image>
#     Prints the image references to push, one per line. <latest> is the output of
#     `scripts/tap-publish.sh latest <tag>` (true: the highest stable v* tag).
#     Newest stable: X.Y.Z, X.Y, X and latest. A backport (stable, not the highest
#     tag): X.Y.Z and X.Y. A pre-release: X.Y.Z only.
#
#   docker-smoke.sh local [dist-dir]       (make docker-smoke)
#     context + build + check for a GoReleaser bin/release/ (default bin/release, from
#     `make snapshot`), with the version and commit from its metadata.json.
#
# Environment: DOCKER (default docker), GO (default go; tools/testkeys makes the
# fixture key), JQ (default jq).
# Exit codes: 0 pass, 1 a check failed, 2 usage error or missing tools or inputs.
#
# POSIX sh.
set -eu

DOCKER=${DOCKER:-docker}
GO=${GO:-go}
JQ=${JQ:-jq}
root=$(cd "$(dirname "$0")/.." && pwd)

# The base image's nonroot user (dist/docker/Dockerfile).
container_uid=65532

usage() {
	echo "usage: docker-smoke.sh context <archives-dir> <version> <out-dir> | build <context-dir> <version> <revision> <image> | check <image> <version> <revision> | remote-config <image@digest> <platform> <version> <revision> | tags <version> <true|false> <image> | local [dist-dir]" >&2
	exit 2
}

need() {
	command -v "$1" >/dev/null 2>&1 || { echo "docker-smoke: $1 not found" >&2; exit 2; }
}

sha256_of() {
	if command -v sha256sum >/dev/null 2>&1; then
		sha256sum <"$1" | awk '{ print $1 }'
	else
		shasum -a 256 <"$1" | awk '{ print $1 }'
	fi
}

# semver X.Y.Z or X.Y.Z-pre, no build metadata (a Docker tag cannot hold "+").
valid_version() {
	printf '%s\n' "$1" | grep -Eq '^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-[0-9A-Za-z.-]+)?$'
}

cmd_context() {
	[ $# -eq 3 ] || usage
	dir=$1
	version=$2
	out=$3
	sums="$dir/checksums.txt"
	[ -f "$sums" ] || { echo "docker-smoke: $sums not found" >&2; exit 2; }
	tmp=$(mktemp -d)
	for arch in amd64 arm64; do
		name="tokenhound_${version}_linux_${arch}.tar.gz"
		[ -f "$dir/$name" ] || { rm -rf "$tmp"; echo "docker-smoke: $name not found in $dir" >&2; exit 1; }
		want=$(awk -v f="$name" '$2 == f { print $1 }' "$sums")
		[ -n "$want" ] || { rm -rf "$tmp"; echo "docker-smoke: $name is not in checksums.txt" >&2; exit 1; }
		got=$(sha256_of "$dir/$name")
		[ "$got" = "$want" ] || { rm -rf "$tmp"; echo "docker-smoke: $name sha256 does not match checksums.txt" >&2; exit 1; }
		mkdir -p "$tmp/linux_$arch"
		tar -xzf "$dir/$name" -C "$tmp/linux_$arch" tokenhound 2>/dev/null ||
			{ rm -rf "$tmp"; echo "docker-smoke: $name holds no tokenhound binary" >&2; exit 1; }
		chmod 0755 "$tmp/linux_$arch/tokenhound"
		# Archive members carry the commit time, so two builds can give a binary of the
		# same size and mtime, which BuildKit's context sync treats as unchanged. A
		# fresh mtime makes it send the new binary (the release build rewrites layer
		# timestamps to SOURCE_DATE_EPOCH, so the digest does not depend on it).
		touch "$tmp/linux_$arch/tokenhound"
	done
	cp "$root/dist/docker/gitconfig" "$tmp/gitconfig"
	rm -rf "$out"
	mkdir -p "$(dirname "$out")"
	mv "$tmp" "$out"
	echo "docker-smoke: build context for $version in $out (archives match checksums.txt)"
}

host_arch() {
	if [ -n "${DOCKER_SMOKE_ARCH:-}" ]; then
		echo "$DOCKER_SMOKE_ARCH"
		return
	fi
	a=$("$DOCKER" version --format '{{.Server.Arch}}')
	case $a in
	amd64 | x86_64) echo amd64 ;;
	arm64 | aarch64) echo arm64 ;;
	*) echo "docker-smoke: Docker host architecture $a is not amd64 or arm64" >&2; exit 2 ;;
	esac
}

cmd_build() {
	[ $# -eq 4 ] || usage
	arch=$(host_arch)
	DOCKER_BUILDKIT=1 "$DOCKER" build --platform "linux/$arch" \
		-f "$root/dist/docker/Dockerfile" \
		--build-arg "VERSION=$2" --build-arg "REVISION=$3" \
		-t "$4" "$1"
}

cmd_tags() {
	[ $# -eq 3 ] || usage
	version=$1
	latest=$2
	image=$3
	valid_version "$version" || { echo "docker-smoke: $version is not X.Y.Z or X.Y.Z-<pre-release>" >&2; exit 2; }
	case $latest in
	true | false) ;;
	*) usage ;;
	esac
	major=${version%%.*}
	rest=${version#*.}
	minor=${rest%%.*}
	echo "$image:$version"
	case $version in
	*-*) return 0 ;;
	esac
	echo "$image:$major.$minor"
	if [ "$latest" = true ]; then
		echo "$image:$major"
		echo "$image:latest"
	fi
}

failed=0
bad() {
	echo "docker-smoke: FAIL: $*" >&2
	failed=1
}

# expected_labels <version> <revision>: "key value" per required OCI label.
expected_labels() {
	echo "org.opencontainers.image.source https://github.com/aiagentpro/tokenhound"
	echo "org.opencontainers.image.version $1"
	echo "org.opencontainers.image.revision $2"
	echo "org.opencontainers.image.licenses Apache-2.0"
	echo "io.modelcontextprotocol.server.name io.github.aiagentpro/tokenhound"
}

# label_value <label> <got> <want>
label_value() {
	if [ -z "$2" ] || [ "$2" = "<no value>" ] || [ "$2" = null ]; then
		bad "label $1 is missing"
	elif [ "$2" != "$3" ]; then
		bad "label $1 is '$2', want '$3'"
	fi
}

# user_entry <user> <entrypoint json>
user_entry() {
	case $1 in
	"" | null | 0 | 0:* | root | root:*) bad "image user is '${1:-unset}' (root); want the nonroot user $container_uid" ;;
	esac
	[ "$2" = '["/usr/bin/tokenhound"]' ] || bad "entrypoint is $2, want [\"/usr/bin/tokenhound\"]"
}

# remote-config <image@digest> <platform> <version> <revision>: labels, user and
# entrypoint of one platform's image in a pushed index, read from the registry.
cmd_remote_config() {
	[ $# -eq 4 ] || usage
	need "$JQ"
	cfg=$("$DOCKER" buildx imagetools inspect "$1" --format "{{json (index .Image \"$2\")}}") ||
		{ echo "docker-smoke: cannot read the $2 image of $1" >&2; exit 1; }
	labels=$(expected_labels "$3" "$4")
	while read -r k want; do
		got=$(printf '%s' "$cfg" | "$JQ" -r --arg k "$k" '.config.Labels[$k] // ""')
		label_value "$k" "$got" "$want"
	done <<LABELS
$labels
LABELS
	user_entry "$(printf '%s' "$cfg" | "$JQ" -r '.config.User // ""')" "$(printf '%s' "$cfg" | "$JQ" -c '.config.Entrypoint')"
	if [ "$failed" -ne 0 ]; then
		exit 1
	fi
	echo "docker-smoke: pass ($1 $2: labels, nonroot user, entrypoint)"
}

# assert_scan <name> <exit code>: the scan output in $tmp/<name>.json must be the
# passing result (checks are reported with bad).
assert_scan() {
	for f in "$1.json" "$1.err"; do
		if grep -qF "$key" "$tmp/$f"; then
			bad "the full fixture key appears in the $1 scan's $f (only the redacted form may)"
		fi
	done
	[ "$2" -eq 0 ] || bad "$1 scan exited $2, want 0 (a dubious-ownership refusal means the image's GIT_CONFIG_GLOBAL file is not read)"
	n=$("$JQ" '.findings | length' "$tmp/$1.json" 2>/dev/null || echo invalid)
	[ "$n" = 1 ] || bad "$1 scan found $n findings, want exactly 1"
	if [ "$n" = 1 ]; then
		ok=$("$JQ" -r '[.findings[0].locations[] | select(.kind == "commit" and (.commit // "") != "" and (.author // "") != "" and (.date // "") != "")] | length > 0' "$tmp/$1.json")
		[ "$ok" = true ] || bad "$1 scan: the finding has no location with commit, author and date"
		red=$("$JQ" -r '.findings[0].redacted // ""' "$tmp/$1.json")
		[ -n "$red" ] || bad "$1 scan: the finding has no redacted form"
	fi
}

# scan_and_check <volume-spec> <name>: the fixture scan at /src must pass, also with
# HOME overridden as GitHub Actions container jobs do (-e HOME=/github/home); returns
# 1 when the control run (GIT_CONFIG_GLOBAL=/dev/null, so without the image's global
# config) also passed, that is when git saw no foreign owner.
scan_and_check() {
	scan="scan /src --history --no-verify --include-test-keys --format json"
	set +e
	# shellcheck disable=SC2086
	"$DOCKER" run --rm -v "$1" "$image" $scan >"$tmp/$2.json" 2>"$tmp/$2.err"
	code=$?
	# shellcheck disable=SC2086
	"$DOCKER" run --rm -e HOME=/github/home -v "$1" "$image" $scan >"$tmp/$2-home.json" 2>"$tmp/$2-home.err"
	home_code=$?
	# shellcheck disable=SC2086
	"$DOCKER" run --rm -e GIT_CONFIG_GLOBAL=/dev/null -v "$1" "$image" $scan >"$tmp/$2-control.json" 2>"$tmp/$2-control.err"
	control=$?
	set -e
	assert_scan "$2" "$code"
	assert_scan "$2-home" "$home_code"
	for f in "$2-control.json" "$2-control.err"; do
		if grep -qF "$key" "$tmp/$f"; then
			bad "the full fixture key appears in the $2 control scan's $f (only the redacted form may)"
		fi
	done
	cn=$("$JQ" '.findings | length' "$tmp/$2-control.json" 2>/dev/null || echo invalid)
	if [ "$control" -eq 0 ] && [ "$cn" = 1 ]; then
		return 1
	fi
	return 0
}

cmd_check() {
	[ $# -eq 3 ] || usage
	image=$1
	version=$2
	revision=$3
	need "$JQ"
	"$DOCKER" image inspect "$image" >/dev/null 2>&1 || { echo "docker-smoke: image $image not found" >&2; exit 2; }

	labels=$(expected_labels "$version" "$revision")
	while read -r k want; do
		got=$("$DOCKER" image inspect --format "{{ index .Config.Labels \"$k\" }}" "$image" 2>/dev/null || true)
		label_value "$k" "$got" "$want"
	done <<LABELS
$labels
LABELS
	user_entry "$("$DOCKER" image inspect --format '{{.Config.User}}' "$image")" \
		"$("$DOCKER" image inspect --format '{{json .Config.Entrypoint}}' "$image")"

	first=$("$DOCKER" run --rm "$image" version | head -n 1 | tr -d '\r') || true
	[ "$first" = "tokenhound $version" ] || bad "version printed '$first', want 'tokenhound $version'"

	# Fixture repository (AD-16), outside the repository so the self-scan never sees it.
	tmp=$(mktemp -d)
	trap 'rm -rf "$tmp"' EXIT
	umask 022
	fx="$tmp/repo"
	mkdir "$fx"
	chmod 0755 "$tmp" "$fx"
	if [ "$(id -u)" = "$container_uid" ]; then
		echo "docker-smoke: this user has the container uid $container_uid; the fixture must be owned by another uid" >&2
		exit 2
	fi
	printf 'OPENAI_API_KEY={{key "openai"}}\n' >"$tmp/fixture.tmpl"
	(cd "$root" && "$GO" run ./tools/testkeys "$tmp/fixture.tmpl") >"$fx/config.env" ||
		{ echo "docker-smoke: tools/testkeys failed" >&2; exit 2; }
	key=$(sed 's/^OPENAI_API_KEY=//' "$fx/config.env")
	gitc() { git -C "$fx" -c user.name=Fixture -c user.email=fixture@example.test -c commit.gpgsign=false "$@"; }
	git init --quiet "$fx"
	gitc add config.env
	gitc commit --quiet -m "add config"
	echo "OPENAI_API_KEY=" >"$fx/config.env"
	gitc commit --quiet -am "remove the key"
	chmod -R a+rX "$fx"

	# Docker Desktop shows a bind-mounted directory as owned by the container user, so
	# git sees no foreign owner there; the control run detects that, and the scan is
	# then repeated on a volume filled with `docker cp` (files owned by root).
	if scan_and_check "$fx:/src" bind; then
		mount="bind mount"
	else
		echo "docker-smoke: the bind mount is not foreign-owned on this Docker host; repeating on a root-owned volume"
		vol="tokenhound-smoke-$$"
		"$DOCKER" volume create "$vol" >/dev/null
		trap 'rm -rf "$tmp"; "$DOCKER" volume rm -f "$vol" >/dev/null 2>&1 || true' EXIT
		cid=$("$DOCKER" create -v "$vol:/src" "$image" version)
		"$DOCKER" cp "$fx/." "$cid:/src"
		"$DOCKER" rm "$cid" >/dev/null
		scan_and_check "$vol:/src" volume || bad "the control scan without the image's GIT_CONFIG_GLOBAL file also passed on a root-owned volume, so git's dubious-ownership check never ran"
		mount="root-owned volume"
	fi

	if [ "$failed" -ne 0 ]; then
		exit 1
	fi
	echo "docker-smoke: pass ($image: labels, nonroot user, entrypoint, version $version, history scan of a repository owned by another uid, also with HOME overridden, $mount)"
}

cmd_local() {
	[ $# -le 1 ] || usage
	dist=${1:-bin/release}
	need "$DOCKER"
	need "$JQ"
	"$DOCKER" info >/dev/null 2>&1 || { echo "docker-smoke: the Docker daemon is not reachable" >&2; exit 2; }
	[ -f "$dist/metadata.json" ] || { echo "docker-smoke: $dist/metadata.json not found; build a snapshot first (make snapshot)" >&2; exit 2; }
	version=$("$JQ" -r .version "$dist/metadata.json")
	revision=$("$JQ" -r .commit "$dist/metadata.json")
	cmd_context "$dist" "$version" "$root/bin/docker"
	# A snapshot version holds "+", which a Docker tag cannot.
	image="tokenhound-smoke:$(printf '%s' "$version" | tr '+' '-')"
	cmd_build "$root/bin/docker" "$version" "$revision" "$image"
	cmd_check "$image" "$version" "$revision"
}

[ $# -ge 1 ] || usage
sub=$1
shift
case $sub in
context) cmd_context "$@" ;;
build) cmd_build "$@" ;;
check) cmd_check "$@" ;;
remote-config) cmd_remote_config "$@" ;;
tags) cmd_tags "$@" ;;
local) cmd_local "$@" ;;
*) usage ;;
esac
