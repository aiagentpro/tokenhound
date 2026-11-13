# TokenHound

Find leaked AI keys before attackers do.

TokenHound finds leaked AI provider keys wherever developers and coding agents leave
them: agent configs and transcripts on your machine, the working tree, staged changes,
full git history, container images, archives, notebooks and whole GitHub orgs or
GitLab groups. It verifies each key safely with read-only calls, prices the exposure
in dollars at risk per day and rolls it all into an A to F grade.

> Status: early development. The repository skeleton is in place; scanning arrives in
> the next releases. See [CHANGELOG.md](CHANGELOG.md).

## Build from source

Requirements: Go 1.27 or later and git.

```sh
git clone https://github.com/aiagentpro/tokenhound.git
cd tokenhound
make build            # writes bin/tokenhound (bin/tokenhound.exe on Windows)
./bin/tokenhound --help
```

Or install straight into your `GOBIN`:

```sh
go install github.com/aiagentpro/tokenhound/cmd/tokenhound@latest
```

## Usage

```sh
tokenhound scan                        # scan the current directory
tokenhound scan path/to/repo           # scan a directory or one file
echo "$TEXT" | tokenhound scan -       # scan standard input
tokenhound scan --format json          # the JSON Report on stdout, summary on stderr
tokenhound scan --format json -o r.json             # the JSON Report to a file
tokenhound scan --format json,terminal -o reports   # reports/tokenhound.json, summary on stdout
tokenhound version                     # version, build and registry snapshot
tokenhound providers                   # providers and detectors this binary knows
tokenhound providers --format json     # the same as JSON
```

Every command accepts `--format`, `--log-format text|json` and `-v` for debug logs.
A usage error prints one line saying what is wrong and the correct form, and exits 2.

`scan` exit codes: `0` no unsuppressed finding matched `fail_on` (by default, no live
key), `1` at least one did, `2` a usage error, a path that cannot be scanned or a
fatal error. Findings from generated test keys are suppressed unless
`--include-test-keys` is given. The JSON Report follows
[`docs/schema/report.v1.json`](docs/schema/report.v1.json).

## Development

```sh
make help             # list targets
make tools            # install the pinned golangci-lint
make release-tools    # install the pinned goreleaser (for make snapshot)
make test             # unit tests with the race detector
make lint             # golangci-lint, including the architecture rules
make lint-selftest    # prove every architecture lint rule still fires
make dash-lint        # no em dashes, en dashes or ellipsis characters
make leak-test        # no output ever shows more of a key than its redacted form
make self-scan        # scan this repository; fails on any unsuppressed finding
make cover            # per-package coverage
make snapshot         # local cross-builds into dist/, nothing is published
```

See [CONTRIBUTING.md](CONTRIBUTING.md) before opening a pull request.

## Security

Please report vulnerabilities privately through
[GitHub security advisories](https://github.com/aiagentpro/tokenhound/security/advisories/new).
See [SECURITY.md](SECURITY.md).

## License

TokenHound is licensed under the [Apache License 2.0](LICENSE). The registry data
under [`registry/`](registry/) is dedicated to the public domain under
[CC0 1.0](registry/LICENSE). See [NOTICE](NOTICE).
