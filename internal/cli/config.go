package cli

import (
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/aiagentpro/tokenhound/config"
)

// Scan flags that override config.
const (
	flagFailOnStatus     = "fail-on-status"
	flagFailOnWarnings   = "fail-on-warnings"
	flagFailOnMinDollars = "fail-on-min-dollars"
	flagTimeout          = "timeout"
	flagNoVerify         = "no-verify"
)

// loadConfig resolves the config once for this run into a.opts and logs its
// warnings. The project root is the scan path (a file's parent directory) for
// `scan <path>`, and the working directory otherwise.
func (a *app) loadConfig(cmd *cobra.Command, args []string) error {
	in := config.Input{
		Root:          configRoot(cmd, args),
		ConfigFile:    a.flags.config,
		LookupEnv:     a.deps.lookupEnv,
		UserConfigDir: a.deps.userConfigDir,
	}
	fl := cmd.Flags()
	// --no-verify sets the flag layer only when true: --no-verify=false is a no-op,
	// so it never overrides a lower layer that turned verification off.
	if fl.Changed(flagNoVerify) && a.flags.noVerify {
		v := false
		in.Flags.Verify = &v
	}
	str := func(name string, v *string) *string {
		if fl.Lookup(name) != nil && fl.Changed(name) {
			return v
		}
		return nil
	}
	in.Flags.FailOnStatus = str(flagFailOnStatus, &a.scan.failOnStatus)
	// An empty status list would silently switch the gate off.
	if in.Flags.FailOnStatus != nil && strings.TrimSpace(*in.Flags.FailOnStatus) == "" {
		return usageErrorf("--%s needs at least one status", flagFailOnStatus)
	}
	in.Flags.FailOnWarnings = str(flagFailOnWarnings, &a.scan.failOnWarnings)
	in.Flags.FailOnMinDollars = str(flagFailOnMinDollars, &a.scan.failOnMinDollars)
	in.Flags.Timeout = str(flagTimeout, &a.scan.timeout)

	opts, err := config.Load(in)
	if err != nil {
		var ce *config.Error
		if !errors.As(err, &ce) || len(ce.Issues) == 0 {
			return &fatalError{msg: "configuration cannot be resolved"}
		}
		lines := make([]string, len(ce.Issues))
		for i, is := range ce.Issues {
			lines[i] = is.String()
		}
		return &configError{lines: lines}
	}
	for _, w := range opts.Warnings {
		a.log.Warn("config value ignored",
			slog.String("code", w.Code),
			slog.String("location", w.Location),
			slog.String("detail_code", w.DetailCode))
	}
	a.opts = opts
	return nil
}

// configRoot is the project root of this run: the path of `scan <path>` or
// `fix <id> <path>`, else "" (the working directory).
func configRoot(cmd *cobra.Command, args []string) string {
	var p string
	switch {
	case cmd.Name() == "scan" && len(args) == 1:
		p = args[0]
	case cmd.Name() == "fix" && len(args) == 2:
		p = args[1]
	}
	if p == "" || p == stdinPath {
		return ""
	}
	if info, err := os.Stat(p); err == nil && !info.IsDir() {
		return filepath.Dir(p)
	}
	return p
}
