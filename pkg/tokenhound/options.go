package tokenhound

import "time"

// Policy types carried by Options. They hold parsed values only, never file paths:
// the config package resolves tokenhound.yaml, the user config file, TOKENHOUND_*
// environment variables and flags into them, and Scan itself never reads a config
// file or the environment. Zero numeric values mean the default.
//
// In this version Scan consumes Verify, Network (proxy, CA bundle and AllowHosts for
// verification), Limits.MaxFileBytes, Limits.DecodeMaxDepth, Ignore, Baseline and Warnings; the other
// values are handed to the stages that use them (pricing, grading, hooks and alerts)
// as those land.

// VerifyOptions configures key verification.
type VerifyOptions struct {
	// Disabled turns verification off (offline): every finding is not-verified.
	Disabled bool
	// MaxConcurrency caps concurrent verification calls per run (default 8).
	MaxConcurrency int
	// Timeout bounds one verification call (default 10s).
	Timeout time.Duration
	// Deadline bounds all verification, measured from the start of the scan; 0
	// means none. A finding whose verification has not finished by then is reported
	// unknown with status_reason deadline instead of being dropped.
	Deadline time.Duration
}

// FailOn is the policy that makes a run fail (exit code 1 in the CLI).
type FailOn struct {
	// Statuses fail the run when an unsuppressed finding has one of them and its
	// dollars at risk per day (missing counts as 0) is at least MinDollarsAtRisk.
	Statuses []Status
	// MinDollarsAtRisk is the minimum dollars at risk per day of a failing finding.
	MinDollarsAtRisk float64
	// Warnings fail the run when the Report has a warning with one of these codes.
	Warnings []string
	// NewOnly (--new-only, user-tier new_only) leaves findings in the baseline out of
	// Statuses and MinDollarsAtRisk: a finding whose NewVsBaseline is false never
	// fails the run. Findings without the field (no baseline loaded) still count.
	NewOnly bool
}

// GradeOptions configures grading.
type GradeOptions struct {
	// FThresholdUSDPerDay is the live dollars at risk per day at which a target gets
	// grade F (default 500).
	FThresholdUSDPerDay float64
}

// Limits bound what one scan reads.
type Limits struct {
	// MaxFileBytes is the largest file or stream scanned; larger ones are skipped
	// with a file_too_large warning (default 10 MiB).
	MaxFileBytes int64
	// ArchiveMaxBytes bounds the expanded size of one archive (default 256 MiB).
	ArchiveMaxBytes int64
	// ArchiveMaxDepth bounds archive nesting (default 5).
	ArchiveMaxDepth int
	// ArchiveMaxEntries bounds the members of one archive (default 10000).
	ArchiveMaxEntries int
	// DecodeMaxDepth bounds nested decoding (default 3).
	DecodeMaxDepth int
}

// NetworkOptions configures outgoing HTTPS calls.
type NetworkOptions struct {
	// HTTPSProxy is the proxy URL for HTTPS calls; empty means none (or the
	// environment when FromEnv is set).
	HTTPSProxy string
	// NoProxy lists hosts that bypass the proxy, comma separated.
	NoProxy string
	// CABundle holds extra PEM root certificates (the file's bytes, not its path).
	CABundle []byte
	// AllowHosts are extra hosts outgoing calls may reach.
	AllowHosts []string
	// FromEnv lets the network client read the standard proxy environment
	// variables. The library never reads them otherwise.
	FromEnv bool
}

// HookOptions configures the git hook.
type HookOptions struct {
	// Mode is "block" (default) or "warn".
	Mode string
	// OnError is "warn-allow" (default) or "block".
	OnError string
	// SessionScan is hook.session_scan: the Claude Code SessionEnd hook scans the
	// session's Claude Code files. The config package sets it true unless the user
	// config turns it off; Scan does not read it.
	SessionScan bool
}

// AlertsOptions configures alerts. The webhook URLs are read from the named
// environment variables when an alert is sent.
type AlertsOptions struct {
	// SlackWebhookEnv names the environment variable holding the Slack webhook URL.
	SlackWebhookEnv string
	// TeamsWebhookEnv names the environment variable holding the Teams webhook URL.
	TeamsWebhookEnv string
	// WebhookURLEnv names the environment variable holding a generic webhook URL.
	WebhookURLEnv string
	// OnStatuses are the statuses that trigger an alert.
	OnStatuses []Status
	// Timeout bounds one alert call.
	Timeout time.Duration
}
