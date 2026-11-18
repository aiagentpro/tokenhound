package cli

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/aiagentpro/tokenhound/internal/gitx/gitxtest"
	tokenhound "github.com/aiagentpro/tokenhound/pkg/tokenhound"
)

// isolateMachine gives the test a fake home (HOME, USERPROFILE and APPDATA) and a
// working directory that is not a git repository, so the surface scans never see the
// real machine. It returns the home.
func isolateMachine(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("APPDATA", filepath.Join(home, "AppData", "Roaming"))
	t.Setenv("LOCALAPPDATA", filepath.Join(home, "AppData", "Local"))
	t.Chdir(t.TempDir())
	return home
}

func writeAt(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func surfaceStatuses(rep tokenhound.Report) map[string]string {
	m := map[string]string{}
	for _, s := range rep.SurfacesChecked {
		m[s.SurfaceID] = s.Status
	}
	return m
}

// machineSurfaceIDs are the surfaces with a machine-tier path, from the registry.
func machineSurfaceIDs(t *testing.T) []string {
	t.Helper()
	var ids []string
	for _, s := range embeddedRegistry(t).Surfaces() {
		for _, p := range s.Paths.For(runtime.GOOS) {
			if strings.HasPrefix(p, "~") || strings.HasPrefix(p, "%") {
				ids = append(ids, s.ID)
				break
			}
		}
	}
	return ids
}

func TestAgentsNothingInstalled(t *testing.T) {
	isolateMachine(t)
	r := runWith(t, scanDeps(t), "agents", "--no-verify", "--no-color")
	if r.code != ExitOK {
		t.Fatalf("code=%d stderr=%q", r.code, r.stderr)
	}
	if !strings.HasPrefix(r.stdout, "Agents checked\nID ") {
		t.Errorf("stdout does not start with the table: %q", r.stdout)
	}
	for _, id := range machineSurfaceIDs(t) {
		re := regexp.MustCompile(`(?m)^` + regexp.QuoteMeta(id) + `\s+.+\s+not installed$`)
		if !re.MatchString(r.stdout) {
			t.Errorf("no 'not installed' row for %s in:\n%s", id, r.stdout)
		}
	}
	if strings.Contains(r.stdout, "dotenv") {
		t.Error("a project-only surface is listed")
	}
	// The table comes first and the normal summary follows, grade shown.
	if !strings.Contains(r.stdout, "\n\nTokenHound 1.2.3") || !strings.Contains(r.stdout, "Grade A.") {
		t.Errorf("no summary after the table:\n%s", r.stdout)
	}
	if strings.Contains(r.stdout, "history not scanned") {
		t.Error("the agents meta line mentions history")
	}
}

func TestAgentsFoundJSONAndTable(t *testing.T) {
	home := isolateMachine(t)
	key := cliKey(t, "openai", 5)
	writeAt(t, filepath.Join(home, ".codex", "auth.json"), `{"OPENAI_API_KEY": "`+key+`"}`)
	writeAt(t, filepath.Join(home, ".zsh_history"), ": 1700000000:0;ls\n: 1700000001:0;export OPENAI_API_KEY="+key+"\n")

	r := runWith(t, scanDeps(t), "agents", "--format", "json", "--include-test-keys")
	if r.code != ExitOK {
		t.Fatalf("code=%d stderr=%q", r.code, r.stderr)
	}
	rep := decodeReport(t, r.stdout)
	st := surfaceStatuses(rep)
	if st["codex-auth"] != "found" || st["shell-history-zsh"] != "found" || st["cursor"] != "not_installed" {
		t.Errorf("statuses = %v", st)
	}
	ids := make([]string, 0, len(rep.SurfacesChecked))
	for _, s := range rep.SurfacesChecked {
		ids = append(ids, s.SurfaceID)
	}
	if !sort.StringsAreSorted(ids) || !slices.Equal(ids, machineSurfaceIDs(t)) {
		t.Errorf("surfaces_checked = %v, want the machine surfaces sorted", ids)
	}
	if len(rep.Findings) != 1 || len(rep.Findings[0].Locations) != 2 {
		t.Fatalf("findings = %+v", rep.Findings)
	}
	for _, l := range rep.Findings[0].Locations {
		if l.Kind != "surface" || l.Target.Kind != "machine" || !strings.HasPrefix(l.Path, "~/") {
			t.Errorf("location = %+v", l)
		}
	}
	// The JSON summary goes to stderr with the table, and no key leaks.
	if !strings.Contains(r.stderr, "Agents checked") || strings.Contains(r.stdout+r.stderr, key[:12]) {
		t.Errorf("stderr = %q", r.stderr)
	}

	// Terminal: found rows, and a live-fail policy with the finding fails the run.
	r = runWith(t, scanDeps(t), "agents", "--include-test-keys", "--fail-on-status", "not-verified")
	if r.code != ExitFindings {
		t.Errorf("fail-on code = %d", r.code)
	}
	for _, id := range []string{"codex-auth", "shell-history-zsh"} {
		if !regexp.MustCompile(`(?m)^` + id + `\s+.+\s+found$`).MatchString(r.stdout) {
			t.Errorf("no found row for %s:\n%s", id, r.stdout)
		}
	}
	if strings.Contains(r.stdout, key[:12]) {
		t.Error("the key leaks")
	}
}

func TestAgentsOutputFileAndQuiet(t *testing.T) {
	isolateMachine(t)
	out := filepath.Join(t.TempDir(), "agents.json")
	r := runWith(t, scanDeps(t), "agents", "--format", "json", "-o", out, "--deterministic")
	if r.code != ExitOK || r.stdout != "" {
		t.Fatalf("code=%d stdout=%q", r.code, r.stdout)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if rep := decodeReport(t, string(data)); len(rep.SurfacesChecked) == 0 {
		t.Error("no surfaces_checked in the file")
	}
	// --quiet prints the headline alone: no table either.
	r = runWith(t, scanDeps(t), "agents", "--quiet")
	if strings.Contains(r.stdout, "Agents checked") || strings.Count(r.stdout, "\n") != 1 {
		t.Errorf("quiet stdout = %q", r.stdout)
	}
}

func TestAgentsUnreadable(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("file modes do not block this user")
	}
	home := isolateMachine(t)
	auth := filepath.Join(home, ".codex", "auth.json")
	writeAt(t, auth, `{"OPENAI_API_KEY": "not-a-real-key-1234"}`)
	if err := os.Chmod(auth, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(auth, 0o600) })
	r := runWith(t, scanDeps(t), "agents", "--format", "json")
	rep := decodeReport(t, r.stdout)
	if surfaceStatuses(rep)["codex-auth"] != "unreadable" {
		t.Errorf("statuses = %v", surfaceStatuses(rep))
	}
	if len(rep.Warnings) != 1 || rep.Warnings[0].Code != "file_unreadable" || rep.Warnings[0].Location != "~/.codex/auth.json" {
		t.Errorf("warnings = %+v", rep.Warnings)
	}
	r = runWith(t, scanDeps(t), "agents", "--no-color")
	if !regexp.MustCompile(`(?m)^codex-auth\s+.+\s+unreadable$`).MatchString(r.stdout) {
		t.Errorf("no unreadable row:\n%s", r.stdout)
	}
}

func TestAgentsUsage(t *testing.T) {
	isolateMachine(t)
	for _, args := range [][]string{{"agents", "extra"}, {"agents", "--history"}, {"agents", "--format", "csv"}} {
		r := runWith(t, scanDeps(t), args...)
		if r.code != ExitUsage || !strings.HasPrefix(r.stderr, "Error: ") {
			t.Errorf("%v: code=%d stderr=%q", args, r.code, r.stderr)
		}
	}
}

func TestBareInsideRepo(t *testing.T) {
	repo := gitxtest.New(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("APPDATA", filepath.Join(home, "AppData", "Roaming"))
	envKey, histKey := cliKey(t, "openai", 11), cliKey(t, "anthropic", 12)
	repo.Write(".env", "FOO\nOPENAI_API_KEY="+envKey+"\n")
	repo.Write("README.md", "hello\n")
	writeAt(t, filepath.Join(home, ".zsh_history"), ": 1700000000:0;export ANTHROPIC_API_KEY="+histKey+"\n")
	t.Chdir(repo.Dir)

	r := runWith(t, scanDeps(t), "--no-verify", "--format", "json", "--include-test-keys")
	if r.code != ExitOK {
		t.Fatalf("code=%d stderr=%q", r.code, r.stderr)
	}
	if strings.Contains(r.stderr, "Not in a git repo") {
		t.Errorf("stderr = %q", r.stderr)
	}
	rep := decodeReport(t, r.stdout)
	if rep.Meta.HistoryScanned {
		t.Error("history was scanned")
	}
	byProvider := map[string]tokenhound.Finding{}
	for _, f := range rep.Findings {
		byProvider[f.Provider] = f
	}
	env, hist := byProvider["openai"], byProvider["anthropic"]
	if len(env.Locations) != 1 || env.Locations[0].Kind != "surface" || env.Locations[0].SurfaceID != "dotenv" ||
		env.Locations[0].Path != ".env" || env.Locations[0].Line != 2 || env.Locations[0].Target.Kind != "repo" {
		t.Errorf(".env finding = %+v", env.Locations)
	}
	if len(hist.Locations) != 1 || hist.Locations[0].SurfaceID != "shell-history-zsh" || hist.Locations[0].Target.Kind != "machine" {
		t.Errorf("history finding = %+v", hist.Locations)
	}
	st := surfaceStatuses(rep)
	if st["dotenv"] != "found" || st["shell-history-zsh"] != "found" || st["cursor"] != "not_installed" {
		t.Errorf("statuses = %v", st)
	}
	// The partial .env gets its one warning.
	if len(rep.Warnings) != 1 || rep.Warnings[0].DetailCode != "partial_parse" || rep.Warnings[0].Location != ".env" {
		t.Errorf("warnings = %+v", rep.Warnings)
	}

	// Terminal: the meta line says what was not scanned; fail_on decides the exit code.
	r = runWith(t, scanDeps(t), "--no-verify", "--include-test-keys", "--fail-on-status", "not-verified", "--no-color")
	if r.code != ExitFindings || !strings.Contains(r.stdout, "history not scanned: add --history") || strings.Contains(r.stdout, "repo not scanned") {
		t.Errorf("code=%d stdout=%q", r.code, r.stdout)
	}
	if strings.Contains(r.stdout+r.stderr, envKey[:12]) || strings.Contains(r.stdout+r.stderr, histKey[:12]) {
		t.Error("a key leaks")
	}
	// --history adds the commit history.
	repo.Commit("add env", "Ann Lee", time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC))
	r = runWith(t, scanDeps(t), "--no-verify", "--history", "--format", "json", "--include-test-keys")
	if rep := decodeReport(t, r.stdout); !rep.Meta.HistoryScanned {
		t.Errorf("--history: %+v", rep.Meta)
	}
}

func TestBareOutsideRepo(t *testing.T) {
	home := isolateMachine(t)
	key := cliKey(t, "anthropic", 13)
	writeAt(t, filepath.Join(home, ".bash_history"), "export ANTHROPIC_API_KEY="+key+"\n")
	// A key in the working directory is not scanned: it is not a repository.
	writeAt(t, "stray.env", "OPENAI_API_KEY="+cliKey(t, "openai", 14)+"\n")

	r := runWith(t, scanDeps(t), "--include-test-keys", "--no-color")
	if r.code != ExitOK {
		t.Fatalf("code=%d stderr=%q", r.code, r.stderr)
	}
	if r.stderr != "Not in a git repo: scanned this machine's agent surfaces only.\n" {
		t.Errorf("stderr = %q", r.stderr)
	}
	if !strings.Contains(r.stdout, "repo not scanned") || strings.Contains(r.stdout, "history not scanned") ||
		!strings.Contains(r.stdout, "not verified") && !strings.Contains(r.stdout, "key") {
		t.Errorf("stdout = %q", r.stdout)
	}
	r = runWith(t, scanDeps(t), "--include-test-keys", "--format", "json")
	rep := decodeReport(t, r.stdout)
	if len(rep.Findings) != 1 || rep.Findings[0].Provider != "anthropic" || len(rep.Targets) != 1 || rep.Targets[0].Kind != "machine" {
		t.Errorf("report = %+v", rep.Findings)
	}
	if surfaceStatuses(rep)["shell-history-bash"] != "found" {
		t.Errorf("statuses = %v", surfaceStatuses(rep))
	}
	// --quiet skips the note, and the repo flags need a repository.
	if r := runWith(t, scanDeps(t), "--quiet"); strings.Contains(r.stderr, "Not in a git repo") {
		t.Errorf("--quiet stderr = %q", r.stderr)
	}
	for _, flag := range []string{"--history", "--staged"} {
		if r := runWith(t, scanDeps(t), flag); r.code != ExitUsage || r.stderr != "Error: not a git repository: .\n" {
			t.Errorf("%s: code=%d stderr=%q", flag, r.code, r.stderr)
		}
	}
}

func TestBareInjectedRepoCheck(t *testing.T) {
	isolateMachine(t)
	d := scanDeps(t)
	d.getwd = func() (string, error) { return "/nonexistent", nil }
	d.inRepo = func(_ context.Context, dir string) (bool, error) {
		if dir != "/nonexistent" {
			t.Errorf("dir = %q", dir)
		}
		return false, nil
	}
	if r := runWith(t, d, "--no-verify"); r.code != ExitOK || !strings.Contains(r.stderr, "Not in a git repo") {
		t.Errorf("code=%d stderr=%q", r.code, r.stderr)
	}
}

func TestBareHelpAndUsage(t *testing.T) {
	isolateMachine(t)
	for _, args := range [][]string{{"--help"}, {"help"}} {
		r := runWith(t, scanDeps(t), args...)
		if r.code != ExitOK || !strings.Contains(r.stdout, "Usage:") || strings.Contains(r.stderr, "Not in a git repo") {
			t.Errorf("%v: code=%d stdout=%q stderr=%q", args, r.code, r.stdout, r.stderr)
		}
	}
	for _, args := range [][]string{{"bogus"}, {"scan", "a", "b"}, {"--format", "csv"}, {"--format", "terminal,json"}} {
		r := runWith(t, scanDeps(t), args...)
		if r.code != ExitUsage || !strings.HasPrefix(r.stderr, "Error: ") || !strings.Contains(r.stderr, "\nUsage: ") {
			t.Errorf("%v: code=%d stderr=%q", args, r.code, r.stderr)
		}
	}
}

// TestSharedScanFlags: scan, the bare command and agents register the same flags
// through one helper.
func TestSharedScanFlags(t *testing.T) {
	a := newApp(&strings.Builder{}, &strings.Builder{}, scanDeps(t))
	root := a.root()
	scan, _, err := root.Find([]string{"scan"})
	if err != nil {
		t.Fatal(err)
	}
	agents, _, err := root.Find([]string{"agents"})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"include-test-keys", "output", "fail-on-status", "fail-on-warnings", "fail-on-min-dollars",
		"timeout", "history", "since", "staged", "include-ignored", "all"} {
		rf, sf := root.Flags().Lookup(name), scan.Flags().Lookup(name)
		if rf == nil || sf == nil || rf.Usage != sf.Usage || rf.Shorthand != sf.Shorthand {
			t.Errorf("flag --%s differs between root and scan: %+v %+v", name, rf, sf)
		}
	}
	for _, name := range []string{"history", "since", "staged", "include-ignored"} {
		if agents.Flags().Lookup(name) != nil {
			t.Errorf("agents has --%s", name)
		}
	}
	for _, name := range []string{"include-test-keys", "output", "fail-on-status", "timeout", "all"} {
		if agents.Flags().Lookup(name) == nil {
			t.Errorf("agents lacks --%s", name)
		}
	}
}

func TestProvidersSurfaces(t *testing.T) {
	d := scanDeps(t)
	r := runWith(t, d, "providers", "--surfaces", "--format", "json")
	if r.code != ExitOK {
		t.Fatalf("code=%d stderr=%q", r.code, r.stderr)
	}
	var out struct {
		Surfaces []struct {
			ID, Name, Parse string
			Paths           struct{ Macos, Linux, Windows []string }
		}
	}
	if err := json.Unmarshal([]byte(r.stdout), &out); err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, s := range out.Surfaces {
		ids = append(ids, s.ID)
		if s.Name == "" || s.Parse == "" || len(s.Paths.Macos) == 0 || len(s.Paths.Linux) == 0 || len(s.Paths.Windows) == 0 {
			t.Errorf("incomplete row %+v", s)
		}
	}
	want := []string{"claude-code", "claude-code-transcripts", "claude-desktop", "codex", "codex-auth", "codex-transcripts", "cursor",
		"cursor-settings", "dotenv", "gemini-cli", "gemini-cli-env", "jupyter", "jupyter-config", "npmrc", "shell-history-bash",
		"shell-history-fish", "shell-history-powershell", "shell-history-zsh", "vscode-mcp", "windsurf"}
	if !slices.Equal(ids, want) {
		t.Errorf("ids = %v, want %v", ids, want)
	}
	if !strings.Contains(r.stdout, `"windows": [`) || !strings.Contains(r.stdout, `%APPDATA%\\Microsoft\\Windows\\PowerShell\\PSReadLine\\ConsoleHost_history.txt`) {
		t.Errorf("windows paths missing: %s", r.stdout)
	}

	r = runWith(t, d, "providers", "--surfaces")
	for _, want := range []string{"ID", "PARSE", "  macos: ~/.zsh_history, ~/.zhistory", "  linux: ", "  windows: "} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("text output lacks %q:\n%s", want, r.stdout)
		}
	}
	if !regexp.MustCompile(`(?m)^shell-history-zsh\s+Zsh history\s+shell-history$`).MatchString(r.stdout) {
		t.Errorf("no zsh row:\n%s", r.stdout)
	}
	if r := runWith(t, d, "providers", "--surfaces", "--spend"); r.code != ExitUsage || !strings.Contains(r.stderr, "cannot be combined") {
		t.Errorf("--surfaces --spend: code=%d stderr=%q", r.code, r.stderr)
	}
}
