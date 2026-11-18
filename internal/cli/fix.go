package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"sync"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/spf13/cobra"

	"github.com/aiagentpro/tokenhound/docs/schema"
	"github.com/aiagentpro/tokenhound/internal/yamlschema"
	"github.com/aiagentpro/tokenhound/pkg/report"
	tokenhound "github.com/aiagentpro/tokenhound/pkg/tokenhound"
)

// fixForm is the correct form shown after a `fix` usage error.
const fixForm = "tokenhound fix <id> [path|-] [--from <report.json>] [flags]"

// maxReportBytes caps a --from report read.
const maxReportBytes = 64 << 20

// findingID is the shape of a finding id: th_ plus 16 lowercase hex digits.
var findingID = regexp.MustCompile(`^th_[0-9a-f]{16}$`)

// fixFlags are the flags of `tokenhound fix` beyond the scan-shaping ones.
type fixFlags struct {
	from string
	open bool
}

// fixUsage is a `fix` usage error with the fix correct form.
func fixUsage(format string, args ...any) error {
	return formUsage(fixForm, format, args...)
}

// formUsage is a usage error shown with the correct form form.
func formUsage(form, format string, args ...any) error {
	return &usageError{msg: fmt.Sprintf(format, args...), form: form}
}

func (a *app) fixCmd() *cobra.Command {
	var ff fixFlags
	cmd := &cobra.Command{
		Use:   "fix <id> [path|-]",
		Short: "Print the fix plan of one finding, or open its revoke page",
		Long: "Print the ordered fix plan of one finding: revoke, replace, purge from history,\n" +
			"check usage and ScopeKeeper, with commands on their own lines to paste.\n\n" +
			"The finding comes from a saved JSON Report (--from <file>, - for standard input;\n" +
			"no scan and no network call) or from a new scan of path (default .) with the\n" +
			"same scan flags as `tokenhound scan`; that scan writes nothing to disk.\n\n" +
			"TokenHound never revokes a key and never contacts a revoke page. --open only\n" +
			"opens the revoke page in your browser; you revoke the key there.\n\n" +
			"Exit codes: 0 the plan was printed, 2 usage or input error (bad id, id not in\n" +
			"the report, unreadable, invalid or newer --from report).",
		Args:        a.fixArgs(&ff),
		Annotations: map[string]string{formatsAnnotation: formatTerminal + "," + formatJSON},
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.runFix(cmd, ff, args)
		},
	}
	f := cmd.Flags()
	f.StringVar(&ff.from, flagFrom, "", "read the finding from this saved JSON Report (- for standard input) instead of scanning")
	f.BoolVar(&ff.open, "open", false, "also open the revoke page in the browser (TokenHound never revokes)")
	a.addScanShapeFlags(f, true)
	return cmd
}

// fixArgs validates the arguments of fix before any read or scan: one id of the right
// shape, at most one path, and no path with --from.
func (a *app) fixArgs(ff *fixFlags) cobra.PositionalArgs {
	return func(cmd *cobra.Command, args []string) error {
		switch {
		case len(args) == 0:
			return fixUsage("fix needs a finding id")
		case len(args) > 2:
			return fixUsage("fix takes an id and at most one path or -, got %d arguments", len(args))
		case !findingID.MatchString(args[0]):
			return fixUsage("invalid finding id %q: ids are th_ followed by 16 lowercase hex digits", args[0])
		case len(args) == 2 && cmd.Flags().Changed(flagFrom):
			return fixUsage("--from reads a saved report; drop the path argument")
		case cmd.Flags().Changed(flagFrom) && ff.from == "":
			return fixUsage("--from needs a report file or -")
		}
		return nil
	}
}

func (a *app) runFix(cmd *cobra.Command, ff fixFlags, args []string) error {
	id := args[0]
	var (
		rep *tokenhound.Report
		err error
	)
	if ff.from != "" {
		rep, err = a.readReport(ff.from, fixForm)
	} else {
		path := "."
		if len(args) == 2 {
			path = args[1]
		}
		rep, err = a.rescan(cmd, path)
	}
	if err != nil {
		return err
	}
	f, ok := findFinding(rep, id)
	if !ok {
		return fixUsage("No finding %s in this report. Run tokenhound scan to list findings.", id)
	}
	plan := tokenhound.FixPlan(f)
	var buf bytes.Buffer
	if err := report.RenderFix(&buf, a.format, rep, f, plan, a.termOpts(a.stdout)); err != nil {
		return &fatalError{msg: "could not render the fix plan"}
	}
	if err := writeOut(a.stdout, buf.Bytes()); err != nil {
		return err
	}
	a.forgetSessionFinding(id)
	if ff.open {
		a.openRevoke(plan)
	}
	return nil
}

// rescan scans path with the scan flags through the public API and writes nothing.
func (a *app) rescan(cmd *cobra.Command, path string) (*tokenhound.Report, error) {
	sources, err := a.scanSources(cmd, path)
	if err != nil {
		return nil, err
	}
	opts := a.opts
	opts.Sources = sources
	return a.scanOnly(cmd, opts, path)
}

// findFinding returns the finding of r with id.
func findFinding(r *tokenhound.Report, id string) (tokenhound.Finding, bool) {
	for _, f := range r.Findings {
		if f.ID == id {
			return f, true
		}
	}
	return tokenhound.Finding{}, false
}

// openRevoke opens the URL of the revoke step in the browser through deps.openURL.
// The result line goes to stdout under the terminal format and to stderr otherwise;
// warnings always go to stderr. It never fails the run.
func (a *app) openRevoke(plan tokenhound.FixPlanResult) {
	u, ok := revokeURL(plan)
	if !ok {
		writeLine(a.stderr, "Warning: no revoke page to open for this finding")
		return
	}
	if a.deps.openURL == nil || a.deps.openURL(u) != nil {
		writeLine(a.stderr, "Warning: could not open a browser; open "+u+" yourself")
		return
	}
	if a.format == formatTerminal {
		_ = writeOut(a.stdout, []byte("\nOpened "+u+" in your browser\n")) // the plan is already out
		return
	}
	writeLine(a.stderr, "Opened "+u+" in your browser")
}

// revokeURL returns the URL of the plan's revoke step when it is safe to hand to the
// OS opener: https, a host without userinfo, printable ASCII without spaces or
// quotes.
func revokeURL(plan tokenhound.FixPlanResult) (string, bool) {
	for _, s := range plan.Steps {
		if s.Kind != tokenhound.FixRevoke || s.URL == "" {
			continue
		}
		return s.URL, safeOpenURL(s.URL)
	}
	return "", false
}

func safeOpenURL(raw string) bool {
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if c <= 0x20 || c >= 0x7f || c == '"' || c == '\'' || c == '`' {
			return false
		}
	}
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "https" && u.User == nil && u.Host != "" && u.Hostname() != ""
}

// compiledReportSchema compiles the embedded report schema once per process.
var compiledReportSchema = sync.OnceValues(func() (*jsonschema.Schema, error) {
	return yamlschema.Compile(schema.ReportV1ID, schema.ReportV1)
})

// errTooLarge is a --from report over maxReportBytes.
var errTooLarge = errors.New("report too large")

// readReport reads and checks a saved Report: readable within maxReportBytes (- is
// standard input), JSON whose meta.schema_version is an integer no newer than this
// binary's, valid against report.v1.json, then decoded. Error messages carry only the
// name the user gave, never file content or foreign error text (AD-3). Usage errors
// show form, the correct form of the calling verb.
func (a *app) readReport(name, form string) (*tokenhound.Report, error) {
	q := strconv.Quote(name)
	data, err := a.readBoundedReport(name)
	if errors.Is(err, errTooLarge) {
		return nil, formUsage(form, "%s is not a valid TokenHound report (docs/schema/report.v1.json)", q)
	}
	if err != nil {
		return nil, formUsage(form, "cannot read report file %s", q)
	}
	invalid := formUsage(form, "%s is not a valid TokenHound report (docs/schema/report.v1.json)", q)

	var head struct {
		Meta struct {
			SchemaVersion json.Number `json:"schema_version"`
		} `json:"meta"`
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if err := dec.Decode(&head); err != nil {
		return nil, invalid
	}
	v, err := strconv.ParseInt(head.Meta.SchemaVersion.String(), 10, 64)
	if err != nil {
		return nil, invalid
	}
	if v > tokenhound.SchemaVersion {
		return nil, formUsage(form, "%s is report schema_version %d; this tokenhound reads version %d. Upgrade tokenhound.", q, v, tokenhound.SchemaVersion)
	}

	sch, err := compiledReportSchema()
	if err != nil {
		return nil, &fatalError{msg: "embedded report schema failed to load"}
	}
	inst, err := jsonschema.UnmarshalJSON(bytes.NewReader(data))
	if err != nil {
		return nil, invalid
	}
	if err := sch.Validate(inst); err != nil {
		return nil, invalid
	}
	var rep tokenhound.Report
	if err := json.Unmarshal(data, &rep); err != nil {
		return nil, invalid
	}
	return &rep, nil
}

// readBoundedReport reads name (- is deps.stdin), at most maxReportBytes.
func (a *app) readBoundedReport(name string) ([]byte, error) {
	var r io.Reader
	if name == stdinPath {
		if a.deps.stdin == nil {
			return nil, os.ErrNotExist
		}
		r = a.deps.stdin
	} else {
		f, err := os.Open(name)
		if err != nil {
			return nil, err
		}
		defer func() { _ = f.Close() }()
		r = f
	}
	data, err := io.ReadAll(io.LimitReader(r, maxReportBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxReportBytes {
		return nil, errTooLarge
	}
	return data, nil
}
