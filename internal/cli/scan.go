package cli

import (
	"bytes"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"

	"github.com/spf13/cobra"

	tokenhound "github.com/aiagentpro/tokenhound"
	"github.com/aiagentpro/tokenhound/report"
)

// stdinPath is the scan argument that reads standard input.
const stdinPath = "-"

// scanFlags are the flags of `tokenhound scan`.
type scanFlags struct {
	includeTestKeys bool
	output          string
}

func (a *app) scanCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "scan [path|-]",
		Short: "Scan a directory, a file or standard input (-) for leaked AI keys",
		Long: "Scan a directory, a file or standard input (-) for leaked AI keys.\n\n" +
			"Exit codes: 0 nothing matched fail_on (default: live keys), 1 something did,\n" +
			"2 usage or fatal error.",
		Args:        maxOnePath,
		Annotations: map[string]string{formatsAnnotation: formatTerminal + "," + formatJSON},
		RunE: func(cmd *cobra.Command, args []string) error {
			path := "."
			if len(args) == 1 {
				path = args[0]
			}
			return a.runScan(cmd, path)
		},
	}
	f := cmd.Flags()
	f.BoolVar(&a.scan.includeTestKeys, "include-test-keys", false, "keep findings from generated test keys unsuppressed")
	f.StringVarP(&a.scan.output, outputFlag, "o", "", "write to this file, or with several formats to this directory")
	return cmd
}

// maxOnePath accepts zero or one positional path.
func maxOnePath(_ *cobra.Command, args []string) error {
	if len(args) > 1 {
		return usageErrorf("scan takes one path or -, got %d arguments", len(args))
	}
	return nil
}

func (a *app) runScan(cmd *cobra.Command, path string) error {
	src := tokenhound.Path(path)
	if path == stdinPath {
		src = tokenhound.Reader(stdinPath, a.deps.stdin)
	}
	version, _, _ := a.deps.buildInfo()
	opts := tokenhound.Options{
		Sources:         []tokenhound.Source{src},
		IncludeTestKeys: a.scan.includeTestKeys,
		Deterministic:   a.flags.deterministic,
		ToolVersion:     version,
	}
	a.log.Debug("scan started", slog.String("path", path), slog.Bool("include_test_keys", opts.IncludeTestKeys))
	rep, err := a.deps.scan(cmd.Context(), opts)
	switch {
	case errors.Is(err, tokenhound.ErrInvalidSource):
		return usageErrorf("path %q cannot be scanned", path)
	case errors.Is(err, tokenhound.ErrRegistry):
		return &fatalError{msg: "embedded registry failed to load"}
	case err != nil || rep == nil:
		return &fatalError{msg: "scan of " + strconv.Quote(path) + " failed"}
	}
	a.log.Debug("scan finished",
		slog.Int("findings", len(rep.Findings)),
		slog.Int("files_scanned", rep.Meta.FilesScanned),
		slog.Int("warnings", len(rep.Warnings)))

	if err := a.writeReport(rep); err != nil {
		return err
	}
	if code := exitCode(rep, defaultFailOn()); code != ExitOK {
		return &exitError{code: code}
	}
	return nil
}

// writeReport routes each format (AD-10): one format goes to stdout, or to the -o
// file; several formats need -o <dir>, where machine formats are written as
// tokenhound.<ext> and terminal goes to stdout. When no terminal output reaches
// stdout, the terminal summary also goes to stderr unless --quiet.
func (a *app) writeReport(rep *tokenhound.Report) error {
	out := a.scan.output
	termOnStdout := false
	var stdout bytes.Buffer
	switch {
	case out == "":
		if err := render(&stdout, a.format, rep); err != nil {
			return err
		}
		termOnStdout = a.format == formatTerminal
	case len(a.formats) == 1:
		if err := writeFile(out, a.format, rep); err != nil {
			return err
		}
	default:
		if err := os.MkdirAll(out, 0o755); err != nil {
			return &fatalError{msg: "could not create directory " + strconv.Quote(out)}
		}
		for _, f := range a.formats {
			if f == formatTerminal {
				if err := render(&stdout, f, rep); err != nil {
					return err
				}
				termOnStdout = true
				continue
			}
			if err := writeFile(filepath.Join(out, "tokenhound."+f), f, rep); err != nil {
				return err
			}
		}
	}
	if err := writeOut(a.stdout, stdout.Bytes()); err != nil {
		return err
	}
	if !termOnStdout && !a.flags.quiet {
		var summary bytes.Buffer
		if err := render(&summary, formatTerminal, rep); err != nil {
			return err
		}
		_, _ = a.stderr.Write(summary.Bytes()) // stderr write errors cannot be reported
	}
	return nil
}

// render renders rep through report.Render into a buffer.
func render(buf *bytes.Buffer, format string, rep *tokenhound.Report) error {
	if err := report.Render(buf, format, rep); err != nil {
		return &fatalError{msg: "could not render the " + format + " report"}
	}
	return nil
}

// writeFile renders rep in format and writes it to path with mode 0600.
func writeFile(path, format string, rep *tokenhound.Report) error {
	var buf bytes.Buffer
	if err := render(&buf, format, rep); err != nil {
		return err
	}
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
	if _, err := f.Write(buf.Bytes()); err != nil {
		_ = f.Close()
		return fail
	}
	if err := f.Close(); err != nil {
		return fail
	}
	return nil
}
