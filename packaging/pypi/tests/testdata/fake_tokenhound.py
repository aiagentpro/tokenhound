"""The fake tokenhound binary as a Python script, for POSIX hosts without Go.

Same commands as testdata/fake/main.go; helpers.make_fake copies it with a shebang
naming the test interpreter.
"""

import json
import os
import sys


def fake(args):
    if not args:
        return 99
    cmd, rest = args[0], args[1:]
    if cmd == "exit":
        return int(rest[0])
    if cmd == "args":
        sys.stdout.write(json.dumps(rest) + "\n")
        return 0
    if cmd == "scan":
        data = sys.stdin.buffer.read()
        sys.stdout.buffer.write(b"stdin:" + data)
        sys.stderr.write("fake stderr\n")
        return 1
    if cmd == "version":
        sys.stdout.write("tokenhound fake\n")
        return 0
    if cmd == "whoami":
        sys.stdout.write(os.path.abspath(sys.argv[0]) + "\n")
        return 0
    if cmd == "pid":
        sys.stdout.write("%d\n" % os.getpid())
        return 0
    sys.stderr.write("fake: unknown command %s\n" % cmd)
    return 99


if __name__ == "__main__":
    sys.exit(fake(sys.argv[1:]))
