# Examples

Copy-paste starting points. Each one is checked nightly (the `examples` job of
`.github/workflows/nightly.yml`, `make examples-test` locally).

| Example | What it does |
| --- | --- |
| [github-actions/tokenhound.yml](github-actions/tokenhound.yml) | Scans pull requests with the TokenHound GitHub Action: one PR comment, annotations and SARIF |
| [pre-commit/.pre-commit-config.yaml](pre-commit/.pre-commit-config.yaml) | Blocks commits and pushes that add a leaked AI key, with the pre-commit framework |
| [claude-code/](claude-code/README.md) | Blocks keys in Claude Code tool calls before they run, and scans the session when it ends |
| [library/](library/main.go) | Scans a directory from Go with `pkg/tokenhound` and prints each finding's redacted key and first fix step |

Run the Go example:

```sh
go run ./examples/library            # scan the current directory, verifying keys
go run ./examples/library -offline . # no network call
```

CI runs it on generated fixtures (synthetic keys with the `TOKENHOUNDTEST` marker,
AD-16), which is what `-include-test-keys` is for. Real keys never appear in this
repository.
