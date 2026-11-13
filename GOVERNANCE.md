# Governance

TokenHound is an open source project licensed under Apache-2.0, with registry data
under CC0-1.0.

## Roles

- **Contributors** are anyone who opens an issue, reviews a change or sends a pull
  request.
- **Maintainers** are listed in [MAINTAINERS.md](MAINTAINERS.md). They review and merge
  pull requests, triage issues, cut releases and enforce the
  [Code of Conduct](CODE_OF_CONDUCT.md).

## Decisions

- Day-to-day changes are decided in pull request review. A pull request needs approval
  from at least one maintainer (see [.github/CODEOWNERS](.github/CODEOWNERS)) and a
  green CI run.
- Changes to architecture rules (the lint rules in `.golangci.yml`, the network
  purposes, the safety rules for verification) are recorded as an architecture
  decision record under `docs/adr/` and need maintainer approval.
- Where maintainers disagree, they seek consensus; if none is reached, the lead
  maintainer decides.

## Becoming a maintainer

Contributors with a sustained record of good reviews and pull requests may be invited
by the existing maintainers. Maintainers who are inactive for six months may be moved to
emeritus status.

## Changes to this document

Changes to governance are made by pull request and need approval from a majority of
maintainers.
