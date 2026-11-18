package cli

import (
	"bytes"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/aiagentpro/tokenhound/pkg/report"
	tokenhound "github.com/aiagentpro/tokenhound/pkg/tokenhound"
)

// stdinPath is the scan argument that reads standard input.
const stdinPath = "-"

// scanFlags are the flags of `tokenhound scan`.
type scanFlags struct {
	includeTestKeys  bool
	output           string
	failOnStatus     string
	failOnWarnings   string
	failOnMinDollars string
	timeout          string
	history          bool
	since            string
	staged           bool
	prePush          bool
	// prePushFallback, set by scanSources for --pre-push, are the sources to rerun
	// once when a pushed remote commit is unknown here (a force push): every range as
	// its local commit minus refs/remotes/*.
	prePushFallback []tokenhound.Source
	includeIgnored  bool
	all             bool
	newOnly         bool
	cardLabel       string
	ignoreFile      string
	baselineFile    string
}

func (a *app) scanCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "scan [path|-]",
		Short: "Scan a directory, a file or standard input (-) for leaked AI keys",
		Long: "Scan a directory, a file or standard input (-) for leaked AI keys.\n\n" +
			"Inside a git repository a plain scan reads what git would commit: tracked files\n" +
			"plus untracked files that are not ignored (--include-ignored walks everything).\n" +
			"--history adds every commit's added lines, with the first commit, author and age\n" +
			"of each key; --since <ref> limits it to commits after ref. The path is the\n" +
			"repository (default .).\n\n" +
			"--staged scans only the staged changes (what the next commit adds), not the\n" +
			"working tree; with --history or --since the history is scanned too. This is what\n" +
			"the git pre-commit hook runs (see `tokenhound hook install`).\n" +
			"--pre-push scans only the commits being pushed: it reads git's pre-push lines\n" +
			"(<local ref> <local sha> <remote ref> <remote sha>) from standard input, or the\n" +
			"PRE_COMMIT_FROM_REF and PRE_COMMIT_TO_REF range of the pre-commit framework. A\n" +
			"new branch scans its commits that no refs/remotes/* ref has; a deletion scans\n" +
			"nothing; no pushed commits prints nothing and exits 0.\n\n" +
			"Config comes from flags, then TOKENHOUND_* environment variables, then the user\n" +
			"file <user config dir>/tokenhound/config.yaml, then tokenhound.yaml at the scan\n" +
			"root (or --config, also spelled --project-config; paths in it resolve against\n" +
			"the scan root), then defaults.\n" +
			"A project fail_on is unioned on top of every layer including flags: it can only\n" +
			"add statuses or warning codes, or lower the minimum.\n\n" +
			"A baseline file (.tokenhound-baseline.json at the scan root, or the baseline\n" +
			"config path; see `tokenhound baseline`) marks each finding new_vs_baseline.\n" +
			"--new-only leaves baselined findings out of fail_on; without a baseline file\n" +
			"every finding counts and a baseline_missing warning is added. --ignore-file and\n" +
			"--baseline replace the ignore and baseline files (CI passes base branch copies).\n\n" +
			"Exit codes: 0 nothing matched fail_on (default: live keys; with CI=true also a\n" +
			"timeout warning), 1 something did, 2 usage, config or fatal error.",
		Args:        maxOnePath,
		Annotations: map[string]string{formatsAnnotation: reportFormats},
		RunE: func(cmd *cobra.Command, args []string) error {
			path := "."
			if len(args) == 1 {
				path = args[0]
			}
			return a.runScan(cmd, path)
		},
	}
	a.addScanFlags(cmd.Flags(), true)
	a.addNewOnlyFlag(cmd.Flags())
	a.addProjectFileFlags(cmd.Flags())
	a.addCardLabelFlag(cmd.Flags())
	return cmd
}

// addProjectFileFlags registers --ignore-file and --baseline, which scan, report and
// the bare command take: they replace the project ignore file and the baseline file
// (CI passes the base branch copies, so a pull request cannot silence its own leak).
func (a *app) addProjectFileFlags(f *pflag.FlagSet) {
	f.StringVar(&a.scan.ignoreFile, flagIgnoreFile, "", "use this ignore file instead of ignore_file or .tokenhound-ignore (must exist)")
	f.StringVar(&a.scan.baselineFile, flagBaseline, "", "use this baseline file instead of baseline or .tokenhound-baseline.json")
}

// addCardLabelFlag registers --card-label, which scan and report take.
func (a *app) addCardLabelFlag(f *pflag.FlagSet) {
	f.StringVar(&a.scan.cardLabel, flagCardLabel, "",
		"caption under the wordmark of --format card (printable ASCII, at most 40 characters)")
}

// addNewOnlyFlag registers --new-only, which only scan and the bare command take
// (they read the baseline; agents and baseline do not).
func (a *app) addNewOnlyFlag(f *pflag.FlagSet) {
	f.BoolVar(&a.scan.newOnly, flagNewOnly, false, "fail only on findings that are not in the baseline file")
}

// addScanFlags registers the flags that scan, agents and the bare command share, on f,
// bound to a.scan. repoFlags adds the ones that read a git repository (--history,
// --since, --staged, --include-ignored), which `agents` does not take.
func (a *app) addScanFlags(f *pflag.FlagSet, repoFlags bool) {
	f.StringVarP(&a.scan.output, outputFlag, "o", "", "write to this file, or with several formats to this directory")
	f.StringVar(&a.scan.failOnStatus, flagFailOnStatus, "", "fail on these statuses, comma separated (live, dead, unknown, rate-limited, not-verified)")
	f.StringVar(&a.scan.failOnWarnings, flagFailOnWarnings, "", "fail on these warning codes, comma separated (for example timeout)")
	f.StringVar(&a.scan.failOnMinDollars, flagFailOnMinDollars, "", "fail only on findings with at least this many dollars at risk per day")
	f.BoolVar(&a.scan.all, "all", false, "show every finding row (the terminal summary shows 20)")
	a.addScanShapeFlags(f, repoFlags)
}

// addScanShapeFlags registers the flags that decide what a scan reads and keeps
// (--include-test-keys, --timeout and, with repoFlags, --history, --since, --staged
// and --include-ignored), bound to a.scan. `fix` takes only these: it re-runs a scan
// but writes no file and evaluates no fail_on.
func (a *app) addScanShapeFlags(f *pflag.FlagSet, repoFlags bool) {
	f.BoolVar(&a.scan.includeTestKeys, "include-test-keys", false, "keep findings from generated test keys unsuppressed")
	f.StringVar(&a.scan.timeout, flagTimeout, "", "stop the scan after this long (for example 90s) and return partial results")
	if !repoFlags {
		return
	}
	f.BoolVar(&a.scan.history, "history", false, "also scan the added lines of every commit of the repository")
	f.StringVar(&a.scan.since, "since", "", "limit history to commits after this commit, branch or tag (implies --history)")
	f.BoolVar(&a.scan.staged, "staged", false, "scan only the staged changes of the repository, not the working tree")
	f.BoolVar(&a.scan.prePush, flagPrePush, false, "scan only the commits being pushed (git pre-push lines on standard input)")
	f.BoolVar(&a.scan.includeIgnored, "include-ignored", false, "scan files .gitignore excludes too (walk the whole tree)")
}

// maxOnePath accepts zero or one positional path.
func maxOnePath(_ *cobra.Command, args []string) error {
	if len(args) > 1 {
		return usageErrorf("scan takes one path or -, got %d arguments", len(args))
	}
	return nil
}

func (a *app) runScan(cmd *cobra.Command, path string) error {
	if err := a.checkCardFlags(cmd); err != nil {
		return err
	}
	sources, err := a.scanSources(cmd, path)
	if errors.Is(err, errNothingPushed) {
		return nil // a push of deletions only, or nothing: nothing to scan
	}
	if err != nil {
		return err
	}
	opts := a.opts
	opts.Sources = sources
	return a.execute(cmd, opts, path, nil)
}

// scanSources builds the sources of a scan of path (a directory, a file or "-" for
// standard input) from the scan flags: the path itself, plus its history with
// --history or --since; with --staged the staged changes replace the path, and with
// --pre-push the pushed ranges are the only sources (errNothingPushed when there are
// none). It rejects the flag combinations that cannot apply to path.
func (a *app) scanSources(cmd *cobra.Command, path string) ([]tokenhound.Source, error) {
	history := a.scan.history || a.scan.since != ""
	if a.scan.prePush {
		if history || a.scan.staged || cmd.Flags().Changed("since") || path == stdinPath {
			return nil, usageErrorf("--pre-push reads the pushed ranges itself: drop --staged, --history, --since and -")
		}
		return a.prePushSources(path)
	}
	if path == stdinPath && (history || a.scan.staged) {
		return nil, usageErrorf("--history, --since and --staged read a git repository, not standard input")
	}
	if cmd.Flags().Changed("since") && a.scan.since == "" {
		return nil, usageErrorf("--since needs a commit, branch or tag")
	}
	src := tokenhound.Path(path)
	if path == stdinPath {
		src = tokenhound.Reader(stdinPath, a.deps.stdin)
	}
	var sources []tokenhound.Source
	if !a.scan.staged {
		sources = append(sources, src)
	}
	if history {
		sources = append(sources, tokenhound.History(path, tokenhound.HistoryOptions{Since: a.scan.since}))
	}
	if a.scan.staged {
		sources = append(sources, tokenhound.Staged(path))
	}
	return sources, nil
}

// execute runs one scan with opts and writes its Report. path names the scan in error
// messages: a path for `scan` and the bare command, "" for a machine-only scan.
// prepare, when set, runs after the scan and sets the text printed before the terminal
// summary.
func (a *app) execute(cmd *cobra.Command, opts tokenhound.Options, path string, prepare func(*tokenhound.Report) error) error {
	rep, err := a.scanOnly(cmd, opts, path)
	if err != nil {
		return err
	}
	if prepare != nil {
		if err := prepare(rep); err != nil {
			return err
		}
	}
	if err := a.writeReport(rep); err != nil {
		return err
	}
	if code := exitCode(rep, a.opts.FailOn); code != ExitOK {
		return &exitError{code: code}
	}
	return nil
}

// scanOnly runs one scan with opts through the public API (with the progress line on
// a TTY) and returns its Report. It writes nothing. Scan errors become fatal or usage
// errors whose text names path ("" for a machine-only scan) and never carries
// foreign error text.
func (a *app) scanOnly(cmd *cobra.Command, opts tokenhound.Options, path string) (*tokenhound.Report, error) {
	version, _, _ := a.deps.buildInfo()
	opts.IncludeIgnored = a.scan.includeIgnored
	opts.IncludeTestKeys = a.scan.includeTestKeys
	opts.Deterministic = a.flags.deterministic
	opts.ToolVersion = version
	a.log.Debug("scan started", slog.String("path", path), slog.Bool("include_test_keys", opts.IncludeTestKeys))
	rep, err := a.scanAPI(cmd, opts)
	if a.scan.prePush && isInvalidRef(err) {
		// A pushed remote commit this repository does not have (a force push over
		// commits never fetched): rerun once with each range as its local commit
		// minus refs/remotes/*.
		if fb := a.scan.prePushFallback; fb != nil {
			a.scan.prePushFallback = nil
			opts.Sources = fb
			rep, err = a.scanAPI(cmd, opts)
		}
		if isInvalidRef(err) {
			return nil, a.prePushRefError()
		}
	}
	switch {
	case errors.Is(err, tokenhound.ErrGitNotFound):
		return nil, &fatalError{msg: "git not found: install git or drop --history/--since/--staged/--pre-push"}
	case errors.Is(err, tokenhound.ErrNotGitRepo):
		return nil, &fatalError{msg: "not a git repository: " + filepath.ToSlash(path)}
	case errors.Is(err, tokenhound.ErrInvalidRef):
		return nil, usageErrorf("invalid --since ref %q: use a commit id, branch or tag that exists", a.scan.since)
	case errors.Is(err, tokenhound.ErrInvalidSource) && path == "":
		return nil, &fatalError{msg: "this machine's agent surfaces cannot be scanned (is the home directory set?)"}
	case errors.Is(err, tokenhound.ErrInvalidSource):
		return nil, usageErrorf("path %q cannot be scanned", path)
	case errors.Is(err, tokenhound.ErrRegistry):
		return nil, &fatalError{msg: "embedded registry failed to load"}
	case err != nil && path == "":
		return nil, &fatalError{msg: "scan of this machine's agent surfaces failed"}
	case err != nil || rep == nil:
		return nil, &fatalError{msg: "scan of " + strconv.Quote(path) + " failed"}
	}
	a.log.Debug("scan finished",
		slog.Int("findings", len(rep.Findings)),
		slog.Int("files_scanned", rep.Meta.FilesScanned),
		slog.Int("warnings", len(rep.Warnings)))
	return rep, nil
}

// scanAPI runs one scan with opts through the public API, with the progress line on
// a TTY, and returns its Report and the raw error.
func (a *app) scanAPI(cmd *cobra.Command, opts tokenhound.Options) (*tokenhound.Report, error) {
	if prog := a.newProgress(); prog != nil {
		rep, err := a.deps.scanProgress(cmd.Context(), opts, prog.update)
		prog.clear()
		return rep, err
	}
	return a.deps.scan(cmd.Context(), opts)
}

// writeReport routes each format (AD-10): one format goes to stdout, or to the -o
// file; several formats need -o <dir>, where each format is written under the file
// name the report registry gives it (report.Lookup) and terminal, which has none,
// goes to stdout. A card adds its alt text and an <img> snippet to stderr. When no
// terminal output reaches stdout, the terminal summary also goes to stderr unless
// --quiet.
// Under GITHUB_ACTIONS=true, when the terminal summary went to stdout, the gha
// workflow commands of the same Report follow it on stdout (also under --quiet).
func (a *app) writeReport(rep *tokenhound.Report) error {
	out := a.scan.output
	termOnStdout := false
	cardSrc := "" // the <img> src of a card written by this run
	var stdout bytes.Buffer
	switch {
	case out == "":
		if err := a.render(&stdout, a.format, rep, a.termOpts(a.stdout)); err != nil {
			return err
		}
		termOnStdout = a.format == formatTerminal
		if a.format == formatCard {
			info, _ := formatInfo(formatCard)
			cardSrc = info.File
		}
	case len(a.formats) == 1:
		if err := a.writeFile(out, a.format, rep, a.termOpts(nil)); err != nil {
			return err
		}
		if a.format == formatCard {
			cardSrc = out
		}
	default:
		if err := os.MkdirAll(out, 0o755); err != nil {
			return &fatalError{msg: "could not create directory " + strconv.Quote(out)}
		}
		for _, f := range a.formats {
			info, ok := formatInfo(f)
			if !ok {
				return &fatalError{msg: "could not render the " + f + " report"}
			}
			if info.File == "" {
				if err := a.render(&stdout, f, rep, a.termOpts(a.stdout)); err != nil {
					return err
				}
				termOnStdout = termOnStdout || f == formatTerminal
				continue
			}
			if err := a.writeFile(filepath.Join(out, info.File), f, rep, a.termOpts(nil)); err != nil {
				return err
			}
			if f == formatCard {
				cardSrc = info.File
			}
		}
	}
	if termOnStdout && a.githubActions() {
		if err := a.render(&stdout, formatGHA, rep, report.TerminalOptions{NewOnly: a.opts.FailOn.NewOnly}); err != nil {
			return err
		}
	}
	if err := writeOut(a.stdout, stdout.Bytes()); err != nil {
		return err
	}
	if cardSrc != "" {
		a.writeCardAlt(rep, cardSrc)
	}
	if !termOnStdout && !a.flags.quiet {
		var summary bytes.Buffer
		if err := a.render(&summary, formatTerminal, rep, a.termOpts(a.stderr)); err != nil {
			return err
		}
		_, _ = a.stderr.Write(summary.Bytes()) // stderr write errors cannot be reported
	}
	return nil
}

// render renders rep through report.Render into a buffer. The terminal format starts
// with a.preamble (the "Agents checked" table of `tokenhound agents`), except under
// --quiet.
func (a *app) render(buf *bytes.Buffer, format string, rep *tokenhound.Report, opts report.TerminalOptions) error {
	if format == formatTerminal && a.preamble != "" && !a.flags.quiet {
		buf.WriteString(a.preamble)
	}
	var err error
	if format == formatCard {
		err = report.RenderCard(buf, report.CardDataFrom(rep, a.scan.cardLabel))
	} else {
		err = report.RenderWith(buf, format, rep, opts)
	}
	if err != nil {
		return &fatalError{msg: "could not render the " + format + " report"}
	}
	return nil
}

// writeFile renders rep in format and writes it to path with mode 0600.
func (a *app) writeFile(path, format string, rep *tokenhound.Report, opts report.TerminalOptions) error {
	var buf bytes.Buffer
	if err := a.render(&buf, format, rep, opts); err != nil {
		return err
	}
	return writePrivate(path, buf.Bytes())
}

// writePrivate writes data to path with mode 0600.
func writePrivate(path string, data []byte) error {
	fail := &fatalError{msg: "could not write " + strconv.Quote(filepath.ToSlash(path))}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return fail
	}
	// An existing file keeps its mode on open; tighten it before writing the report.
	if err := f.Chmod(0o600); err != nil {
		_ = f.Close()
		return fail
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return fail
	}
	if err := f.Close(); err != nil {
		return fail
	}
	return nil
}
