package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

const repoRoot = "../.."

// TestInstallMatrixCoversV10Channels: docs/data/install-matrix.yaml lists every v1.0
// channel, each expands to at least one leg with an install method and a runner, and
// the Docker row stays on Linux.
func TestInstallMatrixCoversV10Channels(t *testing.T) {
	channels, msg := LoadMatrix(repoRoot)
	if msg != "" {
		t.Fatal(msg)
	}
	legs, msg := Legs(channels)
	if msg != "" {
		t.Fatal(msg)
	}
	per := map[string]int{}
	for _, l := range legs {
		per[l.Channel]++
		if l.Runner == "" || l.ID != legID(l.Channel, l.Method, l.OS, l.Arch) {
			t.Errorf("leg %+v", l)
		}
		if l.Channel == "docker" && l.OS != "linux" {
			t.Errorf("docker leg on %s", l.OS)
		}
	}
	for _, id := range V10Channels {
		if per[id] == 0 {
			t.Errorf("v1.0 channel %s has no post-publish leg", id)
		}
		if len(ChannelMethods[id]) == 0 {
			t.Errorf("v1.0 channel %s has no install method", id)
		}
	}
	if per["pypi"] != 12 || per["npm"] != 6 || per["docker"] != 2 || per["scoop"] != 2 || per["homebrew"] != 4 {
		t.Errorf("legs per channel = %v", per)
	}
	if len(Runners) != 6 {
		t.Errorf("runners = %v", Runners)
	}
}

// TestV10ChannelsMatchReadmegen: the v1.0 channel list equals the README generator's.
func TestV10ChannelsMatchReadmegen(t *testing.T) {
	src, err := os.ReadFile(filepath.Join(repoRoot, "tools", "readmegen", "blocks.go"))
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?m)^var V10Channels = \[\]string\{([^}]*)\}`).FindSubmatch(src)
	if m == nil {
		t.Fatal("no V10Channels in tools/readmegen/blocks.go")
	}
	var theirs []string
	for _, f := range strings.Split(string(m[1]), ",") {
		theirs = append(theirs, strings.Trim(strings.TrimSpace(f), `"`))
	}
	if !slices.Equal(theirs, V10Channels) {
		t.Errorf("tools/readmegen V10Channels = %v, tools/gates = %v", theirs, V10Channels)
	}
}

func matrixRoot(t *testing.T, edit func(string) string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(repoRoot, installMatrixFile))
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	write(t, filepath.Join(root, installMatrixFile), edit(string(data)))
	return root
}

func TestInstallMatrixProblems(t *testing.T) {
	cases := map[string]struct {
		edit func(string) string
		want string
	}{
		"missing v1.0 channel": {func(s string) string { return strings.Replace(s, "  - id: scoop\n", "  - id: scoop-extras\n", 1) }, `the v1.0 channel "scoop" is missing`},
		"v1.0 channel moved to v1.x": {func(s string) string {
			i := strings.Index(s, "  - id: docker\n")
			return s[:i] + strings.Replace(s[i:], "scope: v1.0", "scope: v1.x", 1)
		}, `the v1.0 channel "docker" is missing`},
		"unknown field": {func(s string) string {
			return strings.Replace(s, "    scope: v1.0\n", "    scope: v1.0\n    colour: red\n", 1)
		}, "not valid YAML"},
		"v1.0 channel without a method": {func(s string) string {
			return s + "  - id: winget\n    name: winget\n    commands: [winget install tokenhound]\n    os: [windows]\n    arch: [amd64]\n    scope: v1.0\n"
		}, `v1.0 channel "winget" has no post-publish install method`},
		"unknown os": {func(s string) string { return strings.Replace(s, "os: [linux]", "os: [freebsd]", 1) }, "no runner for freebsd/amd64"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, msg := loadLegs(matrixRoot(t, tc.edit))
			if !strings.Contains(msg, tc.want) {
				t.Errorf("message = %q, want %q", msg, tc.want)
			}
		})
	}
	// A v1.x row (Epic 5) is listed but not installed.
	legs, msg := loadLegs(matrixRoot(t, func(s string) string {
		return s + "  - id: nix\n    name: Nix\n    commands: [nix run]\n    os: [linux]\n    arch: [amd64]\n    scope: v1.x\n"
	}))
	if msg != "" || slices.ContainsFunc(legs, func(l Leg) bool { return l.Channel == "nix" }) {
		t.Errorf("v1.x row: %q %v", msg, legs)
	}
	if _, msg := LoadMatrix(t.TempDir()); !strings.Contains(msg, "cannot read") {
		t.Errorf("missing file: %q", msg)
	}
}

func planOutput(t *testing.T, args ...string) (map[string]string, int) {
	t.Helper()
	var out, errOut bytes.Buffer
	code := run(append([]string{"plan", "-root", repoRoot}, args...), &out, &errOut)
	kv := map[string]string{}
	for _, line := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		if k, v, ok := strings.Cut(line, "="); ok {
			kv[k] = v
		}
	}
	return kv, code
}

func allLegs(t *testing.T) []Leg {
	t.Helper()
	legs, msg := loadLegs(repoRoot)
	if msg != "" {
		t.Fatal(msg)
	}
	return legs
}

const pub = "2026-11-20T10:00:00Z"

func TestPlan(t *testing.T) {
	legs := allLegs(t)
	kv, code := planOutput(t, "-version", "1.0.0", "-published-at", pub, "-now", "2026-11-20T11:00:00Z")
	if code != 0 || kv["legs"] != "44" || kv["final"] != "false" || kv["done"] != "false" || len(legs) != 44 {
		t.Fatalf("first run: code %d %v (legs %d)", code, kv, len(legs))
	}
	// A retry leaves out the legs that passed before.
	st := State{Version: "1.0.0", PublishedAt: pub, Legs: map[string]LegState{}}
	for i, l := range legs {
		s := StatusPass
		if i < 3 {
			s = StatusPending
		}
		st.Legs[l.ID] = LegState{Status: s}
	}
	body := filepath.Join(t.TempDir(), "body.md")
	write(t, body, Outcome{State: st}.IssueBody(""))
	kv, _ = planOutput(t, "-version", "1.0.0", "-published-at", pub, "-now", "2026-11-23T10:00:00Z", "-state", body)
	if kv["legs"] != "3" || kv["final"] != "false" {
		t.Errorf("retry: %v", kv)
	}
	// The state of another version is ignored.
	kv, _ = planOutput(t, "-version", "1.0.1", "-published-at", pub, "-now", "2026-11-23T10:00:00Z", "-state", body)
	if kv["legs"] != "44" {
		t.Errorf("other version: %v", kv)
	}
	// After 7 days nothing is retried, unless the run is forced (manual).
	kv, _ = planOutput(t, "-version", "1.0.0", "-published-at", pub, "-now", "2026-11-27T10:00:01Z", "-state", body)
	if kv["legs"] != "0" || kv["final"] != "true" {
		t.Errorf("after 7 days: %v", kv)
	}
	kv, _ = planOutput(t, "-version", "1.0.0", "-published-at", pub, "-now", "2026-11-27T10:00:01Z", "-state", body, "-force")
	if kv["legs"] != "3" || kv["final"] != "false" || kv["done"] != "false" {
		t.Errorf("forced after 7 days: %v", kv)
	}
	// Once a report wrote the final state, the next run has nothing to do; a forced
	// run still retries the legs that did not pass.
	st.Final = true
	write(t, body, Outcome{State: st}.IssueBody(""))
	kv, _ = planOutput(t, "-version", "1.0.0", "-published-at", pub, "-now", "2026-11-28T10:00:00Z", "-state", body)
	if kv["legs"] != "0" || kv["done"] != "true" {
		t.Errorf("final state: %v", kv)
	}
	kv, _ = planOutput(t, "-version", "1.0.0", "-published-at", pub, "-now", "2026-11-28T10:00:00Z", "-state", body, "-force")
	if kv["legs"] != "3" || kv["done"] != "false" {
		t.Errorf("forced after the final state: %v", kv)
	}
	for _, args := range [][]string{{"-version", "v1.0.0", "-published-at", pub}, {"-version", "1.0.0", "-published-at", "yesterday"},
		{"-version", "1.0.0", "-published-at", pub, "-now", "x"}, {"-version", "1.0.0", "-published-at", pub, "-matrix-file", "m.json"}} {
		if _, code := planOutput(t, args...); code != 2 {
			t.Errorf("%v: code = %d", args, code)
		}
	}
}

// TestPlanEveryOpenVersion: the daily run plans every open version into one matrix
// (legs carry their version) and one report entry per version that is not done.
func TestPlanEveryOpenVersion(t *testing.T) {
	dir := t.TempDir()
	mf, rf := filepath.Join(dir, "matrix.json"), filepath.Join(dir, "reports.json")
	legs := allLegs(t)
	done := State{Version: "1.0.1", PublishedAt: pub, Final: true, Legs: map[string]LegState{}}
	half := State{Version: "1.1.0", PublishedAt: pub, Legs: map[string]LegState{}}
	for i, l := range legs {
		done.Legs[l.ID] = LegState{Status: StatusFail}
		if i >= 2 {
			half.Legs[l.ID] = LegState{Status: StatusPass}
		}
	}
	doneBody, halfBody := filepath.Join(dir, "1.0.1.md"), filepath.Join(dir, "1.1.0.md")
	write(t, doneBody, Outcome{State: done}.IssueBody(""))
	write(t, halfBody, Outcome{State: half}.IssueBody(""))
	now := "2026-11-22T10:00:00Z"
	for _, args := range [][]string{
		{"-version", "1.0.0", "-published-at", pub, "-issue", "-"},
		{"-version", "1.0.1", "-published-at", pub, "-issue", "11", "-state", doneBody},
		{"-version", "1.1.0", "-published-at", pub, "-issue", "12", "-state", halfBody},
	} {
		if _, code := planOutput(t, append(args, "-now", now, "-matrix-file", mf, "-reports-file", rf)...); code != 0 {
			t.Fatalf("%v: code %d", args, code)
		}
	}
	var out, errOut bytes.Buffer
	if code := run([]string{"plan-outputs", "-matrix-file", mf, "-reports-file", rf}, &out, &errOut); code != 0 {
		t.Fatalf("plan-outputs: %d %s", code, errOut.String())
	}
	kv := map[string]string{}
	for _, line := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		k, v, _ := strings.Cut(line, "=")
		kv[k] = v
	}
	if kv["legs"] != "46" || kv["versions"] != "2" {
		t.Fatalf("outputs = %v", kv)
	}
	var m struct {
		Include []Leg `json:"include"`
	}
	var r struct {
		Include []ReportEntry `json:"include"`
	}
	if json.Unmarshal([]byte(kv["matrix"]), &m) != nil || json.Unmarshal([]byte(kv["reports"]), &r) != nil {
		t.Fatalf("outputs = %v", kv)
	}
	n := map[string]int{}
	for _, l := range m.Include {
		n[l.Version]++
	}
	if n["1.0.0"] != 44 || n["1.1.0"] != 2 || n["1.0.1"] != 0 {
		t.Errorf("legs per version = %v", n)
	}
	if r.Include[0] != (ReportEntry{Version: "1.0.0", PublishedAt: pub}) || r.Include[1].Version != "1.1.0" || r.Include[1].Issue != "12" {
		t.Errorf("reports = %+v", r.Include)
	}
	// No version planned: empty include lists, not null.
	out.Reset()
	if code := run([]string{"plan-outputs", "-matrix-file", filepath.Join(dir, "none.json"), "-reports-file", filepath.Join(dir, "none2.json")}, &out, &errOut); code != 0 ||
		out.String() != "matrix={\"include\":[]}\nlegs=0\nreports={\"include\":[]}\nversions=0\n" {
		t.Errorf("empty: %d %q", code, out.String())
	}
}

func result(l Leg, version, status, step, reason string) LegResult {
	return LegResult{Leg: l.ID, Channel: l.Channel, Method: l.Method, OS: l.OS, Arch: l.Arch, Version: version,
		LegState: LegState{Status: status, Step: step, Reason: reason}}
}

func TestReportMergesRuns(t *testing.T) {
	legs := allLegs(t)
	p, _ := time.Parse(time.RFC3339, pub)
	planned := map[string]bool{}
	results := map[string]LegResult{}
	for _, l := range legs {
		planned[l.ID] = true
		results[l.ID] = result(l, "1.0.0", StatusPass, "", "")
	}
	if o := Report(legs, planned, results, nil, "1.0.0", p, p.Add(time.Hour), false); o.Status != StatusPass {
		t.Fatalf("all pass: %s", o.Status)
	}
	// Pending rows make the outcome pending, never pass.
	brew := legs[slices.IndexFunc(legs, func(l Leg) bool { return l.Channel == "homebrew" })]
	results[brew.ID] = result(brew, "1.0.0", StatusPending, "probe", "the tap has 0.9.0, not 1.0.0 yet")
	o := Report(legs, planned, results, nil, "1.0.0", p, p.Add(time.Hour), false)
	if o.Status != StatusPending || o.States[brew.ID].Status != StatusPending {
		t.Fatalf("pending: %s %+v", o.Status, o.States[brew.ID])
	}
	// A planned leg with no result failed: its job did not finish.
	delete(results, legs[0].ID)
	o = Report(legs, planned, results, nil, "1.0.0", p, p.Add(time.Hour), false)
	if o.Status != StatusFail || o.States[legs[0].ID].Step != "job" {
		t.Fatalf("missing result: %s %+v", o.Status, o.States[legs[0].ID])
	}
	// A result for another version fails.
	results[legs[0].ID] = result(legs[0], "0.9.0", StatusPass, "", "")
	if o = Report(legs, planned, results, nil, "1.0.0", p, p.Add(time.Hour), false); o.States[legs[0].ID].Status != StatusFail {
		t.Errorf("other version result: %+v", o.States[legs[0].ID])
	}
	results[legs[0].ID] = result(legs[0], "1.0.0", StatusPass, "", "")

	// A retry plans only the pending leg; the others keep their earlier pass, which
	// came from a real install.
	prev := Report(legs, planned, results, nil, "1.0.0", p, p.Add(time.Hour), false).State
	retry := map[string]bool{brew.ID: true}
	o = Report(legs, retry, map[string]LegResult{brew.ID: result(brew, "1.0.0", StatusPass, "", "")}, &prev, "1.0.0", p, p.Add(48*time.Hour), false)
	if o.Status != StatusPass {
		t.Errorf("retry passed: %s", o.Status)
	}
	// Still pending after 7 days fails.
	o = Report(legs, retry, map[string]LegResult{brew.ID: result(brew, "1.0.0", StatusPending, "probe", "tap behind")}, &prev, "1.0.0", p, p.Add(RetryWindow+time.Minute), false)
	if o.Status != StatusFail || !strings.HasPrefix(o.States[brew.ID].Reason, "still pending 7 days after publish") || !o.State.Final {
		t.Errorf("after 7 days: %s %+v", o.Status, o.States[brew.ID])
	}
	// A manual (forced) run after 7 days keeps a pending leg pending and does not
	// finalize; a final earlier state does not stop it either.
	finalPrev := o.State
	o = Report(legs, retry, map[string]LegResult{brew.ID: result(brew, "1.0.0", StatusPending, "probe", "tap behind")}, &finalPrev, "1.0.0", p, p.Add(RetryWindow+time.Hour), true)
	if o.Status != StatusPending || o.State.Final {
		t.Errorf("forced after 7 days: %s final=%v", o.Status, o.State.Final)
	}
	// With no earlier state and nothing planned, a leg is pending, never pass.
	o = Report(legs, nil, nil, nil, "1.0.0", p, p.Add(time.Hour), false)
	if o.Status != StatusPending || o.States[legs[0].ID].Status != StatusPending {
		t.Errorf("no results: %s", o.Status)
	}
}

func TestIssueBodyStateRoundTrip(t *testing.T) {
	legs := allLegs(t)
	p, _ := time.Parse(time.RFC3339, pub)
	res := map[string]LegResult{legs[0].ID: result(legs[0], "1.0.0", StatusFail, "history-scan", "no commit location | names --> it")}
	o := Report(legs, map[string]bool{legs[0].ID: true}, res, nil, "1.0.0", p, p.Add(time.Hour), false)
	body := o.IssueBody("https://github.com/o/r/actions/runs/1")
	st := ParseState(body)
	if st == nil || st.Version != "1.0.0" || st.Legs[legs[0].ID].Status != StatusFail || len(st.Legs) != len(legs) {
		t.Fatalf("state = %+v", st)
	}
	for _, want := range []string{"v1.0.0 post-publish install check: fail", "| npm | npx | macos | amd64 | macos-15-intel | fail | history-scan |", "Last run: https://github.com/o/r/actions/runs/1", "never counted as passed"} {
		if !strings.Contains(body, want) {
			t.Errorf("body lacks %q:\n%s", want, body)
		}
	}
	if strings.Count(body, "-->") != 1 {
		t.Errorf("the reason closed the state comment early:\n%s", body)
	}
	if ParseState("no state here") != nil || ParseState(stateOpen+"{bad"+stateClose) != nil || ParseState(stateOpen+"{}") != nil {
		t.Error("an invalid state parsed")
	}
}

func TestReportCommand(t *testing.T) {
	legs := allLegs(t)
	dir := t.TempDir()
	results := filepath.Join(dir, "results")
	for i, l := range legs {
		status := StatusPass
		if i == 1 {
			status = StatusPending
		}
		data, _ := json.Marshal(result(l, "1.0.0", status, "probe", "registry has not caught up"))
		write(t, filepath.Join(results, "post-publish-"+strings.ReplaceAll(l.ID, "/", "-"), "result.json"), string(data))
	}
	write(t, filepath.Join(results, "junk", "result.json"), "not json")
	summary, issue, status := filepath.Join(dir, "summary.md"), filepath.Join(dir, "issue.md"), filepath.Join(dir, "status")
	write(t, summary, "earlier step\n")
	var out, errOut bytes.Buffer
	code := run([]string{"report", "-root", repoRoot, "-version", "1.0.0", "-published-at", pub, "-now", "2026-11-20T12:00:00Z",
		"-results", results, "-summary", summary, "-issue", issue, "-status", status, "-planned", `{"include":[]}`}, &out, &errOut)
	if code != 1 {
		t.Fatalf("code = %d stderr = %s", code, errOut.String())
	}
	st, _ := os.ReadFile(status)
	sm, _ := os.ReadFile(summary)
	is, _ := os.ReadFile(issue)
	if strings.TrimSpace(string(st)) != StatusPending || !strings.HasPrefix(string(sm), "earlier step\n## v1.0.0") || ParseState(string(is)) == nil {
		t.Errorf("status %q\nsummary:\n%s\nissue:\n%s", st, sm, is)
	}
	if !strings.Contains(out.String(), "pending npm npx on macos/arm64") {
		t.Errorf("stdout:\n%s", out.String())
	}
	if code := run([]string{"report", "-root", repoRoot, "-version", "1.0.0", "-published-at", pub, "-results", results, "-planned", "nope"}, &out, &errOut); code != 2 {
		t.Errorf("bad -planned: %d", code)
	}
}

func TestIssuesCommand(t *testing.T) {
	dir := t.TempDir()
	issues, bodies := filepath.Join(dir, "issues.json"), filepath.Join(dir, "bodies")
	write(t, issues, `[{"number":7,"title":"Post-publish install check: v1.0.0","body":"a"},
		{"number":9,"title":"Post-publish install check: v1.2.0","body":"b"},
		{"number":8,"title":"Post-publish install check: v1.10.0-rc.1","body":"c"},
		{"number":3,"title":"Something else","body":"d"}]`)
	cases := []struct {
		args []string
		want string
	}{
		{nil, "1.0.0 7\n1.2.0 9\n1.10.0-rc.1 8\n"},
		{[]string{"-version", "1.0.0"}, "1.0.0 7\n"},
		{[]string{"-version", "2.0.0"}, "2.0.0 -\n"},
	}
	for _, tc := range cases {
		var out, errOut bytes.Buffer
		if code := run(append([]string{"issues", "-issues", issues, "-bodies", bodies}, tc.args...), &out, &errOut); code != 0 || out.String() != tc.want {
			t.Errorf("%v: code %d out %q", tc.args, code, out.String())
		}
	}
	for v, want := range map[string]string{"1.0.0": "a", "1.2.0": "b", "1.10.0-rc.1": "c", "2.0.0": ""} {
		if got, _ := os.ReadFile(filepath.Join(bodies, v+".md")); string(got) != want {
			t.Errorf("body of %s = %q", v, got)
		}
	}
	var out, errOut bytes.Buffer
	write(t, issues, "[]")
	if code := run([]string{"issues", "-issues", issues, "-bodies", bodies}, &out, &errOut); code != 0 || out.String() != "" {
		t.Errorf("no issues: %q", out.String())
	}
	write(t, issues, "{")
	if code := run([]string{"issues", "-issues", issues, "-bodies", bodies}, &out, &errOut); code != 2 {
		t.Errorf("bad JSON: %d", code)
	}
	if !semverLess("1.9.0", "1.10.0") || semverLess("1.0.0", "1.0.0-rc.1") || !semverLess("1.0.0-rc.1", "1.0.0") {
		t.Error("semverLess")
	}
}

func TestResultCommand(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "r.json")
	var out, errOut bytes.Buffer
	args := []string{"result", "-o", file, "-channel", "npm", "-method", "npx", "-os", "linux", "-arch", "amd64", "-version", "1.0.0", "-status", "fail", "-step", "version", "-reason", "version is \"0.9.0\" |\nwant 1.0.0"}
	if code := run(args, &out, &errOut); code != 0 {
		t.Fatalf("code = %d %s", code, errOut.String())
	}
	got := loadResults(dir)["npm/npx/linux/amd64"]
	if got.Status != StatusFail || got.Step != "version" || strings.ContainsAny(got.Reason, "|\n") {
		t.Errorf("result = %+v", got)
	}
	for _, bad := range [][]string{
		{"result", "-o", file, "-channel", "npm", "-method", "npx", "-os", "linux", "-arch", "amd64", "-version", "1.0.0", "-status", "passed"},
		{"result", "-o", file, "-channel", "npm", "-method", "npx", "-os", "linux", "-arch", "amd64", "-version", "v1", "-status", "pass"},
		{"result", "-o", file, "-channel", "Bad/Id", "-method", "npx", "-os", "linux", "-arch", "amd64", "-version", "1.0.0", "-status", "pass"},
	} {
		if code := run(bad, &out, &errOut); code != 2 {
			t.Errorf("%v: code = %d", bad, code)
		}
	}
}

// TestLoadResultsLatestAttempt: after `gh run rerun --failed`, the report sees a
// leg's result from every attempt and must use the highest one, whatever the file
// order (issue #72: attempt 2 passed but the report used attempt 1).
func TestLoadResultsLatestAttempt(t *testing.T) {
	dir := t.TempDir()
	write := func(sub string, attempt int, status string) {
		t.Helper()
		file := filepath.Join(dir, sub, "result.json")
		args := []string{"result", "-o", file, "-channel", "pypi", "-method", "uvx", "-os", "macos", "-arch", "amd64",
			"-version", "1.0.1", "-status", status, "-attempt", strconv.Itoa(attempt)}
		if status == StatusFail {
			args = append(args, "-step", "history-scan", "-reason", "exited 1")
		}
		var out, errOut bytes.Buffer
		if code := run(args, &out, &errOut); code != 0 {
			t.Fatalf("code = %d %s", code, errOut.String())
		}
	}
	// File order must not matter: "a10" sorts before "a2", and "z" after everything.
	write("post-publish-1.0.1-pypi-uvx-macos-amd64-a10", 10, StatusPass)
	write("post-publish-1.0.1-pypi-uvx-macos-amd64-a2", 2, StatusFail)
	write("post-publish-1.0.1-pypi-uvx-macos-amd64-a1", 1, StatusFail)
	write("z-legacy-without-attempt", 0, StatusFail)
	got := loadResults(dir)["pypi/uvx/macos/amd64"]
	if got.Status != StatusPass || got.Attempt != 10 {
		t.Errorf("result = %+v, want attempt 10 pass", got)
	}
	var out, errOut bytes.Buffer
	if code := run([]string{"result", "-o", filepath.Join(dir, "x.json"), "-channel", "npm", "-method", "npx", "-os", "linux", "-arch", "amd64",
		"-version", "1.0.0", "-status", "pass", "-attempt", "-1"}, &out, &errOut); code != 2 {
		t.Errorf("negative attempt: code = %d", code)
	}
}

func TestCheckVersion(t *testing.T) {
	good := []byte(`npm warn exec\n{"version":"1.0.0","commit":"abc","registry_snapshot":"2026.11.17"}`)
	if p := CheckVersion(good, "1.0.0", "2026.11.17"); len(p) != 0 {
		t.Errorf("good: %v", p)
	}
	if p := CheckVersion(good, "1.0.1", "2026.11.18"); len(p) != 2 || !strings.Contains(p[0], `version is "1.0.0", want "1.0.1"`) {
		t.Errorf("mismatch: %v", p)
	}
	if p := CheckVersion([]byte("tokenhound 1.0.0"), "1.0.0", "x"); len(p) != 1 {
		t.Errorf("not JSON: %v", p)
	}
	dir := t.TempDir()
	f := filepath.Join(dir, "v.json")
	snap, _ := embeddedSnapshot()
	write(t, f, `{"version":"1.0.0","registry_snapshot":"`+snap+`"}`)
	var out, errOut bytes.Buffer
	if code := run([]string{"check-version", "-version", "1.0.0", f}, &out, &errOut); code != 0 {
		t.Errorf("embedded snapshot: %d %s", code, errOut.String())
	}
	if code := run([]string{"check-version", "-version", "1.0.0", "-snapshot", "1999.01.01", f}, &out, &errOut); code != 1 {
		t.Errorf("wrong snapshot: %d", code)
	}
	if code := run([]string{"snapshot"}, &out, &errOut); code != 0 || !strings.Contains(out.String(), snap) {
		t.Errorf("snapshot: %d %q", code, out.String())
	}
}

// TestFixtureAndCheckScan creates the fixture repository with git and checks scan
// reports shaped like TokenHound's against it.
func TestFixtureAndCheckScan(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not found")
	}
	dir := t.TempDir()
	repo, fxFile := filepath.Join(dir, "repo"), filepath.Join(dir, "fixture.json")
	var out, errOut bytes.Buffer
	if code := run([]string{"fixture", "-dir", repo, "-o", fxFile}, &out, &errOut); code != 0 {
		t.Fatalf("fixture: %d %s", code, errOut.String())
	}
	if code := run([]string{"fixture", "-dir", repo, "-o", fxFile}, &out, &errOut); code != 2 {
		t.Errorf("non-empty fixture dir: %d", code)
	}
	var fx Fixture
	data, _ := os.ReadFile(fxFile)
	if err := json.Unmarshal(data, &fx); err != nil || len(fx.Commit) != 40 {
		t.Fatalf("fixture = %s", data)
	}
	key, _ := fixtureKey(fx.Seed)
	if strings.Contains(string(data), key) || strings.Contains(out.String(), key) {
		t.Fatal("the fixture record or output holds the key")
	}
	head, _ := os.ReadFile(filepath.Join(repo, fixtureFile))
	if strings.Contains(string(head), key) {
		t.Error("the key is still in the working tree")
	}
	logged, err := exec.Command("git", "-C", repo, "log", "--format=%H %an %aI", "--reverse").Output()
	if err != nil || !strings.HasPrefix(string(logged), fx.Commit+" "+fixtureAuthor+" 2026-01-02T03:04:05") {
		t.Fatalf("git log = %s", logged)
	}

	report := func(provider, commit, author, date string) string {
		return `{"findings":[{"id":"th_0123456789abcdef","provider":"` + provider + `","redacted":"sk-pro...TEST (164)","locations":[` +
			`{"kind":"file","path":"config.env"},{"kind":"commit","path":"config.env","commit":"` + commit + `","author":"` + author + `","date":"` + date + `"}]}]}`
	}
	good := report("openai", fx.Commit, fixtureAuthor, "2026-01-02T03:04:05Z")
	cases := []struct {
		name, stdout, stderr, want string
	}{
		{"pass", good, "", ""},
		{"pass with another zone", report("openai", fx.Commit, fixtureAuthor, "2026-01-02T04:04:05+01:00"), "", ""},
		{"wrong commit", report("openai", strings.Repeat("f", 40), fixtureAuthor, "2026-01-02T03:04:05Z"), "", "no commit location names the planted commit"},
		{"no author", report("openai", fx.Commit, "", "2026-01-02T03:04:05Z"), "", "author is"},
		{"no date", report("openai", fx.Commit, fixtureAuthor, ""), "", "date is"},
		{"wrong provider", report("anthropic", fx.Commit, fixtureAuthor, "2026-01-02T03:04:05Z"), "", `provider "anthropic"`},
		{"no findings", `{"findings":[]}`, "", "found 0 findings"},
		{"not JSON", "error", "", "did not print a JSON Report"},
		{"key on stderr", good, "debug: " + key, "key material leaked"},
		{"key on stdout", strings.Replace(good, `"redacted":"sk-pro...TEST (164)"`, `"redacted":"`+key+`"`, 1), "", "key material leaked"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			probs := CheckScan([]byte(tc.stdout), []byte(tc.stderr), fx, key)
			joined := strings.Join(probs, "; ")
			if tc.want == "" && len(probs) != 0 || tc.want != "" && !strings.Contains(joined, tc.want) {
				t.Errorf("problems = %q, want %q", joined, tc.want)
			}
			if strings.Contains(joined, key) {
				t.Error("a problem message holds the key")
			}
		})
	}
	scan, scanErr := filepath.Join(dir, "scan.json"), filepath.Join(dir, "scan.err")
	write(t, scan, good)
	write(t, scanErr, "")
	if code := run([]string{"check-scan", "-fixture", fxFile, "-stderr", scanErr, scan}, &out, &errOut); code != 0 {
		t.Errorf("check-scan: %d %s", code, errOut.String())
	}
	write(t, scan, `{"findings":[]}`)
	if code := run([]string{"check-scan", "-fixture", fxFile, scan}, &out, &errOut); code != 1 {
		t.Errorf("check-scan no findings: %d", code)
	}
	if code := run([]string{"check-scan", "-fixture", scan, scan}, &out, &errOut); code != 2 {
		t.Errorf("check-scan bad fixture: %d", code)
	}
}
