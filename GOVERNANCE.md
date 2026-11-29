# Governance

TokenHound is an open source project licensed under Apache-2.0, with registry data
under CC0-1.0.

## Roles

- **Contributors** are anyone who opens an issue, reviews a change or sends a pull
  request.
- **Registry reviewers** review pull requests that change `registry/` (providers,
  surfaces and spend data) against the [registry review](#registry-review) rules.
  They are listed in [MAINTAINERS.md](MAINTAINERS.md) and own `/registry/` in
  [.github/CODEOWNERS](.github/CODEOWNERS). Every maintainer is also a registry
  reviewer.
- **Maintainers** are listed in [MAINTAINERS.md](MAINTAINERS.md). They review and merge
  pull requests, triage issues, cut releases and enforce the
  [Code of Conduct](CODE_OF_CONDUCT.md).
- The **lead maintainer** is a maintainer who also breaks ties, owns the repository
  settings and the release workflow, and handles security reports
  ([SECURITY.md](SECURITY.md)) and code of conduct reports.

## Decisions

- Day-to-day changes are decided in pull request review. A pull request needs approval
  from at least one code owner (see [.github/CODEOWNERS](.github/CODEOWNERS)) and a
  green CI run.
- Changes to `internal/secret` (the redacted key type), `internal/netx` (the only
  network client), `.github/workflows/` and `.goreleaser.yaml` (the release chain)
  always need a maintainer's approval, even when a registry reviewer approved the rest.
- Changes to architecture rules (the lint rules in `.golangci.yml`, the network
  purposes, the safety rules for verification) are recorded as an architecture
  decision record under `docs/adr/` and need maintainer approval.
- Where maintainers disagree, they seek consensus; if none is reached, the lead
  maintainer decides.

## Registry review

A pull request that adds or changes a provider, surface or spend file is merged when a
registry reviewer has checked that:

- **Ids are permanent.** A provider `id` or pattern `name` that appeared in a release
  is never removed or renamed. A rename keeps the old id in `aliases`; a retirement
  sets `deprecated: true` and the id stays reserved. `make registry-ids` and the nightly CI
  job `registry id stability` enforce this against the latest `v*` tag, and a
  reviewer never approves a change that works around them.
- **Verification is read-only.** The `verify` call is a documented `GET` or `HEAD`, or
  a `POST` with `read_only: true` and a note explaining why it has no side effects.
  Never a generation, billing or write call, and only to the provider's own host.
- **No key material.** Fixtures are `{{key "<id>"}}` templates expanded at test time;
  `negative_examples` hold placeholders and look-alikes, never a real or realistic key.
- **Sources are linked.** Key formats, verify endpoints and spend figures link the
  provider's public documentation, and spend files say `UNCONFIRMED` with their
  `as_of` date until checked against the live pricing page.
- **The tests pass**, with the goldens recorded as in
  [CONTRIBUTING.md](CONTRIBUTING.md#add-a-provider-in-10-minutes).

Registry contributors are credited in the release notes and in `.all-contributorsrc`.

## Becoming a maintainer

1. **Contributor.** Send pull requests and review other people's pull requests over a
   sustained period (as a guide, three months).
2. **Registry reviewer.** A contributor with several merged registry pull requests
   may be invited by a maintainer to review registry changes.
3. **Maintainer.** A contributor with a sustained record of good reviews and pull
   requests may be nominated by any maintainer. The nomination is accepted when a
   majority of the maintainers agree and none objects within a week. The new
   maintainer is added to [MAINTAINERS.md](MAINTAINERS.md) and `.github/CODEOWNERS`
   in one pull request.

Maintainers and registry reviewers who are inactive for six months may be moved to
emeritus status, which the same process can reverse.

## Changes to this document

Changes to governance are made by pull request and need approval from a majority of
maintainers.
