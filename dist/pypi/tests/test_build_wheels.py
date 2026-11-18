"""build_wheels.py tests: tags, RECORD, modes, METADATA, reproducibility, failures."""

import base64
import csv
import hashlib
import io
import os
import shutil
import tempfile
import time
import unittest
import zipfile
from unittest import mock

from helpers import PYPI, binary_content, build_wheels, make_dist, replace_archive, run_build

VERSION = "1.2.3"
PLATFORMS = [
    "macosx_12_0_arm64",
    "macosx_12_0_x86_64",
    "manylinux_2_17_x86_64.manylinux2014_x86_64",
    "manylinux_2_17_aarch64.manylinux2014_aarch64",
    "musllinux_1_2_x86_64",
    "musllinux_1_2_aarch64",
    "win_amd64",
    "win_arm64",
]
# Which archive's binary each wheel must carry.
SOURCE = {
    "macosx_12_0_arm64": ("darwin", "arm64"),
    "macosx_12_0_x86_64": ("darwin", "amd64"),
    "manylinux_2_17_x86_64.manylinux2014_x86_64": ("linux", "amd64"),
    "musllinux_1_2_x86_64": ("linux", "amd64"),
    "manylinux_2_17_aarch64.manylinux2014_aarch64": ("linux", "arm64"),
    "musllinux_1_2_aarch64": ("linux", "arm64"),
    "win_amd64": ("windows", "amd64"),
    "win_arm64": ("windows", "arm64"),
}


def wheel_name(platform, version=VERSION):
    return "tokenhound-%s-py3-none-%s.whl" % (version, platform)


class BuildTestCase(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.mkdtemp(prefix="th-pypi-test-")
        self.addCleanup(shutil.rmtree, self.tmp, True)
        self.out = os.path.join(self.tmp, "out")
        env = mock.patch.dict(os.environ, {"SOURCE_DATE_EPOCH": "1763400000"})
        env.start()
        self.addCleanup(env.stop)

    def build(self, dist=None, archive_version=VERSION, version=None, out=None):
        args = ["--dist", dist or make_dist(self.tmp), "--archive-version", archive_version,
                "--out", out or self.out]
        if version is not None:
            args += ["--version", version]
        return run_build(args)

    def wheels(self, out=None):
        d = out or self.out
        return sorted(f for f in os.listdir(d) if f.endswith(".whl")) if os.path.isdir(d) else []


class TestBuild(BuildTestCase):
    def test_eight_wheels_with_the_expected_tags(self):
        code, _, err = self.build()
        self.assertEqual(code, 0, err)
        self.assertEqual(self.wheels(), sorted(wheel_name(p) for p in PLATFORMS))

    def test_wheel_file_tags_and_purelib(self):
        self.assertEqual(self.build()[0], 0)
        for platform in PLATFORMS:
            with zipfile.ZipFile(os.path.join(self.out, wheel_name(platform))) as z:
                wheel = z.read("tokenhound-1.2.3.dist-info/WHEEL").decode()
            lines = wheel.splitlines()
            self.assertIn("Wheel-Version: 1.0", lines)
            self.assertIn("Root-Is-Purelib: false", lines)
            tags = [line[len("Tag: "):] for line in lines if line.startswith("Tag: ")]
            self.assertEqual(tags, ["py3-none-" + p for p in platform.split(".")], platform)

    def test_layout_binary_and_modes(self):
        self.assertEqual(self.build()[0], 0)
        for platform in PLATFORMS:
            goos, goarch = SOURCE[platform]
            exe = "tokenhound.exe" if goos == "windows" else "tokenhound"
            with zipfile.ZipFile(os.path.join(self.out, wheel_name(platform))) as z:
                names = z.namelist()
                self.assertEqual(names, [
                    "tokenhound/__init__.py",
                    "tokenhound/__main__.py",
                    "tokenhound-1.2.3.data/scripts/" + exe,
                    "tokenhound-1.2.3.dist-info/METADATA",
                    "tokenhound-1.2.3.dist-info/WHEEL",
                    "tokenhound-1.2.3.dist-info/licenses/LICENSE",
                    "tokenhound-1.2.3.dist-info/licenses/NOTICE",
                    "tokenhound-1.2.3.dist-info/RECORD",
                ])
                binary = "tokenhound-1.2.3.data/scripts/" + exe
                self.assertEqual(z.read(binary), binary_content(goos, goarch), platform)
                for info in z.infolist():
                    want = 0o100755 if info.filename == binary else 0o100644
                    self.assertEqual(info.external_attr >> 16, want, info.filename)
                    self.assertEqual(info.create_system, 3)
                with open(os.path.join(PYPI, "tokenhound", "__main__.py"), "rb") as f:
                    self.assertEqual(z.read("tokenhound/__main__.py"), f.read())
                self.assertEqual(z.read("tokenhound-1.2.3.dist-info/licenses/LICENSE"),
                                 b"Apache License 2.0 (test)\n")
                self.assertEqual(z.read("tokenhound-1.2.3.dist-info/licenses/NOTICE"),
                                 b"TokenHound NOTICE (test)\n")

    def test_record_hashes_every_entry(self):
        self.assertEqual(self.build()[0], 0)
        for platform in PLATFORMS:
            with zipfile.ZipFile(os.path.join(self.out, wheel_name(platform))) as z:
                rows = list(csv.reader(io.StringIO(z.read("tokenhound-1.2.3.dist-info/RECORD").decode())))
                self.assertEqual([r[0] for r in rows], z.namelist())
                self.assertEqual(rows[-1], ["tokenhound-1.2.3.dist-info/RECORD", "", ""])
                for name, digest, size in rows[:-1]:
                    data = z.read(name)
                    want = base64.urlsafe_b64encode(hashlib.sha256(data).digest()).rstrip(b"=").decode()
                    self.assertEqual(digest, "sha256=" + want, name)
                    self.assertEqual(int(size), len(data), name)

    def test_metadata(self):
        self.assertEqual(self.build()[0], 0)
        with zipfile.ZipFile(os.path.join(self.out, wheel_name("win_amd64"))) as z:
            meta = z.read("tokenhound-1.2.3.dist-info/METADATA").decode()
        head, _, body = meta.partition("\n\n")
        fields = [tuple(line.split(": ", 1)) for line in head.splitlines()]
        for want in [
            ("Metadata-Version", "2.4"),
            ("Name", "tokenhound"),
            ("Version", VERSION),
            ("License-Expression", "Apache-2.0"),
            ("License-File", "LICENSE"),
            ("License-File", "NOTICE"),
            ("Requires-Python", ">=3.9"),
            ("Description-Content-Type", "text/markdown"),
            ("Project-URL", "Source, https://github.com/aiagentpro/tokenhound"),
        ]:
            self.assertIn(want, fields)
        self.assertTrue(any(k == "Summary" and v for k, v in fields))
        self.assertFalse(any(k == "Requires-Dist" for k, _ in fields), "no runtime dependency")
        with open(os.path.join(PYPI, "tokenhound", "README.md"), encoding="utf-8") as f:
            self.assertEqual(body, f.read())
        # MCP registry ownership marker (Story 4.7): the PyPI description names the server.
        self.assertIn("\nmcp-name: io.github.aiagentpro/tokenhound\n", body)

    def test_linux_binary_serves_glibc_and_musl(self):
        self.assertEqual(self.build()[0], 0)
        for arch in ("x86_64", "aarch64"):
            datas = []
            for platform in PLATFORMS:
                if platform.startswith(("manylinux", "musllinux")) and arch in platform:
                    with zipfile.ZipFile(os.path.join(self.out, wheel_name(platform))) as z:
                        datas.append(z.read("tokenhound-1.2.3.data/scripts/tokenhound"))
            self.assertEqual(len(datas), 2)
            self.assertEqual(datas[0], datas[1])

    def test_snapshot_maps_to_a_dev_version(self):
        dist = make_dist(self.tmp, version="0.0.1-snapshot+abc1234")
        code, _, err = self.build(dist, "0.0.1-snapshot+abc1234", "0.0.1.dev0+abc1234")
        self.assertEqual(code, 0, err)
        self.assertEqual(self.wheels(), sorted(wheel_name(p, "0.0.1.dev0+abc1234") for p in PLATFORMS))
        with zipfile.ZipFile(os.path.join(self.out, wheel_name("win_arm64", "0.0.1.dev0+abc1234"))) as z:
            self.assertIn("tokenhound-0.0.1.dev0+abc1234.data/scripts/tokenhound.exe", z.namelist())

    def test_stale_wheels_are_removed(self):
        os.makedirs(self.out)
        stale = os.path.join(self.out, wheel_name("win_amd64", "0.9.0"))
        open(stale, "w").close()
        stale_tmp = stale + ".tmp"
        open(stale_tmp, "w").close()
        keep = os.path.join(self.out, "other.txt")
        open(keep, "w").close()
        self.assertEqual(self.build()[0], 0)
        self.assertFalse(os.path.exists(stale))
        self.assertFalse(os.path.exists(stale_tmp))
        self.assertEqual([f for f in os.listdir(self.tmp) if f.startswith(".tokenhound-wheels-")], [])
        self.assertTrue(os.path.exists(keep))
        self.assertEqual(len(self.wheels()), 8)


class TestReproducible(BuildTestCase):
    def build_bytes(self, out):
        dist = os.path.join(self.tmp, "dist")
        if not os.path.isdir(dist):
            make_dist(self.tmp)
        code, _, err = self.build(dist=dist, out=out)
        self.assertEqual(code, 0, err)
        result = {}
        for name in self.wheels(out):
            with open(os.path.join(out, name), "rb") as f:
                result[name] = f.read()
        return result

    def test_same_inputs_same_bytes(self):
        a = self.build_bytes(os.path.join(self.tmp, "a"))
        b = self.build_bytes(os.path.join(self.tmp, "b"))
        self.assertEqual(len(a), 8)
        self.assertEqual(a, b)

    def test_timestamps_come_from_source_date_epoch(self):
        self.build_bytes(self.out)
        want = time.gmtime(1763400000)[:6]
        want = want[:5] + (want[5] - want[5] % 2,)  # zip stores even seconds
        for name in self.wheels():
            with zipfile.ZipFile(os.path.join(self.out, name)) as z:
                for info in z.infolist():
                    self.assertEqual(info.date_time, want, info.filename)

    def test_epoch_changes_the_bytes(self):
        a = self.build_bytes(os.path.join(self.tmp, "a"))
        with mock.patch.dict(os.environ, {"SOURCE_DATE_EPOCH": "1763500000"}):
            b = self.build_bytes(os.path.join(self.tmp, "b"))
        self.assertNotEqual(a, b)

    def test_unset_epoch_is_1980(self):
        with mock.patch.dict(os.environ):
            del os.environ["SOURCE_DATE_EPOCH"]
            self.build_bytes(self.out)
        with zipfile.ZipFile(os.path.join(self.out, wheel_name("win_amd64"))) as z:
            self.assertEqual(z.infolist()[0].date_time, (1980, 1, 1, 0, 0, 0))


class TestFailures(BuildTestCase):
    def assert_fails(self, result, code, *needles):
        got, _, err = result
        self.assertEqual(got, code, err)
        for n in needles:
            self.assertIn(n, err)
        self.assertEqual(self.wheels(), [], "no wheel may be written")

    def test_checksum_mismatch_names_the_archive(self):
        dist = make_dist(self.tmp)
        name = "tokenhound_1.2.3_linux_arm64.tar.gz"
        with open(os.path.join(dist, name), "ab") as f:
            f.write(b"tampered")
        self.assert_fails(self.build(dist), 1, "checksum mismatch for " + name)

    def test_missing_archive(self):
        dist = make_dist(self.tmp, skip=[("windows", "arm64")])
        self.assert_fails(self.build(dist), 1, "missing archive(s)", "tokenhound_1.2.3_windows_arm64.zip")

    def test_archive_not_in_checksums(self):
        dist = make_dist(self.tmp)
        sums = os.path.join(dist, "checksums.txt")
        with open(sums) as f:
            lines = [l for l in f if "darwin_amd64.tar.gz" not in l or l.rstrip().endswith(".spdx.json")]
        with open(sums, "w") as f:
            f.writelines(lines)
        self.assert_fails(self.build(dist), 1, "tokenhound_1.2.3_darwin_amd64.tar.gz is not listed in checksums.txt")

    def test_no_checksums_file(self):
        dist = make_dist(self.tmp)
        os.remove(os.path.join(dist, "checksums.txt"))
        self.assert_fails(self.build(dist), 1, "checksums.txt not found")

    def test_archive_without_notice(self):
        dist = make_dist(self.tmp, drop="NOTICE")
        self.assert_fails(self.build(dist), 1, "has no NOTICE")

    def test_corrupt_archive(self):
        dist = make_dist(self.tmp)
        name = "tokenhound_1.2.3_windows_amd64.zip"
        replace_archive(dist, name, b"not a zip")
        self.assert_fails(self.build(dist), 1, "cannot read " + name)

    def test_corrupt_member_data_is_exit_1_not_a_traceback(self):
        for name in ("tokenhound_1.2.3_windows_arm64.zip", "tokenhound_1.2.3_linux_amd64.tar.gz"):
            with self.subTest(name=name):
                root = tempfile.mkdtemp(dir=self.tmp)
                dist = make_dist(root, big=True)
                with open(os.path.join(dist, name), "rb") as f:
                    data = bytearray(f.read())
                mid = len(data) // 2
                if name.endswith(".zip"):
                    data[mid:mid + 64] = bytes(64)  # the zip CRC check fails
                else:
                    del data[mid:]  # the gzip stream ends early
                replace_archive(dist, name, bytes(data))
                code, _, err = self.build(dist)
                self.assertEqual(code, 1, err)
                self.assertIn("cannot read " + name, err)
                self.assertNotIn("Traceback", err)
                self.assertEqual(self.wheels(), [])

    def test_failed_build_keeps_the_previous_wheels(self):
        self.assertEqual(self.build()[0], 0)
        before = self.wheels()
        open(os.path.join(self.out, "tokenhound-0.9.0-py3-none-win_amd64.whl.tmp"), "w").close()
        root = tempfile.mkdtemp(dir=self.tmp)
        dist = make_dist(root, version="1.2.4")
        replace_archive(dist, "tokenhound_1.2.4_windows_amd64.zip", b"not a zip")
        code, _, err = self.build(dist, archive_version="1.2.4")
        self.assertEqual(code, 1, err)
        self.assertEqual(self.wheels(), before)
        leftovers = [f for f in os.listdir(self.tmp) if f.startswith(".tokenhound-wheels-")]
        self.assertEqual(leftovers, [], "staging dir left behind")

    def test_dot_slash_zip_members(self):
        dist = make_dist(self.tmp, dot_slash=True)
        code, _, err = self.build(dist)
        self.assertEqual(code, 0, err)
        self.assertEqual(len(self.wheels()), 8)


class TestVersions(BuildTestCase):
    def test_release_version_must_equal_archive_version(self):
        self.assert_usage(self.build(version="1.2.4"), "must equal the release version 1.2.3")

    def test_explicit_equal_version(self):
        self.assertEqual(self.build(version=VERSION)[0], 0)

    def test_not_pep440(self):
        dist = make_dist(self.tmp, version="0.0.1-snapshot+abc1234")
        self.assert_usage(self.build(dist, "0.0.1-snapshot+abc1234", "0.0.1-snapshot+abc1234"),
                          "not a normalized PEP 440 version")

    def test_release_segment_must_match(self):
        dist = make_dist(self.tmp, version="0.0.1-snapshot+abc1234")
        self.assert_usage(self.build(dist, "0.0.1-snapshot+abc1234", "0.0.10.dev0+abc1234"),
                          "does not start with the release segment 0.0.1")
        self.assert_usage(self.build(dist, "0.0.1-snapshot+abc1234", "0.0.1.5.dev0"),
                          "does not start with the release segment 0.0.1")

    def test_archive_version_with_v(self):
        self.assert_usage(self.build(archive_version="v1.2.3"), "not a semantic version")

    def test_bad_source_date_epoch(self):
        with mock.patch.dict(os.environ, {"SOURCE_DATE_EPOCH": "yesterday"}):
            self.assert_usage(self.build(), "SOURCE_DATE_EPOCH")

    def test_missing_arguments(self):
        code, _, err = run_build(["--dist", self.tmp])
        self.assertEqual(code, 2)
        self.assertIn("usage:", err)

    def test_prereleases_map_without_version(self):
        for archive, wheel in [("1.0.0-rc.1", "1.0.0rc1"), ("1.0.0-beta.2", "1.0.0b2"),
                               ("2.3.4-alpha.0", "2.3.4a0")]:
            with self.subTest(archive=archive):
                root = tempfile.mkdtemp(dir=self.tmp)
                out = os.path.join(root, "out")
                code, _, err = self.build(make_dist(root, version=archive), archive, out=out)
                self.assertEqual(code, 0, err)
                self.assertEqual(self.wheels(out), sorted(wheel_name(p, wheel) for p in PLATFORMS))

    def test_unmapped_archive_version_needs_version(self):
        for archive in ("0.0.1-snapshot+abc1234", "1.0.0-rc1", "1.0.0+build.5", "1.0.0-rc.1+b"):
            with self.subTest(archive=archive):
                root = tempfile.mkdtemp(dir=self.tmp)
                self.assert_usage(self.build(make_dist(root, version=archive), archive),
                                  "no automatic PEP 440 mapping")

    def test_prerelease_or_build_never_gets_a_clean_version(self):
        for archive, version in [("0.0.1-snapshot+abc1234", "0.0.1"), ("1.0.0-rc.1", "1.0.0"),
                                 ("1.0.0+build.5", "1.0.0.post1")]:
            with self.subTest(archive=archive):
                root = tempfile.mkdtemp(dir=self.tmp)
                self.assert_usage(self.build(make_dist(root, version=archive), archive, version),
                                  "is a clean release")
        root = tempfile.mkdtemp(dir=self.tmp)
        out = os.path.join(root, "out")
        dist = make_dist(root, version="1.0.0+build.5")
        self.assertEqual(self.build(dist, "1.0.0+build.5", "1.0.0+build.5", out=out)[0], 0)

    def test_pep440_examples(self):
        for good in ["1.2.3", "1.0.0rc1", "1.0.0.dev0+abc1234", "1.0.0.post1", "1!1.0.0"]:
            self.assertTrue(build_wheels.PEP440.match(good), good)
        for bad in ["1.2.3-rc.1", "v1.2.3", "1.0.0.dev0+ABC", "01.2.3", "1.2.3+", "1.2.3 "]:
            self.assertFalse(build_wheels.PEP440.match(bad), bad)

    def assert_usage(self, result, needle):
        code, _, err = result
        self.assertEqual(code, 2, err)
        self.assertIn(needle, err)
        self.assertEqual(self.wheels(), [])


if __name__ == "__main__":
    unittest.main()
