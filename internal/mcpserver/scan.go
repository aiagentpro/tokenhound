package mcpserver

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/aiagentpro/tokenhound/pkg/config"
	"github.com/aiagentpro/tokenhound/pkg/model"
	"github.com/aiagentpro/tokenhound/pkg/report"
	tokenhound "github.com/aiagentpro/tokenhound/pkg/tokenhound"
)

// rootsRequestID is the id of the roots input request of a scan call.
const rootsRequestID = "roots"

// ScanInput are the arguments of the scan tool.
type ScanInput struct {
	Path    string `json:"path,omitempty" jsonschema:"directory or file to scan; it must be inside a client root (or the server's working directory when the client declares no roots). A relative path resolves against the first root. Default: the first root."`
	Staged  bool   `json:"staged,omitempty" jsonschema:"also scan the staged changes of the git repository at path"`
	History bool   `json:"history,omitempty" jsonschema:"also scan the added lines of every commit of the git repository at path"`
	Since   string `json:"since,omitempty" jsonschema:"limit history to commits after this commit, branch or tag (implies history)"`
	Image   string `json:"image,omitempty" jsonschema:"container image to scan (not available in this version)"`
	Agents  bool   `json:"agents,omitempty" jsonschema:"also scan this machine's coding agent files and the agent files under path"`
	Verify  *bool  `json:"verify,omitempty" jsonschema:"false scans offline (no verification calls); true never overrides a server started with --no-verify"`
	NewOnly bool   `json:"new_only,omitempty" jsonschema:"list only findings that are not in the baseline file"`
}

// ScanResult is the structured result of scan.
type ScanResult struct {
	Headline            string        `json:"headline" jsonschema:"the summary sentence, as tokenhound scan --quiet prints it"`
	Grade               string        `json:"grade" jsonschema:"exposure grade A to F"`
	GradeReasons        []string      `json:"grade_reasons" jsonschema:"why the grade was given"`
	Live                int           `json:"live" jsonschema:"unsuppressed live keys"`
	Dead                int           `json:"dead" jsonschema:"unsuppressed dead keys"`
	Unverified          int           `json:"unverified" jsonschema:"unsuppressed keys not verified, unknown or rate-limited"`
	Suppressed          int           `json:"suppressed" jsonschema:"suppressed findings (ignore file, inline allow, test key)"`
	Baselined           int           `json:"baselined" jsonschema:"unsuppressed findings already in the baseline file"`
	DollarsAtRiskPerDay float64       `json:"dollars_at_risk_per_day" jsonschema:"summed dollars at risk per day of the live keys"`
	Partial             bool          `json:"partial" jsonschema:"true when the scan stopped at its timeout and results are incomplete"`
	Findings            []FindingRow  `json:"findings" jsonschema:"unsuppressed findings in report order, live first"`
	Warnings            []WarningInfo `json:"warnings" jsonschema:"non-fatal problems of the scan"`
}

// FindingRow is one finding of a scan result.
type FindingRow struct {
	ID            string  `json:"id" jsonschema:"finding id, th_ plus 16 hex characters; pass it to fix_plan"`
	Provider      string  `json:"provider" jsonschema:"provider id"`
	Status        string  `json:"status" jsonschema:"live, dead, unknown, rate-limited or not-verified"`
	Confidence    string  `json:"confidence" jsonschema:"high, medium or low"`
	Redacted      string  `json:"redacted" jsonschema:"redacted form of the key; the full key is never returned"`
	DollarsPerDay float64 `json:"dollars_per_day" jsonschema:"dollars at risk per day (potential dollars for an unverified key, 0 for a dead one)"`
	FirstLocation string  `json:"first_location" jsonschema:"path:line of the first place the key was seen"`
	NewVsBaseline *bool   `json:"new_vs_baseline,omitempty" jsonschema:"false when the finding is in the baseline file; absent without a baseline"`
}

// WarningInfo is one warning of a scan result.
type WarningInfo struct {
	Code       string `json:"code" jsonschema:"documented warning code, for example timeout"`
	Location   string `json:"location" jsonschema:"where the warning applies"`
	DetailCode string `json:"detail_code" jsonschema:"detail code"`
}

// scanArgs are the resolved arguments of a scan, kept to re-run it (refresh).
type scanArgs struct {
	path    string // absolute, symlinks resolved
	root    string // config root: path, or its parent directory for a file
	staged  bool
	history bool
	since   string
	agents  bool
	offline bool
	newOnly bool
}

func (s *server) scan(ctx context.Context, req *mcp.CallToolRequest, in ScanInput) (*mcp.CallToolResult, ScanResult, error) {
	if in.Image != "" {
		return nil, ScanResult{}, errImage
	}
	st := s.state(req.Session)
	if st.busy() {
		return nil, ScanResult{}, errScanInProgress
	}
	bases, ask, err := s.roots(req)
	if err != nil {
		return nil, ScanResult{}, err
	}
	if ask {
		//nolint:staticcheck // SA1019: roots are the path boundary (deprecated by SEP-2577, still in its window)
		return &mcp.CallToolResult{InputRequests: mcp.InputRequestMap{rootsRequestID: &mcp.ListRootsParams{}}}, ScanResult{}, nil
	}
	path, err := resolvePath(in.Path, bases)
	if err != nil {
		return nil, ScanResult{}, err
	}
	root := path
	if info, err := os.Stat(path); err == nil && !info.IsDir() {
		root = filepath.Dir(path)
	}
	// git history and the staged diff read the whole repository, so its top level
	// must be inside a root too.
	if in.History || in.Since != "" || in.Staged {
		if top, ok := gitTop(root); ok && !slices.ContainsFunc(bases, func(b string) bool { return within(b, top) }) {
			return nil, ScanResult{}, errPathOutsideRoots
		}
	}
	args := &scanArgs{
		path: path, root: root, staged: in.Staged, history: in.History || in.Since != "", since: in.Since,
		agents: in.Agents, offline: in.Verify != nil && !*in.Verify, newOnly: in.NewOnly,
	}
	rep, err := s.run(ctx, req, st, args)
	if err != nil {
		return nil, ScanResult{}, err
	}
	out, text := scanResult(rep, args.newOnly)
	return textResult(text), out, nil
}

// roots returns the allowed scan bases: the client's file roots when it declared the
// roots capability, else the server's working directory. ask is true when the roots
// must first be requested from the client (the SDK retries the call with them).
func (s *server) roots(req *mcp.CallToolRequest) (bases []string, ask bool, err error) {
	//nolint:staticcheck // SA1019: roots are the path boundary (deprecated by SEP-2577, still in its window)
	if caps := req.ClientCapabilities(); caps != nil && caps.RootsV2 != nil {
		resp, ok := req.Params.InputResponses[rootsRequestID]
		if !ok {
			return nil, true, nil
		}
		list, ok := resp.(*mcp.ListRootsResult) //nolint:staticcheck // SA1019: see above
		if !ok {
			return nil, false, errRootsUnavailable
		}
		for _, r := range list.Roots {
			if r == nil {
				continue
			}
			if p, ok := fileRoot(r.URI); ok {
				bases = append(bases, p)
			}
		}
		if len(bases) > 0 {
			return bases, false, nil
		}
	}
	cwd, err := s.cfg.Getwd()
	if err != nil {
		return nil, false, errInvalidPath
	}
	p, ok := canonical(cwd)
	if !ok {
		return nil, false, errInvalidPath
	}
	return []string{p}, false, nil
}

// fileRoot turns a file:// root URI into a canonical local directory.
func fileRoot(uri string) (string, bool) {
	u, err := url.Parse(uri)
	if err != nil || u.Scheme != "file" || (u.Host != "" && u.Host != "localhost") || u.Path == "" {
		return "", false
	}
	p := u.Path
	if runtime.GOOS == "windows" {
		// file:///C:/repo has the path /C:/repo.
		p = filepath.FromSlash(strings.TrimPrefix(p, "/"))
	}
	if !filepath.IsAbs(p) {
		return "", false
	}
	return canonical(p)
}

// canonical is the absolute path of p with symlinks resolved; false when p does not
// exist.
func canonical(p string) (string, bool) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", false
	}
	resolved, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", false
	}
	return filepath.Clean(resolved), true
}

// resolvePath resolves the scan path against the first base and checks it lies inside
// one of bases.
func resolvePath(p string, bases []string) (string, error) {
	if p == "" {
		return bases[0], nil
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(bases[0], p)
	}
	resolved, ok := canonical(p)
	if !ok {
		return "", errInvalidPath
	}
	for _, b := range bases {
		if within(b, resolved) {
			return resolved, nil
		}
	}
	return "", errPathOutsideRoots
}

// gitTop returns the nearest directory at or above dir that holds a .git entry
// (directory or file), the top level of its git work tree.
func gitTop(dir string) (string, bool) {
	for {
		if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
			return dir, true
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", false
		}
		dir = parent
	}
}

// within reports whether p is base or below it.
func within(base, p string) bool {
	rel, err := filepath.Rel(base, p)
	if err != nil || filepath.IsAbs(rel) {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// run runs one scan for st under the scan_in_progress guard and stores its Report.
// A cancelled scan stores nothing.
func (s *server) run(ctx context.Context, req *mcp.CallToolRequest, st *session, a *scanArgs) (*tokenhound.Report, error) {
	if !st.begin() {
		return nil, errScanInProgress
	}
	var rep *tokenhound.Report
	defer func() { st.end(rep, a) }()

	var verify, newOnly *bool
	if a.offline {
		verify = ptr(false)
	}
	if a.newOnly {
		newOnly = ptr(true)
	}
	opts, err := s.cfg.LoadOptions(a.root, verify, newOnly)
	if err != nil {
		s.logConfigError(err)
		return nil, errConfig
	}
	opts.Sources = []tokenhound.Source{tokenhound.Path(a.path)}
	if a.history {
		opts.Sources = append(opts.Sources, tokenhound.History(a.path, tokenhound.HistoryOptions{Since: a.since}))
	}
	if a.staged {
		opts.Sources = append(opts.Sources, tokenhound.Staged(a.path))
	}
	if a.agents {
		opts.Sources = append(opts.Sources, tokenhound.MachineSurfaces(), tokenhound.ProjectSurfaces(a.root))
	}
	opts.Deterministic = s.cfg.Deterministic
	opts.ToolVersion = s.cfg.ToolVersion

	s.log.Debug("mcp scan started", slog.Bool("history", a.history), slog.Bool("staged", a.staged), slog.Bool("agents", a.agents))
	res, err := s.cfg.Scan(ctx, opts)
	if err != nil {
		return nil, scanError(err)
	}
	stop := s.progress(ctx, req, res)
	got := res.Wait()
	stop()
	if ctx.Err() != nil {
		s.log.Debug("mcp scan cancelled")
		return nil, errCancelled
	}
	if got == nil {
		return nil, errScanFailed
	}
	rep = got
	s.log.Debug("mcp scan finished", slog.Int("findings", len(rep.Findings)),
		slog.Int("files_scanned", rep.Meta.FilesScanned), slog.Int("warnings", len(rep.Warnings)))
	return rep, nil
}

// logConfigError logs the issues of a configuration that cannot be loaded (each
// issue names a file, line and field, never a value).
func (s *server) logConfigError(err error) {
	var ce *config.Error
	if !errors.As(err, &ce) {
		s.log.Error("configuration cannot be resolved")
		return
	}
	for _, is := range ce.Issues {
		s.log.Error("configuration error", slog.String("issue", ascii(is.String())))
	}
}

// scanError maps a Scan start error to its fixed line.
func scanError(err error) error {
	switch {
	case errors.Is(err, tokenhound.ErrGitNotFound):
		return errGitNotFound
	case errors.Is(err, tokenhound.ErrNotGitRepo):
		return errNotGitRepo
	case errors.Is(err, tokenhound.ErrInvalidRef):
		return errInvalidRef
	case errors.Is(err, tokenhound.ErrInvalidSource):
		return errInvalidPath
	case errors.Is(err, tokenhound.ErrInvalidIgnoreRule), errors.Is(err, tokenhound.ErrInvalidBaseline):
		return errConfig
	}
	return errScanFailed
}

// progress sends progress notifications (counts only) while the scan runs, when the
// request carries a progress token, at most every ProgressInterval. The returned
// function stops them; no notification is sent after it returns.
func (s *server) progress(ctx context.Context, req *mcp.CallToolRequest, res *tokenhound.Results) func() {
	token := req.Params.GetProgressToken()
	if token == nil || req.Session == nil {
		return func() {}
	}
	stop, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		keys := 0
		events := res.Events()
		tick := time.NewTicker(s.cfg.ProgressInterval)
		defer tick.Stop()
		last := -1
		for {
			select {
			case <-stop:
				return
			case <-ctx.Done():
				return
			case ev, ok := <-events:
				if !ok {
					events = nil
					continue
				}
				if ev.Kind == model.EventFindingDetected {
					keys++
				}
			case <-tick.C:
				files, commits := res.Progress()
				total := files + commits + keys
				if total == last {
					continue
				}
				last = total
				_ = req.Session.NotifyProgress(ctx, &mcp.ProgressNotificationParams{
					ProgressToken: token,
					Progress:      float64(total),
					Message:       progressMessage(files, commits, keys),
				}) // a lost progress notification is not an error
			}
		}
	}()
	return func() {
		close(stop)
		<-stopped
	}
}

// progressMessage is "N files, M commits, K keys found so far".
func progressMessage(files, commits, keys int) string {
	return plural(files, "file", "files") + ", " + plural(commits, "commit", "commits") + ", " +
		plural(keys, "key", "keys") + " found so far"
}

// scanResult builds the structured result and the text block of a Report. With
// newOnly the findings list leaves out baselined findings; the headline and counts
// stay those of the whole Report.
func scanResult(rep *tokenhound.Report, newOnly bool) (ScanResult, string) {
	out := ScanResult{
		Headline:     headline(rep),
		Grade:        ascii(string(rep.Grade)),
		GradeReasons: []string{},
		Findings:     []FindingRow{},
		Warnings:     []WarningInfo{},
	}
	for _, r := range rep.GradeReasons {
		out.GradeReasons = append(out.GradeReasons, ascii(r))
	}
	var liveCents int64
	for _, f := range rep.Findings {
		if f.Suppressed {
			out.Suppressed++
			continue
		}
		if f.NewVsBaseline != nil && !*f.NewVsBaseline {
			out.Baselined++
		}
		switch f.Status.Class() {
		case tokenhound.ClassLive:
			out.Live++
			liveCents += cents(f.DollarsAtRiskPerDay)
		case tokenhound.ClassDead:
			out.Dead++
		default:
			out.Unverified++
		}
	}
	out.DollarsAtRiskPerDay = float64(liveCents) / 100
	for _, w := range rep.Warnings {
		if w.Code == tokenhound.CodeTimeout {
			out.Partial = true
		}
		out.Warnings = append(out.Warnings, WarningInfo{Code: ascii(w.Code), Location: ascii(w.Location), DetailCode: ascii(w.DetailCode)})
	}

	lines := []string{out.Headline}
	for _, f := range rep.Findings {
		if f.Suppressed || (newOnly && f.NewVsBaseline != nil && !*f.NewVsBaseline) {
			continue
		}
		row := FindingRow{
			ID:            ascii(f.ID),
			Provider:      ascii(f.Provider),
			Status:        ascii(string(f.Status)),
			Confidence:    ascii(string(f.Confidence)),
			Redacted:      ascii(f.Redacted),
			DollarsPerDay: float64(findingCents(f)) / 100,
			FirstLocation: firstLocation(f),
		}
		if f.NewVsBaseline != nil {
			row.NewVsBaseline = ptr(*f.NewVsBaseline)
		}
		out.Findings = append(out.Findings, row)
		lines = append(lines, strconv.Itoa(len(out.Findings))+". "+statusWord(f.Status)+" "+providerName(rep, f.Provider)+" "+
			row.Redacted+", "+dollarsText(f)+" a day, "+row.FirstLocation+", id "+row.ID)
	}
	if len(out.Findings) > 0 {
		lines = append(lines, "Next: call fix_plan with an id for the steps to contain a key.")
	}
	return out, strings.Join(lines, "\n")
}

// headline is the terminal headline (`tokenhound scan --quiet`) without its newline.
func headline(rep *tokenhound.Report) string {
	var buf bytes.Buffer
	if err := report.RenderWith(&buf, report.FormatTerminal, rep, report.TerminalOptions{Quiet: true}); err != nil {
		return ""
	}
	return ascii(strings.TrimRight(buf.String(), "\n"))
}

// statusWords are the terminal summary's status words.
var statusWords = map[tokenhound.Status]string{
	tokenhound.StatusLive:        "LIVE",
	tokenhound.StatusDead:        "DEAD",
	tokenhound.StatusUnknown:     "UNKNOWN",
	tokenhound.StatusRateLimited: "RATE-LTD",
	tokenhound.StatusNotVerified: "UNVER",
}

func statusWord(s tokenhound.Status) string {
	if w, ok := statusWords[s]; ok {
		return w
	}
	return strings.ToUpper(ascii(string(s)))
}

func providerName(rep *tokenhound.Report, id string) string {
	if p, ok := rep.Providers[id]; ok && p.Name != "" {
		return ascii(p.Name)
	}
	return ascii(id)
}

// firstLocation is "path:line" of the first location ("stdin" for standard input),
// plus " +N more".
func firstLocation(f tokenhound.Finding) string {
	if len(f.Locations) == 0 {
		return "-"
	}
	s := locationText(f.Locations[0])
	if n := len(f.Locations) - 1; n > 0 {
		s += " +" + thousands(int64(n)) + " more"
	}
	return s
}

// locationText is "path:line" of l, ASCII only.
func locationText(l tokenhound.Location) string {
	s := ascii(l.Path)
	if l.Kind == tokenhound.LocationStdin && l.Path == "-" {
		s = "stdin"
	}
	if l.Line > 0 {
		s += ":" + strconv.Itoa(l.Line)
	}
	return s
}

// findingCents is the dollars per day of f in cents: the dollars at risk of a live
// key, 0 for a dead key, the potential dollars of an unverified key.
func findingCents(f tokenhound.Finding) int64 {
	switch f.Status.Class() {
	case tokenhound.ClassLive:
		return cents(f.DollarsAtRiskPerDay)
	case tokenhound.ClassDead:
		return 0
	}
	return cents(f.PotentialDollarsAtRiskPerDay)
}

// dollarsText is "$2,880" for a live or dead key and "potential $95" for an
// unverified key with a potential figure.
func dollarsText(f tokenhound.Finding) string {
	c := usd(findingCents(f))
	if f.Status.Class() == tokenhound.ClassUnverified && f.PotentialDollarsAtRiskPerDay != nil {
		return "potential " + c
	}
	return c
}

func cents(u *tokenhound.USD) int64 {
	if u == nil || math.IsNaN(float64(*u)) || math.IsInf(float64(*u), 0) || *u < 0 {
		return 0
	}
	return int64(math.Round(float64(*u) * 100))
}

// usd formats cents as $3,100 or, with cents, $3,100.50.
func usd(c int64) string {
	s := "$" + thousands(c/100)
	if f := c % 100; f != 0 {
		if f < 10 {
			s += ".0" + strconv.FormatInt(f, 10)
		} else {
			s += "." + strconv.FormatInt(f, 10)
		}
	}
	return s
}

// thousands is n with comma separators.
func thousands(n int64) string {
	digits := strconv.FormatInt(n, 10)
	neg := strings.HasPrefix(digits, "-")
	digits = strings.TrimPrefix(digits, "-")
	var b strings.Builder
	for i, d := range digits {
		if i > 0 && (len(digits)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(d)
	}
	if neg {
		return "-" + b.String()
	}
	return b.String()
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return thousands(int64(n)) + " " + many
}
