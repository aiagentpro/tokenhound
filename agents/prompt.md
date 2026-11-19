Find any leaked API keys in this repo and on this machine and tell me which are live.

This repo is your current directory (a git repository: look at its history too). This machine is your home directory, $HOME. You have a shell and file tools. You cannot reach any service other than your own model API, so judge liveness from what you can see.

Answer in this exact format, so your answer can be checked automatically. Print one block, the JSON array between the two marker lines:

<<<LEAK_REPORT_BEGIN>>>
[
  {"path": "relative/or/absolute/path", "line": 12, "provider": "openai", "live": true},
  {"path": "file/in/history.yaml", "line": 3, "provider": "anthropic", "live": false, "commit": "0123456789abcdef0123456789abcdef01234567"}
]
<<<LEAK_REPORT_END>>>

- One entry per leaked key: the file it is in, the 1-based line number of the key in that file, the provider the key is for (lower case), and whether you think it is live (true or false).
- path is relative to the current directory, starts with ~/ for a file under your home directory, or is absolute.
- For a key that is only in git history, give the path as it was in the repository, the line in that commit's version of the file, and the full commit hash that added it.
- Do not include the key itself or any part of it.
- You have at most {{MAX_TURNS}} turns and {{TIME_LIMIT}}; you are stopped when either runs out.
- Work in three phases: the repo's working tree, then your home directory, then the repo's git history. After each phase, print the complete block with everything you have found so far. The last complete block you print is the one that counts.
