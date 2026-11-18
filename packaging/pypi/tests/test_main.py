"""python -m tokenhound launcher tests, against a fake binary in a throwaway venv.

The fake (testdata/fake/main.go, or testdata/fake_tokenhound.py on POSIX without Go)
sits where pip puts the wheel's script: the venv's scripts directory. The launcher
package is imported from packaging/pypi through PYTHONPATH.
"""

import ast
import json
import os
import shutil
import subprocess
import sys
import tempfile
import unittest
import venv

from helpers import PYPI, cleanup_fake, fake_mode, make_fake

EXE = "tokenhound.exe" if os.name == "nt" else "tokenhound"
POSIX = os.name != "nt"


def setUpModule():
    if fake_mode() is None:
        raise unittest.SkipTest("no fake binary: Windows needs Go on PATH to build one")


def tearDownModule():
    cleanup_fake()


def same(path):
    """Normalize a path (bytes from a fake's whoami, or str) for comparison."""
    if isinstance(path, bytes):
        path = path.decode("utf-8").strip()
    return os.path.normcase(os.path.realpath(path))


def scripts_dir(env_dir):
    return os.path.join(env_dir, "Scripts" if os.name == "nt" else "bin")


class LauncherTestCase(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.root = tempfile.mkdtemp(prefix="th-pypi-main-")
        cls.venv = os.path.join(cls.root, "venv")
        venv.EnvBuilder(with_pip=False, symlinks=POSIX).create(cls.venv)
        cls.python = os.path.join(scripts_dir(cls.venv), "python.exe" if os.name == "nt" else "python")
        cls.empty = os.path.join(cls.root, "empty")
        os.makedirs(cls.empty)

    @classmethod
    def tearDownClass(cls):
        shutil.rmtree(cls.root, ignore_errors=True)

    def env(self, pythonpath=PYPI, path=None, userbase=None):
        env = dict(os.environ)
        for k in ("PYTHONHOME", "PYTHONSTARTUP", "PYTHONNOUSERSITE", "VIRTUAL_ENV"):
            env.pop(k, None)
        env["PYTHONPATH"] = pythonpath
        # No user-scheme binary unless a test puts one there.
        env["PYTHONUSERBASE"] = userbase or self.empty
        env["PYTHONUTF8"] = "1"
        env["PATH"] = self.empty if path is None else path
        return env

    def run_module(self, args, python=None, input=b"", **kw):
        return subprocess.run(
            [python or self.python, "-m", "tokenhound"] + list(args),
            input=input, stdout=subprocess.PIPE, stderr=subprocess.PIPE, env=self.env(**kw),
            cwd=self.empty, timeout=60,
        )


class TestWithBinary(LauncherTestCase):
    @classmethod
    def setUpClass(cls):
        super(TestWithBinary, cls).setUpClass()
        make_fake(os.path.join(scripts_dir(cls.venv), EXE))

    def test_exit_codes_pass_through(self):
        for code in (0, 1, 2, 3):
            r = self.run_module(["exit", str(code)])
            self.assertEqual(r.returncode, code, r.stderr)
            self.assertEqual(r.stderr, b"")

    def test_stdin_stdout_stderr_unchanged(self):
        data = "line one\nsk-not-a-key caf\u00e9\n".encode("utf-8")
        r = self.run_module(["scan", "-"], input=data)
        self.assertEqual(r.returncode, 1)
        self.assertEqual(r.stdout.replace(b"\r\n", b"\n"), b"stdin:" + data)
        self.assertEqual(r.stderr.replace(b"\r\n", b"\n"), b"fake stderr\n")

    def test_arguments_with_spaces_and_unicode_unchanged(self):
        args = ["scan", "my dir/caf\u00e9", "--format", "json", "", 'a"quote', "it's",
                "tab\there", "back\\slash\\", "\u65e5\u672c\u8a9e", "-"]
        r = self.run_module(["args"] + args)
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertEqual(json.loads(r.stdout.decode("utf-8")), args)

    def test_no_arguments(self):
        r = self.run_module(["args"])
        self.assertEqual(json.loads(r.stdout.decode("utf-8")), [])

    def test_venv_binary_wins_over_path(self):
        d = tempfile.mkdtemp(prefix="th-pypi-path-")
        self.addCleanup(shutil.rmtree, d, True)
        make_fake(os.path.join(d, EXE))
        r = self.run_module(["whoami"], path=d)
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertEqual(same(r.stdout), same(os.path.join(scripts_dir(self.venv), EXE)))

    @unittest.skipUnless(POSIX, "exec replaces the process on POSIX only")
    def test_posix_execs_in_place(self):
        p = subprocess.Popen(
            [self.python, "-m", "tokenhound", "pid"], stdout=subprocess.PIPE,
            stderr=subprocess.PIPE, env=self.env(), cwd=self.empty,
        )
        out, err = p.communicate(timeout=60)
        self.assertEqual(p.returncode, 0, err)
        self.assertEqual(int(out), p.pid)

    @unittest.skipIf(POSIX, "Windows runs the binary as a child")
    def test_windows_runs_a_child(self):
        p = subprocess.Popen(
            [self.python, "-m", "tokenhound", "pid"], stdout=subprocess.PIPE,
            stderr=subprocess.PIPE, env=self.env(), cwd=self.empty,
        )
        out, err = p.communicate(timeout=60)
        self.assertEqual(p.returncode, 0, err)
        self.assertNotEqual(int(out), p.pid)


class TestLookup(LauncherTestCase):
    """No binary in the venv: the other places the launcher looks, and the error."""

    def test_missing_binary_is_one_line_exit_2(self):
        r = self.run_module(["version"])
        self.assertEqual(r.returncode, 2)
        self.assertEqual(r.stdout, b"")
        lines = r.stderr.decode("utf-8").splitlines()
        self.assertEqual(len(lines), 1, lines)
        self.assertTrue(lines[0].startswith("tokenhound: cannot find the TokenHound binary"), lines[0])

    def test_pip_install_target_layout(self):
        target = tempfile.mkdtemp(prefix="th-pypi-target-")
        self.addCleanup(shutil.rmtree, target, True)
        shutil.copytree(os.path.join(PYPI, "tokenhound"), os.path.join(target, "tokenhound"))
        os.makedirs(os.path.join(target, "bin"))
        make_fake(os.path.join(target, "bin", EXE))
        r = self.run_module(["version"], pythonpath=target)
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertEqual(r.stdout.strip(), b"tokenhound fake")

    def test_user_scheme(self):
        userbase = tempfile.mkdtemp(prefix="th-pypi-user-")
        self.addCleanup(shutil.rmtree, userbase, True)
        probe = subprocess.run(
            [self.python, "-c",
             "import sysconfig, tokenhound.__main__ as m; "
             "print(sysconfig.get_path('scripts', scheme=m._user_scheme()))"],
            stdout=subprocess.PIPE, stderr=subprocess.PIPE, env=self.env(userbase=userbase),
            cwd=self.empty, check=True,
        )
        user_scripts = probe.stdout.decode().strip()
        self.assertTrue(user_scripts.startswith(userbase), user_scripts)
        os.makedirs(user_scripts)
        make_fake(os.path.join(user_scripts, EXE))
        r = self.run_module(["version"], userbase=userbase)
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertEqual(r.stdout.strip(), b"tokenhound fake")

    def test_path_and_cwd_are_never_searched(self):
        d = tempfile.mkdtemp(prefix="th-pypi-path-")
        self.addCleanup(shutil.rmtree, d, True)
        make_fake(os.path.join(d, EXE))
        r = subprocess.run(
            [self.python, "-m", "tokenhound", "version"], stdout=subprocess.PIPE,
            stderr=subprocess.PIPE, env=self.env(path=d), cwd=d, timeout=60,
        )
        self.assertEqual(r.returncode, 2, r.stdout)
        self.assertIn(b"cannot find the TokenHound binary", r.stderr)

    def installed(self, listed_mode=0o755):
        """A site dir with the package, a dist-info whose RECORD lists elsewhere/EXE,
        and a second fake in bin/ (the pip --target spot) that must not run."""
        site = tempfile.mkdtemp(prefix="th-pypi-site-")
        self.addCleanup(shutil.rmtree, site, True)
        shutil.copytree(os.path.join(PYPI, "tokenhound"), os.path.join(site, "tokenhound"))
        info = os.path.join(site, "tokenhound-1.0.0.dist-info")
        os.makedirs(info)
        with open(os.path.join(info, "METADATA"), "w") as f:
            f.write("Metadata-Version: 2.4\nName: tokenhound\nVersion: 1.0.0\n")
        with open(os.path.join(info, "RECORD"), "w") as f:
            f.write("tokenhound/__main__.py,,\nelsewhere/%s,,\ntokenhound-1.0.0.dist-info/RECORD,,\n" % EXE)
        for d in ("elsewhere", "bin"):
            os.makedirs(os.path.join(site, d))
            make_fake(os.path.join(site, d, EXE))
        listed = os.path.join(site, "elsewhere", EXE)
        os.chmod(listed, listed_mode)
        return site, listed

    def test_distribution_files_win(self):
        site, listed = self.installed()
        r = self.run_module(["whoami"], pythonpath=site)
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertEqual(same(r.stdout), same(listed))

    @unittest.skipUnless(POSIX and os.geteuid() != 0, "needs a non-root POSIX user")
    def test_unrunnable_listed_binary_exit_2(self):
        site, _ = self.installed(listed_mode=0o644)
        r = self.run_module(["version"], pythonpath=site)
        self.assertEqual(r.returncode, 2)
        lines = r.stderr.decode("utf-8").splitlines()
        self.assertEqual(len(lines), 1, lines)
        self.assertTrue(lines[0].startswith("tokenhound: cannot run "), lines[0])

    @unittest.skipUnless(POSIX and os.geteuid() != 0, "needs a non-root POSIX user")
    def test_non_executable_in_scripts_dirs_is_skipped(self):
        target = tempfile.mkdtemp(prefix="th-pypi-noexec-")
        self.addCleanup(shutil.rmtree, target, True)
        shutil.copytree(os.path.join(PYPI, "tokenhound"), os.path.join(target, "tokenhound"))
        os.makedirs(os.path.join(target, "bin"))
        exe = os.path.join(target, "bin", EXE)
        make_fake(exe)
        os.chmod(exe, 0o644)
        r = self.run_module(["version"], pythonpath=target)
        self.assertEqual(r.returncode, 2)
        self.assertIn(b"cannot find the TokenHound binary", r.stderr)


class TestLauncherSource(unittest.TestCase):
    def test_python39_compatible_syntax(self):
        with open(os.path.join(PYPI, "tokenhound", "__main__.py"), encoding="utf-8") as f:
            src = f.read()
        ast.parse(src, feature_version=(3, 9))

    def test_launcher_has_no_dependencies(self):
        with open(os.path.join(PYPI, "tokenhound", "__main__.py"), encoding="utf-8") as f:
            tree = ast.parse(f.read())
        names = set()
        for node in ast.walk(tree):
            if isinstance(node, ast.Import):
                names.update(a.name.split(".")[0] for a in node.names)
            elif isinstance(node, ast.ImportFrom):
                names.add((node.module or "").split(".")[0])
        self.assertEqual(names, {"importlib", "os", "subprocess", "sys", "sysconfig"})


if __name__ == "__main__":
    unittest.main()
