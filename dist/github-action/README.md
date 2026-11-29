# TokenHound Action

Fail pull requests that add a live AI key. The Action runs the
[TokenHound](https://github.com/aiagentpro/tokenhound) binary on the pull request,
verifies keys with read-only calls, prices the exposure and reports it in one place:

- one pull request comment, updated in place on every run;
- annotations on the lines that hold a key (at most 10 per level, GitHub's per-step limit);
- SARIF uploaded to code scanning (category `tokenhound`);
- step outputs for later steps.

No key is ever printed: the comment, annotations, outputs and logs show only the
redacted form (`sk-pro...a1b2 (51)`).

## Usage

```yaml
name: tokenhound
on:
  pull_request:

permissions:
  contents: read

jobs:
  scan:
    runs-on: ubuntu-latest
    permissions:
      contents: read
      pull-requests: write    # the PR comment
      security-events: write  # the SARIF upload
    steps:
      - uses: actions/checkout@<sha> # pin by commit SHA
        with:
          fetch-depth: 0      # history since the base commit is scanned
      - uses: aiagentpro/tokenhound/dist/github-action@<commit-sha> # v1.0.0
        with:
          new-only: true      # fail only on keys that are not in the baseline
```

The Action lives in the TokenHound repository at `dist/github-action`, so the
reference is `aiagentpro/tokenhound/dist/github-action@<ref>`. Pin `<ref>` to a release
tag (`v1.0.0`) or, better, that tag's commit SHA with the tag in a comment. There is
no moving `@v1` tag: release tags never move.

Without `fetch-depth: 0` the Action deepens a shallow checkout itself, which takes
longer.

## Inputs

| Input | Default | What it does |
| --- | --- | --- |
| `version` | `1.0.0` | TokenHound release to run (an exact version). |
| `path` | `.` | Directory to scan, relative to the workspace. |
| `new-only` | `false` | Fail only on findings that are not in the base branch baseline file. |
| `comment` | `true` | Post or update the pull request comment. Off: the summary goes to the job summary. |
| `upload-sarif` | `true` | Upload `tokenhound.sarif` to code scanning. |
| `github-token` | `${{ github.token }}` | Token for the comment and the SARIF upload. |
| `signer-identity` | (unset) | Test only, see below. Leave it unset. |

## Outputs

| Output | Value |
| --- | --- |
| `grade` | Grade of the scan, A to F. |
| `live-count` | Live keys found (not suppressed). |
| `new-count` | Findings not in the base branch baseline (not suppressed). |
| `dollars-at-risk-per-day` | Dollars a day at risk from live keys, for example `310.00`. |
| `report-dir` | Directory holding `tokenhound.json` and `tokenhound.sarif`. |

## Exit status

The step fails like `tokenhound scan`: it passes when nothing matched `fail_on`
(default: live keys), fails when something did, and fails with
`TokenHound could not run: <code>` when the scan itself could not run.

## A pull request cannot silence its own leak

`tokenhound.yaml`, the ignore file and the baseline file are read from the pull
request's base commit (`git show <base sha>:<file>`) and passed to the binary with
`--project-config`, `--ignore-file` and `--baseline`. A pull request that loosens
`fail_on`, ignores its key or adds it to the baseline changes nothing for its own
check; the comment says which of these files changed and that the base branch
version was used. A file the base commit lacks is treated as empty (no baseline).

## Permissions and forks

The comment needs `pull-requests: write` and the SARIF upload needs
`security-events: write`. A pull request from a fork gets a read-only token, so the
comment and the upload are skipped: the summary goes to the job summary with one
warning. The same happens when a permission is missing. Neither case fails the check;
only the scan decides that.

## How the binary is verified

The Action holds no scanning logic: it downloads the release binary and runs it. The
binary runs only after both checks pass:

1. `checksums.txt`, `checksums.txt.sigstore.json` and the archive are downloaded from
   `https://github.com/aiagentpro/tokenhound/releases/download/v<version>/`.
2. `cosign verify-blob --bundle checksums.txt.sigstore.json` checks `checksums.txt`
   against the certificate identity
   `https://github.com/aiagentpro/tokenhound/.github/workflows/release.yml@refs/heads/main`
   and the issuer `https://token.actions.githubusercontent.com`.
3. The archive's sha256 must match its line in `checksums.txt`.

Any failure prints `TokenHound binary verification failed: <reason>` and fails the
step without running the binary.

Release asset contract: tag `v<version>`; archives
`tokenhound_<version>_<os>_<arch>.tar.gz` (`.zip` for windows) with the binary
`tokenhound` (`tokenhound.exe`) at the archive root, os `linux`, `darwin` or
`windows`, arch `amd64` or `arm64`; `checksums.txt` and
`checksums.txt.sigstore.json`.

Supported runners: GitHub-hosted ubuntu, macOS and Windows runners on x64 and arm64
(`ubuntu-latest`, `ubuntu-24.04-arm`, `macos-latest`, `macos-15-intel`,
`windows-latest`, `windows-11-arm`).
cosign comes from `sigstore/cosign-installer` on every runner except Windows ARM64,
where that installer stops with `unsupported architecture ARM64`. There the Action
downloads cosign v3.1.4's `cosign-windows-amd64.exe` from the sigstore/cosign GitHub
release (cosign publishes no Windows ARM64 build; Windows 11 on ARM runs it under x64
emulation) and checks its sha256 against the value pinned in
[`scripts/install-cosign.sh`](scripts/install-cosign.sh), taken from that release's
`cosign_checksums.txt`; on a mismatch nothing is installed and the step fails. On
Windows ARM runners use a release after `v1.0.0`, which fails there.

### Test only: `signer-identity` and `TOKENHOUND_TEST_RELEASE_URL`

The Action's own self-test (the `action-selftest` job of
[`.github/workflows/ci.yml`](../../.github/workflows/ci.yml), which runs it with
`uses: ./dist/github-action`) builds TokenHound from source, signs its test `checksums.txt` keyless with the self-test workflow's
identity, points the download at those files with the `TOKENHOUND_TEST_RELEASE_URL`
environment variable and passes that identity as `signer-identity`. Both exist for the
self-test only. The signature and checksum checks still run; do not set either in
your workflows.

## License

Apache-2.0, see [LICENSE](LICENSE).
