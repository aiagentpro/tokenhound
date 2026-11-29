# Releasing TokenHound

Releases are cut by one workflow, `.github/workflows/release.yml`, with no manual
build, tag or upload step. Nobody pushes tags by hand.

## How a release happens

1. Pull requests target the integration branch `dev` with Conventional Commit titles
   (`feat: ...`, `fix: ...`) and a line under `## [Unreleased]` in `CHANGELOG.md`, as
   described in `CONTRIBUTING.md`.
2. To start a release, a maintainer opens a pull request from `dev` into `main` and
   merges it once CI passes (merge commit, so the Conventional Commits reach `main`).
3. On every push to `main`, the `release-please` job opens or updates one release PR
   that bumps `.github/.release-please-manifest.json`. Before 1.0.0 a `feat` bumps the minor
   version and a breaking change also bumps only the minor version.
4. `CHANGELOG.md` stays hand-written. release-please runs with `skip-changelog: true`;
   the `changelog` job checks out the release PR branch and runs
   `go run ./tools/changelogrelease cut X.Y.Z YYYY-MM-DD`, which renames
   `## [Unreleased]` to `## [X.Y.Z] - YYYY-MM-DD` and adds a fresh, empty
   `## [Unreleased]`. It commits to the release PR only when the file changed, so
   reruns are harmless. The cut fails if `## [Unreleased]` is empty. The date in the
   heading is the day the release PR was prepared, not the day it is merged.
5. A maintainer reviews and merges the release PR on GitHub (web UI or
   `gh pr merge`; never by pushing a local merge). release-please then creates tag
   `vX.Y.Z` and the GitHub Release as a draft.
6. The `tag-signature` job (gated on `release_created`) runs
   `scripts/tag-signature.sh` and fails the run, naming the tag, unless the tag
   resolves to this run's commit and that commit carries a GitHub-verified signature
   (see
   [Release tag signatures](#release-tag-signatures)). Every build and publish job
   below needs it, so an unsigned tag stops the release before anything is built.
7. In the same workflow run, the `goreleaser` job (gated on `release_created`) checks
   out the tag and runs GoReleaser v2.20.2 with `--skip=publish`. It builds six
   binaries (darwin, linux and windows on amd64 and arm64) with `CGO_ENABLED=0`,
   `-trimpath` and commit-time stamps, one archive and one SPDX JSON SBOM per target,
   and `checksums.txt`, which it signs with cosign v3.1.4 keyless (bundle
   `checksums.txt.sigstore.json`).
8. The job checks that the binary reports the tag version, then self-scans `bin/release/`
   with the freshly built binary. Any finding fails the job before anything is
   uploaded; the log names finding ids only, never key material. It then verifies the
   cosign bundle with the same `cosign verify-blob` command shown below.
9. It builds the release notes with `changelogrelease notes -repo`: that version's
   `CHANGELOG.md` section, the benchmark table rendered from
   `docs/benchmark/results.json` with links into the tag (`benchsync -notes`), the
   `cosign verify-blob`, `sha256sum` and `cosign verify` commands for this release,
   the install matrix from `docs/data/install-matrix.yaml` with version-pinned commands such as the Action pinned to this release (`readmegen -install-table -version X.Y.Z`),
   and a "Registry contributors" list of the authors of merged `registry/` pull
   requests since the previous tag (`tools/releasecredits`; bots, the `dev`
   integration PR and release-please PRs excluded). A missing CHANGELOG section,
   benchmark table or install matrix fails the step, so nothing is uploaded or
   published.
10. Only then does it upload the archives, SBOMs, `checksums.txt` and the bundle to the
   draft release with `gh release upload` (GoReleaser runs with `--skip=publish`, so
   its `release.mode: keep-existing` setting does not upload anything here), set the
   notes, and finally publish the release (`gh release edit --draft=false`).
11. Once the release is published, the `npm-publish` job (also gated on
    `release_created`) downloads the archives, `checksums.txt` and its bundle from the
    release with `gh release download`, verifies the bundle with the same
    `cosign verify-blob` identity, and runs `dist/npm/build.mjs`, which checks
    every archive's sha256 against `checksums.txt` before packaging the binary inside
    it. `dist/npm/publish.mjs` then publishes the six platform packages and the
    main package last with `npm publish --provenance --access public` (see
    [npm](#npm)).
12. In parallel, the `pypi-publish` job (also gated on `release_created`) downloads
    and verifies the same assets the same way, runs `dist/pypi/build_wheels.py`
    (same sha256 check against `checksums.txt`, `SOURCE_DATE_EPOCH` set to the tag's
    commit time, wheel version derived from the tag: `X.Y.Z`, or `X.Y.ZrcN`, `bN`,
    `aN` for `-rc.N`, `-beta.N`, `-alpha.N`), runs the pinned `twine check --strict`
    and `check-wheel-contents`, installs the manylinux x86_64 wheel and checks that
    `tokenhound version` prints the tag version, and only then uploads the eight
    wheels with `pypa/gh-action-pypi-publish`
    through OIDC trusted publishing, with PEP 740 attestations (see [PyPI](#pypi)).
13. Also in parallel, the `tap-gate` job checks whether the tag is a stable release
    and the highest `v*` tag; a backport or a pre-release prints a log line and the
    `tap-publish` job is skipped, and a failing tag lookup fails the run (see
    [Homebrew, Scoop and go install](#homebrew-scoop-and-go-install)). For the newest
    stable release, `tap-publish` (protected environment `tap-publish`,
    `contents: read`, no `id-token`) takes the cask the goreleaser job rendered and checked
    (`tools/channelcheck`), verifies the release's `checksums.txt` with the same
    `cosign verify-blob` identity and that it is the file the build used, renders the
    Scoop manifest with `tools/scoopmanifest`, checks both again, and commits
    `Casks/tokenhound.rb` to `aiagentpro/homebrew-tap` and `bucket/tokenhound.json` to
    `aiagentpro/scoop-bucket` as `github-actions[bot]` with the message
    `tokenhound X.Y.Z`, over SSH with each repository's own deploy key and GitHub's
    pinned host keys (or HTTPS with the fallback token). A push failure fails the
    job; the release assets are unaffected.
14. After `tap-gate`, the `docker-publish` job (protected environment
    `docker-publish`, the only job with `packages: write`) downloads the two linux
    archives, `checksums.txt` and its bundle, verifies the bundle with the same
    `cosign verify-blob` identity, and `scripts/docker-smoke.sh context` checks each
    archive's sha256 against `checksums.txt` before taking its binary. It pushes
    `ghcr.io/aiagentpro/tokenhound` for linux/amd64 and linux/arm64 by digest only,
    smoke-tests that digest (labels, nonroot user, entrypoint, version and a history
    scan of a fixture repository owned by another uid), signs it with cosign keyless,
    and only then adds the tags the newest-line check allows (see
    [Docker image](#docker-image)).
15. When npm, PyPI and Docker are published, the `mcp-registry` job (protected
    environment `mcp-registry`; skipped for pre-releases) checks the image is
    anonymously pullable, renders `server.json` for the tag with
    `tools/serverjson`, logs in to the official MCP registry with GitHub OIDC and
    publishes it, then reads the registry API back and fails unless it lists the tag
    version and the three packages (see [MCP registry](#mcp-registry)).
16. Merge `main` back into `dev` after each release, so the cut `CHANGELOG.md` and the
    bumped `.github/.release-please-manifest.json` reach `dev`.

To release a specific version (for example 1.0.0), add a `Release-As: 1.0.0` footer
to a commit merged into `main`. A bad release is fixed forward with a new release;
tags are never moved, deleted or force-pushed.

Milestone tags: before the first release, each completed epic was tagged on `dev`
(`v0.1.0` find, verify and price; `v0.2.0` act on findings; `v0.3.0` prevent). They
are annotated git tags only, with no GitHub Release and no artefacts, and the
manifest starts at `0.3.0` so release-please never proposes one of those versions
again. The launch release is cut with a `Release-As: 1.0.0` footer (see
[Cutting v1.0.0](#cutting-v100)).

## Release gates

`.github/workflows/release-gates.yml` runs on every release-please pull request
(head branch `release-please--*`) and blocks its merge, so no tag is created, until
every v1.0 gate passes (Story 4.18, NFR11). It checks out the pull request head (the
release commit); each gate job records what it measured with
`go run ./tools/gates run -gate <name> -o metrics -- <command>`, and the
`release-gates` job evaluates everything with `go run ./tools/gates evaluate`. The
thresholds are in `tools/gates`, whose tests feed metric files just above and just
below each one. The job uploads `gates-summary.json` (gate, status, measured value,
threshold), writes the same table to the job summary, and fails with one line per
failing gate: `release gate <gate> failed: measured <value>, threshold <threshold>`.

| Gate | Passes when |
| --- | --- |
| `benchmark:reproduce`, `benchmark:precision_verified`, `benchmark:recall` | `make -C benchmark reproduce` regenerates the corpus from a clean checkout and matches the published summary, `precision_verified >= 0.95`, and TokenHound's recall is at least the recall of the gitleaks and TruffleHog union. Until `benchmark/` is in the repository (Story 4.22) the gate is `pending: benchmark not in repo yet`, which fails it. |
| `coverage:<package>` | Each core package has at least 85% statement coverage, compared as `go test` reports it (one decimal: 85.0 passes, 84.9 fails): `tools/covercore` (the public `pkg/report` and `pkg/config` packages, `internal/{engine,decode,detect,suppress,verify,enrich,grade,fixplan,secret,netx,registry,gitx,candidate,warnx}` and the rest of its list) and `scripts/cover-library.sh` for the root library package. A listed package that was not measured fails. |
| `scorecard` | Always: the OpenSSF Scorecard score from the Scorecard API is recorded, or `unavailable`. The 8.0 threshold is Story 5.16. |
| `leak-test` | The AD-3 leak test (`make leak-test`) passes. |
| `dash-lint` | `go run ./tools/dashlint` passes. |
| `no-benchmark-tag` | No binary of a snapshot build of the release commit is a benchmark build. |
| `reproducible-build` | Two independent builds of the release commit give identical binaries. |
| `golden-inventory` | Every provider pattern has a line in `internal/registry/testdata/detect.golden` and every surface appears in an `internal/engine/testdata/surfaces-*.golden`. |
| `golden-inventory:e2e-ubuntu`, `-macos`, `-windows` | `go test ./...` (unit, black-box and end-to-end suites) and the v1.0 adoption suite (`go test -tags e2e ./e2e/adoption/`, see [the checklist](release/v1-checklist.md)) passed on that OS for the release commit. |

A gate whose job did not run or did not record a result fails (`not measured`), and a
record from another commit fails (`gates evaluate` requires `-commit`). Making `release-gates` a required check is a
maintainer setting ([security setup](security-setup.md), section 3). The release PR
only triggers it when release-please runs with `RELEASE_PLEASE_TOKEN` (see Maintainer
setup); otherwise start it by hand (close and reopen the PR). Every other pull request
into `main` skips the workflow's jobs, which a required check counts as passing.

## Post-publish install check

`.github/workflows/post-publish.yml` runs when the Release workflow finishes on
`main` and that run's commit carries a `v*` tag (also when the run failed, so a
partly published release is checked), daily as a retry over every open post-publish
issue (each version in one run), and by hand for one version (`workflow_dispatch`,
input `version`; a manual run ignores the 7-day window and an earlier final state). For each v1.0 row
of `docs/data/install-matrix.yaml` it installs exactly `X.Y.Z` on every listed runner
(linux on `ubuntu-latest` and `ubuntu-24.04-arm`, macOS on `macos-latest` (arm64) and
`macos-15-intel`, Windows on `windows-latest` and `windows-11-arm`, where the row lists
that OS and arch) with `scripts/post-publish-install.sh`:

| Channel | Method |
| --- | --- |
| npm | `npx --yes tokenhound@X.Y.Z` |
| PyPI | `uvx --from tokenhound==X.Y.Z tokenhound` and `pipx run --spec tokenhound==X.Y.Z tokenhound` |
| Homebrew | `brew update`, then `brew install aiagentpro/tap/tokenhound` once the tap's cask is at `X.Y.Z` |
| Scoop | `scoop install aiagentpro/tokenhound` once the bucket's manifest is at `X.Y.Z` |
| Docker | `docker run ghcr.io/aiagentpro/tokenhound:X.Y.Z` (linux amd64 and arm64) |
| Go | `go install github.com/aiagentpro/tokenhound/cmd/tokenhound@vX.Y.Z` |
| GitHub Action | `uses: ./dist/github-action` from the release tag checkout (the Action as users reference it, `aiagentpro/tokenhound/dist/github-action@vX.Y.Z`) with `version: X.Y.Z`; it verifies the release with cosign and sha256, and its installed binary is checked |
| Binaries | the release archive, after `cosign verify-blob` of `checksums.txt` against the release workflow identity and the archive's sha256 (`gh attestation verify` joins in Story 5.16) |

The Homebrew rows mirror a user's auto-updating Homebrew: the workflow runs
`brew update` (analytics off) before the install, which then runs with
`HOMEBREW_NO_AUTO_UPDATE=1` so brew does not update a second time. Without it the
runner image's brew can be older than the cask needs (v1.0.0's `homebrew brew (macos
amd64)` row: Homebrew 6.0.18 on `macos-15-intel` rejected the cask's `zap` stanza).

On `windows-11-arm`, `sigstore/cosign-installer` has no ARM64 support (`ERROR:
unsupported architecture ARM64`), so the Binaries row there downloads cosign's
`cosign-windows-amd64.exe` for `COSIGN_VERSION` and checks it against
`COSIGN_WINDOWS_AMD64_SHA256` in `post-publish.yml`, and the Action does the same with
`dist/github-action/scripts/install-cosign.sh` (Story 4.30). A cosign bump changes the
version and both pinned sha256 values together, each taken from that release's
`cosign_checksums.txt`; `tests/action` fails when the three disagree. A release tag
older than this fix keeps the broken Action, so its GitHub Action row on
`windows-11-arm` fails until the next release (v1.0.0 is one).

Each install then runs `tokenhound version --format json`, which must report `X.Y.Z`
and the registry snapshot the tag embeds, and
`scan <fixture> --history --no-verify --include-test-keys --format json` over a
fixture repository generated at run time (`go run ./tools/gates fixture`: an AD-16
test key committed by a fixed author at a fixed date, then removed). The scan must
exit 0 with exactly that key, on a commit location with the planted commit, author
and date, and no output may hold more of the key than its redacted form.

Pending rules:

- A row whose channel has not caught up is `pending`: npm, PyPI or the Go module proxy
  without the version, or a tap or bucket still at an older version. A pending row is never marked passed; only a real install that
  passes the version and scan checks is `pass`.
- Any row that is not `pass` opens or updates one issue labelled `release-blocker`,
  titled `Post-publish install check: vX.Y.Z`, with a table of channel, method, OS,
  arch, runner, status, failing step (`probe`, `install`, `verify`, `version`,
  `history-scan`, or `job` when a leg did not finish) and reason. The same table is in
  the run's job summary. The issue body carries the state of every row.
- The daily run reads every open post-publish issue and retries, per version, only
  the rows that have not passed, for up to 7 days after that release was published.
  After that, a row still pending is a failure and retries stop; the issue stays open
  until a maintainer resolves it (fix forward with a new release, or run the workflow
  by hand for that version once the channel is fixed: a manual run retries the rows
  that have not passed whatever their age).
- Right after a release, npm, PyPI and the Go module proxy can answer some runners
  before others. The script retries the registry probes, and the npx, uvx and pipx
  runs, with backoff for `POST_PUBLISH_PROPAGATION_SECONDS` (set in `post-publish.yml`)
  before a row is `pending` or `fail`.
- A failed row keeps the failing step's output, with long key-like tokens redacted, as
  `output.log` in its artifact, and prints its last lines in the job log.
- **Re-run failed jobs** on a post-publish run is safe: each artifact carries the run
  attempt, the report takes every row from its highest attempt, and the report finds
  the open issue by title even when the plan job (not re-run) predates it.
- When every row has passed, the issue is updated and closed.
- An open post-publish `release-blocker` issue blocks the launch announcement.

`make workflow-check` and the CI `workflow lint` job run
`scripts/post-publish-install-selftest.sh`, which drives the script with fake channel
tools through pass, pending and fail rows for every method and then a real binary
built from the checkout.

## Release tag signatures

release-please creates the release tag through the GitHub API as a lightweight tag on
the commit of the push that triggered the run (`GITHUB_SHA`, the merge of the release
PR), and GitHub signs that merge commit (web-flow signature).
`scripts/tag-signature.sh <owner/repo> <tag> "$GITHUB_SHA"` asks the GitHub API
(`gh api`, job token with `contents: read`) and passes only when both hold:

- the tag resolves to `GITHUB_SHA`: directly for a lightweight tag, through the tag
  object for an annotated tag;
- that commit has `verification.verified: true`.

Any other tag fails with `tag-signature: release tag vX.Y.Z fails the signature
check: <what failed>` and exit 1: a tag on another commit (even a verified one, and
even through a verified annotated tag), an unsigned or unverifiable commit, a missing
tag, a tag that names something other than a commit, or a failed API lookup (the
message includes the first line `gh` printed). The release
stays fully automated; nobody signs anything by hand. `make workflow-check` and the
CI `workflow lint` job run `scripts/tag-signature-selftest.sh`, which exercises every
case against a fake `gh`.

## When a release run fails

The release stays a draft, so nobody can download a half-built release. Fix the
cause and use **Re-run failed jobs** on the same workflow run: it keeps the
release-please outputs (`release_created`, `tag_name`), so the goreleaser job runs
again for the same tag, and uploads replace earlier assets. If the fix needs a code
change, ship it forward as a new release. Never move, delete or force-push a tag.

## Cutting v1.0.0

v1.0.0 is cut once, by the maintainer, with the same workflows as every release. The
version comes from a `Release-As: 1.0.0` footer; nothing is tagged or published by
hand.

Preconditions, all on `main`:

1. Every `v1.0` row of [the v1.0 release checklist](release/v1-checklist.md) is green:
   CI passed for the latest merge into `main`, the latest nightly run on `main`
   passed, including its `e2e-adoption` job on every OS of its matrix (run
   `.github/workflows/nightly.yml` by hand after the merge rather than wait for the
   schedule), and `make checklist-check` passes. A `v1.x` row is not a
   blocker: it is tracked to its Epic 5 story.
2. The published benchmark is current: `docs/benchmark/results.json` comes from the
   newest run under `benchmark/results/` (`make bench-sync`, `make bench-check`), and
   it meets the accuracy gate.
3. The one-time setup is done: the [maintainer setup](#maintainer-setup), the npm
   [bootstrap](#one-time-bootstrap), the PyPI
   [pending publisher](#one-time-setup-pending-publisher), the
   [tap and bucket](#one-time-setup-tap-and-bucket), [ghcr.io](#one-time-setup-ghcrio)
   and [MCP registry](#one-time-setup-mcp-registry) setup, and `release-gates` as a
   required check on `main` with up-to-date branches
   ([security setup](security-setup.md), section 3).
4. No issue labelled `release-blocker` is open.

Steps:

1. On `dev`, commit the version footer and merge `dev` into `main` with the usual
   pull request (merge commit):

   ```sh
   git commit --allow-empty -m "chore: release 1.0.0" -m "Release-As: 1.0.0"
   ```

2. release-please opens the release pull request for `1.0.0`, and the `changelog` job
   cuts `## [1.0.0]` in `CHANGELOG.md`. Check the section reads as the launch notes.
3. The release gates run on the release pull request
   ([Release gates](#release-gates)). Every gate must pass; `gates-summary.json` names
   any gate that does not, with its measured value and threshold. Fix forward on `dev`
   and let release-please update the pull request.
4. Merge the release pull request on GitHub. The Release workflow tags `v1.0.0`,
   checks the tag signature, builds, signs and publishes the release with its notes
   (the CHANGELOG section, the benchmark table, the verification commands, the
   install matrix and the registry contributor credits), then publishes npm, PyPI,
   Homebrew, Scoop, the Docker image and the MCP registry entry `1.0.0`. The GitHub
   Action ships in this repository and is used by path at the tag,
   `uses: aiagentpro/tokenhound/dist/github-action@v1.0.1`: there is no separate
   action repository and no `v1` action tag to cut.
5. Merge `main` back into `dev`.
6. Watch the [post-publish install check](#post-publish-install-check) for `v1.0.0`:
   every row of `docs/data/install-matrix.yaml` on every listed OS and arch must be
   `pass`, and the `Post-publish install check: v1.0.0` issue, if one was opened,
   closed. A failure is fixed forward ([Rollback](#rollback)).
7. Announce the launch (`docs/launch/`) only after that. Any `pending` post-publish
   row blocks announcing the launch.

## Rollback

A published release is never changed in place. A broken release is fixed forward as
the next patch release (for `v1.0.0`, `v1.0.1`), and the broken version is then
pulled from each channel that allows it. No tag is ever moved, deleted or
force-pushed, and no version number is ever reused.

1. Fix the cause on `dev` with a `fix:` commit and release it as usual: release-please
   proposes `1.0.1`, the release gates run, and the Release workflow publishes every
   channel.
2. Pull the broken version, once `1.0.1` is out (or right away when the broken
   version is dangerous to install):
   - **npm:** `npm deprecate tokenhound@1.0.0 "<reason>; use 1.0.1"`, and the same for
     each `@tokenhound/<os>-<arch>@1.0.0` platform package. Never `npm unpublish`.
   - **PyPI:** yank `1.0.0` on pypi.org (Manage project, Releases, Options, Yank) with
     the reason. Never delete the release or its files.
   - **Homebrew and Scoop:** if `1.0.1` cannot ship soon, `git revert` the
     `tokenhound 1.0.0` commit in `aiagentpro/homebrew-tap` and
     `aiagentpro/scoop-bucket` so both point at the previous version again; the
     `1.0.1` release then moves them forward. Never force-push either repository.
   - **Docker:** the `1.0.1` release moves `1.0`, `1` and `latest`. Until it ships,
     the broken digest is also `1.0`, `1` and `latest`, so deleting it early breaks
     `docker pull` for every one of those tags. Ship forward first and delete the
     `1.0.0` version in the package settings on GitHub only after `1.0.1` has moved
     the tags. Only when the image itself is dangerous, delete it early, and accept
     knowingly that those tags fail to pull until the fix ships: no workflow re-points
     them to the previous release's digest, and an image is never pushed or re-tagged
     from a local machine.
   - **MCP registry:** a version is published once; the `1.0.1` release publishes the
     new listing, and the registry's newest version is what clients install.
   - **Go:** the module proxy keeps every version; add
     `retract v1.0.0 // <reason>` to `go.mod` in the fix so `go install ...@latest`
     skips it.
   - **GitHub Release and Action:** edit the `v1.0.0` release notes to start with a
     warning that names `v1.0.1`; Action users move from `@v1.0.0` to `@v1.0.1`. Keep
     the release and its tag.
3. There is no crates.io step: TokenHound is not published there.
4. Comment on the `release-blocker` issue with what was pulled, and close it once the
   post-publish check for `v1.0.1` passes.

## npm

`npx tokenhound` runs the main package `tokenhound`, a launcher with no install
scripts and no dependencies beyond six optional platform packages in the
`@tokenhound` npm organization scope: `@tokenhound/darwin-arm64`,
`@tokenhound/darwin-x64`, `@tokenhound/linux-arm64`, `@tokenhound/linux-x64`,
`@tokenhound/win32-arm64` and `@tokenhound/win32-x64` (the esbuild layout), each
pinned to the exact release version and carrying the binary from that release's
archive. The launcher resolves only these scoped names. The main package stays
unscoped, so users still run `npx tokenhound`. Plugins, when they come, use
`@tokenhound/plugin-*` names in the same scope. Scoped packages are always published
with `--access public`. The `npm-publish` job
in `release.yml` runs in the protected environment `npm-publish` and authenticates
with OIDC trusted publishing (npm 11.5.1 or later, `id-token: write`); no npm token
is stored for it, and `tools/workflowcheck` fails if any workflow except
`npm-bootstrap.yml` references `NPM_TOKEN`, `NPM_BOOTSTRAP_TOKEN` or
`NODE_AUTH_TOKEN`, or gives `actions/setup-node` a `registry-url`.

- **Re-runs:** a package whose version is already on npm is skipped, so
  **Re-run failed jobs** finishes a partly published release.
- **Backports:** a version lower than a package's current `latest` dist-tag is
  published with `--tag release-X.Y`, so `latest` never moves backward. This takes
  effect once release branches exist (Story 5.16); today `release.yml` runs only on
  `main`, so every release is the newest.
- **Prereleases:** a version such as `1.0.0-rc.1` is published under the `next`
  dist-tag, never `latest`.
- **Rollback:** ship forward and `npm deprecate` the bad version; never unpublish
  (see [Rollback](#rollback)).

### One-time bootstrap

Trusted publishing can only be configured for a package that already exists, so the
names are claimed once before the first release:

1. On npmjs.com, create the free npm organization `tokenhound` first (Add
   Organization, the free plan for public packages), owned by the maintainer account.
   The `@tokenhound` scope exists only once the organization does; without it the
   scoped placeholders cannot be published.
2. Create a granular access token with read and write access to packages and scopes
   (all packages, or the `tokenhound` package plus the `@tokenhound` scope), a short
   expiry (one day) and no organization permissions.
3. Store it as the repository secret `NPM_BOOTSTRAP_TOKEN` (Settings, Secrets and
   variables, Actions).
4. Run the `npm bootstrap` workflow (`.github/workflows/npm-bootstrap.yml`, Actions
   tab, Run workflow, from `main`; it does nothing on other branches). It publishes
   version `0.0.0` of each of the seven packages that does not exist yet (the six
   `@tokenhound/<os>-<arch>` names, then `tokenhound`), each with `--access public`:
   a README pointing to this repository, no binary, no scripts. Each name is tried
   once; the first failure stops the run, and a re-run publishes only the names
   still missing. It fails, publishing nothing, if every package already exists.
   `node dist/npm/publish.mjs bootstrap --work bin/npm-bootstrap --dry-run` prints
   the seven `npm publish` commands without publishing.
5. In the repository settings (Environments), create the environment
   `npm-publish` with required reviewers, or a deployment branch rule that allows
   only `main`. The `npm-publish` job runs in it.
6. For each of the seven packages on npmjs.com (package Settings, Trusted
   publishing), add a GitHub Actions trusted publisher: organization or user
   `aiagentpro`, repository `tokenhound`, workflow filename `release.yml`,
   environment `npm-publish`. The seven packages are `tokenhound`,
   `@tokenhound/darwin-arm64`, `@tokenhound/darwin-x64`, `@tokenhound/linux-arm64`,
   `@tokenhound/linux-x64`, `@tokenhound/win32-arm64` and `@tokenhound/win32-x64`.
7. Delete the `NPM_BOOTSTRAP_TOKEN` secret and revoke the token on npmjs.com. Then,
   in each package's settings, set publishing access to require two-factor
   authentication and disallow tokens.
8. After the first real release is published, deprecate the placeholders so nobody
   installs them by version (`<1.0.0` covers both `0.0.0` and the `0.0.0-stage`
   version npm adds while a new package is staged; the pause keeps the calls apart):

   ```sh
   for p in tokenhound @tokenhound/darwin-arm64 @tokenhound/darwin-x64 @tokenhound/linux-arm64 @tokenhound/linux-x64 @tokenhound/win32-arm64 @tokenhound/win32-x64; do
     npm deprecate "$p@<1.0.0" "placeholder"
     sleep 5
   done
   ```

#### The old unscoped placeholders

The first bootstrap attempt on 27 Nov 2026 claimed unscoped platform names and npm's
spam detection stopped it at `tokenhound-win32-arm64` ("Package name triggered spam
detection"): seven near-identical new top-level names in a minute look like name
squatting. Four unscoped `0.0.0` placeholders were published before the stop:
`tokenhound-darwin-arm64`, `tokenhound-darwin-x64`, `tokenhound-linux-arm64` and
`tokenhound-linux-x64`. Nothing installs or resolves them; the launcher only uses
the scoped names.

After `1.0.0` is published, deprecate all four (the whole package, every version)
with a message pointing to `tokenhound`, one command at a time:

```sh
npm deprecate tokenhound-darwin-arm64 "Not used by TokenHound. Install tokenhound: npx tokenhound"
npm deprecate tokenhound-darwin-x64 "Not used by TokenHound. Install tokenhound: npx tokenhound"
npm deprecate tokenhound-linux-arm64 "Not used by TokenHound. Install tokenhound: npx tokenhound"
npm deprecate tokenhound-linux-x64 "Not used by TokenHound. Install tokenhound: npx tokenhound"
```

Never unpublish them, and never unpublish several names in a burst: deprecation keeps
the names held and tells anyone who finds them where to go.

### Verifying an npm release

In an empty directory:

```sh
npm install tokenhound@X.Y.Z
npm audit signatures
npx --no-install tokenhound version
```

`npm audit signatures` must report verified registry signatures and verified
attestations for `tokenhound` and the platform package installed for your machine.
Each package page on npmjs.com links its provenance to the `release.yml` run that
built it.

### Testing locally

`make npm-test` runs the launcher, build and publish tests (`node --test`, Node 18
or later; skipped when node is missing). `make snapshot` followed by
`make npm-install-test` builds the seven packages from `bin/release/`, packs them, installs
this machine's platform tarball plus the main tarball into a temporary project and
runs `npx --no-install tokenhound version` and a stdin scan. CI runs both on
ubuntu on every pull request and the nightly workflow on every other OS. Nothing is ever published from a pull request or a local machine.

## PyPI

`uvx tokenhound`, `pipx run tokenhound` and `pip install tokenhound` install one of
eight `py3-none` platform wheels, each carrying the binary from that release's
archive as the `tokenhound` script, plus a `tokenhound` package whose `__main__.py`
only runs that binary (`python -m tokenhound`):

| Wheel platform tag | Archive |
|---|---|
| `macosx_12_0_arm64` | `darwin_arm64` |
| `macosx_12_0_x86_64` | `darwin_amd64` |
| `manylinux_2_17_x86_64.manylinux2014_x86_64`, `musllinux_1_2_x86_64` | `linux_amd64` |
| `manylinux_2_17_aarch64.manylinux2014_aarch64`, `musllinux_1_2_aarch64` | `linux_arm64` |
| `win_amd64` | `windows_amd64` |
| `win_arm64` | `windows_arm64` |

macOS wheels need macOS 12 or later because Go 1.25 and later binaries do; older
macOS, 32-bit ARM and other platforms get pip's "no matching distribution" instead
of a binary that cannot start. There is no sdist, no build backend and no runtime
dependency; wheels require Python 3.9 or later and their version equals the tag.
The `pypi-publish` job runs in the protected environment `pypi-publish` and
authenticates with OIDC trusted publishing (`id-token: write`); no PyPI token is
stored, and `tools/workflowcheck` fails if any workflow references `PYPI_API_TOKEN`
or `PYPI_TOKEN` (any case), sets a `TWINE_PASSWORD` or `INPUT_PASSWORD` env key, or
gives `pypa/gh-action-pypi-publish` a `password`. `python -m tokenhound` runs only
the binary its own installed distribution lists (or the scripts, user or `--target`
directory next to it), never another `tokenhound` on PATH.

- **Re-runs:** `skip-existing: true` skips wheels already on PyPI, so
  **Re-run failed jobs** finishes a partly uploaded release and a full re-run
  succeeds.
- **Rollback:** ship forward and yank the bad version on pypi.org; never delete a
  release (PyPI never accepts the same file name twice). See [Rollback](#rollback).

### One-time setup: pending publisher

PyPI can trust a workflow before the project exists (a pending publisher), so the
first release creates the `tokenhound` project:

1. In the repository settings (Environments), create the environment
   `pypi-publish` with required reviewers, or a deployment branch rule that allows
   only `main`. The `pypi-publish` job runs in it.
2. On pypi.org, signed in as a maintainer with two-factor authentication, open
   Account settings, Publishing, and add a pending GitHub publisher: PyPI project
   name `tokenhound`, owner `aiagentpro`, repository `tokenhound`, workflow name
   `release.yml`, environment name `pypi-publish`.
3. The first release's `pypi-publish` job creates the project and turns the pending
   publisher into a normal trusted publisher. Then add a second maintainer to the
   project on pypi.org. No API token is ever created.

### Verifying a PyPI release

In an empty directory:

```sh
python3 -m pip download --no-deps --only-binary=:all: tokenhound==X.Y.Z -d wheels
uvx pypi-attestations verify pypi --repository https://github.com/aiagentpro/tokenhound pypi:"$(basename wheels/tokenhound-*.whl)"
uvx tokenhound@X.Y.Z version
```

`pip download` must fetch the wheel for your platform without building anything,
`pypi-attestations` must report the PEP 740 attestation verified against this
repository's `release.yml`, and `version` must print `tokenhound X.Y.Z`. The
project's file pages on pypi.org also show each wheel's provenance.

### Testing locally

`make pypi-test` runs the builder and launcher tests (`python3 -m unittest`,
Python 3.9 or later; skipped when python3 is missing). `make snapshot` followed by
`make pypi-install-test` (needs uv) builds the eight wheels from `bin/release/` twice and
compares the bytes, runs pinned `twine check --strict` and `check-wheel-contents`,
installs this machine's wheel into a fresh venv and runs `tokenhound version`,
`python -m tokenhound version`, a stdin scan, `uvx --from <wheel> tokenhound version`
and, when pipx exists, `pipx run --spec <wheel> tokenhound version`. A snapshot
version such as `0.0.1-snapshot+abc1234` is not PEP 440, so those wheels are
versioned `0.0.1.dev0+abc1234`. CI runs both on ubuntu on every pull request and the
nightly workflow on every other OS, the unit tests on Python 3.9 and on the default
Python. Nothing is ever uploaded from a pull request or a
local machine.

## Homebrew, Scoop and go install

```sh
brew install aiagentpro/tap/tokenhound
scoop bucket add aiagentpro https://github.com/aiagentpro/scoop-bucket
scoop install tokenhound
go install github.com/aiagentpro/tokenhound/cmd/tokenhound@vX.Y.Z
```

- **Cask** (`homebrew_casks` in `.goreleaser.yaml`, `skip_upload: true`): GoReleaser
  renders `bin/release/homebrew/Casks/tokenhound.rb` with the darwin (and linux) arm64 and
  amd64 release URLs, their sha256 from `checksums.txt`, `binary "tokenhound"` and
  one macOS `postflight_steps` step that runs `xattr -dr com.apple.quarantine` on the
  staged binary, because the binary is not notarized. Nothing else.
- **Scoop manifest**: `go run ./tools/scoopmanifest -checksums bin/release/checksums.txt
  -version X.Y.Z -o tokenhound.json` renders `dist/scoop/tokenhound.json.tmpl`
  with the windows amd64 (`64bit`) and arm64 URLs and hashes and `bin:
  tokenhound.exe`. A windows archive missing from `checksums.txt` fails it by name.
- **Checks**: `go run ./tools/channelcheck dist` asserts the cask's version, URLs,
  sha256s, binary name and hook, and the rendered manifest's version, URLs, hashes
  and binary, for every target. It runs in the nightly `snapshot` job, in
  `make release-check` (`make channel-check` alone after `make snapshot`) and in the
  release jobs before anything is pushed.
- **Backports and pre-releases**: a release whose tag is not the highest `v*` tag
  skips both pushes, so `brew` and `scoop` never move to an older line, and a
  pre-release (`vX.Y.Z-rc.N` or any other `-` suffix) is never published to the
  Homebrew tap or the Scoop bucket. Today `release.yml` runs only on `main`, so every release is the
  newest; the check takes effect with release branches (Story 5.16).
- **go install**: a `go install` build has no ldflags, so `tokenhound version` reads
  `debug.ReadBuildInfo`: the module version without the leading `v` (`X.Y.Z`, or a
  pseudo-version such as `0.0.0-20261117120000-abcdef123456` as-is), the VCS commit
  and time, and the embedded registry snapshot. The nightly `go-install` job (and
  `make go-install-check`) installs `./cmd/tokenhound` from `main` on every OS
  and fails on `dev`, `none` or `unknown`. Installing `@vX.Y.Z` needs the tag on the
  module proxy, so it is a post-release check:

  ```sh
  GOBIN="$(mktemp -d)" go install github.com/aiagentpro/tokenhound/cmd/tokenhound@vX.Y.Z
  "$GOBIN/tokenhound" version   # first line: tokenhound X.Y.Z
  ```

- **Rollback**: ship forward; to pull a bad version, revert the `tokenhound X.Y.Z`
  commit in the tap and the bucket. Never force-push either repository. See
  [Rollback](#rollback).

### One-time setup: tap and bucket

1. Create the public repositories `aiagentpro/homebrew-tap` and
   `aiagentpro/scoop-bucket`, each with an initial commit (a README). The release
   writes `Casks/tokenhound.rb` and `bucket/tokenhound.json`.
2. Give each repository its own SSH deploy key with write access. A deploy key
   reaches one repository and no account, does not expire, and is created and stored
   with `gh` (fine-grained tokens have no API and must be made and rotated by hand).
   Run this once per repository, in an empty temporary directory, so the private key
   never lands in a checkout:

   ```sh
   # homebrew-tap; repeat with scoop-bucket and SCOOP_BUCKET_DEPLOY_KEY
   ssh-keygen -t ed25519 -N '' -C 'tokenhound tap-publish' -f homebrew-tap
   gh repo deploy-key add homebrew-tap.pub --repo aiagentpro/homebrew-tap \
     --allow-write --title 'tokenhound tap-publish'
   gh secret set HOMEBREW_TAP_DEPLOY_KEY --repo aiagentpro/tokenhound \
     --env tap-publish < homebrew-tap
   rm homebrew-tap homebrew-tap.pub
   ```

   The environment `tap-publish` (step 3) must exist before `gh secret set --env`.
3. In this repository's settings (Environments), create the environment
   `tap-publish` with deployment branches limited to `main` (optionally with required
   reviewers). Store the keys as that environment's secrets `HOMEBREW_TAP_DEPLOY_KEY`
   and `SCOOP_BUCKET_DEPLOY_KEY`, not as repository secrets, so only jobs running in
   the environment can read them. `tools/workflowcheck` fails if any tap or bucket
   credential name (the deploy keys or the fallback tokens below) appears anywhere
   except the `tap-publish` job of `release.yml`, if that job asks for `id-token`, or
   if any workflow passes every secret (`toJSON(secrets)`, `secrets: inherit`).

   `scripts/tap-publish.sh push` writes the key with umask 077 to a file in the
   job's temp directory, removes it on exit, never prints it (git's output is masked),
   and pushes to `git@github.com:<owner/repo>.git` with
   `ssh -i <key> -o IdentitiesOnly=yes -o IdentityAgent=none
   -o StrictHostKeyChecking=yes -o UserKnownHostsFile=scripts/github-known-hosts
   -o GlobalKnownHostsFile=/dev/null`. `scripts/github-known-hosts` pins GitHub's
   ed25519, ecdsa and rsa host keys from `https://api.github.com/meta` (`ssh_keys`),
   checked against GitHub's documented fingerprints. If GitHub rotates a host key the
   push fails with "Host key verification failed" and a line saying to update that
   file: replace the keys from `api.github.com/meta`, compare
   `ssh-keygen -lf scripts/github-known-hosts` with GitHub's fingerprint page, and
   re-run the job.

   **Fallback:** when a deploy key secret is not set, the push uses the fine-grained
   token in `HOMEBREW_TAP_TOKEN` or `SCOOP_BUCKET_TOKEN` (same environment; contents
   read and write on that one repository only) over HTTPS, as before. Once both
   deploy keys work, delete the two token secrets and revoke the tokens.

   **Rotation:** make a new key as in step 2 with a new title, `gh secret set` it
   (this replaces the old value), then remove the old key with
   `gh repo deploy-key list --repo aiagentpro/homebrew-tap` and
   `gh repo deploy-key delete <id> --repo aiagentpro/homebrew-tap`. Rotate at once
   if a key may have leaked, and otherwise when maintainers change.
4. After the first release, check `brew install aiagentpro/tap/tokenhound` on macOS
   arm64 and amd64 and `scoop install tokenhound` on Windows amd64 and arm64; each
   `tokenhound version` must print `tokenhound X.Y.Z`.

## Docker image

```sh
docker run --rm -v "$PWD:/src" ghcr.io/aiagentpro/tokenhound:X.Y.Z scan /src --history
```

`ghcr.io/aiagentpro/tokenhound` is built from `dist/docker/Dockerfile` on the
Chainguard git image (git and CA certificates, no shell tools beyond the base, no
package manager), pinned by the digest of its multi-arch index; Dependabot proposes
digest updates. The image holds the release binary for its architecture unchanged,
as `/usr/bin/tokenhound`, the entrypoint, and runs as the base image's nonroot user
(uid 65532). Labels: `org.opencontainers.image.source`, `version` (the tag without
`v`), `revision` (the tag's commit), `licenses=Apache-2.0` and
`io.modelcontextprotocol.server.name=io.github.aiagentpro/tokenhound` (the MCP
registry's ownership marker for OCI packages).

- **Mounted repositories:** a repository mounted with `-v` belongs to the host user,
  so git would refuse it as "dubious ownership". The image sets `GIT_CONFIG_GLOBAL`
  to `/etc/tokenhound.gitconfig` (`dist/docker/gitconfig`, root-owned, read-only,
  `safe.directory = *`), and `internal/gitx` passes `GIT_CONFIG_GLOBAL` to git when it
  is set, so this holds even when the runtime overrides `HOME` (GitHub Actions
  container jobs, `docker://` steps). Users can point `GIT_CONFIG_GLOBAL` at their
  own file. The system config stays off (`GIT_CONFIG_NOSYSTEM=1`) and the `gitx`
  hardening flags win over any global config: no hooks, fsmonitor, textconv or
  external diff run.
- **Build:** the `docker-publish` job builds from the verified release archives (the
  same binaries npm and PyPI ship), not inside the goreleaser job, and only after the
  release is published. The Dockerfile has no `RUN` step, so both platforms build
  without emulation on a BuildKit builder whose image is pinned by digest
  (`BUILDKIT_IMAGE` in `release.yml`). The index is pushed by digest only
  (`push-by-digest=true`), so no tag is public yet; the job pulls that digest and
  runs the full smoke test on linux/amd64, checks the linux/arm64 image's labels,
  user and entrypoint from the registry (`docker-smoke.sh remote-config`), signs and
  verifies the digest with cosign, and only then adds the tags with
  `docker buildx imagetools create`, checking each tag points to the signed digest.
  `SOURCE_DATE_EPOCH` (the tag's commit time) and `rewrite-timestamp=true` make a
  rebuild give the same digest. No provenance or SBOM attestation is pushed yet: SLSA
  provenance for the image is Story 5.16.
- **Tags** (`scripts/docker-smoke.sh tags`, from `scripts/tap-publish.sh latest`,
  recomputed in the job from the full tag list and required to agree with
  `tap-gate`, so a re-run after a newer release fails instead of moving tags): the newest
  stable release pushes `X.Y.Z`, `X.Y`, `X` and `latest`; a backport `X.Y.Z` and
  `X.Y`; a pre-release `X.Y.Z` only, so `latest` and the major tag never move
  backward. Today `release.yml` runs only on `main`, so backports start with release
  branches (Story 5.16).
- **Re-runs:** a re-run rebuilds the same digest, signs it again and re-points the
  tags to it; it fails if a newer release has appeared since (see Tags).
- **Rollback:** ship forward; the next release moves `X.Y`, `X` and `latest`. To
  pull a bad version, delete it in the package settings on GitHub. Never push an
  image from a local machine. See [Rollback](#rollback).

### One-time setup: ghcr.io

1. In this repository's settings (Environments), create the environment
   `docker-publish` with deployment branches limited to `main` (optionally with
   required reviewers). It holds no secret: the job pushes with its `GITHUB_TOKEN`
   (`packages: write`) and signs with its OIDC identity. `tools/workflowcheck` fails
   if any other job asks for `packages: write`.
2. After the first release creates the package, open the package settings
   (github.com/orgs/aiagentpro/packages/container/tokenhound/settings): set the
   visibility to **public**, link it to this repository, and under Manage Actions
   access give only `aiagentpro/tokenhound` the **Write** role.

### Verifying the image

```sh
cosign verify ghcr.io/aiagentpro/tokenhound:X.Y.Z --certificate-identity https://github.com/aiagentpro/tokenhound/.github/workflows/release.yml@refs/heads/main --certificate-oidc-issuer https://token.actions.githubusercontent.com
docker buildx imagetools inspect ghcr.io/aiagentpro/tokenhound:X.Y.Z   # linux/amd64 and linux/arm64
docker run --rm ghcr.io/aiagentpro/tokenhound:X.Y.Z version             # first line: tokenhound X.Y.Z
```

The signature covers the multi-arch index digest, so it holds for both platforms.

### Testing locally

`make snapshot` followed by `make docker-smoke` builds the image from `bin/release/`
for this machine's architecture and runs the same checks as the release:
`scripts/docker-smoke.sh` checks the archives against `checksums.txt`, then the five
labels, the nonroot user, the entrypoint, `version`, and a history scan
(`scan /src --history --no-verify --include-test-keys --format json`) of a fixture
repository generated at test time (a `TOKENHOUNDTEST` key from `tools/testkeys` in an
earlier commit) owned by another uid: exactly one finding with commit, author and
date, the redacted form only, exit 0. The same scan must pass with
`-e HOME=/github/home` (as GitHub Actions container jobs run it), and a control run
with `GIT_CONFIG_GLOBAL=/dev/null` must fail, which proves the dubious-ownership check
was in play and the image's global config satisfied it. Docker
Desktop shows bind mounts as owned by the container user, so there the script repeats
the scan on a root-owned volume. `make docker-smoke` is skipped when Docker is not
running; `make ci` runs it after `release-check`. The nightly `docker` job runs it on
linux/amd64 and linux/arm64, and
`scripts/docker-smoke-selftest.sh` (in `make workflow-check`) proves each check fails
against a fake docker.

## MCP registry

TokenHound is listed in the official MCP registry as
`io.github.aiagentpro/tokenhound`, with three packages, each started over stdio with
the argument `mcp`: npm `tokenhound`, PyPI `tokenhound` and OCI
`ghcr.io/aiagentpro/tokenhound:X.Y.Z` (run as `docker run --rm -i -v <workspace>:/src`).

- **server.json is a template.** Its version fields are never edited by hand:
  `go run ./tools/serverjson render -version X.Y.Z` sets the server version, the npm
  version, the PyPI version (`X.Y.Z`, or `X.Y.ZrcN`, `bN`, `aN` for pre-releases, as
  the wheels) and the image tag, refuses a template without exactly those three
  packages, and validates the result against the registry schema named in `$schema`
  (embedded as `tools/serverjson/server.schema.json`; update both together).
- **Ownership markers:** the registry checks that each package names the server:
  `mcpName` in the npm main package.json (`dist/npm/templates/main-package.json`),
  the `mcp-name: io.github.aiagentpro/tokenhound` line in the PyPI description
  (`dist/pypi/tokenhound/README.md`) and the image label. `TestOwnershipMarkers` in
  `tools/serverjson` fails if one is missing, which is why the job runs only after
  `npm-publish`, `pypi-publish` and `docker-publish`.
- **Pre-releases** are not listed: the job is skipped for any tag with a `-` suffix,
  so a pre-release never becomes the registry's latest version.
- **Public image first:** before publishing, the job reads the `X.Y.Z` manifest from
  ghcr.io anonymously, as the registry and MCP clients do. A private package (the
  first release, before the one-time setup below) fails it with "make the ghcr package
  public, then re-run mcp-registry": set the package public, then re-run only the
  `mcp-registry` job.
- **Workspace mount:** the OCI package's runtime arguments are `--rm -i -v
  {workspace}:/src`, with `workspace` a required file path the client asks for, so the
  server scans the user's directory at `/src` instead of an empty container.
- **Publish:** `mcp-publisher` (version and sha256 pinned in `release.yml`) logs in
  with `login github-oidc`, which proves the `io.github.aiagentpro` namespace from
  the workflow's OIDC token, and runs `publish`. No registry token is stored.
- **Post-publish check:** the job reads
  `https://registry.modelcontextprotocol.io/v0.1/servers/io.github.aiagentpro%2Ftokenhound/versions/X.Y.Z`
  (retrying for a minute) and `tools/serverjson verify` fails unless it lists the
  tag version and the three packages with their versions.
- **Re-runs and rollback:** when the registry already lists the tag version, the job
  skips `publish` (a version is published once) and still runs the check, so
  **Re-run failed jobs** is safe. A bad listing is fixed forward with a new release.

### One-time setup: MCP registry

1. In this repository's settings (Environments), create the environment
   `mcp-registry` with deployment branches limited to `main`. It holds no secret.
2. Nothing to register in advance: GitHub OIDC login grants the `io.github.aiagentpro`
   namespace to workflows of repositories owned by `aiagentpro`. Bump
   `MCP_PUBLISHER_VERSION` and `MCP_PUBLISHER_SHA256` together, from the
   `mcp-publisher_linux_amd64.tar.gz` asset of a registry release at least two weeks
   old.

## Repository settings (manual)

Some settings cannot be changed from a workflow, or must not be: the maintainer applies
them by hand, once when the repository goes public and again whenever they change.
CI never runs them.

1. **Discussions and topics.** Run `sh scripts/repo-settings.sh` (needs `gh auth
   login` with admin rights on the repository; `--dry-run` first shows what it would
   change). It enables Discussions and sets exactly the 20 repository topics. It is
   idempotent: a second run changes nothing. GitHub has no API to create a discussion
   category, so the script lists any of Q&A, Ideas, Show and tell and Registry that is
   missing, with the link to create it, and exits 1 until all four exist; create them
   (Registry for provider and surface proposals) and run it again.
   `scripts/repo-settings-selftest.sh` tests it against a fake `gh`.
2. **Social preview.** Upload `docs/media/social-preview.png` (1280x640) in Settings,
   General, Social preview. It is rendered by `go run ./tools/socialpreview` (also
   `make social-preview`) from the share card fonts and DESIGN.md colours, and CI
   (`community` job) fails if the committed file drifts from its renderer. Upload it
   again whenever the file changes.
3. **Labels.** `.github/workflows/labels.yml` syncs `.github/labels.yml` when it
   changes on `main`; run it by hand (Actions, Labels, Run workflow) after the first
   push, and add a `backport release/vX.Y` label with its branch in
   `supported_branches` when a minor release ships.
4. **Code owners.** In the branch protection rules for `main` and `dev`, require a
   pull request review from code owners, so `.github/CODEOWNERS` takes effect
   (maintainer review for `internal/secret`, `internal/netx`, `.github/workflows/` and
   `.goreleaser.yaml`; registry reviewers for `registry/`).
5. **Scorecard badge (launch).** After the first Scorecard run, set the Scorecard
   badge `status: published` in `docs/data/badges.yaml` and run `make readme-gen`, so
   the README badge row shows it (a `pending` badge is hidden; `make readme-check`
   fails until the README is regenerated). Details:
   [security-setup.md](security-setup.md#5-scorecard-results).

## Maintainer setup

- **The repository must be public before the first signed release.** Keyless signing
  records the signing certificate in the public Rekor transparency log, which names
  the repository and workflow. Do not merge a release PR while the repository is
  private.
- Optional secret `RELEASE_PLEASE_TOKEN`: a fine-grained token limited to this
  repository with contents and pull requests write access. With it, the release PR
  and the CHANGELOG commit trigger CI like any other pull request. Without it the
  workflow falls back to `GITHUB_TOKEN`, whose pushes and pull requests do not
  trigger workflows, so CI on the release PR must be started by hand
  (`workflow_dispatch`, or close and reopen the PR).
- Allow GitHub Actions to create pull requests (Settings, Actions, General, Workflow
  permissions), with the default token left at read. `scripts/repo-settings.sh` sets
  it. Without it the Release workflow's release-please job pushes the release branch
  and then fails with "GitHub Actions is not permitted to create or approve pull
  requests"; once it is allowed, re-run the failed job.
- No signing key or registry token is stored: cosign, npm, PyPI and the MCP
  registry use the workflow's OIDC identity, and ghcr.io the job's `GITHUB_TOKEN`. The only npm token ever stored is the short-lived
  `NPM_BOOTSTRAP_TOKEN`, deleted after the one-time
  [bootstrap](#one-time-bootstrap). The only long-lived secrets are the two
  repo-scoped write deploy keys `HOMEBREW_TAP_DEPLOY_KEY` and
  `SCOOP_BUCKET_DEPLOY_KEY` (or, as a fallback, the tokens `HOMEBREW_TAP_TOKEN` and
  `SCOOP_BUCKET_TOKEN`; [setup](#one-time-setup-tap-and-bucket)), stored as secrets
  of the protected `tap-publish` environment and used only by the `tap-publish` job.

## Verifying a release

Download `checksums.txt`, `checksums.txt.sigstore.json` and the archives you want
from the release, then:

```sh
cosign verify-blob --bundle checksums.txt.sigstore.json --certificate-identity https://github.com/aiagentpro/tokenhound/.github/workflows/release.yml@refs/heads/main --certificate-oidc-issuer https://token.actions.githubusercontent.com checksums.txt
sha256sum --ignore-missing -c checksums.txt
```

(`shasum -a 256 --ignore-missing -c checksums.txt` on macOS.) Every archive has an
SPDX JSON SBOM named `<archive>.spdx.json`, also listed in `checksums.txt`.

## Checks before a release

`make ci` runs all of these on every change. Pull request CI (`ci.yml`, the fast
tier) runs `workflow lint`, `community files` and `self-scan` on every pull request
into `main`; the nightly workflow (`nightly.yml`) runs the docs walkthrough, examples,
snapshot and reproducible build jobs on `main` every day, and opens or updates one
issue labelled `ci-nightly` when a job fails:

- `workflow lint`: pinned `actionlint` plus `go run ./tools/workflowcheck`, which
  requires every third-party action pinned by full commit SHA, top-level
  `permissions: contents: read`, write scopes only on the jobs that need them, and
  every build and publish job of `release.yml` to depend on `tag-signature`. The same
  job runs the release script self-tests, validates the tool pins
  (`scripts/tool-pins.sh`) and, as one of its steps, the threat model check:
  `go run ./tools/threatmodelcheck` (also `make threat-model-check`) fails if
  `docs/threat-model.md` cites a test, CI job, lint rule or file that does not exist.
- `community files`: `go run ./tools/communitycheck` (issue forms, labels,
  `CITATION.cff`, `.all-contributorsrc`, CODEOWNERS, the pull request template and the
  examples), the issue-guard self-test on fake event payloads, the social preview
  drift check, the `repo-settings.sh` self-test, `cffconvert --validate` and the dash
  lint (`make community-check`).
- `docs walkthrough`: `sh scripts/docs-walkthrough.sh` runs the commands of
  CONTRIBUTING.md "Add a provider in 10 minutes" for a throwaway provider and fails
  if one fails or the guide takes more than 10 minutes (`make docs-walkthrough`).
- `examples`: the Go library example's tests, a run on generated fixtures and
  actionlint over the workflow example (`make examples-test`).
- `self-scan`: `tokenhound scan . --history --no-verify` over the working tree and
  every commit (full clone); any finding outside the generated test keys fails it.
- `goreleaser check` and a snapshot build with SBOMs (`make snapshot`), whose
  `bin/release/` is self-scanned like a release.
- `reproducible build`: two independent jobs build the same commit with
  `goreleaser release --snapshot --clean --skip=publish,sign,sbom` and a third
  compares the sha256 of all six binaries, naming any target that differs
  (`make release-check` does the same locally).
- On the release PR itself, the release gates run as well ([Release gates](#release-gates)),
  and after the release the post-publish install check
  ([Post-publish install check](#post-publish-install-check)).
