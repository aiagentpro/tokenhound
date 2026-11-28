# tokenhound

Find the AI keys your coding agents have spread, see which are live and what they
cost, and stop them going public.

```sh
npx tokenhound
npx tokenhound scan path/to/repo
echo "$TEXT" | npx tokenhound scan -
```

This package is a thin launcher for the native TokenHound binary. npm installs the
binary for your platform from one of six optional dependencies
(`@tokenhound/darwin-arm64`, `@tokenhound/darwin-x64`, `@tokenhound/linux-arm64`,
`@tokenhound/linux-x64`, `@tokenhound/win32-arm64`, `@tokenhound/win32-x64`), all
pinned to this exact version. There are no install scripts. The launcher only runs that
binary with your arguments, stdin, stdout and stderr, forwards SIGINT, SIGTERM and
SIGHUP (on Windows, Ctrl+C reaches the binary directly), and exits with the binary's exit code (0 clean, 1 findings, 2 error).

If your install skipped optional dependencies (`--omit=optional`,
`--no-optional`) or your platform is not one of the six, the launcher says so and
exits 2. See https://github.com/aiagentpro/tokenhound#install for other ways to
install.

Every package is published from the GitHub release workflow with npm provenance.
Check it with `npm audit signatures` after installing.

Documentation, source and issues: https://github.com/aiagentpro/tokenhound
