# tokenhound

Find the AI keys your coding agents have spread, see which are live and what they
cost, and stop them going public.

```sh
uvx tokenhound
pipx run tokenhound scan path/to/repo
echo "$TEXT" | uvx tokenhound scan -
```

This package ships the native TokenHound binary in platform wheels for macOS 12 or
later (arm64, x86_64), Linux with glibc 2.17 or later or musl 1.2 or later (x86_64,
aarch64) and Windows (x64, arm64). It needs Python 3.9 or later only to install.
There is no source distribution: on any other platform pip reports that no matching
distribution exists and builds nothing.

The wheel installs the binary as the `tokenhound` command. `python -m tokenhound`
runs the same binary with your arguments, stdin, stdout and stderr, and returns its
exit code (0 clean, 1 findings, 2 error). There is no Python API and no dependency.

Every wheel is built from the signed GitHub release archives and uploaded from the
release workflow with PyPI trusted publishing and PEP 740 attestations, visible on
each file's page on pypi.org.

Documentation, source and issues: https://github.com/aiagentpro/tokenhound

TokenHound is listed in the official MCP registry; the next line is the ownership
marker the registry checks.

mcp-name: io.github.aiagentpro/tokenhound
