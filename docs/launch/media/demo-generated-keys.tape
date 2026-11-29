# VHS tape for the launch-post demo GIF (X, LinkedIn, dev.to). Unlike
# docs/media/demo.tape (the README demo, recorded by a maintainer with disposable
# real keys), this one uses randomly generated keys of the real shapes and runs with
# verification off, so no provider is contacted and nothing is ever reported live.
# The first frame says so.
#
#   TH_DEMO_DIR=<sandbox from scripts/demo-env.sh with generated keys> \
#     vhs docs/launch/media/demo-generated-keys.tape

Output docs/launch/media/demo-generated-keys.gif

Require npx

Set Shell "bash"
Set FontSize 18
Set Width 1200
Set Height 600
Set Padding 28
Set Framerate 20
Set TypingSpeed 40ms
Set CursorBlink false
Set Theme { "name": "TokenHound Ink", "background": "#0E1116", "foreground": "#E6E8EB", "cursor": "#F2A93B", "selection": "#2A2F38", "black": "#0E1116", "red": "#E5534B", "green": "#57AB5A", "yellow": "#F2A93B", "blue": "#539BF5", "magenta": "#B083F0", "cyan": "#39C5CF", "white": "#E6E8EB", "brightBlack": "#636E7B", "brightRed": "#FF938A", "brightGreen": "#6BC46D", "brightYellow": "#F2A93B", "brightBlue": "#6CB6FF", "brightMagenta": "#DCBDFB", "brightCyan": "#56D4DD", "brightWhite": "#FFFFFF" }

Hide
Type `test -n "$TH_DEMO_DIR" || exit 2; export HOME="$TH_DEMO_DIR/home" npm_config_yes=true npm_config_update_notifier=false TOKENHOUND_VERIFY=false TOKENHOUND_NO_UPDATE_CHECK=1 PS1='$ '; cd "$TH_DEMO_DIR/project"`
Enter
Type "npx tokenhound@1.0.1 version >/dev/null 2>&1; clear; echo READY-$((6*7))"
Enter
Wait+Screen@120s /READY-42/
Type "clear"
Enter
Sleep 300ms
Show

Type "# Demo with generated test keys (verification off): where did my agents leave keys?"
Enter
Sleep 600ms
Type "npx tokenhound"
Sleep 300ms
Enter
Wait+Screen@15s /a day at risk, grade [A-F]/
Sleep 4.5s
Type `npx tokenhound hook install --claude-code --command "npx tokenhound"`
Sleep 300ms
Enter
Wait+Screen@15s /Undo:/
Sleep 3.5s
