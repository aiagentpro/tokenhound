"""Shared helpers for the PyPI packaging tests: fake release archives and a fake binary."""

import hashlib
import io
import os
import shutil
import subprocess
import sys
import tarfile
import tempfile
import zipfile

TESTS = os.path.dirname(os.path.abspath(__file__))
PYPI = os.path.dirname(TESTS)
REPO = os.path.dirname(os.path.dirname(PYPI))
if PYPI not in sys.path:
    sys.path.insert(0, PYPI)

import build_wheels  # noqa: E402

FAKE_GO = os.path.join(TESTS, "testdata", "fake", "main.go")
FAKE_PY = os.path.join(TESTS, "testdata", "fake_tokenhound.py")


def binary_content(goos, goarch):
    return ("binary for %s/%s\n" % (goos, goarch)).encode("ascii")


def _tar_gz(path, entries):
    with tarfile.open(path, "w:gz") as t:
        for name, (data, mode) in entries.items():
            info = tarfile.TarInfo(name)
            info.size = len(data)
            info.mode = mode
            t.addfile(info, io.BytesIO(data))


def _zip(path, entries):
    with zipfile.ZipFile(path, "w") as z:
        for name, (data, mode) in entries.items():
            info = zipfile.ZipInfo(name)
            info.external_attr = (0o100000 | mode) << 16
            z.writestr(info, data)


def make_dist(root, version="1.2.3", skip=(), drop=None, big=False, dot_slash=False):
    """Write six archives and checksums.txt like GoReleaser's into root/dist.

    skip lists (goos, goarch) whose archive is not written; drop names a file left out
    of every archive; big pads each binary with incompressible bytes (so corrupting
    the middle of an archive hits compressed member data); dot_slash prefixes every
    member with "./".
    """
    dist = os.path.join(root, "dist")
    os.makedirs(dist)
    lines = []
    for goos, goarch, ext, _ in build_wheels.TARGETS:
        if (goos, goarch) in skip:
            continue
        name = build_wheels.archive_name(version, goos, goarch, ext)
        entries = {
            build_wheels.exe_name(goos): (binary_content(goos, goarch), 0o755),
            "LICENSE": (b"Apache License 2.0 (test)\n", 0o644),
            "NOTICE": (b"TokenHound NOTICE (test)\n", 0o644),
            "README.md": (b"readme\n", 0o644),
            "registry/LICENSE": (b"CC0\n", 0o644),
        }
        if drop:
            del entries[drop]
        if big:
            exe = build_wheels.exe_name(goos)
            pad = hashlib.sha256(name.encode()).digest() * 8192  # 256 KiB, little redundancy
            pad = bytes(b ^ (i & 0xFF) for i, b in enumerate(pad))
            entries[exe] = (entries[exe][0] + pad, 0o755)
        if dot_slash:
            entries = {"./" + k: v for k, v in entries.items()}
        path = os.path.join(dist, name)
        (_zip if ext == "zip" else _tar_gz)(path, entries)
        with open(path, "rb") as f:
            lines.append("%s  %s" % (hashlib.sha256(f.read()).hexdigest(), name))
    lines.append("%s  tokenhound_%s_linux_amd64.tar.gz.spdx.json" % ("0" * 64, version))
    with open(os.path.join(dist, "checksums.txt"), "w") as f:
        f.write("\n".join(lines) + "\n")
    return dist


def replace_archive(dist, name, data):
    """Overwrite dist/name with data and update its checksums.txt line to match."""
    with open(os.path.join(dist, name), "wb") as f:
        f.write(data)
    sums = os.path.join(dist, "checksums.txt")
    with open(sums) as f:
        lines = f.read().splitlines()
    digest = hashlib.sha256(data).hexdigest()
    lines = [("%s  %s" % (digest, name)) if l.endswith("  " + name) else l for l in lines]
    with open(sums, "w") as f:
        f.write("\n".join(lines) + "\n")


class Capture(object):
    def __init__(self):
        self.buf = io.StringIO()

    def write(self, s):
        self.buf.write(s)

    def getvalue(self):
        return self.buf.getvalue()


def run_build(args):
    out, err = Capture(), Capture()
    code = build_wheels.main(args, stdout=out, stderr=err)
    return code, out.getvalue(), err.getvalue()


_fake_cache = {}


def fake_mode():
    """go (a compiled fake, needed on Windows) or python (a shebang script, POSIX)."""
    mode = os.environ.get("TOKENHOUND_FAKE_MODE")
    if mode:
        return mode
    if shutil.which("go"):
        return "go"
    return "python" if os.name != "nt" else None


def make_fake(path):
    """Write a fake tokenhound binary at path; return False when none can be made."""
    mode = fake_mode()
    if mode == "go":
        if "go" not in _fake_cache:
            out = tempfile.mkdtemp(prefix="th-pypi-fake-")
            exe = os.path.join(out, "tokenhound.exe" if os.name == "nt" else "tokenhound")
            env = dict(os.environ, CGO_ENABLED="0")
            subprocess.run(
                ["go", "build", "-o", exe, FAKE_GO], cwd=REPO, env=env, check=True,
                stdout=subprocess.DEVNULL,
            )
            _fake_cache["go"] = exe
        shutil.copyfile(_fake_cache["go"], path)
    elif mode == "python" and os.name != "nt":
        with open(FAKE_PY, encoding="utf-8") as f:
            body = f.read()
        with open(path, "w", encoding="utf-8") as f:
            f.write("#!%s\n%s" % (sys.executable, body))
    else:
        return False
    os.chmod(path, 0o755)
    return True


def cleanup_fake():
    exe = _fake_cache.pop("go", None)
    if exe:
        shutil.rmtree(os.path.dirname(exe), ignore_errors=True)
