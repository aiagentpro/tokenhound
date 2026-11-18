package cli

import (
	"bytes"
	"cmp"
	"os"
	"path/filepath"
	"slices"
	"strconv"

	"github.com/spf13/cobra"

	tokenhound "github.com/aiagentpro/tokenhound/pkg/tokenhound"
)

// baselineVerb is the name of `tokenhound baseline`.
const baselineVerb = "baseline"

// baselineResult is the JSON shape of `tokenhound baseline --format json`.
type baselineResult struct {
	Path  string `json:"path"`
	Count int    `json:"count"`
}

func (a *app) baselineCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   baselineVerb + " [path|-]",
		Short: "Record today's findings in .tokenhound-baseline.json so CI fails only on new ones",
		Long: "Scan like `tokenhound scan` and write every unsuppressed finding to the baseline\n" +
			"file: the baseline config path, or .tokenhound-baseline.json at the scan root\n" +
			"(docs/schema/baseline.v1.json). The file lists each finding's id, provider,\n" +
			"detector and redacted form, sorted by id; it holds no status, locations or\n" +
			"timestamps, so an unchanged repository gives a byte-identical file. Commit it.\n\n" +
			"Keys are not verified (the file stores no status), the existing baseline is\n" +
			"never read, and fail_on is not applied. Then `tokenhound scan --new-only` fails\n" +
			"only on findings that are not in the baseline.\n\n" +
			"Exit codes: 0 written, 2 usage, config or fatal error.",
		Args:        maxOnePath,
		Annotations: map[string]string{formatsAnnotation: formatTerminal + "," + formatJSON},
		RunE: func(cmd *cobra.Command, args []string) error {
			path := "."
			if len(args) == 1 {
				path = args[0]
			}
			return a.runBaseline(cmd, path)
		},
	}
	a.addScanFlags(cmd.Flags(), true)
	return cmd
}

// runBaseline scans path with verification off and writes the baseline file.
func (a *app) runBaseline(cmd *cobra.Command, path string) error {
	if a.scan.output != "" {
		return &usageError{
			msg:  "baseline writes to the baseline config path; -o is not supported",
			form: cmd.CommandPath() + " [path|-] [--format json]",
		}
	}
	srcs, err := a.scanSources(cmd, path)
	if err != nil {
		return err
	}
	opts := a.opts
	opts.Sources = srcs
	// The file stores no status, so verification would spend provider calls for
	// nothing; the set of findings is the same either way.
	opts.Verify.Disabled = true
	opts.Baseline = nil
	rep, err := a.scanOnly(cmd, opts, path)
	if err != nil {
		return err
	}
	b := baselineOf(rep)
	var buf bytes.Buffer
	if err := writeJSON(&buf, b); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(a.baselinePath), 0o755); err != nil {
		return &fatalError{msg: "could not create directory " + strconv.Quote(filepath.ToSlash(filepath.Dir(a.baselinePath)))}
	}
	if err := writePrivate(a.baselinePath, buf.Bytes()); err != nil {
		return err
	}
	display := a.baselinePath
	if cwd, err := a.getwd(); err == nil {
		display = displayPath(cwd, a.baselinePath)
	} else {
		display = filepath.ToSlash(display)
	}
	if a.format == formatJSON {
		return writeJSON(a.stdout, baselineResult{Path: display, Count: len(b.Findings)})
	}
	return writeOut(a.stdout, []byte(asciiText("Wrote "+count(len(b.Findings), "finding", "findings")+" to "+display+"\n")))
}

// baselineOf is the baseline of rep: its unsuppressed findings, sorted by id, with
// only the id, provider, detector and redacted form of each.
func baselineOf(rep *tokenhound.Report) tokenhound.Baseline {
	b := tokenhound.Baseline{
		SchemaVersion:    tokenhound.BaselineSchemaVersion,
		ToolVersion:      rep.Meta.ToolVersion,
		RegistrySnapshot: rep.Meta.RegistrySnapshot,
		Findings:         []tokenhound.BaselineFinding{},
	}
	for _, f := range rep.Findings {
		if f.Suppressed {
			continue
		}
		b.Findings = append(b.Findings, tokenhound.BaselineFinding{ID: f.ID, Provider: f.Provider, Detector: f.Detector, Redacted: f.Redacted})
	}
	slices.SortFunc(b.Findings, func(x, y tokenhound.BaselineFinding) int { return cmp.Compare(x.ID, y.ID) })
	return b
}

// displayPath names file relative to cwd with forward slashes when it is inside cwd,
// else as its absolute slash path.
func displayPath(cwd, file string) string {
	if rel, err := filepath.Rel(cwd, file); err == nil && filepath.IsLocal(rel) {
		return filepath.ToSlash(rel)
	}
	return filepath.ToSlash(file)
}
