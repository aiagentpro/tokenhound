package cli

import (
	"io"
	"runtime/debug"
	"strings"

	"github.com/spf13/cobra"
)

// Build metadata, injected at link time by GoReleaser through ldflags:
//
//	-X github.com/aiagentpro/tokenhound/internal/cli.Version=...
//
// When a value is not injected (go install, make build), BuildInfo falls back to the
// module version and VCS stamps the Go toolchain embeds.
var (
	Version = defaultVersion
	Commit  = defaultCommit
	Date    = defaultDate
)

// Exit codes. Only this package maps outcomes to exit codes.
const (
	ExitOK    = 0
	ExitUsage = 2
)

// NewRoot returns the root command. Verbs are added by later stories.
func NewRoot(stdout, stderr io.Writer) *cobra.Command {
	root := &cobra.Command{
		Use:           "tokenhound",
		Short:         "Find leaked AI keys before attackers do",
		Long:          longHelp(),
		SilenceErrors: true,
		SilenceUsage:  true,
		Args:          cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return cmd.Help()
		},
	}
	root.SetOut(stdout)
	root.SetErr(stderr)
	return root
}

// Defaults that mean "not injected by ldflags".
const (
	defaultVersion = "dev"
	defaultCommit  = "none"
	defaultDate    = "unknown"
)

// BuildInfo returns the version, commit and date of this binary: the ldflags values
// when set, otherwise the values recorded by the Go toolchain.
func BuildInfo() (version, commit, date string) {
	info, ok := debug.ReadBuildInfo()
	return resolveBuild(Version, Commit, Date, info, ok)
}

// resolveBuild fills defaults in version, commit and date from info.
func resolveBuild(version, commit, date string, info *debug.BuildInfo, ok bool) (string, string, string) {
	if !ok || info == nil {
		return version, commit, date
	}
	if version == defaultVersion {
		if v := info.Main.Version; v != "" && v != "(devel)" {
			version = v
		}
	}
	for _, s := range info.Settings {
		switch {
		case s.Key == "vcs.revision" && commit == defaultCommit && s.Value != "":
			commit = s.Value
		case s.Key == "vcs.time" && date == defaultDate && s.Value != "":
			date = s.Value
		}
	}
	return version, commit, date
}

// longHelp returns the root help text, which carries the build metadata until the
// version verb lands (Story 1.3).
func longHelp() string {
	version, commit, date := BuildInfo()
	return strings.Join([]string{
		"TokenHound finds leaked AI keys, verifies them safely and prices the exposure.",
		"",
		"Build: " + version + " (commit " + commit + ", built " + date + ")",
	}, "\n")
}

// Run executes the CLI with args and returns the process exit code.
func Run(args []string, stdout, stderr io.Writer) int {
	root := NewRoot(stdout, stderr)
	root.SetArgs(args)
	if err := root.Execute(); err != nil {
		root.PrintErrln("Error:", err)
		root.PrintErrln("Run 'tokenhound --help' for usage.")
		return ExitUsage
	}
	return ExitOK
}
