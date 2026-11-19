# Security policy

TokenHound handles leaked credentials, so we take reports seriously.

## Reporting a vulnerability

Report vulnerabilities privately through GitHub private vulnerability reporting
(security advisories):
<https://github.com/aiagentpro/tokenhound/security/advisories/new>

Please do not open a public issue, pull request or discussion for a security problem,
and never include a real, working credential in a report. A redacted form
(first and last few characters) is enough.

Useful details: the TokenHound version (the output of `tokenhound version`), your OS,
the command you ran and what you expected versus what happened.

## What to expect

- We acknowledge every report within **72 hours**.
- We confirm or reject the issue and share a remediation plan as soon as we can.
- **90-day disclosure window**: we aim to ship a fix and publish a GitHub security
  advisory within 90 days of your report, and we agree the disclosure date with you.
  If a fix needs longer, we agree a short extension with you or publish the advisory
  with mitigations. After 90 days you are free to disclose.
- We credit reporters in the advisory unless you ask us not to.

## Scope

In scope: anything that could make TokenHound print, log, cache or transmit a full
key; make a network call it should not (a non-read-only verification request, a
request to a host outside the registry, or any request to a revoke or rotate URL);
or execute untrusted code from scanned content or configuration. That includes:

- **Key leakage in any output**: every report format, logs at any level, warnings,
  release assets, and the output of the hooks and the MCP server.
- **Verification safety**: a verification request that is not read-only, follows a
  redirect, reaches a host the registry does not declare, ignores proxy or CA
  settings, or ignores a provider's rate limits.
- **Registry refresh**: once `tokenhound providers --refresh` ships, any way to make
  it accept a snapshot that is unsigned, signed by another identity or does not match
  its digest.
- **Hooks**: an agent hook allowing a key it should block, putting a key into an
  agent's context, or blocking every tool call because of a bad config; a git hook
  install that overwrites or runs a script it should not.
- **MCP**: an MCP tool returning key material or error text, or scanning outside the
  roots the client granted.
- **Untrusted config**: a repository's `tokenhound.yaml` changing network, verifier,
  hook, alert or `fail_on` settings that only the user tier may set.
- **The release chain**: anything that lets a binary, signature, tag or package be
  published that did not come from the reviewed release workflow.

The threat model, with each mitigation and the test that proves it, is
[docs/threat-model.md](docs/threat-model.md).

## Supported versions

| Version | Security fixes |
| --- | --- |
| Latest minor release (`X.Y`) | Yes |
| Previous minor release | Security backports on its `release/vX.Y` branch for 6 months after the next minor ships (from Story 5.16) |
| Older releases | No; upgrade to the latest release |

TokenHound has not had a release yet; the table applies from the first release.
Release branches, backport releases and their signing identity (the
`release/vX.Y` ref in the certificate identity below) arrive with Story 5.16; until
then every release is built from `main`.

## Verify a release

Every release is built and signed by `.github/workflows/release.yml` with no stored
signing key. The release job `tag-signature` fails before anything is built or
published unless the release tag resolves (directly, or through an annotated tag
object) to the commit that triggered the release run, the GitHub-signed merge of the
release pull request, and that commit has `verification.verified: true` in the GitHub
API. `docs/releasing.md` describes the whole chain.

Use cosign v3.0.0 or later for the `cosign verify-blob` and `cosign verify` commands
below: releases are signed with cosign v3, whose Sigstore bundle format
(`checksums.txt.sigstore.json` and the image signature) cosign v2 does not verify by
default.

### Binaries

Download `checksums.txt`, `checksums.txt.sigstore.json` and the archives you want
from the GitHub release, then:

```sh
cosign verify-blob --bundle checksums.txt.sigstore.json --certificate-identity https://github.com/aiagentpro/tokenhound/.github/workflows/release.yml@refs/heads/main --certificate-oidc-issuer https://token.actions.githubusercontent.com checksums.txt
sha256sum --ignore-missing -c checksums.txt
```

(`shasum -a 256 --ignore-missing -c checksums.txt` on macOS.) Every archive has an
SPDX JSON SBOM named `<archive>.spdx.json`, also listed in `checksums.txt`.

### npm

In an empty directory:

```sh
npm install tokenhound@X.Y.Z
npm audit signatures
```

`npm audit signatures` must report verified registry signatures and verified
attestations for `tokenhound` and the platform package installed for your machine.

### PyPI

```sh
python3 -m pip download --no-deps --only-binary=:all: tokenhound==X.Y.Z -d wheels
uvx pypi-attestations verify pypi --repository https://github.com/aiagentpro/tokenhound pypi:"$(basename wheels/tokenhound-*.whl)"
```

`pypi-attestations` must report the PEP 740 attestation verified against this
repository's `release.yml`.

### Container image

```sh
cosign verify ghcr.io/aiagentpro/tokenhound:X.Y.Z --certificate-identity https://github.com/aiagentpro/tokenhound/.github/workflows/release.yml@refs/heads/main --certificate-oidc-issuer https://token.actions.githubusercontent.com
```

The signature covers the multi-arch image index, so it holds for linux/amd64 and
linux/arm64.

### SLSA provenance

`gh attestation verify <archive> --repo aiagentpro/tokenhound` applies once SLSA
provenance ships (Story 5.16). Until then the binaries carry no GitHub attestation;
use `cosign verify-blob` above.
