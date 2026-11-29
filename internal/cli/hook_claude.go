package cli

import (
	"context"
	"errors"
	"io"
	"io/fs"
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
	if !fl.project && !fl.force && !a.claudeCodeFound(home, filepath.Dir(path)) {
		return a.hookExit(agenthook.NotFoundLine)
	}
	command, missing, runner := fl.command, false, false
	if !fl.commandSet {
		command, missing, runner = a.hookProgram()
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
	if runner || fl.commandSet {
		// Undo through the same command the hook runs: an npx or uvx user has no
		// bare tokenhound to run.
		target.Undo = command + strings.TrimPrefix(target.Undo, agenthook.Program)
	}
	writeLines(a.stdout, agenthook.InstallLines(target, res))
	if runner && res.Wrote {
		writeLine(a.stdout, agenthook.RunnerLinePrefix+command+" (pass --command to change it)")
	}
	if missing && res.Wrote {
		writeLine(a.stderr, agenthook.NotOnPathLine)
	}
	return nil
}

// claudeTarget returns the settings file to change and how output names it: the
// user's settings.json in Claude Code's configuration directory (~/.claude, or the
// directory CLAUDE_CONFIG_DIR names, as Claude Code resolves it), or with project the
// repository's .claude/settings.json.
func (a *app) claudeTarget(ctx context.Context, home string, project bool) (string, agenthook.Target, error) {
	if !project {
		return a.claudeUserTarget(home)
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

// claudeUserTarget is the user settings file of claudeTarget. With CLAUDE_CONFIG_DIR
// set, the hook goes to settings.json in that directory and output names the real
// path; a value that is not an absolute path, or a directory that exists but cannot
// be read, ends the run with exit 2 naming it. A directory that does not exist yet
// is created by an install with --force.
func (a *app) claudeUserTarget(home string) (string, agenthook.Target, error) {
	raw, _ := a.deps.lookupEnv(agenthook.ClaudeConfigDirEnv)
	if strings.TrimSpace(raw) == "" {
		return filepath.Join(home, ".claude", "settings.json"),
			agenthook.Target{File: claudeUserFile, Undo: claudeUndo}, nil
	}
	dir, ok := agenthook.ClaudeDir(a.deps.goos, home, a.getenv)
	if !ok {
		return "", agenthook.Target{}, a.hookExit(claudeConfigDirRelativeLine(raw))
	}
	if err := readableDir(dir); err != nil {
		return "", agenthook.Target{}, a.hookExit(claudeConfigDirUnreadableLine(dir))
	}
	path := filepath.Join(dir, "settings.json")
	display := asciiText(agenthook.DisplayFile(path, home, a.deps.goos))
	return path, agenthook.Target{
		File:  display,
		Where: display + " (from " + agenthook.ClaudeConfigDirEnv + ")",
		Undo:  claudeUndo,
	}, nil
}

// claudeConfigDirRelativeLine: CLAUDE_CONFIG_DIR is not an absolute path (exit 2).
func claudeConfigDirRelativeLine(raw string) string {
	return agenthook.ClaudeConfigDirEnv + " is not an absolute path (" + asciiText(raw) +
		"): set it to an absolute path, as Claude Code expects, then run again."
}

// claudeConfigDirUnreadableLine: CLAUDE_CONFIG_DIR exists but is not a readable
// directory (exit 2).
func claudeConfigDirUnreadableLine(dir string) string {
	return "Cannot read " + agenthook.ClaudeConfigDirEnv + " " + asciiText(filepath.ToSlash(dir)) +
		": not a readable directory. Fix it or unset " + agenthook.ClaudeConfigDirEnv + ", then run again."
}

// readableDir returns nil when dir is a readable directory or does not exist yet, and
// an error when it exists but is another kind of file or cannot be listed.
func readableDir(dir string) error {
	fi, err := os.Stat(dir)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil
	case err != nil:
		return err
	case !fi.IsDir():
		return errNotDir
	}
	f, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	_, err = f.Readdirnames(1)
	if err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	return nil
}

// errNotDir marks a CLAUDE_CONFIG_DIR that is not a directory.
var errNotDir = errors.New("not a directory")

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

// getenv reads a variable through deps.lookupEnv ("" when unset).
func (a *app) getenv(name string) string {
	v, _ := a.deps.lookupEnv(name)
	return v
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

// claudeCodeFound reports whether Claude Code is installed for the user at home,
// whose configuration directory is claudeDir.
func (a *app) claudeCodeFound(home, claudeDir string) bool {
	var paths []string
	if reg, _, err := a.deps.loadRegistry(); err == nil {
		getenv := func(name string) string {
			v, _ := a.deps.lookupEnv(name)
			return v
		}
		paths = agenthook.ClaudeCodePaths(reg, a.deps.goos, home, getenv)
	}
	return agenthook.ClaudeCodeFound(claudeDir, paths)
}

// hookProgram is the program the installed hook runs (see agenthook.ResolveCommand).
// With no lasting tokenhound, a binary run from an npx or uvx cache is run through
// that runner again (runner is true); otherwise the bare name, and missing reports
// that no lasting tokenhound was found.
func (a *app) hookProgram() (command string, missing, runner bool) {
	if p := a.hookProgramPath(); p != "" {
		return agenthook.Quote(p), false, false
	}
	if r := agenthook.RunnerCommand(a.executable()); r != "" {
		return r, false, true
	}
	return agenthook.Program, true, false
}

// executable is the running binary's path, or "" when it cannot be found.
func (a *app) executable() string {
	exe := a.deps.executable
	if exe == nil {
		exe = executablePath
	}
	p, err := exe()
	if err != nil {
		return ""
	}
	return p
}

// hookProgramPath is the unquoted absolute path hookProgram quotes, or "" when no
// lasting tokenhound was found (see agenthook.ResolveProgram).
func (a *app) hookProgramPath() string {
	lookPath := a.deps.lookPath
	if lookPath == nil {
		lookPath = pathPrograms
	}
	return agenthook.ResolveProgram(a.executable(), lookPath(agenthook.Program))
}
