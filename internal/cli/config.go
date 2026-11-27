package cli

import (
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/aiagentpro/tokenhound/pkg/config"
)

// Scan flags that override config.
const (
	flagFailOnStatus     = "fail-on-status"
	flagFailOnWarnings   = "fail-on-warnings"
	flagFailOnMinDollars = "fail-on-min-dollars"
	flagTimeout          = "timeout"
	flagNoVerify         = "no-verify"
	flagVerify           = "verify"
	flagNewOnly          = "new-only"
	flagFrom             = "from"
	flagConfig           = "config"
	flagProjectConfig    = "project-config"
	flagIgnoreFile       = "ignore-file"
	flagBaseline         = "baseline"
)

// verifyFlag is the flag layer of verify: false for --no-verify, true for --verify
// (which overrides verify: false in a config file and TOKENHOUND_VERIFY=false), nil
// for neither. Each sets the layer only when true, so --no-verify=false and
// --verify=false are no-ops. Both together are a usage error.
func (a *app) verifyFlag(fl *pflag.FlagSet) (*bool, error) {
	off := fl.Changed(flagNoVerify) && a.flags.noVerify
	on := fl.Changed(flagVerify) && a.flags.verify
	switch {
	case off && on:
		return nil, usageErrorf("--%s and --%s contradict each other; give one", flagVerify, flagNoVerify)
	case off:
		v := false
		return &v, nil
	case on:
		v := true
		return &v, nil
	}
	return nil, nil
}

// loadConfig resolves the config once for this run into a.opts and logs its
// warnings. The project root is the scan path (a file's parent directory) for
// `scan <path>` and `baseline <path>`, and the working directory otherwise. Only
// scan and the bare command read the baseline file; the baseline verb resolves
// where to write it instead.
func (a *app) loadConfig(cmd *cobra.Command, args []string) error {
	fl := cmd.Flags()
	cfgFile := a.flags.config
	if fl.Changed(flagProjectConfig) {
		if fl.Changed(flagConfig) {
			return usageErrorf("--%s and --%s name the same file; give one", flagConfig, flagProjectConfig)
		}
		cfgFile = a.flags.projectConfig
	}
	in := config.Input{
		Root:          configRoot(cmd, args),
		ConfigFile:    cfgFile,
		LookupEnv:     a.deps.lookupEnv,
		UserConfigDir: a.deps.userConfigDir,
		SkipBaseline:  !readsBaseline(cmd),
	}
	for _, pf := range []struct {
		name string
		val  *string
		dst  *string
	}{{flagIgnoreFile, &a.scan.ignoreFile, &in.IgnoreFile}, {flagBaseline, &a.scan.baselineFile, &in.BaselineFile}} {
		if fl.Lookup(pf.name) == nil || !fl.Changed(pf.name) {
			continue
		}
		if strings.TrimSpace(*pf.val) == "" {
			return usageErrorf("--%s needs a file", pf.name)
		}
		*pf.dst = *pf.val
	}
	verify, err := a.verifyFlag(fl)
	if err != nil {
		return err
	}
	in.Flags.Verify = verify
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
	if fl.Lookup(flagNewOnly) != nil && fl.Changed(flagNewOnly) {
		v := a.scan.newOnly
		in.Flags.NewOnly = &v
	}

	opts, err := config.Load(in)
	if err != nil {
		return cliConfigError(err)
	}
	if cmd.Name() == baselineVerb {
		if a.baselinePath, err = config.BaselinePath(in); err != nil {
			return cliConfigError(err)
		}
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

// readsBaseline reports whether cmd scans with the baseline file: scan, the bare
// command and `report` when it re-scans (not with --from, which reads a saved
// Report that already carries new_vs_baseline).
func readsBaseline(cmd *cobra.Command) bool {
	switch {
	case cmd == cmd.Root() || cmd.Name() == "scan":
		return true
	case cmd.Name() == reportVerb:
		return !cmd.Flags().Changed(flagFrom)
	}
	return false
}

// cliConfigError turns a config.Load error into the error run prints.
func cliConfigError(err error) error {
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

// configRoot is the project root of this run: the path of `scan <path>`,
// `baseline <path>`, `report <path>` or `fix <id> <path>`, else "" (the working
// directory).
func configRoot(cmd *cobra.Command, args []string) string {
	var p string
	switch {
	case (cmd.Name() == "scan" || cmd.Name() == baselineVerb || cmd.Name() == reportVerb) && len(args) == 1:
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
