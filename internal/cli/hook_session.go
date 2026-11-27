package cli

import (
	"log/slog"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/aiagentpro/tokenhound/internal/agenthook"
	"github.com/aiagentpro/tokenhound/internal/hook"
	"github.com/aiagentpro/tokenhound/pkg/config"
	"github.com/aiagentpro/tokenhound/pkg/model"
	tokenhound "github.com/aiagentpro/tokenhound/pkg/tokenhound"
)

// runSessionEnd runs the Claude Code session-end scan. It always exits 0 and writes
// nothing to stdout: Claude Code discards a SessionEnd hook's output.
func (a *app) runSessionEnd(cmd *cobra.Command) error {
	slog.SetDefault(slog.New(slog.DiscardHandler))
	hook.RunSessionEnd(cmd.Context(), a.stderr, a.deps.stdin, a.sessionConfig(cmd))
	return nil
}

// sessionConfig resolves the session-end configuration from the user config file and
// the environment only: no tokenhound.yaml (neither the working directory's nor the
// session's, nor --config), no project ignore file and no project baseline, so a
// repository cannot turn the scan or verification off. --no-verify and --verify
// still apply.
func (a *app) sessionConfig(cmd *cobra.Command) hook.SessionConfig {
	cfg := hook.SessionConfig{Scan: a.deps.scan, Now: a.deps.now}
	if a.deps.userConfigDir != nil {
		if dir, err := a.deps.userConfigDir(); err == nil && dir != "" {
			cfg.StateDir = hook.StateDir(dir)
		}
	}
	in := config.Input{
		LookupEnv:     a.deps.lookupEnv,
		UserConfigDir: a.deps.userConfigDir,
		UserOnly:      true,
		SkipBaseline:  true,
	}
	verify, err := a.verifyFlag(cmd.Flags())
	if err != nil {
		cfg.ConfigInvalid = true
		return cfg
	}
	in.Flags.Verify = verify
	opts, err := config.Load(in)
	if err != nil {
		cfg.ConfigInvalid = true
		return cfg
	}
	if !opts.Hook.SessionScan {
		cfg.Disabled = true
		return cfg
	}
	version, _, _ := a.deps.buildInfo()
	opts.ToolVersion = version
	opts.IncludeTestKeys = a.hook.includeTestKeys
	cfg.Options = opts
	if home, err := a.homeDir(); err == nil {
		cfg.Home = home
		if reg, _, err := a.deps.loadRegistry(); err == nil {
			getenv := func(name string) string {
				v, _ := a.deps.lookupEnv(name)
				return v
			}
			cfg.HomeFiles = agenthook.ClaudeCodeFiles(reg, a.deps.goos, home, getenv)
		}
		var moved bool
		cfg.ClaudeDir, moved = agenthook.ClaudeDir(a.deps.goos, home, a.getenv)
		cfg.ConfigDirRelative = !moved && strings.TrimSpace(a.getenv(agenthook.ClaudeConfigDirEnv)) != ""
	}
	return cfg
}

// sessionStateDir is the session-end state directory, or "" when the user config
// directory is unknown.
func (a *app) sessionStateDir() string {
	if a.deps.userConfigDir == nil {
		return ""
	}
	dir, err := a.deps.userConfigDir()
	if err != nil || dir == "" {
		return ""
	}
	return hook.StateDir(dir)
}

// sessionReminder reads the keys the last Claude Code session-end scans found. After
// a complete scan (see completeScan) the ids rep no longer has, unsuppressed, are
// dropped from the state file, but only those stored with a home location ("~/...",
// or a path under a CLAUDE_CONFIG_DIR outside home):
// agents and the bare command always scan the home files, while a project file of
// the session may not be part of this scan, so such an id stays until
// tokenhound fix removes it. It sets the
// count the meta line shows. A missing file is never created and read errors are
// silent.
func (a *app) sessionReminder(rep *tokenhound.Report) {
	dir := a.sessionStateDir()
	if dir == "" {
		return
	}
	pending := hook.PendingFindings(dir)
	if len(pending) == 0 {
		a.pendingSession = 0
		return
	}
	if !completeScan(rep) {
		a.pendingSession = len(pending)
		return
	}
	present := map[string]bool{}
	for _, f := range rep.Findings {
		if !f.Suppressed {
			present[f.ID] = true
		}
	}
	claudeDir := ""
	if home, err := a.homeDir(); err == nil {
		if d, moved := agenthook.ClaudeDir(a.deps.goos, home, a.getenv); moved {
			claudeDir = filepath.ToSlash(d) + "/"
		}
	}
	a.pendingSession = hook.KeepPending(dir, func(f hook.SessionFinding) bool {
		scanned := strings.HasPrefix(f.Location, "~/") || claudeDir != "" && strings.HasPrefix(f.Location, claudeDir)
		return present[f.ID] || !scanned
	})
}

// completeScan reports whether rep read everything it set out to.
func completeScan(rep *tokenhound.Report) bool {
	for _, w := range rep.Warnings {
		switch w.Code {
		case tokenhound.CodeTimeout, tokenhound.CodeFileTooLarge, tokenhound.CodeReadFailed,
			tokenhound.CodeFileUnreadable, model.CodeSurfaceParseFailed:
			return false
		}
	}
	return true
}

// forgetSessionFinding drops id from the session-end state file once its fix plan
// was printed.
func (a *app) forgetSessionFinding(id string) {
	if dir := a.sessionStateDir(); dir != "" {
		hook.KeepPending(dir, func(f hook.SessionFinding) bool { return f.ID != id })
	}
}
