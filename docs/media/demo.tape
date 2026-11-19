# VHS tape for the README demo GIF. Record only by following
# docs/media/README-recording.md: it builds the sandbox with scripts/demo-env.sh,
# revokes the keys afterwards and checks the result with make readme-check.
#
# Run from the repository root, with TH_DEMO_DIR set to the sandbox directory:
#
#   TH_DEMO_DIR=<sandbox> vhs docs/media/demo.tape
#
# This file holds no key: the hidden setup only points HOME at the sandbox, whose
# files scripts/demo-env.sh wrote from the environment. Needs VHS 0.8 or later (Wait).

Output docs/media/demo.gif
# The tape output log: the frame text the leak check and the README alt text read.
Output docs/media/demo.txt

Require npx
Require git

Set Shell "bash"
Set FontSize 18
Set Width 1200
Set Height 560
Set Padding 28
Set Framerate 24
Set TypingSpeed 45ms
Set CursorBlink false
Set Theme { "name": "TokenHound Ink", "background": "#0E1116", "foreground": "#E6E8EB", "cursor": "#F2A93B", "selection": "#2A2F38", "black": "#0E1116", "red": "#E5534B", "green": "#57AB5A", "yellow": "#F2A93B", "blue": "#539BF5", "magenta": "#B083F0", "cyan": "#39C5CF", "white": "#E6E8EB", "brightBlack": "#636E7B", "brightRed": "#FF938A", "brightGreen": "#6BC46D", "brightYellow": "#F2A93B", "brightBlue": "#6CB6FF", "brightMagenta": "#DCBDFB", "brightCyan": "#56D4DD", "brightWhite": "#FFFFFF" }

# Hidden setup: sandbox HOME and project, a quiet prompt, and npx's package cache
# warmed so the visible run does not show a download prompt.
Hide
Type `test -n "$TH_DEMO_DIR" || exit 2; export HOME="$TH_DEMO_DIR/home" npm_config_yes=true PS1='$ '; cd "$TH_DEMO_DIR/project"`
Enter
# The marker is computed by the shell, so the wait never matches the typed text.
Type "npx tokenhound version >/dev/null 2>&1; clear; echo READY-$((6*7))"
Enter
Wait+Screen@120s /READY-42/
Type "clear"
Enter
Sleep 300ms
Show

# Visible part, ending on the headline frame "N live keys, $X a day at risk, grade G"
# (redacted keys only). Worst case: 0.5 s + 0.6 s typing + 0.4 s + 9 s wait + 3.5 s
# hold = 14 s, under the 15 s limit.
Sleep 500ms
Type "npx tokenhound"
Sleep 400ms
Enter
Wait+Screen@9s /a day at risk, grade [A-F]/
Sleep 3.5s
