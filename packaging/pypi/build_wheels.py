#!/usr/bin/env python3
"""Build the eight TokenHound PyPI wheels from a release's archives (AD-17).

    python3 packaging/pypi/build_wheels.py --dist <dir> --archive-version X.Y.Z \
        [--version X.Y.Z] --out <dir>

<dir> from --dist holds the GoReleaser archives tokenhound_<archive-version>_<os>_<arch>
(.tar.gz, .zip on Windows) and checksums.txt. Every archive's sha256 is checked against
checksums.txt and every binary is read before anything is written; the binary inside
the verified archive is packaged unchanged as tokenhound-<version>.data/scripts/
tokenhound[.exe], so pip, uv and pipx install it as the `tokenhound` script. Each wheel
also carries the `tokenhound` package, whose __main__.py only runs that binary
(`python -m tokenhound`). Verifying the cosign bundle over checksums.txt is the
caller's job (release.yml).

--version is the PEP 440 wheel version. When omitted it is derived: X.Y.Z stays X.Y.Z
(a release's wheels carry the tag version) and X.Y.Z-alpha.N, -beta.N, -rc.N become
X.Y.ZaN, bN, rcN. A snapshot archive version such as 0.0.1-snapshot+abc1234 is not
PEP 440, so CI passes 0.0.1.dev0+abc1234. The release segment must match, and a
prerelease or build archive version never yields a clean wheel version.

All eight wheels are built in a staging directory next to --out; the old
tokenhound-*.whl files in --out are replaced only after every wheel succeeded.

Wheels are py3-none-<platform> (no sdist, no build backend, stdlib only) and
byte-reproducible: entries are sorted, and every timestamp is SOURCE_DATE_EPOCH
(default 1980-01-01, the earliest a zip can hold).

Exit codes: 0 built, 1 verification or extraction failed (no wheel written),
2 usage error.
"""

import argparse
import base64
import csv
import hashlib
import io
import os
import re
import sys
import tarfile
import shutil
import tempfile
import time
import zipfile
import zlib

NAME = "tokenhound"
HERE = os.path.dirname(os.path.abspath(__file__))
PACKAGE_DIR = os.path.join(HERE, "tokenhound")
REPO_URL = "https://github.com/aiagentpro/tokenhound"
SUMMARY = (
    "Find the AI keys your coding agents have spread, see which are live and what "
    "they cost, and stop them going public."
)

# Each release archive (GoReleaser os/arch) and the wheel platform tags it feeds. The
# static linux binary serves glibc (manylinux) and musl (musllinux) alike. macOS wheels
# say 12.0 because Go 1.25+ binaries need macOS 12 or later.
TARGETS = [
    ("darwin", "arm64", "tar.gz", ["macosx_12_0_arm64"]),
    ("darwin", "amd64", "tar.gz", ["macosx_12_0_x86_64"]),
    ("linux", "amd64", "tar.gz", [
        "manylinux_2_17_x86_64.manylinux2014_x86_64",
        "musllinux_1_2_x86_64",
    ]),
    ("linux", "arm64", "tar.gz", [
        "manylinux_2_17_aarch64.manylinux2014_aarch64",
        "musllinux_1_2_aarch64",
    ]),
    ("windows", "amd64", "zip", ["win_amd64"]),
    ("windows", "arm64", "zip", ["win_arm64"]),
]

# Canonical (normalized) PEP 440 versions only, so the file name, the .data and
# .dist-info directories and METADATA all spell the version the same way.
PEP440 = re.compile(
    r"^(?:[1-9][0-9]*!)?(?:0|[1-9][0-9]*)(?:\.(?:0|[1-9][0-9]*))*"
    r"(?:(?:a|b|rc)(?:0|[1-9][0-9]*))?(?:\.post(?:0|[1-9][0-9]*))?"
    r"(?:\.dev(?:0|[1-9][0-9]*))?(?:\+[a-z0-9]+(?:\.[a-z0-9]+)*)?$"
)
SEMVER = re.compile(
    r"^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)"
    r"(?:-([0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*))?(?:\+([0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*))?$"
)
CHECKSUM_LINE = re.compile(r"^([0-9a-f]{64}) [ *]?(.+)$")

ZIP_EPOCH = 315532800  # 1980-01-01T00:00:00Z
MODE_FILE = 0o100644
MODE_EXEC = 0o100755


class UsageError(Exception):
    """Bad arguments (exit 2)."""


class BuildError(Exception):
    """Verification or extraction failed (exit 1)."""


def archive_name(version, goos, goarch, ext):
    return "%s_%s_%s_%s.%s" % (NAME, version, goos, goarch, ext)


def exe_name(goos):
    return NAME + ".exe" if goos == "windows" else NAME


def wheel_name(version, platform):
    return "%s-%s-py3-none-%s.whl" % (NAME, version, platform)


def expand_tags(platform):
    """Return the WHEEL Tag values for a (possibly compressed) platform tag."""
    return ["py3-none-" + p for p in platform.split(".")]


# A wheel version with a pre-release (a, b, rc), dev or local segment.
PRE_DEV_LOCAL = re.compile(r"(?:[0-9](?:a|b|rc)[0-9]+|\.dev[0-9]+|\+)")
PRERELEASE = {"alpha": "a", "beta": "b", "rc": "rc"}


def default_version(m, archive_version):
    """Map a SemVer archive version to its PEP 440 wheel version.

    X.Y.Z stays X.Y.Z; X.Y.Z-alpha.N, -beta.N and -rc.N become X.Y.ZaN, bN and rcN.
    Anything else (a snapshot, build metadata) needs an explicit --version.
    """
    release = ".".join(m.group(i) for i in (1, 2, 3))
    pre, build = m.group(4), m.group(5)
    if pre is None and build is None:
        return archive_version
    pm = re.match(r"^(alpha|beta|rc)\.(0|[1-9][0-9]*)$", pre or "")
    if build is None and pm:
        return "%s%s%s" % (release, PRERELEASE[pm.group(1)], pm.group(2))
    raise UsageError(
        "--archive-version %s has no automatic PEP 440 mapping; pass --version "
        "(a snapshot maps to X.Y.Z.devN+<sha>)" % archive_version
    )


def check_versions(archive_version, version):
    """Validate both versions; return the wheel version."""
    m = SEMVER.match(archive_version or "")
    if not m:
        raise UsageError(
            "--archive-version %r is not a semantic version (no leading v)" % archive_version
        )
    plain = m.group(4) is None and m.group(5) is None
    release = ".".join(m.group(i) for i in (1, 2, 3))
    if version is None:
        version = default_version(m, archive_version)
    if not PEP440.match(version):
        raise UsageError(
            "--version %r is not a normalized PEP 440 version "
            "(map a snapshot to X.Y.Z.devN+<sha>)" % version
        )
    if plain and version != archive_version:
        raise UsageError(
            "--version %s must equal the release version %s" % (version, archive_version)
        )
    if not re.match(re.escape(release) + r"(?!\.?[0-9])", version.split("!")[-1]):
        raise UsageError(
            "--version %s does not start with the release segment %s of %s"
            % (version, release, archive_version)
        )
    if not plain and not PRE_DEV_LOCAL.search(version):
        raise UsageError(
            "--version %s is a clean release, but %s is a prerelease or build; give it a "
            "pre, dev or local segment" % (version, archive_version)
        )
    return version


def parse_checksums(text):
    """Read GoReleaser's checksums.txt ("<sha256>  <name>" lines) into a dict."""
    sums = {}
    for line in text.splitlines():
        m = CHECKSUM_LINE.match(line.strip())
        if m:
            sums[m.group(2)] = m.group(1)
    return sums


def sha256_file(path):
    h = hashlib.sha256()
    with open(path, "rb") as f:
        for chunk in iter(lambda: f.read(1 << 20), b""):
            h.update(chunk)
    return h.hexdigest()


def verify_archives(dist, archive_version):
    """Check that all six archives exist and match checksums.txt.

    Returns [(target, archive path)]. Writes nothing.
    """
    sums_file = os.path.join(dist, "checksums.txt")
    if not os.path.isfile(sums_file):
        raise BuildError("checksums.txt not found in %s" % dist)
    with open(sums_file, encoding="utf-8") as f:
        sums = parse_checksums(f.read())
    missing = []
    verified = []
    for target in TARGETS:
        goos, goarch, ext, _ = target
        name = archive_name(archive_version, goos, goarch, ext)
        path = os.path.join(dist, name)
        if not os.path.isfile(path):
            missing.append(name)
            continue
        want = sums.get(name)
        if not want:
            raise BuildError("%s is not listed in checksums.txt" % name)
        got = sha256_file(path)
        if got != want:
            raise BuildError(
                "checksum mismatch for %s: sha256 %s, checksums.txt says %s" % (name, got, want)
            )
        verified.append((target, path))
    if missing:
        raise BuildError("missing archive(s) in %s: %s" % (dist, ", ".join(missing)))
    return verified


def read_members(archive, names):
    """Return {name: bytes} for the regular files `names` at the archive's top level."""
    base = os.path.basename(archive)
    found = {}
    try:
        if archive.endswith(".zip"):
            with zipfile.ZipFile(archive) as z:
                for info in z.infolist():
                    name = info.filename[2:] if info.filename.startswith("./") else info.filename
                    if name in names and not info.is_dir():
                        found[name] = z.read(info)
        else:
            with tarfile.open(archive, "r:gz") as t:
                for member in t.getmembers():
                    name = member.name[2:] if member.name.startswith("./") else member.name
                    if name in names and member.isfile():
                        found[name] = t.extractfile(member).read()
    except (OSError, zlib.error, tarfile.TarError, zipfile.BadZipFile, EOFError) as err:
        raise BuildError("cannot read %s: %s" % (base, err.__class__.__name__))
    for name in names:
        if name not in found:
            raise BuildError("%s has no %s" % (base, name))
    return found


def source_date_epoch():
    raw = os.environ.get("SOURCE_DATE_EPOCH", "").strip()
    if not raw:
        return ZIP_EPOCH
    if not raw.isdigit():
        raise UsageError("SOURCE_DATE_EPOCH %r is not a whole number of seconds" % raw)
    return max(int(raw), ZIP_EPOCH)


def record_hash(data):
    digest = base64.urlsafe_b64encode(hashlib.sha256(data).digest()).rstrip(b"=")
    return "sha256=" + digest.decode("ascii")


def read_text(path):
    with open(path, encoding="utf-8") as f:
        return f.read()


def metadata(version, readme):
    lines = [
        "Metadata-Version: 2.4",
        "Name: " + NAME,
        "Version: " + version,
        "Summary: " + SUMMARY,
        "License-Expression: Apache-2.0",
        "License-File: LICENSE",
        "License-File: NOTICE",
        "Project-URL: Homepage, " + REPO_URL,
        "Project-URL: Source, " + REPO_URL,
        "Project-URL: Issues, " + REPO_URL + "/issues",
        "Project-URL: Changelog, " + REPO_URL + "/blob/main/CHANGELOG.md",
        "Keywords: secrets,api-keys,security,ai,llm,coding-agents,secret-scanning",
        "Classifier: Development Status :: 4 - Beta",
        "Classifier: Environment :: Console",
        "Classifier: Intended Audience :: Developers",
        "Classifier: Programming Language :: Go",
        "Classifier: Topic :: Security",
        "Requires-Python: >=3.9",
        "Description-Content-Type: text/markdown",
    ]
    return ("\n".join(lines) + "\n\n" + readme).encode("utf-8")


def wheel_file(platform):
    lines = [
        "Wheel-Version: 1.0",
        "Generator: tokenhound build_wheels.py",
        "Root-Is-Purelib: false",
    ]
    lines += ["Tag: " + t for t in expand_tags(platform)]
    return ("\n".join(lines) + "\n").encode("utf-8")


def wheel_entries(version, platform, exe, binary, license_text, notice, package, readme):
    """Return [(arcname, data, mode)] for one wheel, RECORD last.

    Order: the tokenhound package, the .data scripts, the .dist-info files (sorted
    within each group), then RECORD, which lists every other entry with its hash.
    """
    data_dir = "%s-%s.data" % (NAME, version)
    info_dir = "%s-%s.dist-info" % (NAME, version)
    files = [(NAME + "/" + name, body, MODE_FILE) for name, body in sorted(package.items())]
    files.append(("%s/scripts/%s" % (data_dir, exe), binary, MODE_EXEC))
    info = [
        (info_dir + "/METADATA", metadata(version, readme), MODE_FILE),
        (info_dir + "/WHEEL", wheel_file(platform), MODE_FILE),
        (info_dir + "/licenses/LICENSE", license_text, MODE_FILE),
        (info_dir + "/licenses/NOTICE", notice, MODE_FILE),
    ]
    files += sorted(info)
    out = io.StringIO()
    writer = csv.writer(out, lineterminator="\n")
    for name, body, _ in files:
        writer.writerow([name, record_hash(body), str(len(body))])
    writer.writerow([info_dir + "/RECORD", "", ""])
    files.append((info_dir + "/RECORD", out.getvalue().encode("utf-8"), MODE_FILE))
    return files


def write_wheel(path, entries, epoch):
    date_time = time.gmtime(epoch)[:6]
    with zipfile.ZipFile(path, "w") as z:
        for name, body, mode in entries:
            info = zipfile.ZipInfo(name, date_time=date_time)
            info.create_system = 3  # Unix, so external_attr carries the file mode
            info.external_attr = mode << 16
            info.compress_type = zipfile.ZIP_DEFLATED
            z.writestr(info, body, compresslevel=9)


def load_package():
    """Return {file name: bytes} of the launcher package (README.md is METADATA only)."""
    package = {}
    for name in ("__init__.py", "__main__.py"):
        with open(os.path.join(PACKAGE_DIR, name), "rb") as f:
            package[name] = f.read()
    return package


def build(dist, archive_version, version, out, log=lambda m: None):
    """Verify the archives in dist and write eight wheels to out; return their paths."""
    version = check_versions(archive_version, version)
    epoch = source_date_epoch()
    verified = verify_archives(dist, archive_version)
    log("verified %d archives against checksums.txt" % len(verified))

    package = load_package()
    readme = read_text(os.path.join(PACKAGE_DIR, "README.md"))
    staged = []
    for (goos, goarch, ext, platforms), archive in verified:
        exe = exe_name(goos)
        files = read_members(archive, [exe, "LICENSE", "NOTICE"])
        staged.append((exe, platforms, files))

    # Build all eight in a staging dir next to out; out changes only once all succeed,
    # so a failed build never leaves a mix of wheels for packages-dir to upload.
    out = os.path.abspath(out)
    parent = os.path.dirname(out)
    os.makedirs(parent, exist_ok=True)
    stage = tempfile.mkdtemp(prefix=".tokenhound-wheels-", dir=parent)
    try:
        names = []
        try:
            for exe, platforms, files in staged:
                for platform in platforms:
                    name = wheel_name(version, platform)
                    entries = wheel_entries(
                        version, platform, exe, files[exe], files["LICENSE"],
                        files["NOTICE"], package, readme,
                    )
                    write_wheel(os.path.join(stage, name), entries, epoch)
                    names.append(name)
        except (OSError, zlib.error) as err:
            raise BuildError("cannot write wheels: %s" % err)
        os.makedirs(out, exist_ok=True)
        for stale in os.listdir(out):
            if stale.startswith(NAME + "-") and stale.endswith((".whl", ".whl.tmp")):
                os.remove(os.path.join(out, stale))
        written = []
        for name in names:
            path = os.path.join(out, name)
            os.replace(os.path.join(stage, name), path)
            written.append(path)
            log("wrote " + name)
        return written
    finally:
        shutil.rmtree(stage, ignore_errors=True)


class _Parser(argparse.ArgumentParser):
    def error(self, message):
        raise UsageError(message)


def main(argv=None, stdout=None, stderr=None):
    stdout = stdout or sys.stdout
    stderr = stderr or sys.stderr
    parser = _Parser(prog="build_wheels.py", add_help=False)
    parser.add_argument("--dist", required=True)
    parser.add_argument("--archive-version", required=True)
    parser.add_argument("--version")
    parser.add_argument("--out", required=True)
    try:
        args = parser.parse_args(sys.argv[1:] if argv is None else argv)
        build(
            args.dist, args.archive_version, args.version, args.out,
            log=lambda m: stdout.write("build_wheels: %s\n" % m),
        )
        return 0
    except UsageError as err:
        stderr.write("build_wheels: %s\n" % err)
        stderr.write(
            "usage: build_wheels.py --dist <dir> --archive-version X.Y.Z "
            "[--version <pep440>] --out <dir>\n"
        )
        return 2
    except BuildError as err:
        stderr.write("build_wheels: %s\n" % err)
        return 1
    except OSError as err:
        stderr.write("build_wheels: %s: %s\n" % (err.filename or "I/O error", err.strerror or err))
        return 1


if __name__ == "__main__":
    sys.exit(main())
