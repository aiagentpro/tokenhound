package cli

import (
	"strings"

	"github.com/spf13/cobra"

	"github.com/aiagentpro/tokenhound/pkg/report"
	tokenhound "github.com/aiagentpro/tokenhound/pkg/tokenhound"
)

// reportVerb is the name of `tokenhound report`.
const reportVerb = "report"

// reportForm is the correct form shown after a `report` usage error.
const reportForm = "tokenhound report [path|-] [--from <report.json>] [flags]"

// defaultReportFile is where `report` writes without --format and -o.
const defaultReportFile = "tokenhound.json"

func (a *app) reportCmd() *cobra.Command {
	var from string
	cmd := &cobra.Command{
		Use:   reportVerb + " [path|-] [--from <report.json>]",
		Short: "Render a saved Report, or a new scan, in any output format",
		Long: "Render a Report in one or more output formats. The Report comes from a saved JSON\n" +
			"Report (--from <file>, - for standard input; validated against\n" +
			"docs/schema/report.v1.json, no scan and no network call) or from a new scan of\n" +
			"path (default .) with the same flags as `tokenhound scan`.\n\n" +
			"Without --format the JSON Report is written to -o (default ./tokenhound.json) and\n" +
			"\"Wrote <file>\" is printed. One --format goes to stdout or to the -o file;\n" +
			"several need -o <dir>, where each is written under its file name and terminal\n" +
			"goes to stdout. When stdout carries no terminal output the summary goes to\n" +
			"stderr unless --quiet. Written files have mode 0600.\n\n" +
			"Formats and their -o <dir> file names:\n" + formatTable() + "\n" +
			"Exit codes: 0 nothing in the Report matched fail_on, 1 something did, 2 usage,\n" +
			"config, input or fatal error (an unreadable, invalid or newer --from report).",
		Args:        reportArgs(&from),
		Annotations: map[string]string{formatsAnnotation: reportFormats},
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.runReport(cmd, from, args)
		},
	}
	f := cmd.Flags()
	f.StringVar(&from, flagFrom, "", "render this saved JSON Report (- for standard input) instead of scanning")
	a.addScanFlags(f, true)
	a.addNewOnlyFlag(f)
	a.addProjectFileFlags(f)
	a.addCardLabelFlag(f)
	return cmd
}

// formatTable lists every registered format with where it goes under -o <dir>.
func formatTable() string {
	var b strings.Builder
	for _, name := range report.Formats() {
		info, _ := formatInfo(name)
		where := info.File
		if where == "" {
			where = "stdout"
		}
		b.WriteString("  " + name + strings.Repeat(" ", max(1, 10-len(name))) + where + "\n")
	}
	return b.String()
}

// reportArgs validates the arguments of report before any read or scan: at most one
// path, and no path with --from.
func reportArgs(from *string) cobra.PositionalArgs {
	return func(cmd *cobra.Command, args []string) error {
		changed := cmd.Flags().Changed(flagFrom)
		switch {
		case len(args) > 1:
			return formUsage(reportForm, "report takes one path or -, got %d arguments", len(args))
		case len(args) == 1 && changed:
			return formUsage(reportForm, "--from reads a saved report; drop the path argument")
		case changed && *from == "":
			return formUsage(reportForm, "--from needs a report file or -")
		}
		return nil
	}
}

// runReport reads the Report (--from) or scans path, writes it through writeReport
// and exits by fail_on.
func (a *app) runReport(cmd *cobra.Command, from string, args []string) error {
	if err := a.checkCardFlags(cmd); err != nil {
		return err
	}
	defaulted := !cmd.Flags().Changed("format")
	if defaulted && a.scan.output == "" {
		a.scan.output = defaultReportFile
	}
	var (
		rep *tokenhound.Report
		err error
	)
	if from != "" {
		a.fromSaved = true
		rep, err = a.readReport(from, reportForm)
	} else {
		path := "."
		if len(args) == 1 {
			path = args[0]
		}
		rep, err = a.rescan(cmd, path)
	}
	if err != nil {
		return err
	}
	if err := a.writeReport(rep); err != nil {
		return err
	}
	if defaulted {
		if err := writeOut(a.stdout, []byte(asciiText("Wrote "+a.scan.output+"\n"))); err != nil {
			return err
		}
	}
	if code := exitCode(rep, a.opts.FailOn); code != ExitOK {
		return &exitError{code: code}
	}
	return nil
}
