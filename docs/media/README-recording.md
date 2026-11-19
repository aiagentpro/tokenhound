# Recording the README demo GIF

The README demo is `docs/media/demo.gif`, recorded with [VHS](https://github.com/charmbracelet/vhs)
from [`demo.tape`](demo.tape) by a maintainer, never by CI or an agent session. It
shows `npx tokenhound` in a sandboxed home seeded with freshly created, disposable
real keys, so the keys are reported live with real dollars at risk. Those keys exist
only for the recording: they are read from the environment at record time, never
written into the tape or the repository, and revoked right after.

Until the GIF is committed, the README demo block shows synthetic text output.
`make readme-gen` switches the block to the GIF once `docs/media/demo.gif` and its
tape output log `docs/media/demo.txt` exist.

## What you need

- VHS 0.8 or later (with `ttyd` and `ffmpeg`), Node.js with `npx`, git and Go.
- The released `tokenhound` package on npm (the version the README is for).
- Accounts at OpenAI and Anthropic (Groq optional) where you can create and revoke
  API keys. Use a project or workspace with the lowest spend limit you can set.

## Checklist

Tick every step; do not skip the revoke steps even if the recording failed.

1. [ ] Create one new API key at each provider for this recording only. Name it
   `tokenhound-demo-<date>` so it is easy to find and revoke.
2. [ ] Export the keys in the shell you record from. Type them at a prompt that does
   not save history and does not echo them (in bash or zsh: `read -rs DEMO_OPENAI_KEY`
   then `export DEMO_OPENAI_KEY`), never on a command line that ends up in your shell
   history: `DEMO_OPENAI_KEY`, `DEMO_ANTHROPIC_KEY` and optionally `DEMO_GROQ_KEY`.
3. [ ] Build the sandbox outside the repository:
   `TH_DEMO_DIR="$(mktemp -d)/th-demo" && sh scripts/demo-env.sh "$TH_DEMO_DIR"`.
   It exits 2 and names the variable if a key is missing, and refuses a directory
   inside this repository or any other git work tree. If it fails, it deletes the
   directory it created.
4. [ ] From the repository root, record:
   `TH_DEMO_DIR="$TH_DEMO_DIR" vhs docs/media/demo.tape`. This writes
   `docs/media/demo.gif` and `docs/media/demo.txt`.
5. [ ] Watch the GIF to the end. It must last at most 15 seconds, end on the headline
   frame "N live keys, $X a day at risk, grade G", and show only redacted keys such as
   `sk-pro...a1b2 (51)`. If the headline is missing (no live key), check the keys and
   record again.
6. [ ] **Revoke every key from step 1 now**, at each provider's key page.
7. [ ] Confirm the keys are dead: run
   `HOME="$TH_DEMO_DIR/home" npx tokenhound` from `"$TH_DEMO_DIR/project"` again. Every
   seeded key must show `DEAD`; if one is still live, revoke it again and repeat.
8. [ ] Delete the sandbox and clear the keys from your shell:
   `rm -rf "$TH_DEMO_DIR"; unset DEMO_OPENAI_KEY DEMO_ANTHROPIC_KEY DEMO_GROQ_KEY`.
9. [ ] Regenerate and check the README: `make readme-gen && make readme-check`. The
   check fails if the GIF is 5 MB or larger, lasts longer than 15 seconds, has no
   headline in `demo.txt`, or if `demo.txt` or the README holds any key-shaped string.
   If the GIF is too large, lower `Set Framerate` or `Set Width` in the tape and
   record again (with new keys: the old ones are revoked).
10. [ ] Commit `docs/media/demo.gif`, `docs/media/demo.txt` and `README.md` together.
    The alt text of the GIF is generated from the last headline in `demo.txt`.

The keys never leave your machine: `demo-env.sh` prints only paths, the tape refers
to the sandbox by the `TH_DEMO_DIR` variable, and TokenHound prints keys only in
their redacted form.
