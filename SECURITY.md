# Security policy

TokenHound handles leaked credentials, so we take reports seriously.

## Reporting a vulnerability

Report vulnerabilities privately through GitHub security advisories:
<https://github.com/aiagentpro/tokenhound/security/advisories/new>

Please do not open a public issue, pull request or discussion for a security problem,
and never include a real, working credential in a report. A redacted form
(first and last few characters) is enough.

Useful details: the TokenHound version (the Build line of `tokenhound --help` for now), your OS, the
command you ran and what you expected versus what happened.

## What to expect

- We acknowledge every report within **72 hours**.
- We confirm or reject the issue and share a remediation plan as soon as we can.
- We credit reporters in the advisory unless you ask us not to.

## Scope

In scope: anything that could make TokenHound print, log, cache or transmit a full
key; make a network call it should not (a non-read-only verification request, a
request to a host outside the registry, or any request to a revoke or rotate URL);
or execute untrusted code from scanned content or configuration.

## Supported versions

TokenHound has not had a release yet. Once it does, security fixes target the latest
release.
