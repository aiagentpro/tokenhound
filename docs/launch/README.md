# Launch artefacts

Drafts for the TokenHound launch. Nothing here is posted, emailed or opened as a pull
request automatically: the maintainer posts each draft by hand and adds any date at
posting time.

| File | What it is | Made by |
| --- | --- | --- |
| `benchmark-writeup.md` | The benchmark write-up | `make launch-render` from `templates/benchmark-writeup.md.tmpl` |
| `what-your-coding-agent-remembers.md` | Files, formats and key fields per agent and OS | `go run ./tools/genremembers` from the surface registry |
| `video-script.md` | The launch video shot list and recording checklist | `make launch-render` from `templates/video-script.md.tmpl` |
| `posts/` | Show HN, X, LinkedIn, dev.to, newsletter emails and awesome-list pull request texts | `make launch-render` from `templates/posts/` |
| `share-card.png` | The share card of the posts, totals only, no repository name | `make launch-render`, from the demo fixture scan |

## Rules

- Every number comes from a placeholder: `{{bench.<path>}}` reads
  `docs/benchmark/results.json`, `{{registry.providers}}`, `{{registry.surfaces}}` and
  `{{registry.agents}}` count the embedded registry, `{{card.alt}}` is the share card
  sentence prefixed "Demo:", and `{{video.<path>}}` reads `templates/video.yaml` (the
  recording parameters, only in `templates/video-script.md.tmpl`). Formats: `|pct`,
  `|int`, `|num`, `|short`, `|raw`, `|count` (see `tools/launchrender`). Never type a
  number.
- Edit the templates, never the rendered files, then run `make launch-render`. It
  exits with an error when `results.json` no longer supports a comparison the prose states (for
  example TokenHound raising more false alarms than TruffleHog).
- Every draft leads with numbers, states the benchmark's bias in the paragraph of its
  first cited result or the one right after, and carries the share card with its alt
  text.
- Claims about the hook stay within "What the hook prevents and what it does not"
  in [docs/hooks/policy.md](../hooks/policy.md). No draft may claim that TokenHound
  catches everything.
- Plain ASCII: no em or en dashes, no emoji, and keys only in redacted form.

`make launch-check` (part of `make ci` and CI) fails on drift and on any of these
rules. When the benchmark is republished, `make bench-sync` then `make launch-render`
updates every number.

The share card is rendered from the demo fixture scan: the README demo sandbox
(`scripts/demo-env.sh`) seeded with generated test keys, scanned by a benchmark build
whose verification answers come from a ground truth (OpenAI and Groq live, Anthropic
dead), with the label "Demo scan, generated test keys" on the image. No real key is
involved.

## Demo GIF for the posts

`media/demo-generated-keys.gif` (a short clip recorded with VHS from
[`media/demo-generated-keys.tape`](media/demo-generated-keys.tape)) shows `npx tokenhound`
finding the keys an agent left in Claude Code's allowlist, a `.env` file and shell
history, then `hook install --claude-code`. The keys are randomly generated in the
real shapes and verification is off, so the first frame says so and nothing is shown
as live. Use it in the X, LinkedIn and dev.to posts. The README demo is a separate
recording with disposable real keys ([docs/media/README-recording.md](../media/README-recording.md)).

## Launch plan

[posts/launch-plan.md](posts/launch-plan.md) is the step-by-step plan: what to post on each
site, in which order, how to post it, and who does each step.
