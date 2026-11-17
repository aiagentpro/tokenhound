# {{name}}

The native TokenHound binary for {{os}} on {{cpu}}, version {{version}}.

Do not install this package directly. Install `tokenhound`, which depends on it
as an optional dependency and runs it for you:

```sh
npx tokenhound
```

The binary is taken unchanged from the release archive
`{{archive}}`, whose sha256 was checked against the cosign-signed `checksums.txt`
of the GitHub release before packaging.

Documentation, source and issues: https://github.com/aiagentpro/tokenhound
