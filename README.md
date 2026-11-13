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
tokenhound version                     # version, build and registry snapshot
tokenhound providers                   # providers and detectors this binary knows
tokenhound providers --format json     # the same as JSON
```

Every command accepts `--format`, `--log-format text|json` and `-v` for debug logs.
A usage error prints one line saying what is wrong and the correct form, and exits 2.

## Development

```sh
make help             # list targets
make tools            # install the pinned golangci-lint
make release-tools    # install the pinned goreleaser (for make snapshot)
make test             # unit tests with the race detector
make lint             # golangci-lint, including the architecture rules
make lint-selftest    # prove every architecture lint rule still fires
make dash-lint        # no em dashes, en dashes or ellipsis characters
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
