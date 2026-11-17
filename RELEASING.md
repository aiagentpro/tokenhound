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
   that bumps `.release-please-manifest.json`. Before 1.0.0 a `feat` bumps the minor
   version and a breaking change also bumps only the minor version.
4. `CHANGELOG.md` stays hand-written. release-please runs with `skip-changelog: true`;
   the `changelog` job checks out the release PR branch and runs
   `go run ./tools/changelogrelease cut X.Y.Z YYYY-MM-DD`, which renames
   `## [Unreleased]` to `## [X.Y.Z] - YYYY-MM-DD` and adds a fresh, empty
   `## [Unreleased]`. It commits to the release PR only when the file changed, so
   reruns are harmless. The cut fails if `## [Unreleased]` is empty. The date in the
   heading is the day the release PR was prepared, not the day it is merged.
5. A maintainer reviews and merges the release PR. release-please then creates tag
   `vX.Y.Z` and the GitHub Release as a draft.
6. In the same workflow run, the `goreleaser` job (gated on `release_created`) checks
   out the tag and runs GoReleaser v2.20.2 with `--skip=publish`. It builds six
   binaries (darwin, linux and windows on amd64 and arm64) with `CGO_ENABLED=0`,
   `-trimpath` and commit-time stamps, one archive and one SPDX JSON SBOM per target,
   and `checksums.txt`, which it signs with cosign v3.1.4 keyless (bundle
   `checksums.txt.sigstore.json`).
7. The job checks that the binary reports the tag version, then self-scans `dist/`
   with the freshly built binary. Any finding fails the job before anything is
   uploaded; the log names finding ids only, never key material. It then verifies the
   cosign bundle with the same `cosign verify-blob` command shown below.
8. It builds the release notes: that version's `CHANGELOG.md` section
   (`changelogrelease notes`) plus a "Registry contributors" list of the authors of
   merged `registry/` pull requests since the previous tag (`tools/releasecredits`;
   bots, the `dev` integration PR and release-please PRs excluded).
9. Only then does it upload the archives, SBOMs, `checksums.txt` and the bundle to the
   draft release with `gh release upload` (GoReleaser runs with `--skip=publish`, so
   its `release.mode: keep-existing` setting does not upload anything here), set the
   notes, and finally publish the release (`gh release edit --draft=false`).
10. Once the release is published, the `npm-publish` job (also gated on
    `release_created`) downloads the archives, `checksums.txt` and its bundle from the
    release with `gh release download`, verifies the bundle with the same
    `cosign verify-blob` identity, and runs `packaging/npm/build.mjs`, which checks
    every archive's sha256 against `checksums.txt` before packaging the binary inside
    it. `packaging/npm/publish.mjs` then publishes the six platform packages and the
    main package last with `npm publish --provenance --access public` (see
    [npm](#npm)).
11. Merge `main` back into `dev` after each release, so the cut `CHANGELOG.md` and the
    bumped `.release-please-manifest.json` reach `dev`.

To release a specific version (for example 1.0.0), add a `Release-As: 1.0.0` footer
to a commit merged into `main`. A bad release is fixed forward with a new release;
tags are never moved, deleted or force-pushed.

## When a release run fails

The release stays a draft, so nobody can download a half-built release. Fix the
cause and use **Re-run failed jobs** on the same workflow run: it keeps the
release-please outputs (`release_created`, `tag_name`), so the goreleaser job runs
again for the same tag, and uploads replace earlier assets. If the fix needs a code
change, ship it forward as a new release. Never move, delete or force-push a tag.

## npm

`npx tokenhound` runs the main package `tokenhound`, a launcher with no install
scripts and no dependencies beyond six optional platform packages
`tokenhound-darwin-arm64`, `tokenhound-darwin-x64`, `tokenhound-linux-arm64`,
`tokenhound-linux-x64`, `tokenhound-win32-arm64` and `tokenhound-win32-x64`, each
pinned to the exact release version and carrying the binary from that release's
archive. The `@tokenhound` scope stays reserved for plugins. The `npm-publish` job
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
- **Rollback:** ship forward and `npm deprecate` the bad version; never unpublish.

### One-time bootstrap

Trusted publishing can only be configured for a package that already exists, so the
names are claimed once before the first release:

1. On npmjs.com, create a granular access token with read and write access to
   packages, a short expiry (one day) and no organization scope.
2. Store it as the repository secret `NPM_BOOTSTRAP_TOKEN` (Settings, Secrets and
   variables, Actions).
3. Run the `npm bootstrap` workflow (`.github/workflows/npm-bootstrap.yml`, Actions
   tab, Run workflow, from `main`; it does nothing on other branches). It publishes version `0.0.0` of each of the seven packages
   that does not exist yet: a README pointing to this repository, no binary, no
   scripts. It fails, publishing nothing, if every package already exists.
4. In the repository settings (Environments), create the environment
   `npm-publish` with required reviewers, or a deployment branch rule that allows
   only `main`. The `npm-publish` job runs in it.
5. For each of the seven packages on npmjs.com (package Settings, Trusted
   publishing), add a GitHub Actions trusted publisher: organization or user
   `aiagentpro`, repository `tokenhound`, workflow filename `release.yml`,
   environment `npm-publish`.
6. Delete the `NPM_BOOTSTRAP_TOKEN` secret and revoke the token on npmjs.com. Then,
   in each package's settings, set publishing access to require two-factor
   authentication and disallow tokens.
7. After the first real release is published, deprecate the placeholders so nobody
   installs them by version:

   ```sh
   for p in tokenhound tokenhound-darwin-arm64 tokenhound-darwin-x64 tokenhound-linux-arm64 tokenhound-linux-x64 tokenhound-win32-arm64 tokenhound-win32-x64; do
     npm deprecate "$p@0.0.0" "placeholder"
   done
   ```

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
`make npm-install-test` builds the seven packages from `dist/`, packs them, installs
this machine's platform tarball plus the main tarball into a temporary project and
runs `npx --no-install tokenhound version` and a stdin scan. CI runs both on every
OS. Nothing is ever published from a pull request or a local machine.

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
  permissions).
- No signing key, registry token or other long-lived release secret is stored:
  cosign and npm use the workflow's OIDC identity. The only npm token ever stored
  is the short-lived `NPM_BOOTSTRAP_TOKEN`, deleted after the one-time
  [bootstrap](#one-time-bootstrap).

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

Pull request CI and `make ci` run these on every change:

- `workflow lint`: pinned `actionlint` plus `go run ./tools/workflowcheck`, which
  requires every third-party action pinned by full commit SHA, top-level
  `permissions: contents: read`, and write scopes only on the jobs that need them.
- `goreleaser check` and a snapshot build with SBOMs (`make snapshot`), whose
  `dist/` is self-scanned like a release.
- `reproducible build`: two independent jobs build the same commit with
  `goreleaser release --snapshot --clean --skip=publish,sign,sbom` and a third
  compares the sha256 of all six binaries, naming any target that differs
  (`make release-check` does the same locally).
