# Security setup: maintainer checklist

Some security controls live in repository settings or on external sites, so no
workflow or pull request can turn them on. A maintainer with admin access does each
step below once, in order, and ticks it in the pull request that records it. The
OpenSSF Scorecard (`.github/workflows/scorecard.yml`) reads most of these settings,
so its published score shows whether they are still in place.

## 1. Private vulnerability reporting

`SECURITY.md` sends reporters to GitHub private vulnerability reporting.

- [ ] Settings, Code security, Private vulnerability reporting: **Enable**.
- [ ] Check that <https://github.com/aiagentpro/tokenhound/security/advisories/new>
      opens the "Report a vulnerability" form for a non-maintainer account.
- [ ] Settings, Code security: enable Dependabot alerts, Dependabot security
      updates, secret scanning and push protection (free for public repositories).

## 2. Make the repository public

Code scanning (CodeQL and Scorecard SARIF), published Scorecard results and keyless
signing all need a public repository (`docs/releasing.md`, Maintainer setup).

- [ ] Run `make self-scan` on `main` first: it scans the working tree and every
      commit and must report 0 unsuppressed findings.
- [ ] Settings, General, Danger zone: change visibility to public.

## 3. Branch protection on `main` and `release/*`

Settings, Rules, Rulesets, New branch ruleset (or Branches, Add rule), once for `main`
and once for the pattern `release/*` (release branches and backport releases arrive
with Story 5.16; the rule protects them from the first one):

- [ ] Require a pull request before merging, with at least 1 approving review,
      dismissal of stale approvals and approval of the most recent push. While there
      is one maintainer, add a bypass for that maintainer for pull requests only
      (Scorecard's Code-Review check stays low until a second maintainer reviews;
      the 8.0 threshold is Story 5.16).
- [ ] Require status checks to pass, with the branch up to date: every job of the
      `CI` workflow (the fast tier, `.github/workflows/ci.yml`), each matrix leg as
      listed on a pull request: `test (ubuntu-latest)`, `test (macos-latest)`,
      `test (windows-latest)`, `lint`, `leak test (ubuntu-latest)`, `self-scan`,
      `workflow lint`, `community files`, `npm packages (ubuntu-latest)`,
      `PyPI wheels (ubuntu-latest)`, `action selftest (ubuntu-latest)` and
      `action selftest (windows-latest)`; and the CodeQL jobs `analyze (go)`,
      `analyze (javascript-typescript)` and `analyze (python)`. Remove any required
      check the fast tier no longer runs on pull requests (`go install (...)`,
      `coverage (core packages)`, `supply chain`, `registry id stability`,
      `goreleaser snapshot`, `container image (...)`, `reproducible build (compare)`,
      the arm64 and other OS legs): those jobs moved to the `Nightly` workflow
      (`.github/workflows/nightly.yml`), which never runs on a pull request, so a
      required check on one would stay pending forever. A nightly failure opens or
      updates one issue labelled `ci-nightly` instead.
- [ ] On `main` only, also require the `release-gates` check (workflow
      `Release gates`, `.github/workflows/release-gates.yml`). It runs every v1.0
      gate on release-please pull requests and fails naming the gate, the measured
      value and the threshold; on every other pull request its jobs are skipped,
      which counts as passing. Keep "Require branches to be up to date before
      merging" enabled on `main`, so the gates ran on the exact commit that merges. With it required, a release PR cannot be merged, and
      so no release tag can be created, while a gate fails or is pending
      (`docs/releasing.md`, Release gates).
- [ ] Block force pushes and deletions.
- [ ] Tag ruleset for the pattern `v*` (Rulesets, New tag ruleset): block updates
      and deletions, so a release tag is never moved. If you also restrict creation,
      add the actor release-please uses (GitHub Actions, or the owner of
      `RELEASE_PLEASE_TOKEN`) to the bypass list, or the release cannot tag.

"Require signed commits" is not needed: the `tag-signature` release job requires the
tag to name the commit GitHub signs when it merges the release pull request
(`docs/releasing.md`). Merge
release pull requests on GitHub (web UI or `gh pr merge`), never by pushing a local
merge, or the release fails that check.

## 4. OpenSSF Best Practices badge

- [ ] Sign in at <https://www.bestpractices.dev> with GitHub and add the project
      `https://github.com/aiagentpro/tokenhound`.
- [ ] Answer every "passing" criterion. Point to: `SECURITY.md` (reporting, 72-hour
      acknowledgement, 90-day disclosure), `docs/threat-model.md`, `CONTRIBUTING.md`,
      `LICENSE`, `CHANGELOG.md`, `docs/releasing.md` (signed releases and how to verify
      them), the `CI` and `Nightly` workflows (tests, linters, `make ci`), `codeql.yml` and
      `dependabot.yml`.
- [ ] When the entry shows the "passing" level, edit the `openssf-best-practices`
      entry in `docs/data/badges.yaml`: set `project_id` to the numeric id from the
      project URL (`https://www.bestpractices.dev/projects/<id>`), `url` to
      `https://www.bestpractices.dev/projects/<id>/badge`, `link` to
      `https://www.bestpractices.dev/projects/<id>` and `status` to `passing`.

## 5. Scorecard results

- [ ] After the repository is public, run the `Scorecard` workflow once (Actions,
      Scorecard, Run workflow) or push to `main`.
- [ ] Open <https://scorecard.dev/viewer/?uri=github.com/aiagentpro/tokenhound>,
      check that a score is shown and that Pinned-Dependencies, Token-Permissions,
      Branch-Protection, Dependency-Update-Tool, SAST, Signed-Releases and Security-Policy
      are detected (Fuzzing follows Story 4.13), then set the `openssf-scorecard` entry
      in `docs/data/badges.yaml` to `status: published`.

## 6. Release environments, ghcr.io and the MCP registry

`release.yml` publishes from protected environments; create each once (Settings,
Environments) with deployment branches limited to `main`. Details are in
`docs/releasing.md`.

- [ ] `npm-publish`, `pypi-publish` and `tap-publish` (the npm, PyPI and tap
      sections of `docs/releasing.md`).
- [ ] `docker-publish`, with no secret: the job pushes to ghcr.io with its own
      `GITHUB_TOKEN` (`packages: write`, allowed in no other job) and signs the image
      with cosign keyless.
- [ ] After the first release, in the `tokenhound` container package settings: set the
      visibility to public, link the package to this repository, and give only
      `aiagentpro/tokenhound` Actions write access.
- [ ] Check the image signature with the `cosign verify` command in
      `docs/releasing.md` (Verifying the image).
- [ ] `mcp-registry`, with no secret: `mcp-publisher login github-oidc` proves the
      `io.github.aiagentpro` namespace from the workflow's OIDC token, so nothing is
      registered in advance and no registry token exists. After the first release,
      check that
      <https://registry.modelcontextprotocol.io/v0.1/servers/io.github.aiagentpro%2Ftokenhound/versions/latest>
      lists the release version.
