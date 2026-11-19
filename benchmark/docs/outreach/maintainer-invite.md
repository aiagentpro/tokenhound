# Draft: invitation to the gitleaks and TruffleHog maintainers

Status: draft for the maintainer to post. Nothing in this file has been posted.
Post it as a public issue (or discussion) in this repository at least five days
before TokenHound's launch, mention the gitleaks and TruffleHog maintainers in
it, then add the issue link to the [Review](../../METHOD.md#review) section of
METHOD.md. Publication of the results does not wait for a reply.

---

**Title:** Review request: method and corpus of the agent leak benchmark (gitleaks, TruffleHog)

Hello gitleaks and TruffleHog maintainers,

We publish an open benchmark that scores TokenHound, gitleaks and TruffleHog on
AI provider keys in the files coding agents leave behind (agent settings,
transcripts, shell histories, notebooks, repository files and git history). We
build TokenHound, so we would like the people who know your tools best to check
that we run them fairly, before we cite the numbers at TokenHound's launch.

- Results: [RESULTS.md](../../RESULTS.md)
- Method: [METHOD.md](../../METHOD.md)
- Your tool's configs: the pinned versions and image digests in
  [tools.lock](../../tools.lock); the default invocation in
  `internal/run/run.go`; the tuned configs in [configs/](../../configs)
- The rule map used for the fairness check:
  [fairness/rules.json](../../fairness/rules.json)

What we already know and state in the method:

- The corpus is generated from TokenHound's own registry patterns, which favours
  TokenHound's recall by construction.
- Some of your rules do not accept the generated key format (for example the
  gitleaks Hugging Face rules accept letters only, and the gitleaks OpenAI rules
  expect the full-length forms); these gaps are listed with every result.
- Every tool runs with `--network none`, so no verification is possible.
- The tuned configs follow your documentation but add no custom rules, since
  the only patterns we could write them from are TokenHound's own.

What we would value your view on:

1. Do the default and tuned invocations represent your tool fairly? Is there a
   documented option we missed that a careful user would turn on?
2. Is any matching or scoring rule unfair to your tool (for example how
   multi-line findings, duplicates or git history are counted)?
3. Are any of the format gaps, or any category, unrepresentative of real keys?

Results are published whatever they show, and every category where TokenHound
scores lower stays in the same table. Any feedback, and every change it leads
to, will be linked from METHOD.md. You can reproduce every number from a clean
clone with `make reproduce`.

Thank you for your time and for the tools.
