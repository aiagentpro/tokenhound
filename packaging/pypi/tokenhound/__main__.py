"""Run the TokenHound binary installed with this wheel: python -m tokenhound [args].

The wheel installs the native binary as the `tokenhound` script; this module only
finds it and runs it with the same arguments, stdin, stdout and stderr, and returns
its exit code (0 clean, 1 findings, 2 error). On POSIX it replaces this process
(exec); on Windows it runs the binary as a child and exits with its code. It carries
no other logic (AD-17).
"""

import os
import subprocess
import sys
import sysconfig

EXE = "tokenhound.exe" if os.name == "nt" else "tokenhound"
MISSING = (
    "tokenhound: cannot find the TokenHound binary for this install; reinstall the "
    "tokenhound wheel for your platform. See https://github.com/aiagentpro/tokenhound#install"
)


def _user_scheme():
    if sys.version_info >= (3, 10):
        return sysconfig.get_preferred_scheme("user")
    if os.name == "nt":
        return "nt_user"
    if sys.platform == "darwin" and getattr(sys, "_framework", None):
        return "osx_framework_user"
    return "posix_user"


def _from_distribution():
    """Return the binary this installed tokenhound distribution lists, or None.

    The wheel ships it under tokenhound-<version>.data/scripts/; the installer
    records where it put it (usually ../../../bin/tokenhound) in RECORD.
    """
    try:
        from importlib import metadata
    except ImportError:
        return None
    try:
        files = metadata.distribution("tokenhound").files or []
    except metadata.PackageNotFoundError:
        return None
    for f in files:
        if f.name == EXE:
            path = os.path.abspath(str(f.locate()))
            if os.path.isfile(path):
                return path
    return None


def _runnable(path):
    return os.path.isfile(path) and (os.name == "nt" or os.access(path, os.X_OK))


def find_binary():
    """Return the path of the installed binary, or None.

    First the binary listed in this distribution's installed files, then this
    interpreter's scripts directory, the user scheme's scripts directory
    (pip install --user) and bin/ next to the package (pip install --target). PATH
    and the current directory are never searched, so another tokenhound never runs.
    """
    path = _from_distribution()
    if path:
        return path
    dirs = [sysconfig.get_path("scripts")]
    try:
        dirs.append(sysconfig.get_path("scripts", scheme=_user_scheme()))
    except KeyError:
        pass
    dirs.append(os.path.join(os.path.dirname(os.path.dirname(os.path.abspath(__file__))), "bin"))
    for d in dirs:
        if d:
            path = os.path.join(d, EXE)
            if _runnable(path):
                return path
    return None


def main():
    binary = find_binary()
    if binary is None:
        sys.stderr.write(MISSING + "\n")
        return 2
    args = [binary] + sys.argv[1:]
    try:
        if os.name != "nt":
            os.execv(binary, args)
        child = subprocess.Popen(args)
    except OSError as err:
        sys.stderr.write("tokenhound: cannot run %s: %s\n" % (binary, err.strerror or err))
        return 2
    while True:
        try:
            return child.wait()
        except KeyboardInterrupt:
            # Ctrl+C reaches the binary directly through the console; wait for it.
            continue


if __name__ == "__main__":
    sys.exit(main())
