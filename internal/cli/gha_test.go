package cli

import (
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// ghaLocations is the number of locations of the non-suppressed findings of the JSON
// Report s: the number of gha lines it renders to.
func ghaLocations(t *testing.T, s string) int {
	t.Helper()
	rep := decodeReport(t, s)
	n := 0
	for _, f := range rep.Findings {
		if !f.Suppressed {
			n += max(len(f.Locations), 1)
		}
	}
	return n
}

func TestScanFormatGHA(t *testing.T) {
	dir := fixtureRepo(t)
	d := scanDeps(t)
	js := runWith(t, d, "scan", dir, "--include-test-keys", "--deterministic", "--format", "json")
	r := runWith(t, d, "scan", dir, "--include-test-keys", "--deterministic", "--format", "gha")
	if r.code != ExitOK {
		t.Fatalf("code=%d stderr=%q", r.code, r.stderr)
	}
	lines := strings.SplitAfter(r.stdout, "\n")
	if lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	// GitHub shows 10 annotations per level per step: the rest are counted in one
	// closing notice.
	locs := ghaLocations(t, js.stdout)
	if locs <= 10 {
		t.Fatalf("the fixture has %d locations; the cap needs more than 10", locs)
	}
	if len(lines) != 11 {
		t.Fatalf("got %d gha lines, want 11:\n%s", len(lines), r.stdout)
	}
	summary := "::notice title=TokenHound::" + strconv.Itoa(locs-10) +
		" more annotations not shown (GitHub shows 10 per level per step); see tokenhound.sarif or the code scanning results.\n"
	if lines[10] != summary {
		t.Errorf("last line = %q, want %q", lines[10], summary)
	}
	for _, l := range lines[:10] {
		// Offline, every generated key is not verified with high confidence.
		if !strings.HasPrefix(l, "::warning ") || !strings.HasSuffix(l, ".\n") || !strings.Contains(l, "title=Unverified ") {
			t.Errorf("line %q", l)
		}
	}
	if !strings.Contains(r.stdout, "::warning file=app.env,line=") {
		t.Errorf("no file annotation:\n%s", r.stdout)
	}
	// The terminal summary goes to stderr, as for every machine format.
	if !strings.Contains(r.stderr, "TokenHound 1.2.3") {
		t.Errorf("stderr lacks the summary: %q", r.stderr)
	}
	// Exit code rules are unchanged.
	if r := runWith(t, d, "scan", dir, "--include-test-keys", "--format", "gha", "--fail-on-status", "not-verified"); r.code != ExitFindings {
		t.Errorf("fail_on not-verified: code=%d", r.code)
	}
	// Without --include-test-keys every fixture finding is suppressed: zero bytes.
	if r := runWith(t, d, "scan", dir, "--format", "gha"); r.code != ExitOK || r.stdout != "" {
		t.Errorf("suppressed: code=%d stdout=%q", r.code, r.stdout)
	}
}

func TestScanGitHubActions(t *testing.T) {
	dir := fixtureRepo(t)
	base := []string{"scan", dir, "--include-test-keys", "--deterministic"}
	run := func(env map[string]string, args ...string) result {
		t.Helper()
		r := runWith(t, withEnv(scanDeps(t), env), append(append([]string{}, base...), args...)...)
		if r.code != ExitOK {
			t.Fatalf("%v: code=%d stderr=%q", args, r.code, r.stderr)
		}
		return r
	}
	gha := run(nil, "--format", "gha").stdout
	if gha == "" {
		t.Fatal("no gha lines")
	}
	on := map[string]string{"GITHUB_ACTIONS": "true"}
	for _, extra := range [][]string{nil, {"--format", "terminal"}, {"--quiet"}} {
		plainArgs := append([]string{"--plain"}, extra...)
		want := run(nil, plainArgs...).stdout + gha
		if got := run(on, extra...); withoutNext(got.stdout) != withoutNext(want) {
			t.Errorf("GITHUB_ACTIONS=true %v stdout:\n%s\nwant:\n%s", extra, got.stdout, want)
		}
	}
	// Without GITHUB_ACTIONS=true exactly, and for a machine format on stdout, no gha
	// lines are added.
	for _, env := range []map[string]string{nil, {"GITHUB_ACTIONS": "1"}, {"GITHUB_ACTIONS": "TRUE"}} {
		if got := run(env); strings.Contains(got.stdout, "::") {
			t.Errorf("env %v added gha lines:\n%s", env, got.stdout)
		}
	}
	if got := run(on, "--format", "json"); strings.Contains(got.stdout, "::warning") || strings.Contains(got.stderr, "::warning") {
		t.Errorf("json under GITHUB_ACTIONS added gha lines")
	}
	if got := run(on, "--format", "gha"); got.stdout != gha {
		t.Errorf("--format gha under GITHUB_ACTIONS:\n%s\nwant:\n%s", got.stdout, gha)
	}
}

// TestGitHubActionsNoColour: under GITHUB_ACTIONS=true the summary is plain even on a
// TTY.
func TestGitHubActionsNoColour(t *testing.T) {
	out, _, _ := ttyRun(t, manyReport(2), map[string]string{"GITHUB_ACTIONS": "true"}, true, false)
	if strings.Contains(out, "\x1b[") {
		t.Errorf("colour under GITHUB_ACTIONS:\n%q", out)
	}
	if !strings.Contains(out, "::error file=f0,line=1,title=Live OpenAI key ($10/day at risk)::sk-pro...a1b2 (164).\n") {
		t.Errorf("no gha lines:\n%s", out)
	}
	plain, _, _ := ttyRun(t, manyReport(2), nil, true, false, "--plain")
	if !strings.HasPrefix(out, plain) {
		t.Errorf("summary is not the plain one:\n%s\nwant prefix:\n%s", out, plain)
	}
}

// TestGHANewOnly: --new-only reaches the gha output on every path (--format gha on
// stdout, gha under -o <dir>, and the GITHUB_ACTIONS=true append): the baselined
// finding is lowered to ::notice while the new one keeps its level.
func TestGHANewOnly(t *testing.T) {
	dir := ignoreTree(t, map[string]string{"a.env": "OPENAI_API_KEY=" + cliKey(t, "openai", 160) + "\n"})
	if r := runWith(t, scanDeps(t), "baseline", dir, "--include-test-keys"); r.code != ExitOK {
		t.Fatalf("baseline: %q", r.stderr)
	}
	writeFile(t, filepath.Join(dir, "b.env"), "OPENAI_API_KEY="+cliKey(t, "openai", 161)+"\n")
	base := []string{"scan", dir, "--include-test-keys", "--deterministic"}
	check := func(name, out string, newOnly bool) {
		t.Helper()
		a := strings.Contains(out, "::notice file=a.env,")
		if newOnly {
			if !a || !strings.Contains(out, "::warning file=b.env,") {
				t.Errorf("%s with --new-only:\n%s", name, out)
			}
			return
		}
		if !strings.Contains(out, "::warning file=a.env,") || !strings.Contains(out, "::warning file=b.env,") {
			t.Errorf("%s without --new-only:\n%s", name, out)
		}
	}
	for _, newOnly := range []bool{false, true} {
		args := slices.Clone(base)
		if newOnly {
			args = append(args, "--new-only")
		}
		check("--format gha", runWith(t, scanDeps(t), append(slices.Clone(args), "--format", "gha")...).stdout, newOnly)
		out := filepath.Join(t.TempDir(), "out")
		r := runWith(t, scanDeps(t), append(slices.Clone(args), "--format", "json,gha", "-o", out)...)
		if r.code != ExitOK {
			t.Fatalf("-o dir: code=%d stderr=%q", r.code, r.stderr)
		}
		check("-o dir", string(readFile(t, filepath.Join(out, "tokenhound.gha.txt"))), newOnly)
		on := withEnv(scanDeps(t), map[string]string{"GITHUB_ACTIONS": "true"})
		check("GITHUB_ACTIONS=true", runWith(t, on, args...).stdout, newOnly)
	}
}
