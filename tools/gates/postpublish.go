package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// RetryWindow is how long after publishing a pending row is retried (daily); after it,
// a row still pending is a failure.
const RetryWindow = 7 * 24 * time.Hour

// IssueTitlePrefix starts the title of the release-blocker issue of one version.
const IssueTitlePrefix = "Post-publish install check: v"

// stateOpen and stateClose wrap the machine-readable state in the issue body.
const (
	stateOpen  = "<!-- tokenhound-post-publish-state "
	stateClose = " -->"
)

var (
	versionRE = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.]+)?$`)
	statusRE  = regexp.MustCompile(`^(pass|fail|pending)$`)
	wordRE    = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)
)

// LegState is the outcome of one leg.
type LegState struct {
	Status string `json:"status"`
	Step   string `json:"step,omitempty"`
	Reason string `json:"reason,omitempty"`
}

// State is kept in the release-blocker issue body between scheduled retries.
type State struct {
	Version     string              `json:"version"`
	PublishedAt string              `json:"published_at"`
	Final       bool                `json:"final,omitempty"`
	Legs        map[string]LegState `json:"legs"`
}

// LegResult is what scripts/post-publish-install.sh writes (through `gates result`)
// for one leg.
type LegResult struct {
	Leg     string `json:"leg"`
	Channel string `json:"channel"`
	Method  string `json:"method"`
	OS      string `json:"os"`
	Arch    string `json:"arch"`
	Version string `json:"version"`
	// Attempt is the workflow run attempt that wrote the result (GITHUB_RUN_ATTEMPT).
	// A re-run of failed jobs keeps the earlier attempts' artifacts, so the report
	// takes each leg's result from its highest attempt (issue #72).
	Attempt int `json:"attempt,omitempty"`
	LegState
}

// ParseState reads the state from an issue body; a body without one gives nil.
func ParseState(body string) *State {
	i := strings.Index(body, stateOpen)
	if i < 0 {
		return nil
	}
	rest := body[i+len(stateOpen):]
	j := strings.Index(rest, stateClose)
	if j < 0 {
		return nil
	}
	var s State
	if json.Unmarshal([]byte(rest[:j]), &s) != nil {
		return nil
	}
	return &s
}

func readState(path string) *State {
	if path == "" {
		return nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	return ParseState(string(data))
}

// clean keeps a reason or step printable in a table cell and an HTML comment.
func clean(s string) string {
	s = strings.NewReplacer("|", "/", "\n", " ", "\r", " ", "-->", "->", "`", "'").Replace(s)
	if len(s) > 300 {
		s = s[:300]
	}
	return strings.TrimSpace(s)
}

func parseTime(name, v string) (time.Time, string) {
	t, err := time.Parse(time.RFC3339, v)
	if err != nil {
		return time.Time{}, fmt.Sprintf("%s %q is not an RFC 3339 time", name, v)
	}
	return t, ""
}

func nowOr(v string) (time.Time, string) {
	if v == "" {
		return time.Now().UTC(), ""
	}
	return parseTime("-now", v)
}

// cmdIssues lists the versions to check from `gh issue list --json number,title,body`
// output: every open "Post-publish install check: vX.Y.Z" issue, or with -version that
// one version (with its issue if there is one). It prints "<version> <number>" lines
// in version order ("-" for no issue) and writes each issue body to
// <bodies>/<version>.md (empty without an issue).
func cmdIssues(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("gates issues", flag.ContinueOnError)
	fs.SetOutput(stderr)
	issues := fs.String("issues", "", "gh issue list --json number,title,body output")
	version := fs.String("version", "", "only this version (listed even without an issue)")
	bodies := fs.String("bodies", "", "directory for <version>.md issue bodies")
	if fs.Parse(args) != nil || fs.NArg() != 0 || *issues == "" || *bodies == "" || (*version != "" && !versionRE.MatchString(*version)) {
		_, _ = fmt.Fprintln(stderr, "usage: gates issues -issues <file> -bodies <dir> [-version X.Y.Z]")
		return 2
	}
	data, err := os.ReadFile(*issues)
	var list []struct {
		Number int    `json:"number"`
		Title  string `json:"title"`
		Body   string `json:"body"`
	}
	if err != nil || json.Unmarshal(data, &list) != nil {
		_, _ = fmt.Fprintf(stderr, "gates issues: %s is not gh issue list JSON\n", *issues)
		return 2
	}
	type entry struct{ number, body string }
	found := map[string]entry{}
	for _, is := range list {
		v, ok := strings.CutPrefix(is.Title, IssueTitlePrefix)
		if !ok || !versionRE.MatchString(v) || (*version != "" && v != *version) {
			continue
		}
		if _, dup := found[v]; !dup {
			found[v] = entry{strconv.Itoa(is.Number), is.Body}
		}
	}
	if *version != "" {
		if _, ok := found[*version]; !ok {
			found[*version] = entry{"-", ""}
		}
	}
	versions := make([]string, 0, len(found))
	for v := range found {
		versions = append(versions, v)
	}
	sort.Slice(versions, func(i, j int) bool { return semverLess(versions[i], versions[j]) })
	if err := os.MkdirAll(*bodies, 0o755); err != nil {
		_, _ = fmt.Fprintf(stderr, "gates issues: cannot create %s\n", *bodies)
		return 2
	}
	for _, v := range versions {
		if err := os.WriteFile(filepath.Join(*bodies, v+".md"), []byte(found[v].body), 0o644); err != nil {
			_, _ = fmt.Fprintf(stderr, "gates issues: cannot write the body of %s\n", v)
			return 2
		}
		_, _ = fmt.Fprintf(stdout, "%s %s\n", v, found[v].number)
	}
	return 0
}

// semverLess compares X.Y.Z numerically; a pre-release sorts before its release.
func semverLess(a, b string) bool {
	pa, pb := semverParts(a), semverParts(b)
	for i := range 3 {
		if pa[i] != pb[i] {
			return pa[i] < pb[i]
		}
	}
	return strings.Contains(a, "-") && !strings.Contains(b, "-")
}

func semverParts(v string) [3]int {
	v, _, _ = strings.Cut(v, "-")
	var out [3]int
	for i, p := range strings.SplitN(v, ".", 3) {
		out[i], _ = strconv.Atoi(p)
	}
	return out
}

// ReportEntry is one version the report job judges.
type ReportEntry struct {
	Version     string `json:"version"`
	PublishedAt string `json:"published_at"`
	Issue       string `json:"issue"`
	Force       bool   `json:"force"`
}

// Plan returns the legs of one version to run now, whether its retry window is over,
// and whether an earlier run already wrote its final state (nothing left to do).
// Legs that passed in an earlier run are left out. force (a manual run) ignores the
// window and the final state.
func Plan(legs []Leg, st *State, version string, pub, now time.Time, force bool) (include []Leg, final, done bool) {
	if st != nil && st.Version != version {
		st = nil
	}
	final = !force && (now.Sub(pub) > RetryWindow || (st != nil && st.Final))
	done = !force && st != nil && st.Final
	include = []Leg{}
	if final {
		return include, final, done
	}
	for _, l := range legs {
		if st != nil && st.Legs[l.ID].Status == StatusPass {
			continue
		}
		l.Version = version
		include = append(include, l)
	}
	return include, final, done
}

// cmdPlan plans one version: it prints legs=, final= and done= and, with
// -matrix-file and -reports-file, appends its legs (each carrying the version) and,
// unless done, its report entry to those JSON files, so one run can plan every open
// version (gates plan-outputs prints the totals).
func cmdPlan(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("gates plan", flag.ContinueOnError)
	fs.SetOutput(stderr)
	root := fs.String("root", ".", "repository root (the release tag checkout)")
	version := fs.String("version", "", "released version X.Y.Z")
	published := fs.String("published-at", "", "release publish time (RFC 3339)")
	statePath := fs.String("state", "", "issue body holding the state of earlier runs")
	issue := fs.String("issue", "", "number of the version's release-blocker issue")
	force := fs.Bool("force", false, "manual run: ignore the 7-day window and a final state")
	matrixFile := fs.String("matrix-file", "", "append the legs to this {\"include\": [...]} file")
	reportsFile := fs.String("reports-file", "", "append the report entry to this {\"include\": [...]} file")
	nowFlag := fs.String("now", "", "current time (RFC 3339; tests)")
	if fs.Parse(args) != nil || fs.NArg() != 0 || !versionRE.MatchString(*version) {
		_, _ = fmt.Fprintln(stderr, "usage: gates plan -version X.Y.Z -published-at <time> [-root .] [-state <file>] [-issue N] [-force] [-matrix-file F -reports-file F] [-now <time>]")
		return 2
	}
	pub, msg := parseTime("-published-at", *published)
	now, msg2 := nowOr(*nowFlag)
	legs, msg3 := loadLegs(*root)
	for _, m := range []string{msg, msg2, msg3} {
		if m != "" {
			_, _ = fmt.Fprintln(stderr, "gates plan: "+m)
			return 2
		}
	}
	include, final, done := Plan(legs, readState(*statePath), *version, pub, now, *force)
	if *matrixFile != "" || *reportsFile != "" {
		if *matrixFile == "" || *reportsFile == "" {
			_, _ = fmt.Fprintln(stderr, "gates plan: -matrix-file and -reports-file go together")
			return 2
		}
		var m struct {
			Include []Leg `json:"include"`
		}
		var r struct {
			Include []ReportEntry `json:"include"`
		}
		if !readOptionalJSON(*matrixFile, &m) || !readOptionalJSON(*reportsFile, &r) {
			_, _ = fmt.Fprintln(stderr, "gates plan: the matrix or reports file is not valid JSON")
			return 2
		}
		m.Include = append(m.Include, include...)
		if !done {
			n := *issue
			if n == "-" {
				n = ""
			}
			r.Include = append(r.Include, ReportEntry{Version: *version, PublishedAt: pub.UTC().Format(time.RFC3339), Issue: n, Force: *force})
		}
		if writeJSON(*matrixFile, m) != nil || writeJSON(*reportsFile, r) != nil {
			_, _ = fmt.Fprintln(stderr, "gates plan: cannot write the matrix or reports file")
			return 2
		}
	}
	_, _ = fmt.Fprintf(stdout, "version=%s\nlegs=%d\nfinal=%t\ndone=%t\n", *version, len(include), final, done)
	return 0
}

func readOptionalJSON(path string, v any) bool {
	data, err := os.ReadFile(path)
	if err != nil {
		return os.IsNotExist(err)
	}
	return json.Unmarshal(data, v) == nil
}

// cmdPlanOutputs prints the plan of every version for GITHUB_OUTPUT: matrix= (all
// legs; {"include":[]} when none), legs= and reports=.
func cmdPlanOutputs(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("gates plan-outputs", flag.ContinueOnError)
	fs.SetOutput(stderr)
	matrixFile := fs.String("matrix-file", "", "matrix file of gates plan")
	reportsFile := fs.String("reports-file", "", "reports file of gates plan")
	if fs.Parse(args) != nil || fs.NArg() != 0 || *matrixFile == "" || *reportsFile == "" {
		_, _ = fmt.Fprintln(stderr, "usage: gates plan-outputs -matrix-file F -reports-file F")
		return 2
	}
	m := struct {
		Include []Leg `json:"include"`
	}{Include: []Leg{}}
	r := struct {
		Include []ReportEntry `json:"include"`
	}{Include: []ReportEntry{}}
	if !readOptionalJSON(*matrixFile, &m) || !readOptionalJSON(*reportsFile, &r) {
		_, _ = fmt.Fprintln(stderr, "gates plan-outputs: the matrix or reports file is not valid JSON")
		return 2
	}
	mj, _ := json.Marshal(m)
	rj, _ := json.Marshal(r)
	_, _ = fmt.Fprintf(stdout, "matrix=%s\nlegs=%d\nreports=%s\nversions=%d\n", mj, len(m.Include), rj, len(r.Include))
	return 0
}

// cmdResult writes the result file of one leg.
func cmdResult(args []string, _, stderr io.Writer) int {
	fs := flag.NewFlagSet("gates result", flag.ContinueOnError)
	fs.SetOutput(stderr)
	out := fs.String("o", "", "result file")
	var r LegResult
	fs.StringVar(&r.Channel, "channel", "", "channel id")
	fs.StringVar(&r.Method, "method", "", "install method")
	fs.StringVar(&r.OS, "os", "", "macos, linux or windows")
	fs.StringVar(&r.Arch, "arch", "", "amd64 or arm64")
	fs.StringVar(&r.Version, "version", "", "version X.Y.Z")
	fs.StringVar(&r.Status, "status", "", "pass, fail or pending")
	fs.StringVar(&r.Step, "step", "", "failing or pending step")
	fs.StringVar(&r.Reason, "reason", "", "why")
	fs.IntVar(&r.Attempt, "attempt", 0, "workflow run attempt (GITHUB_RUN_ATTEMPT)")
	if fs.Parse(args) != nil || fs.NArg() != 0 || *out == "" || r.Attempt < 0 || !statusRE.MatchString(r.Status) || !versionRE.MatchString(r.Version) ||
		!wordRE.MatchString(r.Channel) || !wordRE.MatchString(r.Method) || !wordRE.MatchString(r.OS) || !wordRE.MatchString(r.Arch) {
		_, _ = fmt.Fprintln(stderr, "usage: gates result -o <file> -channel C -method M -os O -arch A -version X.Y.Z -status pass|fail|pending [-step S] [-reason R] [-attempt N]")
		return 2
	}
	r.Leg = legID(r.Channel, r.Method, r.OS, r.Arch)
	r.Step, r.Reason = clean(r.Step), clean(r.Reason)
	if err := writeJSON(*out, r); err != nil {
		_, _ = fmt.Fprintf(stderr, "gates result: cannot write %s\n", *out)
		return 2
	}
	return 0
}

// Outcome is the overall post-publish status of a version.
type Outcome struct {
	Status string
	Legs   []Leg
	States map[string]LegState
	State  State
}

// Report merges this run's leg results with the earlier state. A planned leg with no
// result failed (its job did not finish); a leg not planned keeps its earlier state;
// once RetryWindow has passed every pending leg fails, unless force (a manual run). Only a leg whose install ran and
// passed is ever pass.
func Report(legs []Leg, planned map[string]bool, results map[string]LegResult, prev *State, version string, pub, now time.Time, force bool) Outcome {
	final := !force && (now.Sub(pub) > RetryWindow || (prev != nil && prev.Final))
	states := map[string]LegState{}
	status := StatusPass
	for _, l := range legs {
		var s LegState
		r, have := results[l.ID]
		switch {
		case have && r.Version != version:
			s = LegState{Status: StatusFail, Step: "result", Reason: "the result is for version " + clean(r.Version)}
		case have:
			s = r.LegState
		case planned[l.ID]:
			s = LegState{Status: StatusFail, Step: "job", Reason: "no result: the install job did not finish"}
		case prev != nil && prev.Legs[l.ID].Status != "":
			s = prev.Legs[l.ID]
		default:
			s = LegState{Status: StatusPending, Step: "not run", Reason: "not installed yet"}
		}
		if final && s.Status == StatusPending {
			s = LegState{Status: StatusFail, Step: s.Step, Reason: "still pending 7 days after publish: " + s.Reason}
		}
		states[l.ID] = s
		switch {
		case s.Status == StatusFail:
			status = StatusFail
		case s.Status == StatusPending && status == StatusPass:
			status = StatusPending
		}
	}
	return Outcome{Status: status, Legs: legs, States: states,
		State: State{Version: version, PublishedAt: pub.UTC().Format(time.RFC3339), Final: final, Legs: states}}
}

func loadResults(dir string) map[string]LegResult {
	out := map[string]LegResult{}
	if dir == "" {
		return out
	}
	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || filepath.Ext(path) != ".json" {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		var r LegResult
		if json.Unmarshal(data, &r) != nil || r.Leg == "" || !statusRE.MatchString(r.Status) {
			return nil
		}
		r.Step, r.Reason = clean(r.Step), clean(r.Reason)
		// The highest attempt wins; on a tie the later file (WalkDir is lexical) wins.
		if prev, ok := out[r.Leg]; !ok || r.Attempt >= prev.Attempt {
			out[r.Leg] = r
		}
		return nil
	})
	return out
}

// Table renders the outcome as a Markdown table.
func (o Outcome) Table() string {
	var b strings.Builder
	b.WriteString("| Channel | Method | OS | Arch | Runner | Status | Failing step | Reason |\n")
	b.WriteString("| --- | --- | --- | --- | --- | --- | --- | --- |\n")
	for _, l := range o.Legs {
		s := o.States[l.ID]
		step, reason := s.Step, s.Reason
		if s.Status == StatusPass {
			step, reason = "", ""
		}
		fmt.Fprintf(&b, "| %s | %s | %s | %s | %s | %s | %s | %s |\n", l.Channel, l.Method, l.OS, l.Arch, l.Runner, s.Status, clean(step), clean(reason))
	}
	return b.String()
}

func (o Outcome) headline(version string) string {
	n := map[string]int{}
	for _, l := range o.Legs {
		n[o.States[l.ID].Status]++
	}
	return fmt.Sprintf("v%s post-publish install check: %s (%d passed, %d pending, %d failed of %d)",
		version, o.Status, n[StatusPass], n[StatusPending], n[StatusFail], len(o.Legs))
}

// IssueBody is the release-blocker issue body: the table, the pending rule and the
// state for the next scheduled retry.
func (o Outcome) IssueBody(runURL string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s.\n\nPublished %s. Every row installs exactly %s from its channel on its runner, runs `tokenhound version` and a history scan of a generated fixture repository.\n\n",
		o.headline(o.State.Version), o.State.PublishedAt, o.State.Version)
	b.WriteString(o.Table())
	b.WriteString("\nA `pending` row has not been installed yet (a tap, bucket, registry or the Go module proxy has not caught up). It is retried daily until 7 days after publish, is never counted as passed, and blocks the launch announcement. See docs/releasing.md, Post-publish install check.\n")
	if runURL != "" {
		fmt.Fprintf(&b, "\nLast run: %s\n", runURL)
	}
	st, _ := json.Marshal(o.State)
	fmt.Fprintf(&b, "\n%s%s%s\n", stateOpen, st, stateClose)
	return b.String()
}

func cmdReport(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("gates report", flag.ContinueOnError)
	fs.SetOutput(stderr)
	root := fs.String("root", ".", "repository root (the release tag checkout)")
	version := fs.String("version", "", "released version X.Y.Z")
	published := fs.String("published-at", "", "release publish time (RFC 3339)")
	results := fs.String("results", "", "directory of leg result files")
	plannedJSON := fs.String("planned", "", "the matrix JSON of this run (gates plan-outputs); only legs of -version count")
	statePath := fs.String("state", "", "issue body holding the state of earlier runs")
	force := fs.Bool("force", false, "manual run: a pending leg stays pending after the 7-day window")
	nowFlag := fs.String("now", "", "current time (RFC 3339; tests)")
	summary := fs.String("summary", "", "append the Markdown table here (GITHUB_STEP_SUMMARY)")
	issue := fs.String("issue", "", "write the release-blocker issue body here")
	statusOut := fs.String("status", "", "write pass, pending or fail here")
	runURL := fs.String("run-url", "", "URL of this workflow run")
	if fs.Parse(args) != nil || fs.NArg() != 0 || !versionRE.MatchString(*version) {
		_, _ = fmt.Fprintln(stderr, "usage: gates report -version X.Y.Z -published-at <time> -results <dir> [flags]")
		return 2
	}
	pub, msg := parseTime("-published-at", *published)
	now, msg2 := nowOr(*nowFlag)
	legs, msg3 := loadLegs(*root)
	for _, m := range []string{msg, msg2, msg3} {
		if m != "" {
			_, _ = fmt.Fprintln(stderr, "gates report: "+m)
			return 2
		}
	}
	planned := map[string]bool{}
	if *plannedJSON != "" {
		var m struct {
			Include []Leg `json:"include"`
		}
		if json.Unmarshal([]byte(*plannedJSON), &m) != nil {
			_, _ = fmt.Fprintln(stderr, "gates report: -planned is not matrix JSON")
			return 2
		}
		for _, l := range m.Include {
			// The matrix of one run can hold several versions; legs without a version
			// belong to every version.
			if l.Version == "" || l.Version == *version {
				planned[l.ID] = true
			}
		}
	}
	prev := readState(*statePath)
	if prev != nil && prev.Version != *version {
		prev = nil
	}
	o := Report(legs, planned, loadResults(*results), prev, *version, pub, now, *force)
	writes := []struct{ path, text string }{
		{*summary, "## " + o.headline(*version) + "\n\n" + o.Table()},
		{*issue, o.IssueBody(*runURL)},
		{*statusOut, o.Status + "\n"},
	}
	for i, w := range writes {
		if w.path == "" {
			continue
		}
		write := os.WriteFile
		if i == 0 {
			write = func(p string, d []byte, _ os.FileMode) error { return appendFile(p, string(d)) }
		}
		if err := write(w.path, []byte(w.text), 0o644); err != nil {
			_, _ = fmt.Fprintf(stderr, "gates report: cannot write %s\n", w.path)
			return 2
		}
	}
	_, _ = fmt.Fprintln(stdout, o.headline(*version))
	for _, l := range legs {
		if s := o.States[l.ID]; s.Status != StatusPass {
			_, _ = fmt.Fprintf(stdout, "%s %s on %s/%s: %s at %s: %s\n", s.Status, l.Channel+" "+l.Method, l.OS, l.Arch, s.Status, s.Step, s.Reason)
		}
	}
	if o.Status != StatusPass {
		return 1
	}
	return 0
}
