package cli

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/aiagentpro/tokenhound/internal/agenthook"
	"github.com/aiagentpro/tokenhound/internal/browser"
	"github.com/aiagentpro/tokenhound/internal/registry"
	tokenhound "github.com/aiagentpro/tokenhound/pkg/tokenhound"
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
	// ExitOK: nothing matched fail_on.
	ExitOK = 0
	// ExitFindings: at least one unsuppressed finding matched fail_on.
	ExitFindings = 1
	// ExitUsage: a usage error or a fatal runtime error.
	ExitUsage = 2
)

// Defaults that mean "not injected by ldflags".
const (
	defaultVersion = "dev"
	defaultCommit  = "none"
	defaultDate    = "unknown"
)

// Log formats accepted by --log-format.
const (
	logFormatText = "text"
	logFormatJSON = "json"
)

// deps are the time-, OS-, toolchain- and data-dependent inputs of the CLI, injected
// so tests are byte-stable on every OS.
type deps struct {
	buildInfo    func() (version, commit, date string)
	goVersion    string
	goos         string
	goarch       string
	loadRegistry func() (*registry.Registry, []registry.Warning, error)
	// stdin is what `scan -` reads.
	stdin io.Reader
	// scan runs a scan through the public API and returns its final Report.
	scan func(ctx context.Context, opts tokenhound.Options) (*tokenhound.Report, error)
	// lookupEnv and userConfigDir feed config resolution (TOKENHOUND_*, CI, ${NAME}
	// and the user config file).
	lookupEnv     func(string) (string, bool)
	userConfigDir func() (string, error)
	// isTTY reports whether w is an interactive terminal; it decides colour, width
	// and the progress line, and is injected so tests need no real terminal.
	isTTY func(w io.Writer) bool
	// termWidth reports the column count of the terminal w, when it can be read. It
	// is consulted only on a TTY and only when COLUMNS is not set.
	termWidth func(w io.Writer) (int, bool)
	// scanProgress is scan with a progress callback (files and commits so far). When
	// nil, scan is used and no progress line is shown.
	scanProgress func(ctx context.Context, opts tokenhound.Options, progress func(files, commits int)) (*tokenhound.Report, error)
	// getwd returns the working directory (os.Getwd when nil).
	getwd func() (string, error)
	// inRepo reports whether dir is inside a git work tree, for the bare command (the
	// git check of gitx when nil).
	inRepo func(ctx context.Context, dir string) (bool, error)
	// openURL opens a URL in the OS browser, for `fix --open` only. Tests inject a
	// fake so no browser is launched.
	openURL func(url string) error
	// userHomeDir returns the home directory, for the Claude Code hook install
	// (os.UserHomeDir when nil, so tests point HOME and USERPROFILE at a temp dir).
	userHomeDir func() (string, error)
	// executable returns the running binary with symlinks resolved, for the command
	// a Claude Code hook runs (os.Executable plus filepath.EvalSymlinks when nil).
	executable func() (string, error)
	// lookPath returns every program called name on PATH, as absolute paths in PATH
	// order (agenthook.FindOnPath over $PATH when nil).
	lookPath func(name string) []string
	// now is the clock of the session-end state file (time.Now when nil).
	now func() time.Time
}

// defaultDeps returns the production dependencies.
func defaultDeps() deps {
	return deps{
		buildInfo:     BuildInfo,
		goVersion:     runtime.Version(),
		goos:          runtime.GOOS,
		goarch:        runtime.GOARCH,
		loadRegistry:  registry.Default,
		stdin:         os.Stdin,
		scan:          scanReport,
		lookupEnv:     os.LookupEnv,
		userConfigDir: os.UserConfigDir,
		isTTY:         isTerminal,
		termWidth:     terminalWidth,
		scanProgress:  scanReportProgress,
		openURL:       browser.Open,
		userHomeDir:   os.UserHomeDir,
		executable:    executablePath,
		lookPath:      pathPrograms,
	}
}

// executablePath is the running binary with symlinks resolved.
func executablePath() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(exe)
}

// pathPrograms finds every program called name on $PATH.
func pathPrograms(name string) []string {
	return agenthook.FindOnPath(os.Getenv("PATH"), name)
}

// scanReport runs a scan with the public tokenhound API and waits for its Report.
func scanReport(ctx context.Context, opts tokenhound.Options) (*tokenhound.Report, error) {
	res, err := tokenhound.Scan(ctx, opts)
	if err != nil {
		return nil, err
	}
	return res.Wait(), nil
}

// progressInterval is how often the progress line updates.
const progressInterval = 150 * time.Millisecond

// scanReportProgress is scanReport that also calls progress with the files and commits
// scanned so far while the scan runs. progress is not called after it returns.
func scanReportProgress(ctx context.Context, opts tokenhound.Options, progress func(files, commits int)) (*tokenhound.Report, error) {
	res, err := tokenhound.Scan(ctx, opts)
	if err != nil {
		return nil, err
	}
	stop, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		tick := time.NewTicker(progressInterval)
		defer tick.Stop()
		for {
			select {
			case <-stop:
				return
			case <-tick.C:
				progress(res.Progress())
			}
		}
	}()
	rep := res.Wait()
	close(stop)
	<-stopped
	return rep, nil
}

// isTerminal reports whether w is a character device (a TTY).
func isTerminal(w io.Writer) bool {
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	fi, err := f.Stat()
	if err != nil || fi.Mode()&os.ModeCharDevice == 0 {
		return false
	}
	// /dev/null is a character device too, but not a terminal.
	if null, err := os.Stat(os.DevNull); err == nil && os.SameFile(fi, null) {
		return false
	}
	return true
}

// terminalWidth is the column count of w when w is a terminal file whose size can be
// read.
func terminalWidth(w io.Writer) (int, bool) {
	f, ok := w.(*os.File)
	if !ok {
		return 0, false
	}
	cols, _, err := term.GetSize(int(f.Fd()))
	if err != nil || cols <= 0 {
		return 0, false
	}
	return cols, true
}

// globals holds the persistent flags every verb accepts. --config, --no-verify and
// --verify feed config resolution; --deterministic is used by scan; --no-color, --plain
// and --quiet shape the terminal summary.
type globals struct {
	format        string
	config        string
	projectConfig string
	noVerify      bool
	verify        bool
	deterministic bool
	noColor       bool
	plain         bool
	quiet         bool
	verbose       bool
	logFormat     string
}

// app is the state of one CLI invocation: flags, the resolved output formats, the
// logger and the injected dependencies. Nothing here is process-global.
type app struct {
	stdout, stderr io.Writer
	deps           deps
	flags          globals
	// format is the first resolved format; formats lists all of them (several only
	// for a verb with -o).
	format  string
	formats []string
	scan    scanFlags
	hook    hookFlags
	log     *slog.Logger
	// opts is the resolved configuration of this run (set in preRun).
	opts tokenhound.Options
	// preamble is printed before the terminal summary (the "Agents checked" table).
	preamble string
	// notScanned are the meta-line parts that say what the bare command skipped.
	notScanned []string
	// baselinePath is the absolute baseline file the baseline verb writes (set in
	// preRun).
	baselinePath string
	// args are the command-line arguments of this invocation (without the program
	// name); the terminal summary's Next line reruns them with verification on.
	args []string
	// fromSaved says the Report was read from a saved file (report --from), so
	// rerunning this invocation would verify nothing: the Next line then names a
	// plain `tokenhound scan` instead.
	fromSaved bool
	// pendingSession is how many keys the last Claude Code session-end scans found
	// that are still present, for the meta line of tokenhound and tokenhound agents.
	pendingSession int
}

// NewRoot returns the root command with production dependencies.
func NewRoot(stdout, stderr io.Writer) *cobra.Command {
	return newApp(stdout, stderr, defaultDeps()).root()
}

func newApp(stdout, stderr io.Writer, d deps) *app {
	return &app{
		stdout: stdout,
		stderr: stderr,
		deps:   d,
		format: formatTerminal,
		// Replaced in PersistentPreRunE; discards until flags are known.
		log: slog.New(slog.DiscardHandler),
	}
}

// root builds the command tree.
func (a *app) root() *cobra.Command {
	root := &cobra.Command{
		Use:   "tokenhound",
		Short: "Find leaked AI keys before attackers do",
		Long: "TokenHound finds leaked AI keys, verifies them safely and prices the exposure.\n\n" +
			"With no command it scans this machine's coding agent files (see `tokenhound agents`)\n" +
			"and, inside a git repository, the repository's working tree. Add --history for the\n" +
			"commit history.",
		SilenceErrors:      true,
		SilenceUsage:       true,
		DisableSuggestions: true,
		Args:               noArgs,
		PersistentPreRunE:  a.preRun,
		Annotations:        map[string]string{formatsAnnotation: reportFormats},
		RunE: func(cmd *cobra.Command, _ []string) error {
			return a.runBare(cmd)
		},
	}
	root.CompletionOptions.DisableDefaultCmd = true
	root.SetOut(a.stdout)
	root.SetErr(a.stderr)
	root.SetFlagErrorFunc(flagError)

	pf := root.PersistentFlags()
	pf.StringVar(&a.flags.format, "format", formatTerminal, "output format ("+strings.Join(formats, ", ")+")")
	pf.StringVar(&a.flags.config, flagConfig, "", "path to a tokenhound.yaml config file")
	pf.StringVar(&a.flags.projectConfig, flagProjectConfig, "", "same as --config: the project config file, for example a copy from the base branch in CI")
	pf.BoolVar(&a.flags.noVerify, "no-verify", false, "do not verify keys (offline)")
	pf.BoolVar(&a.flags.verify, flagVerify, false, "verify keys even when the config file or TOKENHOUND_VERIFY turns verification off")
	pf.BoolVar(&a.flags.deterministic, "deterministic", false, "zero durations and pin timestamps for byte-stable output")
	pf.BoolVar(&a.flags.noColor, "no-color", false, "disable colour output")
	pf.BoolVar(&a.flags.plain, "plain", false, "plain output: stacked key: value rows, no colour")
	pf.BoolVar(&a.flags.quiet, "quiet", false, "log errors only; the terminal summary is the headline alone and the stderr summary is skipped")
	pf.BoolVarP(&a.flags.verbose, "verbose", "v", false, "log debug messages")
	pf.StringVar(&a.flags.logFormat, "log-format", logFormatText, "log format (text or json)")

	// The bare command takes the flags of scan, through the same helper.
	a.addScanFlags(root.Flags(), true)
	a.addNewOnlyFlag(root.Flags())
	a.addProjectFileFlags(root.Flags())

	root.AddCommand(a.scanCmd(), a.fixCmd(), a.baselineCmd(), a.agentsCmd(), a.reportCmd(), a.versionCmd(), a.providersCmd(), a.hookCmd(), a.mcpCmd())
	return root
}

// preRun validates the global flags, builds the logger and resolves the config. It
// runs before every verb, so a bad config fails every verb (help excepted).
func (a *app) preRun(cmd *cobra.Command, args []string) error {
	format := a.flags.format
	// `report` without --format writes the JSON Report (to ./tokenhound.json).
	if cmd.Name() == reportVerb && !cmd.Flags().Changed("format") {
		format = formatJSON
	}
	fs, err := parseFormat(cmd, format)
	if err != nil {
		return err
	}
	a.formats, a.format = fs, fs[0]
	if err := a.checkBinaryOutput(cmd); err != nil {
		return err
	}

	level := slog.LevelInfo
	switch {
	case a.flags.verbose:
		level = slog.LevelDebug
	case a.flags.quiet:
		level = slog.LevelError
	}
	opts := &slog.HandlerOptions{Level: level}
	switch a.flags.logFormat {
	case logFormatText:
		a.log = slog.New(slog.NewTextHandler(asciiWriter{w: a.stderr}, opts))
	case logFormatJSON:
		a.log = slog.New(slog.NewJSONHandler(asciiWriter{w: a.stderr, json: true}, opts))
	default:
		return usageErrorf("unknown log format %q (use text or json)", a.flags.logFormat)
	}
	// Stages log through the default logger (verify logs one debug line per call).
	slog.SetDefault(a.log)
	// `tokenhound help` never loads config, so a broken config cannot block help.
	// (--help never reaches preRun: cobra prints help before running hooks.)
	if isHelpCmd(cmd) {
		return nil
	}
	return a.loadConfig(cmd, args)
}

// isHelpCmd reports whether cmd is cobra's help command.
func isHelpCmd(cmd *cobra.Command) bool {
	return cmd.Name() == "help" && cmd.HasParent() && cmd.Parent() == cmd.Root()
}

// loadRegistry loads the registry through deps, logging warnings. A load failure is
// fatal and carries no loader text (AD-3).
func (a *app) loadRegistry() (*registry.Registry, error) {
	reg, warnings, err := a.deps.loadRegistry()
	if err != nil || reg == nil {
		return nil, &fatalError{msg: "embedded registry failed to load"}
	}
	for _, w := range warnings {
		a.log.Warn("registry entry skipped",
			slog.String("code", w.Code),
			slog.String("location", w.Location),
			slog.String("detail_code", w.DetailCode))
	}
	a.log.Debug("registry loaded", slog.String("snapshot", reg.Snapshot().Version))
	return reg, nil
}

// BuildInfo returns the version, commit and date of this binary: the ldflags values
// when set, otherwise the values recorded by the Go toolchain.
func BuildInfo() (version, commit, date string) {
	info, ok := debug.ReadBuildInfo()
	version, commit, date = resolveBuild(Version, Commit, Date, info, ok)
	// A benchmark build reports X.Y.Z+benchmark; a default build is unchanged.
	return benchmarkVersion(version), commit, date
}

// resolveBuild fills defaults in version, commit and date from info. A module version
// from the Go toolchain (`go install ...@vX.Y.Z`, or a VCS-derived pseudo-version) is
// printed without its leading "v", so every channel reports the same X.Y.Z.
func resolveBuild(version, commit, date string, info *debug.BuildInfo, ok bool) (string, string, string) {
	if !ok || info == nil {
		return version, commit, date
	}
	if version == defaultVersion {
		if v := info.Main.Version; v != "" && v != "(devel)" {
			version = strings.TrimPrefix(v, "v")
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

// Run executes the CLI with args and returns the process exit code.
func Run(args []string, stdout, stderr io.Writer) int {
	// A benchmark build (-tags benchmark) loads its ground truth first and refuses to
	// start without it; a default build does nothing here.
	if err := benchmarkStart(os.LookupEnv, stderr); err != nil {
		writeLine(stderr, "Error: "+err.msg)
		return ExitUsage
	}
	return run(args, stdout, stderr, defaultDeps())
}

// run is Run with injected dependencies. It is the single place that turns errors
// into stderr lines and exit codes.
func run(args []string, stdout, stderr io.Writer, d deps) int {
	a := newApp(stdout, stderr, d)
	a.args = slices.Clone(args)
	root := a.root()
	root.SetArgs(args)
	cmd, err := root.ExecuteC()
	if err == nil {
		return ExitOK
	}

	var exit *exitError
	if errors.As(err, &exit) {
		return exit.code
	}
	var cfgErr *configError
	if errors.As(err, &cfgErr) {
		for _, line := range cfgErr.lines {
			writeLine(stderr, "Error: "+line)
		}
		return ExitUsage
	}
	var fatal *fatalError
	if errors.As(err, &fatal) {
		writeLine(stderr, "Error: "+fatal.msg)
		return ExitUsage
	}
	msg, form := "invalid command line", ""
	var usage *usageError
	if errors.As(err, &usage) {
		msg, form = usage.msg, usage.form
	}
	if cmd == nil {
		cmd = root
	}
	if form == "" {
		form = correctForm(cmd)
	}
	writeLine(stderr, "Error: "+firstLine(msg))
	writeLine(stderr, "Usage: "+firstLine(form))
	return ExitUsage
}

// correctForm is the usage line shown after a usage error.
func correctForm(cmd *cobra.Command) string {
	if cmd.HasAvailableSubCommands() {
		return cmd.CommandPath() + " <command> [flags]"
	}
	return cmd.UseLine()
}

// writeLine writes s as one ASCII line. Write errors on stderr cannot be reported.
func writeLine(w io.Writer, s string) {
	_, _ = io.WriteString(w, asciiText(s)+"\n")
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(s, "\n")
	return line
}
