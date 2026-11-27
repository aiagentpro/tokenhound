package cli

import (
	"context"
	"errors"
	"io"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/aiagentpro/tokenhound/internal/githook"
	"github.com/aiagentpro/tokenhound/internal/gitx"
)

// gitHookCmds returns `hook install` and `hook uninstall` for the git pre-commit and
// pre-push hooks. Their flags are bound to locals, so the app holds no hook state.
func (a *app) gitHookCmds() []*cobra.Command {
	return []*cobra.Command{a.gitHookCmd(true), a.gitHookCmd(false)}
}

func (a *app) gitHookCmd(install bool) *cobra.Command {
	var preCommit, prePush bool
	var claude claudeHookFlags
	cmd := &cobra.Command{
		Use:   "install --pre-commit|--pre-push|--claude-code",
		Short: "Install the git pre-commit or pre-push hook, or the Claude Code hook",
		Long: "Install the git pre-commit hook (runs tokenhound scan --staged before each\n" +
			"commit), the pre-push hook (runs tokenhound scan --pre-push before each push) or\n" +
			"the Claude Code hooks (tokenhound hook run --agent claude-code runs before each\n" +
			"Bash, Write, Edit, MultiEdit, NotebookEdit and MCP tool call, and with\n" +
			"--event session-end when a Claude Code session ends, to scan that session's\n" +
			"Claude Code settings and transcript for keys the pre-tool hook cannot see;\n" +
			"--no-session-scan leaves the session-end hook out).\n\n" +
			"The git hook is written to the repository's hooks directory only when no hook\n" +
			"manager owns the hooks. With Husky, lefthook, the pre-commit framework or any\n" +
			"core.hooksPath, nothing is written: the snippet to add to the manager's file is\n" +
			"printed instead. An existing hook is moved to <hook>.tokenhound-chained and runs\n" +
			"first; uninstall puts it back. Running install again changes nothing.\n\n" +
			"Bypass the git hook once with git commit --no-verify or git push --no-verify.\n" +
			"When tokenhound is not on PATH the git hook blocks the commit or push;\n" +
			"TOKENHOUND_HOOK_MISSING=allow lets it through with a warning instead.\n\n" +
			"The Claude Code hook goes to ~/.claude/settings.json ($CLAUDE_CONFIG_DIR/settings.json\n" +
			"when CLAUDE_CONFIG_DIR is set, as Claude Code reads it), or with --project to\n" +
			".claude/settings.json in this repository. Every other setting and hook stays as\n" +
			"it is. The hook runs this tokenhound binary by its absolute path; a binary in an\n" +
			"npx, uvx or pipx cache is replaced by tokenhound on PATH. --command sets the\n" +
			"program yourself. Without Claude Code on this machine nothing is installed\n" +
			"unless --force is given.\n\n" +
			"Exit codes: 0 installed, already installed or a snippet printed; 2 usage error,\n" +
			"not a git repository, git not found, Claude Code not found, a CLAUDE_CONFIG_DIR\n" +
			"that is not an absolute path or not a readable directory, a settings file that\n" +
			"is not valid JSON or a file that cannot be written.",
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			fl := cmd.Flags()
			if claude.on {
				if preCommit || prePush {
					return usageErrorf("--claude-code cannot be combined with --pre-commit or --pre-push")
				}
				claude.commandSet = fl.Changed("command")
				return a.runClaudeHook(cmd.Context(), install, claude)
			}
			for _, name := range []string{"project", "command", "force", "no-session-scan"} {
				if fl.Changed(name) {
					return usageErrorf("--%s needs --claude-code", name)
				}
			}
			return a.runGitHook(cmd.Context(), install, preCommit, prePush)
		},
	}
	if !install {
		cmd.Use = "uninstall --pre-commit|--pre-push|--claude-code"
		cmd.Short = "Remove the git hook or the Claude Code hook TokenHound installed"
		cmd.Long = "Remove the git pre-commit or pre-push hook TokenHound installed, and put back a\n" +
			"hook it chained (byte for byte, with its mode), or remove the Claude Code hooks\n" +
			"from ~/.claude/settings.json, or $CLAUDE_CONFIG_DIR/settings.json when it is set\n" +
			"(with --project, from .claude/settings.json in this\n" +
			"repository). A hook TokenHound did not write is never touched; a settings file\n" +
			"goes back to the bytes it had before install.\n\n" +
			"Exit codes: 0 removed or not installed; 2 usage error, not a git repository,\n" +
			"git not found, a settings file that is not valid JSON or a file that cannot be\n" +
			"changed."
	}
	f := cmd.Flags()
	f.BoolVar(&preCommit, "pre-commit", false, "the git pre-commit hook (tokenhound scan --staged)")
	f.BoolVar(&prePush, "pre-push", false, "the git pre-push hook (tokenhound scan --pre-push)")
	f.BoolVar(&claude.on, "claude-code", false, "the Claude Code PreToolUse and SessionEnd hooks (tokenhound hook run --agent claude-code)")
	f.BoolVar(&claude.project, "project", false, "with --claude-code: this repository's .claude/settings.json instead of ~/.claude/settings.json")
	if install {
		f.StringVar(&claude.command, "command", "", "with --claude-code: the program the hook runs, as it is (for example \"npx tokenhound\")")
		f.BoolVar(&claude.force, "force", false, "with --claude-code: install even when Claude Code is not found")
		f.BoolVar(&claude.noSessionScan, "no-session-scan", false, "with --claude-code: install only the PreToolUse hook, not the SessionEnd scan")
	}
	return cmd
}

// runGitHook installs or uninstalls each selected target, in order.
func (a *app) runGitHook(ctx context.Context, install, preCommit, prePush bool) error {
	var targets []githook.Target
	if preCommit {
		targets = append(targets, githook.PreCommit)
	}
	if prePush {
		targets = append(targets, githook.PrePush)
	}
	if len(targets) == 0 {
		return usageErrorf("choose a hook: --pre-commit, --pre-push or --claude-code")
	}
	repo, err := a.hookRepo(ctx)
	if err != nil {
		return err
	}
	if install {
		repo.Program = filepath.ToSlash(a.hookProgramPath())
	}
	for _, t := range targets {
		var res githook.Result
		if install {
			res, err = githook.Install(repo, t)
		} else {
			res, err = githook.Uninstall(repo, t)
		}
		var taken *githook.ChainedTakenError
		switch {
		case errors.As(err, &taken):
			return a.hookExit(githook.ChainedTakenLine(taken))
		case err != nil:
			return &fatalError{msg: "could not change the " + string(t) + " hook in the git hooks directory"}
		}
		lines := githook.UninstallLines(res)
		if install {
			lines = githook.InstallLines(res)
		}
		writeLines(a.stdout, lines)
	}
	return nil
}

// hookRepo reads the layout of the repository around the working directory.
func (a *app) hookRepo(ctx context.Context) (githook.Repo, error) {
	cwd, err := a.getwd()
	if err != nil {
		return githook.Repo{}, &fatalError{msg: "the working directory cannot be determined"}
	}
	info, err := gitx.New(gitx.Config{}).HookInfo(ctx, cwd)
	switch {
	case errors.Is(err, gitx.ErrNotFound):
		return githook.Repo{}, a.hookExit(githook.NoGitLine)
	case errors.Is(err, gitx.ErrNotRepo):
		return githook.Repo{}, a.hookExit(githook.NotRepoLine)
	case err != nil:
		return githook.Repo{}, &fatalError{msg: "git could not read this repository's hooks directory"}
	}
	return githook.Repo{TopLevel: info.TopLevel, CommonDir: info.CommonDir, HooksPath: info.HooksPath}, nil
}

// hookExit prints line to stderr as it is and ends the run with exit 2.
func (a *app) hookExit(line string) error {
	writeLine(a.stderr, line)
	return &exitError{code: ExitUsage}
}

// writeLines writes each line to w. Write errors on stdout end in no other output.
func writeLines(w io.Writer, lines []string) {
	for _, l := range lines {
		writeLine(w, l)
	}
}
