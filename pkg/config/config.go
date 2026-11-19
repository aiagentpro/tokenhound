package config

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	iconfig "github.com/aiagentpro/tokenhound/internal/config"
	tokenhound "github.com/aiagentpro/tokenhound/pkg/tokenhound"
)

// ProjectFile is the project config file name at the scan root.
const ProjectFile = iconfig.ProjectFile

// Input says where to resolve configuration from. Nil lookups use the process
// environment and os.UserConfigDir.
type Input struct {
	// Root is the project root: the scan root directory ("" means the working
	// directory). The project file is <Root>/tokenhound.yaml.
	Root string
	// ConfigFile replaces <Root>/tokenhound.yaml (--config). It stays project tier,
	// because its content may come from the repository. A relative path resolves
	// against the working directory; relative paths inside the file resolve against Root. A missing file, or one that is not a regular file, is an error.
	ConfigFile string
	// Flags override every other layer, with one exception: a project-tier fail_on
	// is unioned on top of every layer including flags, so it can only add statuses
	// or warning codes, or lower the minimum.
	Flags Flags
	// LookupEnv reads an environment variable (nil means os.LookupEnv).
	LookupEnv func(string) (string, bool)
	// UserConfigDir returns the user config directory (nil means
	// os.UserConfigDir); an error skips the user tier.
	UserConfigDir func() (string, error)
	// UserOnly reads no project tier: no tokenhound.yaml (ConfigFile is ignored), no
	// project ignore file and no project baseline file; the user file, the user
	// machine ignore file, the environment and Flags still apply. The Claude Code
	// session-end hook sets it, so a repository cannot turn its scan off.
	UserOnly bool
	// SkipBaseline leaves the baseline file unread: Options.Baseline stays nil and no
	// baseline_missing warning is added. The baseline verb sets it, because the
	// baseline it writes must never depend on the one it replaces.
	SkipBaseline bool
	// IgnoreFile replaces the project ignore file (the ignore_file key of every tier,
	// or <Root>/.tokenhound-ignore) when set (--ignore-file). Its content is project
	// tier, like ConfigFile (project-scope rules, patterns relative to Root), but the
	// path is the caller's choice, so it may sit outside Root. A relative path resolves
	// against the working directory. A missing file is an error.
	IgnoreFile string
	// BaselineFile replaces the baseline file (the baseline key of every tier, or
	// <Root>/.tokenhound-baseline.json) when set (--baseline). A relative path resolves
	// against the working directory and the path may sit outside Root. A missing file
	// is no baseline (with new_only on, a baseline_missing warning), as for the
	// default file.
	BaselineFile string
}

// Flags are command line overrides. A nil field is not set; string fields hold the
// raw flag text (lists comma separated, durations like 90s).
type Flags struct {
	// Verify is false for --no-verify. Leave it nil for --no-verify=false, so a
	// lower layer that disables verification is not overridden.
	Verify *bool
	// FailOnStatus is --fail-on-status, for example "live,unknown". An empty string
	// is an empty list, which disables status failures; the CLI rejects an empty
	// --fail-on-status as a usage error.
	FailOnStatus *string
	// FailOnWarnings is --fail-on-warnings, for example "timeout".
	FailOnWarnings *string
	// FailOnMinDollars is --fail-on-min-dollars.
	FailOnMinDollars *string
	// Timeout is --timeout.
	Timeout *string
	// NewOnly is --new-only.
	NewOnly *bool
}

// Issue is one config problem.
type Issue struct {
	// File is the config file as displayed, or the environment variable or flag
	// name; empty when the issue is about reading a file at all.
	File string
	// Line is the 1-based line in File, or 0 when File has no lines.
	Line int
	// Field is the config key, for example fail_on.status[1].
	Field string
	// Message says what is wrong. It never contains the config value.
	Message string
}

// String formats the issue as "file:line: field: message".
func (i Issue) String() string {
	s := ""
	if i.File != "" {
		s = i.File
		if i.Line > 0 {
			s += ":" + strconv.Itoa(i.Line)
		}
		s += ": "
	}
	if i.Field != "" {
		s += i.Field + ": "
	}
	return s + i.Message
}

// Error is a configuration that cannot be used: a file that cannot be read, an
// unsupported version or a schema violation. It lists every issue.
type Error struct {
	Issues []Issue
}

// Error returns one line per issue.
func (e *Error) Error() string {
	lines := make([]string, len(e.Issues))
	for i, is := range e.Issues {
		lines[i] = is.String()
	}
	return strings.Join(lines, "\n")
}

// Load resolves the configuration of one run into tokenhound.Options: flags, then
// TOKENHOUND_* environment variables, then the user file
// <user config dir>/tokenhound/config.yaml, then the project tokenhound.yaml, then
// defaults. The project file is untrusted: it cannot set network, alerts, hook or
// ping, disable verification, set a timeout or lower a limit, and its fail_on is
// unioned on top of every other layer (tighten only); each ignored value is an
// untrusted_config_key warning. The project ignore file (ignore_file, or
// <Root>/.tokenhound-ignore) and the user machine ignore file
// <user config dir>/tokenhound/ignore are parsed into Options.Ignore; a configured
// ignore file that is missing, or a malformed rule, is an *Error. The baseline file
// (baseline, or <Root>/.tokenhound-baseline.json) is parsed into Options.Baseline
// unless SkipBaseline is set; an absent file is no baseline (with new_only on, a
// baseline_missing warning), an invalid or newer one is an *Error. new_only sets
// FailOn.NewOnly and is ignored from the project tier. The Options carry parsed values only (a CA bundle as its bytes, never
// a path), every value explicitly, Network.FromEnv set, and the config warnings in
// Warnings. Sources and run settings (IncludeTestKeys, Deterministic, ToolVersion)
// are left for the caller. A bad configuration returns an *Error.
func Load(in Input) (tokenhound.Options, error) {
	res, warns, err := iconfig.Resolve(iconfig.Input{
		Root:       in.Root,
		ConfigFile: in.ConfigFile,
		Flags: iconfig.Flags{
			Verify:           in.Flags.Verify,
			FailOnStatus:     in.Flags.FailOnStatus,
			FailOnWarnings:   in.Flags.FailOnWarnings,
			FailOnMinDollars: in.Flags.FailOnMinDollars,
			Timeout:          in.Flags.Timeout,
			NewOnly:          in.Flags.NewOnly,
		},
		LookupEnv:     in.LookupEnv,
		UserConfigDir: in.UserConfigDir,
		SkipBaseline:  in.SkipBaseline,
		UserOnly:      in.UserOnly,
		IgnoreFile:    in.IgnoreFile,
		BaselineFile:  in.BaselineFile,
	})
	if err != nil {
		return tokenhound.Options{}, publicError(err)
	}
	return options(res, warns), nil
}

// BaselineFile is the default baseline file name at the scan root.
const BaselineFile = iconfig.BaselineFile

// BaselinePath returns the absolute path of the baseline file the configuration of in
// names: the baseline key (a project-tier value only when it stays inside Root), or
// <Root>/.tokenhound-baseline.json. The baseline file itself is never read. A bad
// configuration returns an *Error, as Load does, and so does a project-tier or
// default path that leads outside Root through a symlink.
func BaselinePath(in Input) (string, error) {
	cwd, err := os.Getwd()
	if err != nil {
		cwd = "."
	}
	res, _, err := iconfig.Resolve(iconfig.Input{
		Root:          in.Root,
		ConfigFile:    in.ConfigFile,
		Flags:         iconfig.Flags{NewOnly: in.Flags.NewOnly},
		LookupEnv:     in.LookupEnv,
		UserConfigDir: in.UserConfigDir,
		Cwd:           cwd,
		SkipBaseline:  true,
		BaselineFile:  in.BaselineFile,
	})
	if err != nil {
		return "", publicError(err)
	}
	root := in.Root
	if !filepath.IsAbs(root) {
		root = filepath.Join(cwd, root)
	}
	p, perr := iconfig.BaselinePath(res, filepath.Clean(root), cwd)
	if perr != nil {
		return "", publicError(perr)
	}
	return p, nil
}

// publicError maps an internal config error to *Error.
func publicError(err error) error {
	var ce *iconfig.Error
	if !errors.As(err, &ce) {
		return &Error{Issues: []Issue{{Message: "configuration cannot be resolved"}}}
	}
	out := &Error{Issues: make([]Issue, len(ce.Issues))}
	for i, is := range ce.Issues {
		out.Issues[i] = Issue{File: is.File, Line: is.Line, Field: is.Field, Message: is.Message}
	}
	return out
}

// options maps a resolved configuration onto Options. Paths are not copied.
func options(r iconfig.Resolved, warns []tokenhound.Warning) tokenhound.Options {
	return tokenhound.Options{
		Timeout: r.Timeout,
		Verify: tokenhound.VerifyOptions{
			Disabled:       !r.Verify.Enabled,
			MaxConcurrency: r.Verify.MaxConcurrency,
			Timeout:        r.Verify.Timeout,
		},
		FailOn: tokenhound.FailOn{
			Statuses:         r.FailOn.Statuses,
			MinDollarsAtRisk: r.FailOn.MinDollarsAtRisk,
			Warnings:         r.FailOn.Warnings,
			NewOnly:          r.NewOnly,
		},
		Grade: tokenhound.GradeOptions{FThresholdUSDPerDay: r.Grade.FThresholdUSDPerDay},
		Limits: tokenhound.Limits{
			MaxFileBytes:      r.Limits.MaxFileBytes,
			ArchiveMaxBytes:   r.Limits.ArchiveMaxBytes,
			ArchiveMaxDepth:   r.Limits.ArchiveMaxDepth,
			ArchiveMaxEntries: r.Limits.ArchiveMaxEntries,
			DecodeMaxDepth:    r.Limits.DecodeMaxDepth,
		},
		Network: tokenhound.NetworkOptions{
			HTTPSProxy: r.Network.HTTPSProxy,
			NoProxy:    r.Network.NoProxy,
			CABundle:   r.Network.CABundle,
			AllowHosts: r.Network.AllowHosts,
			FromEnv:    true,
		},
		Hook: tokenhound.HookOptions{Mode: r.Hook.Mode, OnError: r.Hook.OnError, SessionScan: r.Hook.SessionScan},
		Alerts: tokenhound.AlertsOptions{
			SlackWebhookEnv: r.Alerts.SlackWebhookEnv,
			TeamsWebhookEnv: r.Alerts.TeamsWebhookEnv,
			WebhookURLEnv:   r.Alerts.WebhookURLEnv,
			OnStatuses:      r.Alerts.OnStatuses,
			Timeout:         r.Alerts.Timeout,
		},
		Ping:     r.Ping,
		Ignore:   r.Ignore,
		Baseline: r.Baseline,
		Warnings: warns,
	}
}
