# TokenHound launch plan

One place for the whole launch: what to post, where, in which order, how to do it on
each site, and who does it. The post texts themselves live next to this file; this plan
links to them, and holds the Reddit and Discord texts that have no file of their own.

**Who does what**

- **You**: anything posted from your accounts or in your voice (Hacker News, Reddit,
  Discord, X, LinkedIn, dev.to, newsletter emails, forms that ask for your sign-off).
- **Claude**: everything in this repository (fixes, releases, docs, articles, CI), drafts
  of every post and reply, and pull requests to awesome lists from the project account
  once you approve each batch.
- **Together**: replies. You paste a comment into the Claude session, Claude drafts the
  answer, you check it and post it.

## Ground rules for every site

- Post as yourself, from your own account. Never create extra accounts, never ask friends
  to upvote, never share a link that asks for votes. Every site below detects vote rings
  and removes or bans for them.
- Lead with the problem (agents leave API keys in files nobody reviews), not the product.
- Say the limits up front: the hook does not see keys pasted into a prompt, the live
  check covers only the providers that offer a read-only call, and the dollar figures are
  rough worst-case estimates.
- Reply to every comment, politely, within a few hours. Agree with fair criticism. Ask
  Claude for a draft whenever a reply is tricky.
- One community per day. Posting the same text everywhere at once reads as spam.
- Read each community's rules before posting; some ban self-promotion outside a weekly
  thread.

## Before launch (today)

| Step | Who | How |
| --- | --- | --- |
| Hacker News account and profile | You | See [Hacker News](#hacker-news) below. |
| Start taking part on HN (Show HN comes later) | You | See [Hacker News](#hacker-news). |
| Same short bio everywhere | You (or Claude through the GitHub CLI, if you approve) | Use the bio in [Profile bio](#profile-bio) on GitHub, HN, Reddit and X. |
| Submit the awesome-claude-code form | You | Text in [pr-awesome-claude-code.md](pr-awesome-claude-code.md). |
| Optional: record the README demo with throwaway real keys | You | [README-recording.md](../../media/README-recording.md). |

## Schedule

The day numbers count from the first posting day. Hacker News comes last, once the account
has taken part for a while; everything else does not wait for it.

| Day | You post | Claude does |
| --- | --- | --- |
| Day one | r/ClaudeAI, Claude Developers Discord, X thread, LinkedIn | Drafts replies, watches GitHub issues, fixes anything reported the same day |
| Day two | r/ChatGPTCoding (or r/cursor), MCP Discord, newsletter emails | Same, plus a short note of what people asked |
| Day three | r/netsec (the write-up link), dev.to article | Same |
| Day four | r/golang | Same |
| Day five | r/devops or r/cybersecurity | Same, plus the first growth report |
| After about two weeks on HN | Show HN | Drafts replies live while you answer |
| The week after | Product Hunt (optional) | Listing batch two, a patch release with the fixes people asked for |

## Profile bio

Use this (or a shorter cut of it) on GitHub, Hacker News, Reddit and X so people
recognise you across communities. Keep your email out of public bios.

```text
I work on making AI coding agents safer to use: fewer leaked secrets, clearer guardrails, and tools that keep humans in control of what agents do on their machines.

Currently building TokenHound, an open source scanner that finds the API keys coding agents leave behind, with a Claude Code hook that blocks new live and high-confidence keys: https://github.com/aiagentpro/tokenhound

Happy to talk about agent security, guardrails and open source tooling.
```

## Hacker News

**Text:** [show-hn.md](show-hn.md) (title, URL and the first comment).

**Account (once)**

1. Open https://news.ycombinator.com/login and use **Create Account** at the bottom.
2. Click your user name (top right), paste the bio above into **about**, put your email
   in **email** (only HN admins see it), and press **update**.

**New-account limit.** HN has temporarily stopped Show HN posts from new accounts (it
shows an "Update re Show HNs" page) because of a flood of submissions from people new to
the site. Do not work around it: no second account, and no posting the repository as an
ordinary link instead. Become a regular member first:

1. Read the pages HN links on that screen: https://news.ycombinator.com/newsguidelines.html,
   https://news.ycombinator.com/newswelcome.html and https://news.ycombinator.com/showhn.html.
2. For about two weeks, read daily, upvote what you find useful, and leave a few
   thoughtful comments on threads you know about (AI coding agents, Claude Code,
   security, Go). Real answers, no links to TokenHound unless someone asks directly.
3. Then post the Show HN as below. Everything else in this plan goes ahead without it.

**Posting**

1. Post in the morning, US Eastern time (`8-10 am ET`, `13:00-15:00 UTC`), Monday to
   Thursday.
2. Open https://news.ycombinator.com/submit. Paste the **Title** and the **URL** from
   show-hn.md, leave the text box empty, press **submit**.
3. Open your post (click **discuss** under the title) and paste the **First comment**
   from show-hn.md as a comment.
4. Stay for the first two to three hours and answer every comment (paste them to Claude
   for drafts).

**If it gets little attention:** do not delete it and do not repost it the same week.
Email hn@ycombinator.com and politely ask whether it could go into the second-chance pool.

## Reddit

**Account:** use one personal account; put the bio above in your Reddit profile. New
Reddit accounts with no history are often filtered, so comment helpfully in a couple of
these communities for a few days first if the account is new.

**How to post (every subreddit)**

1. Open the subreddit, read the sidebar rules (look for self-promotion, flair and
   "weekly thread" rules).
2. **Create Post**, choose **Text** (or **Link** for r/netsec), paste the title and body
   below, pick a flair such as "Tool", "Project" or "Showcase" if the subreddit asks for one.
3. Stay an hour or two to answer comments.

### r/ClaudeAI (day one)

Title: `Claude Code's "don't ask again" list keeps your API keys in plain text. I made an open source tool to find and block them`

```text
If you've ever approved a command like `curl -H "Authorization: Bearer sk-..."` and picked "don't ask again", Claude Code saved that whole command, key included, in your settings file. Keys also end up in MCP server configs (`env` sections), session transcripts and shell history.

I built TokenHound, a free, open source (Apache-2.0) CLI that:

- finds AI API keys in those agent files, plus your repo and its git history (26 providers: OpenAI, Anthropic, Groq, Gemini and more)
- checks which keys are still live with one read-only call to the provider, and only ever prints keys redacted
- installs a Claude Code hook that blocks live and high-confidence keys in Bash commands, file writes and MCP calls before they run

Try it, no account and no telemetry:

    npx tokenhound
    npx tokenhound hook install --claude-code --command "npx tokenhound"

Demo: https://raw.githubusercontent.com/aiagentpro/tokenhound/main/docs/launch/media/demo-generated-keys.gif
Repo: https://github.com/aiagentpro/tokenhound

Limits: the hook can't see keys you paste into a prompt. Feedback very welcome, especially false positives.
```

### r/ChatGPTCoding or r/cursor (day two)

Title: `Your coding agent may have copied API keys into files you never check. Free tool to find them`

```text
Coding agents (Claude Code, Codex, Cursor, Gemini CLI, Windsurf) store config, approved commands and transcripts in your home directory, and API keys end up there: in allowlisted commands, MCP configs, transcripts and shell history. Normal secret scanners only look at your repo.

TokenHound is a free, open source CLI that scans those places plus your repo, tells you which keys are still live (one read-only call per key, keys shown redacted), and gives the revoke link for each.

    npx tokenhound      (or: uvx tokenhound)

No account, no telemetry. Repo and demo: https://github.com/aiagentpro/tokenhound

Which agent files should it check next? Happy to add them.
```

### r/netsec (day three, link post only)

r/netsec removes product announcements and accepts technical write-ups. Post a **Link**
with no text:

- Title: `What your coding agent remembers: where Claude Code, Codex and Cursor keep API keys on disk`
- Link: `https://github.com/aiagentpro/tokenhound/blob/main/docs/launch/what-your-coding-agent-remembers.md`

If someone asks, say in a comment that you maintain the scanner the write-up mentions.

### r/golang (day four)

Check for a weekly "what are you working on" thread first and post there if it exists.

Title: `TokenHound: a Go CLI that finds leaked AI API keys in coding agent files`

```text
I've been building TokenHound, an Apache-2.0 Go CLI that scans coding agent files (Claude Code, Codex, Cursor), repos and git history for AI provider keys and verifies which are live with one read-only request each.

A few Go things that might interest people here:
- the provider registry (26 providers) is YAML embedded with go:embed and validated against a JSON schema
- a single static binary, shipped to npm and PyPI as platform packages and wheels, so `npx tokenhound` and `uvx tokenhound` both run the Go binary
- releases are reproducible and signed with cosign keyless
- it also runs as an MCP server and as a Claude Code hook

Repo: https://github.com/aiagentpro/tokenhound
There are good-first-issues for adding providers if anyone wants a small Go contribution.
```

### r/devops or r/cybersecurity (day five)

Title: `Open source scanner for AI API keys, including the ones coding agents leave on developer machines`

```text
Secret scanners cover repos and CI. Coding agents added a new place for keys: allowlisted commands, MCP configs and transcripts in the developer's home directory.

TokenHound (Apache-2.0) scans those plus repos and git history for 26 AI providers, verifies which keys are live with one read-only call each, and puts a rough worst-case cost per day on each live key. It ships git pre-commit/pre-push hooks and a GitHub Action that fails a PR adding a live key.

Honest benchmark, with its bias stated: on 1,047 planted AI keys it found all of them, against 87% for gitleaks and TruffleHog combined, but the test keys are generated from TokenHound's own patterns, and its precision is lower than TruffleHog's (39 false alarms against 8). Method: https://github.com/aiagentpro/tokenhound/blob/main/benchmark/METHOD.md

    npx tokenhound

Repo: https://github.com/aiagentpro/tokenhound
```

## Discord

**How:** join the server, read its rules channel, and post only in the channel meant for
projects (often named showcase, projects or share-your-work). Never post in general chat
or send direct messages to strangers about the project.

### Claude Developers Discord (day one)

```text
Built an open source tool for a Claude Code gotcha: "don't ask again" saves the whole approved command, so a curl with an API key keeps that key in your settings. TokenHound finds keys like that (also MCP configs, transcripts, shell history), checks which are live, and adds a PreToolUse hook that blocks live and high-confidence keys before Claude runs or writes them.

npx tokenhound
https://github.com/aiagentpro/tokenhound
Feedback welcome!
```

### MCP Discord (day two)

```text
TokenHound runs as an MCP server (listed on the MCP registry): agents can call scan, verify_status, fix_plan and report tools to find leaked AI API keys in a repo and see which are live. It also scans MCP config files themselves for keys sitting in `env` sections.

https://github.com/aiagentpro/tokenhound
```

## X (Twitter)

**Text:** [x-thread.md](x-thread.md).

1. Post the first tweet with the demo GIF attached
   (`docs/launch/media/demo-generated-keys.gif`; download it from the repository).
2. Reply to your own tweet with the next part, one reply per part, so it forms a thread.
3. Pin the thread to your profile for the launch week.

## LinkedIn

**Text:** [linkedin.md](linkedin.md).

1. **Start a post**, paste the text, attach the demo GIF (or the share card
   `docs/launch/share-card.png`).
2. Put the repository link in the post itself, then answer comments the same day.

## dev.to (and Hashnode)

**Text:** [devto.md](devto.md).

1. Sign in at https://dev.to, **Create Post**, paste the article (it is Markdown).
2. Add up to four tags, for example `security`, `ai`, `opensource`, `go`.
3. Publish. Optionally cross-post the same article to Hashnode with a canonical link
   back to the dev.to post.

## Newsletters (day two)

**Texts:** [email-tldr-sec.md](email-tldr-sec.md), [email-tldr-ai.md](email-tldr-ai.md),
[email-latent-space.md](email-latent-space.md), [email-changelog.md](email-changelog.md).

1. On each newsletter's website, find its submission form or contact address (look
   for "submit", "suggest a link" or "contact" in the footer).
2. Send the matching text from your own email, one newsletter per message, no
   attachments, with the repository link in the first lines.
3. Do not follow up more than once, and not before a week has passed.

## Awesome lists and directories

| List | Status | Who |
| --- | --- | --- |
| awesome-security | Pull request open (`sbilly/awesome-security#866`) | Claude watches and answers review comments |
| awesome-claude-code | Form | You, text in [pr-awesome-claude-code.md](pr-awesome-claude-code.md) |
| awesome-mcp-servers (through a glama.ai listing) | Batch two | Claude, after you approve |
| awesome-devsecops | Batch two, text in [pr-awesome-devsecops.md](pr-awesome-devsecops.md) | Claude, after you approve |
| pre-commit hooks list | Batch two | Claude, after you approve |
| awesome-go | When the project meets their entry rules | Claude, after you approve |
| MCP server directories | Text in [pr-mcp-server-lists.md](pr-mcp-server-lists.md) | Claude, after you approve |

## Product Hunt (optional, the week after)

1. Sign in at https://www.producthunt.com and choose **Submit**, then **Launch a product**.
2. Name: TokenHound. Tagline: `Find the AI API keys your coding agents left behind`.
   Link: the repository. Add the demo GIF and the share card as gallery images.
3. Schedule it for a weekday, and post a short maker comment saying why it exists and what
   feedback you want. Answer comments through the day.

## Lobsters (optional)

Lobsters is invitation-only. If someone you know is a member, ask them for an invite;
once in, submit the write-up link
(`docs/launch/what-your-coding-agent-remembers.md`) with the `security` tag, not a
product announcement.

## GitHub Marketplace (later)

The Marketplace lists an action only from a repository whose `action.yml` is at the root
and that holds no workflow files, so it cannot list the action from this repository as it
is. If the Action gets used, Claude can prepare a separate action repository for you to
publish to the Marketplace (publishing needs your acceptance of GitHub's Marketplace terms).

## Replying to comments

1. Copy the comment (and the post it answers, if it is a reply) into the Claude session.
2. Claude drafts a reply that answers the question directly, admits limits, and links the
   right doc when one exists.
3. You check it, change anything that does not sound like you, and post it.
4. Bug reports go to GitHub issues; Claude fixes them and you can reply with the fixed
   release.

Common questions and the short answer:

| Question | Answer |
| --- | --- |
| Why not gitleaks or TruffleHog? | Use them too. They scan repositories; TokenHound adds agent files in your home directory, live checks for AI keys and the Claude Code hook. |
| Your benchmark is biased. | Agreed, and the post says so. Ask for real-world samples that our patterns miss. |
| Is sending my key to verify it safe? | One read-only call, only to that key's own provider; `--no-verify` turns it off. |
| The dollar figure is absurd. | It is a worst case (rate limit times list price) to rank urgency, not a forecast; the price tables are marked as estimates. |
| Only Claude Code? | It scans Codex, Cursor, Gemini CLI and Windsurf files too; hooks for Codex and Cursor are next. |

## Measuring

Claude sends a growth report after day five and then weekly: stars, unique visitors and
referrers (GitHub traffic), npm and PyPI downloads, new issues and contributors, and which
post brought people in. The plan for the following week follows from it.
