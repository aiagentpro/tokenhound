package cli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/aiagentpro/tokenhound/internal/agenthook"
	"github.com/aiagentpro/tokenhound/internal/gitx"
)

// claudeHookFlags are the Claude Code flags of `hook install` and `hook uninstall`.
type claudeHookFlags struct {
	on, project, force bool
	// noSessionScan leaves the SessionEnd hook out of an install.
	noSessionScan bool
	command       string
	commandSet    bool
}

// Display paths of the Claude Code settings files (forward slashes on every OS).
const (
	claudeUserFile    = "~/.claude/settings.json"
	claudeProjectFile = ".claude/settings.json"
	claudeUndo        = "tokenhound hook uninstall --claude-code"
	// claudeProjectDirMode is the mode of a .claude/ directory created in a repo,
	// which is shared with the team like any project directory.
	claudeProjectDirMode os.FileMode = 0o755
	// noGitClaudeLine: --project and git is not on PATH (exit 2).
	noGitClaudeLine = "git not found: install git to install a Claude Code project hook"
)

// runClaudeHook installs or uninstalls the Claude Code hooks.
func (a *app) runClaudeHook(ctx context.Context, install bool, fl claudeHookFlags) error {
	if fl.commandSet && strings.TrimSpace(fl.command) == "" {
		return usageErrorf("--command needs a program, for example --command \"npx tokenhound\"")
	}
	var home string
	if !fl.project {
		h, err := a.homeDir()
		if err != nil {
			return err
		}
		home = h
	}
	path, target, err := a.claudeTarget(ctx, home, fl.project)
	if err != nil {
		return err
	}
	entries := agenthook.ClaudeCodeEntries()
	if install && fl.noSessionScan {
		entries = agenthook.WithoutEvent(entries, agenthook.EventSessionEnd)
	}
	if !install {
		res, err := agenthook.Uninstall(path, entries)
		if err != nil {
			return a.claudeHookError(target, err)
		}
		writeLines(a.stdout, agenthook.UninstallLines(target, res))
		return nil
	}
	if !fl.project && !fl.force && !a.claudeCodeFound(home) {
		return a.hookExit(agenthook.NotFoundLine)
	}
	command, missing := fl.command, false
	if !fl.commandSet {
		command, missing = a.hookProgram()
	}
	if fl.project {
		if err := os.MkdirAll(filepath.Dir(path), claudeProjectDirMode); err != nil {
			return &fatalError{msg: "could not write " + target.File}
		}
	}
	res, err := agenthook.Install(path, entries, command)
	if err != nil {
		return a.claudeHookError(target, err)
	}
	writeLines(a.stdout, agenthook.InstallLines(target, res))
	if missing && res.Wrote {
		writeLine(a.stderr, agenthook.NotOnPathLine)
	}
	return nil
}

// claudeTarget returns the settings file to change and how output names it: the
// user's ~/.claude/settings.json, or with project the repository's
// .claude/settings.json.
func (a *app) claudeTarget(ctx context.Context, home string, project bool) (string, agenthook.Target, error) {
	if !project {
		return filepath.Join(home, ".claude", "settings.json"),
			agenthook.Target{File: claudeUserFile, Undo: claudeUndo}, nil
	}
	cwd, err := a.getwd()
	if err != nil {
		return "", agenthook.Target{}, &fatalError{msg: "the working directory cannot be determined"}
	}
	info, err := gitx.New(gitx.Config{}).HookInfo(ctx, cwd)
	switch {
	case errors.Is(err, gitx.ErrNotFound):
		return "", agenthook.Target{}, a.hookExit(noGitClaudeLine)
	case errors.Is(err, gitx.ErrNotRepo):
		return "", agenthook.Target{}, a.hookExit(agenthook.NotRepoLine)
	case err != nil:
		return "", agenthook.Target{}, &fatalError{msg: "git could not read this repository"}
	}
	return filepath.Join(info.TopLevel, ".claude", "settings.json"), agenthook.Target{
		File:  claudeProjectFile,
		Where: claudeProjectFile + " (project settings in this repo)",
		Undo:  claudeUndo + " --project",
	}, nil
}

// claudeHookError turns an agenthook error into its one line and exit 2.
func (a *app) claudeHookError(t agenthook.Target, err error) error {
	var bad *agenthook.MalformedError
	switch {
	case errors.As(err, &bad):
		return a.hookExit(agenthook.MalformedLine(t.File, bad))
	case errors.Is(err, agenthook.ErrRead):
		return &fatalError{msg: "could not read " + t.File}
	}
	return &fatalError{msg: "could not write " + t.File}
}

// homeDir returns the user's home directory.
func (a *app) homeDir() (string, error) {
	home := a.deps.userHomeDir
	if home == nil {
		home = os.UserHomeDir
	}
	dir, err := home()
	if err != nil || dir == "" {
		return "", &fatalError{msg: "the home directory cannot be determined"}
	}
	return dir, nil
}

// claudeCodeFound reports whether Claude Code is installed for the user at home.
func (a *app) claudeCodeFound(home string) bool {
	var paths []string
	if reg, _, err := a.deps.loadRegistry(); err == nil {
		getenv := func(name string) string {
			v, _ := a.deps.lookupEnv(name)
			return v
		}
		paths = agenthook.ClaudeCodePaths(reg, a.deps.goos, home, getenv)
	}
	return agenthook.ClaudeCodeFound(home, paths)
}

// hookProgram is the program the installed hook runs (see agenthook.ResolveCommand);
// missing reports that no lasting tokenhound was found.
func (a *app) hookProgram() (string, bool) {
	exe, lookPath := a.deps.executable, a.deps.lookPath
	if exe == nil {
		exe = executablePath
	}
	if lookPath == nil {
		lookPath = pathPrograms
	}
	path, err := exe()
	if err != nil {
		path = ""
	}
	return agenthook.ResolveCommand(path, lookPath(agenthook.Program))
}
