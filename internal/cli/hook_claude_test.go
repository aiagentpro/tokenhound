package cli

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/aiagentpro/tokenhound/internal/gitx/gitxtest"
)

// claudeExe is the running binary the Claude Code hook tests pretend to be.
const claudeExe = "/usr/local/bin/tokenhound"

// claudeHome points HOME and USERPROFILE at a new temp dir (so os.UserHomeDir never
// sees the real home) and returns it with deps whose binary is claudeExe and whose
// PATH has no tokenhound.
func claudeHome(t *testing.T) (string, deps) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "") // scans read the process environment
	d := hookDeps(t, home)
	d.goos = runtime.GOOS
	d.executable = func() (string, error) { return claudeExe, nil }
	d.lookPath = func(string) []string { return nil }
	return home, d
}

// claudeTranscript is exit code, stdout, stderr and the settings file (by its
// display name) of one run.
func claudeTranscript(t *testing.T, r result, display, path string) string {
	t.Helper()
	s := transcript(t, r)
	data, err := os.ReadFile(path)
	if err != nil {
		return s + "--- file " + display + " (missing)\n"
	}
	return s + "--- file " + display + "\n" + string(data)
}

func readFixture(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "hook_claude", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

type claudeCase struct {
	name string
	// setup prepares home (and may change deps); it returns the args to run when they
	// differ from a plain install.
	setup func(t *testing.T, home string, d *deps) []string
	code  int
}

func withSettings(content string) func(*testing.T, string, *deps) []string {
	return func(t *testing.T, home string, _ *deps) []string {
		writeAt(t, filepath.Join(home, ".claude", "settings.json"), content)
		return nil
	}
}

func withClaudeDir(t *testing.T, home string, _ *deps) []string {
	if err := os.MkdirAll(filepath.Join(home, ".claude"), 0o700); err != nil {
		t.Fatal(err)
	}
	return nil
}

const staleSettings = `{
  "hooks": {
    "PreToolUse": [
      {
        "matcher": "Bash|Write|Edit|MultiEdit|NotebookEdit|mcp__.*",
        "hooks": [
          {
            "type": "command",
            "command": "/old/place/tokenhound hook run --agent claude-code"
          }
        ]
      }
    ]
  }
}
`

// customSessionEnd has a TokenHound SessionEnd hook with the user's own timeout.
const customSessionEnd = `{
  "hooks": {
    "SessionEnd": [
      {
        "hooks": [
          {
            "type": "command",
            "command": "/usr/local/bin/tokenhound hook run --agent claude-code --event session-end",
            "timeout": 3
          }
        ]
      }
    ]
  }
}
`

// staleTimeout has both TokenHound hooks, the SessionEnd one without a timeout.
const staleTimeout = `{
  "hooks": {
    "PreToolUse": [
      {
        "matcher": "Bash|Write|Edit|MultiEdit|NotebookEdit|mcp__.*",
        "hooks": [
          {
            "type": "command",
            "command": "/usr/local/bin/tokenhound hook run --agent claude-code"
          }
        ]
      }
    ],
    "SessionEnd": [
      {
        "hooks": [
          {
            "type": "command",
            "command": "/usr/local/bin/tokenhound hook run --agent claude-code --event session-end"
          }
        ]
      }
    ]
  }
}
`

func claudeCases() []claudeCase {
	install := []string{"hook", "install", "--claude-code"}
	uninstall := []string{"hook", "uninstall", "--claude-code"}
	args := func(extra ...string) []string { return append(append([]string{}, install...), extra...) }
	return []claudeCase{
		{name: "install-missing-file", setup: withClaudeDir},
		{name: "install-empty-object", setup: withSettings("{}\n")},
		{name: "install-whitespace-file", setup: withSettings("\n")},
		{name: "install-populated", setup: func(t *testing.T, home string, d *deps) []string {
			return withSettings(readFixture(t, "populated.json"))(t, home, d)
		}},
		{name: "already-installed", setup: func(t *testing.T, home string, d *deps) []string {
			withClaudeDir(t, home, d)
			if r := runWith(t, *d, install...); r.code != ExitOK {
				t.Fatalf("first install: %+v", r)
			}
			return nil
		}},
		{name: "stale-command", setup: withSettings(staleSettings)},
		{name: "malformed-install", setup: withSettings("{\n  \"env\": {\n    x\n  }\n}\n"), code: ExitUsage},
		{name: "malformed-uninstall", setup: func(t *testing.T, home string, d *deps) []string {
			withSettings("{\"env\": {\"A\": 1}")(t, home, d)
			return uninstall
		}, code: ExitUsage},
		{name: "malformed-top-level", setup: withSettings("[]\n"), code: ExitUsage},
		{name: "malformed-hooks-not-object", setup: withSettings("{\"hooks\": []}\n"), code: ExitUsage},
		{name: "malformed-event-not-list", setup: func(t *testing.T, home string, d *deps) []string {
			withSettings("{\"hooks\": {\"PreToolUse\": \"x\"}}\n")(t, home, d)
			return uninstall
		}, code: ExitUsage},
		{name: "not-found", setup: func(*testing.T, string, *deps) []string { return nil }, code: ExitUsage},
		{name: "found-by-claude-json", setup: func(t *testing.T, home string, _ *deps) []string {
			writeAt(t, filepath.Join(home, ".claude.json"), "{}\n")
			return nil
		}},
		{name: "force", setup: func(*testing.T, string, *deps) []string { return args("--force") }},
		{name: "ephemeral-path-hit", setup: func(t *testing.T, home string, d *deps) []string {
			withClaudeDir(t, home, d)
			npx := "/home/u/.npm/_npx/9f/node_modules/.bin/tokenhound"
			d.executable = func() (string, error) { return npx, nil }
			d.lookPath = func(string) []string { return []string{npx, "/home/u/.local/bin/tokenhound"} }
			return nil
		}},
		{name: "ephemeral-not-on-path", setup: func(t *testing.T, home string, d *deps) []string {
			withClaudeDir(t, home, d)
			d.executable = func() (string, error) { return "/home/u/.cache/uv/archive-v0/x/bin/tokenhound", nil }
			return nil
		}},
		{name: "npx-not-on-path", setup: func(t *testing.T, home string, d *deps) []string {
			withClaudeDir(t, home, d)
			d.executable = func() (string, error) { return "/home/u/.npm/_npx/9f/node_modules/.bin/tokenhound", nil }
			return nil
		}},
		{name: "npx-windows-not-on-path", setup: func(t *testing.T, home string, d *deps) []string {
			withClaudeDir(t, home, d)
			d.executable = func() (string, error) {
				return `C:\Users\u\AppData\Local\npm-cache\_npx\9f\node_modules\@tokenhound\win32-x64\bin\tokenhound.exe`, nil
			}
			return nil
		}},
		{name: "npx-command-flag-wins", setup: func(t *testing.T, home string, d *deps) []string {
			withClaudeDir(t, home, d)
			d.executable = func() (string, error) { return "/home/u/.npm/_npx/9f/node_modules/.bin/tokenhound", nil }
			return args("--command", "/opt/tokenhound/bin/tokenhound")
		}},
		{name: "go-run-not-on-path", setup: func(t *testing.T, home string, d *deps) []string {
			withClaudeDir(t, home, d)
			d.executable = func() (string, error) { return "/tmp/go-build123/b001/exe/tokenhound", nil }
			return nil
		}},
		{name: "quoted-path", setup: func(t *testing.T, home string, d *deps) []string {
			withClaudeDir(t, home, d)
			d.executable = func() (string, error) { return "/Users/a b/bin/tokenhound", nil }
			return nil
		}},
		{name: "command-flag", setup: func(t *testing.T, home string, d *deps) []string {
			withClaudeDir(t, home, d)
			return args("--command", "npx tokenhound")
		}},
		{name: "uninstall-after-install", setup: func(t *testing.T, home string, d *deps) []string {
			withClaudeDir(t, home, d)
			if r := runWith(t, *d, install...); r.code != ExitOK {
				t.Fatalf("install: %+v", r)
			}
			return uninstall
		}},
		{name: "uninstall-twice", setup: func(t *testing.T, home string, d *deps) []string {
			withSettings("{}\n")(t, home, d)
			return uninstall
		}},
		{name: "uninstall-missing-file", setup: func(*testing.T, string, *deps) []string { return uninstall }},
		{name: "usage-project-without-claude-code", setup: func(*testing.T, string, *deps) []string {
			return []string{"hook", "install", "--project"}
		}, code: ExitUsage},
		{name: "usage-command-without-claude-code", setup: func(*testing.T, string, *deps) []string {
			return []string{"hook", "install", "--pre-commit", "--command", "x"}
		}, code: ExitUsage},
		{name: "usage-force-without-claude-code", setup: func(*testing.T, string, *deps) []string {
			return []string{"hook", "install", "--force"}
		}, code: ExitUsage},
		{name: "usage-claude-code-with-git", setup: func(*testing.T, string, *deps) []string {
			return []string{"hook", "uninstall", "--claude-code", "--pre-push"}
		}, code: ExitUsage},
		{name: "usage-empty-command", setup: func(*testing.T, string, *deps) []string { return args("--command", " ") }, code: ExitUsage},
		{name: "usage-no-target", setup: func(*testing.T, string, *deps) []string { return []string{"hook", "install"} }, code: ExitUsage},
		{name: "usage-uninstall-force", setup: func(*testing.T, string, *deps) []string {
			return append(append([]string{}, uninstall...), "--force")
		}, code: ExitUsage},
		{name: "no-session-scan", setup: func(t *testing.T, home string, d *deps) []string {
			withClaudeDir(t, home, d)
			return args("--no-session-scan")
		}},
		{name: "no-session-scan-keeps-session-end", setup: func(t *testing.T, home string, d *deps) []string {
			withSettings(customSessionEnd)(t, home, d)
			return args("--no-session-scan")
		}},
		{name: "uninstall-removes-both", setup: func(t *testing.T, home string, d *deps) []string {
			withSettings(customSessionEnd)(t, home, d)
			if r := runWith(t, *d, args("--no-session-scan")...); r.code != ExitOK {
				t.Fatalf("install: %+v", r)
			}
			return uninstall
		}},
		{name: "session-end-timeout-updated", setup: withSettings(staleTimeout)},
		{name: "usage-no-session-scan-without-claude-code", setup: func(*testing.T, string, *deps) []string {
			return []string{"hook", "install", "--pre-commit", "--no-session-scan"}
		}, code: ExitUsage},
		{name: "usage-uninstall-no-session-scan", setup: func(*testing.T, string, *deps) []string {
			return append(append([]string{}, uninstall...), "--no-session-scan")
		}, code: ExitUsage},
	}
}

// TestClaudeHookGoldens pins exit code, stdout, stderr and the resulting settings
// bytes of every Claude Code install and uninstall case.
func TestClaudeHookGoldens(t *testing.T) {
	goldenDir, err := filepath.Abs(filepath.Join("testdata", "hook_claude"))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range claudeCases() {
		t.Run(tc.name, func(t *testing.T) {
			home, d := claudeHome(t)
			args := tc.setup(t, home, &d)
			if args == nil {
				args = []string{"hook", "install", "--claude-code"}
			}
			r := runWith(t, d, args...)
			if r.code != tc.code {
				t.Errorf("exit %d, want %d (stderr %q)", r.code, tc.code, r.stderr)
			}
			path := filepath.Join(home, ".claude", "settings.json")
			goldenAt(t, filepath.Join(goldenDir, tc.name+".golden"), claudeTranscript(t, r, claudeUserFile, path))
		})
	}
}

// TestClaudeHookPopulatedRoundTrip: install into a populated settings file then
// uninstall gives back the original bytes; reinstall changes nothing.
func TestClaudeHookPopulatedRoundTrip(t *testing.T) {
	home, d := claudeHome(t)
	original := readFixture(t, "populated.json")
	path := filepath.Join(home, ".claude", "settings.json")
	writeAt(t, path, original)
	if r := runWith(t, d, "hook", "install", "--claude-code"); r.code != ExitOK {
		t.Fatalf("install %+v", r)
	}
	installed, _ := os.ReadFile(path)
	r := runWith(t, d, "hook", "install", "--claude-code")
	if again, _ := os.ReadFile(path); r.code != ExitOK || !strings.HasPrefix(r.stdout, "Already installed") || string(again) != string(installed) {
		t.Errorf("reinstall %+v", r)
	}
	r = runWith(t, d, "hook", "uninstall", "--claude-code")
	if got, _ := os.ReadFile(path); r.code != ExitOK || string(got) != original {
		t.Errorf("uninstall %+v\n%s", r, got)
	}
	r = runWith(t, d, "hook", "uninstall", "--claude-code")
	if r.stdout != "Not installed: no TokenHound hook in ~/.claude/settings.json.\n" {
		t.Errorf("uninstall twice %q", r.stdout)
	}
}

func TestClaudeHookProject(t *testing.T) {
	_, d := claudeHome(t)
	repo := gitxtest.New(t)
	sub := filepath.Join(repo.Dir, "sub")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	d.getwd = func() (string, error) { return sub, nil }
	path := filepath.Join(repo.Dir, ".claude", "settings.json")

	r := runWith(t, d, "hook", "install", "--claude-code", "--project")
	golden(t, filepath.Join("hook_claude", "project-install.golden"), claudeTranscript(t, r, claudeProjectFile, path))
	if runtime.GOOS != "windows" {
		di, _ := os.Stat(filepath.Dir(path))
		fi, _ := os.Stat(path)
		if di.Mode().Perm() != 0o755 || fi.Mode().Perm() != 0o600 {
			t.Errorf("modes %v %v", di.Mode(), fi.Mode())
		}
	}
	r = runWith(t, d, "hook", "install", "--claude-code", "--project")
	golden(t, filepath.Join("hook_claude", "project-already.golden"), claudeTranscript(t, r, claudeProjectFile, path))
	r = runWith(t, d, "hook", "uninstall", "--claude-code", "--project")
	golden(t, filepath.Join("hook_claude", "project-uninstall.golden"), claudeTranscript(t, r, claudeProjectFile, path))

	d.getwd = func() (string, error) { return t.TempDir(), nil }
	for _, verb := range []string{"install", "uninstall"} {
		r = runWith(t, d, "hook", verb, "--claude-code", "--project")
		if r.code != ExitUsage || r.stdout != "" || r.stderr != "Not in a git repo: no Claude Code project hook installed.\n" {
			t.Errorf("%s not a repo: %+v", verb, r)
		}
	}
	t.Setenv("PATH", t.TempDir())
	r = runWith(t, d, "hook", "install", "--claude-code", "--project")
	if r.code != ExitUsage || r.stderr != "git not found: install git to install a Claude Code project hook\n" {
		t.Errorf("no git: %+v", r)
	}
}

func TestClaudeHookWriteFailure(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("POSIX permissions as a normal user")
	}
	home, d := claudeHome(t)
	original := readFixture(t, "populated.json")
	path := filepath.Join(home, ".claude", "settings.json")
	writeAt(t, path, original)
	dir := filepath.Dir(path)
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	r := runWith(t, d, "hook", "install", "--claude-code")
	if r.code != ExitUsage || r.stdout != "" || r.stderr != "Error: could not write ~/.claude/settings.json\n" {
		t.Errorf("%+v", r)
	}
	if got, _ := os.ReadFile(path); string(got) != original {
		t.Error("file changed")
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o000); err != nil {
		t.Fatal(err)
	}
	r = runWith(t, d, "hook", "uninstall", "--claude-code")
	if r.code != ExitUsage || r.stderr != "Error: could not read ~/.claude/settings.json\n" {
		t.Errorf("unreadable: %+v", r)
	}
}

// withConfigDir makes deps report CLAUDE_CONFIG_DIR=dir.
func withConfigDir(d *deps, dir string) {
	d.lookupEnv = func(k string) (string, bool) {
		if k == "CLAUDE_CONFIG_DIR" {
			return dir, true
		}
		return "", false
	}
}

// TestClaudeHookConfigDir: with CLAUDE_CONFIG_DIR the hooks go to settings.json in
// that directory (the output names it), uninstall removes them there, and
// ~/.claude/settings.json is never touched.
func TestClaudeHookConfigDir(t *testing.T) {
	home, d := claudeHome(t)
	moved := filepath.Join(t.TempDir(), "claude")
	if err := os.MkdirAll(moved, 0o700); err != nil {
		t.Fatal(err)
	}
	withConfigDir(&d, moved)
	path := filepath.Join(moved, "settings.json")
	shown := filepath.ToSlash(path)

	r := runWith(t, d, "hook", "install", "--claude-code")
	if r.code != ExitOK || !strings.HasPrefix(r.stdout, "Wrote "+shown+" (from CLAUDE_CONFIG_DIR): added the PreToolUse hook") {
		t.Fatalf("install: %+v", r)
	}
	data, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(data), claudeExe+" hook run --agent claude-code") ||
		!strings.Contains(string(data), "--event session-end") {
		t.Fatalf("settings %q %v", data, err)
	}
	if _, err := os.Stat(filepath.Join(home, ".claude", "settings.json")); err == nil {
		t.Error("~/.claude/settings.json was written")
	}
	r = runWith(t, d, "hook", "install", "--claude-code")
	if r.code != ExitOK || !strings.HasPrefix(r.stdout, "Already installed: "+shown+" (from CLAUDE_CONFIG_DIR) runs") {
		t.Errorf("reinstall: %+v", r)
	}
	r = runWith(t, d, "hook", "uninstall", "--claude-code")
	if r.code != ExitOK || r.stdout != "Removed the TokenHound PreToolUse hook from "+shown+".\n"+
		"Removed the TokenHound SessionEnd hook from "+shown+".\n" {
		t.Errorf("uninstall: %+v", r)
	}
	if data, _ := os.ReadFile(path); strings.Contains(string(data), "tokenhound") {
		t.Errorf("hooks left after uninstall: %s", data)
	}

	// A config dir below home is named with "~/".
	inHome := filepath.Join(home, ".claude-work")
	if err := os.MkdirAll(inHome, 0o700); err != nil {
		t.Fatal(err)
	}
	withConfigDir(&d, inHome)
	r = runWith(t, d, "hook", "install", "--claude-code")
	if r.code != ExitOK || !strings.HasPrefix(r.stdout, "Wrote ~/.claude-work/settings.json (from CLAUDE_CONFIG_DIR): ") {
		t.Errorf("install below home: %+v", r)
	}

	// A missing config dir is "not found" unless --force, which creates it.
	missing := filepath.Join(t.TempDir(), "new-claude")
	withConfigDir(&d, missing)
	r = runWith(t, d, "hook", "install", "--claude-code")
	if r.code != ExitUsage || r.stderr != "Claude Code not found: no hook installed.\n" {
		t.Errorf("missing dir: %+v", r)
	}
	r = runWith(t, d, "hook", "install", "--claude-code", "--force")
	if _, err := os.Stat(filepath.Join(missing, "settings.json")); r.code != ExitOK || err != nil {
		t.Errorf("missing dir --force: %+v %v", r, err)
	}
}

// TestClaudeHookConfigDirErrors: a relative CLAUDE_CONFIG_DIR, or one that is not a
// readable directory, exits 2 with one line naming it, for install and uninstall.
func TestClaudeHookConfigDirErrors(t *testing.T) {
	home, d := claudeHome(t)
	withClaudeDir(t, home, &d)
	withConfigDir(&d, "relative/claude")
	for _, verb := range []string{"install", "uninstall"} {
		r := runWith(t, d, "hook", verb, "--claude-code")
		want := "CLAUDE_CONFIG_DIR is not an absolute path (relative/claude): set it to an absolute path, as Claude Code expects, then run again.\n"
		if r.code != ExitUsage || r.stdout != "" || r.stderr != want {
			t.Errorf("%s relative: %+v", verb, r)
		}
	}
	file := filepath.Join(t.TempDir(), "claude")
	writeAt(t, file, "not a directory")
	withConfigDir(&d, file)
	for _, verb := range []string{"install", "uninstall"} {
		r := runWith(t, d, "hook", verb, "--claude-code")
		want := "Cannot read CLAUDE_CONFIG_DIR " + filepath.ToSlash(file) + ": not a readable directory. Fix it or unset CLAUDE_CONFIG_DIR, then run again.\n"
		if r.code != ExitUsage || r.stdout != "" || r.stderr != want {
			t.Errorf("%s not a dir: %+v", verb, r)
		}
	}
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		return
	}
	locked := filepath.Join(t.TempDir(), "claude")
	if err := os.Mkdir(locked, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o700) })
	withConfigDir(&d, locked)
	r := runWith(t, d, "hook", "install", "--claude-code")
	if r.code != ExitUsage || !strings.HasPrefix(r.stderr, "Cannot read CLAUDE_CONFIG_DIR "+filepath.ToSlash(locked)+": ") {
		t.Errorf("unreadable: %+v", r)
	}
}

func TestClaudeHookHomeError(t *testing.T) {
	_, d := claudeHome(t)
	d.userHomeDir = func() (string, error) { return "", os.ErrNotExist }
	r := runWith(t, d, "hook", "install", "--claude-code")
	if r.code != ExitUsage || r.stderr != "Error: the home directory cannot be determined\n" {
		t.Errorf("%+v", r)
	}
	// --project never needs the home directory.
	repo := gitxtest.New(t)
	d.getwd = func() (string, error) { return repo.Dir, nil }
	for _, verb := range []string{"install", "uninstall"} {
		if r := runWith(t, d, "hook", verb, "--claude-code", "--project"); r.code != ExitOK {
			t.Errorf("%s --project without a home: %+v", verb, r)
		}
	}
}

// TestHookRunIncludeTestKeys: the hidden --include-test-keys of hook run keeps a
// generated key unsuppressed (the end-to-end suite relies on it); without it the key
// passes silently as a test key.
func TestHookRunIncludeTestKeys(t *testing.T) {
	oai := cliKey(t, "openai", 53)
	payload := hookPayload(t, "Bash", map[string]any{"command": "export OPENAI_API_KEY=" + oai})
	for _, include := range []bool{false, true} {
		inTempDir(t)
		d := scanDeps(t)
		d.stdin = strings.NewReader(payload)
		args := []string{"hook", "run", "--agent", "claude-code"}
		if include {
			args = append(args, "--include-test-keys")
		}
		r := runWith(t, d, args...)
		deny := strings.Contains(r.stdout, `"permissionDecision":"deny"`)
		if r.code != ExitOK || deny != include {
			t.Errorf("include=%v: code %d stdout %q", include, r.code, r.stdout)
		}
		assertNoLeaks(t, "hook run include", map[string]string{"stdout": r.stdout, "stderr": r.stderr}, []string{oai})
	}
}
