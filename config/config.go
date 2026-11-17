package config

import (
	"errors"
	"strconv"
	"strings"

	tokenhound "github.com/aiagentpro/tokenhound"
	iconfig "github.com/aiagentpro/tokenhound/internal/config"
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
// ignore file that is missing, or a malformed rule, is an *Error. The Options carry parsed values only (a CA bundle as its bytes, never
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
		},
		LookupEnv:     in.LookupEnv,
		UserConfigDir: in.UserConfigDir,
	})
	if err != nil {
		var ce *iconfig.Error
		if !errors.As(err, &ce) {
			return tokenhound.Options{}, &Error{Issues: []Issue{{Message: "configuration cannot be resolved"}}}
		}
		out := &Error{Issues: make([]Issue, len(ce.Issues))}
		for i, is := range ce.Issues {
			out.Issues[i] = Issue{File: is.File, Line: is.Line, Field: is.Field, Message: is.Message}
		}
		return tokenhound.Options{}, out
	}
	return options(res, warns), nil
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
		Hook: tokenhound.HookOptions{Mode: r.Hook.Mode, OnError: r.Hook.OnError},
		Alerts: tokenhound.AlertsOptions{
			SlackWebhookEnv: r.Alerts.SlackWebhookEnv,
			TeamsWebhookEnv: r.Alerts.TeamsWebhookEnv,
			WebhookURLEnv:   r.Alerts.WebhookURLEnv,
			OnStatuses:      r.Alerts.OnStatuses,
			Timeout:         r.Alerts.Timeout,
		},
		Ping:     r.Ping,
		Ignore:   r.Ignore,
		Warnings: warns,
	}
}
