package agenthook

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/aiagentpro/tokenhound/internal/registry"
)

func TestEphemeral(t *testing.T) {
	for p, want := range map[string]bool{
		"/home/u/.npm/_npx/1a2b/node_modules/.bin/tokenhound":                    true,
		`C:\Users\u\AppData\Local\npm-cache\_npx\1a2b\node_modules\tokenhound`:   true,
		"/home/u/.local/pipx/.cache/abc/bin/tokenhound":                          true,
		"/home/u/.cache/uv/archive-v0/x/bin/tokenhound":                          true,
		`C:\Users\u\AppData\Local\UV\Cache\archive-v0\x\Scripts\tokenhound.exe`:  true,
		"/Users/u/Library/Caches/uv/archive-v0/x/bin/tokenhound":                 true,
		"/tmp/go-build123/b001/exe/tokenhound":                                   true,
		`C:\Users\u\AppData\Local\Temp\GO-BUILD9\b001\exe\tokenhound.exe`:        true,
		"/usr/local/bin/tokenhound":                                              false,
		"/home/u/go/bin/tokenhound":                                              false,
		`C:\Program Files\TokenHound\tokenhound.exe`:                             false,
		"/home/u/npx/tokenhound":                                                 false,
		"/home/u/.local/share/pnpm/dlx/abc/node_modules/.bin/tokenhound":         true,
		`C:\Users\u\AppData\Local\pnpm\dlx\abc\node_modules\.bin\tokenhound.cmd`: true,
		"/tmp/bunx-501-tokenhound@latest/node_modules/.bin/tokenhound":           true,
		"/opt/go-buildtools/bin/tokenhound":                                      false,
		"/home/u/go-build/bin/tokenhound":                                        false,
	} {
		if got := Ephemeral(p); got != want {
			t.Errorf("Ephemeral(%q) = %v, want %v", p, got, want)
		}
	}
}

func TestRunnerCommand(t *testing.T) {
	for p, want := range map[string]string{
		"/home/u/.npm/_npx/9f/node_modules/.bin/tokenhound":                                    "npx tokenhound",
		"/Users/a/.npm/_npx/9f/node_modules/@tokenhound/darwin-arm64/bin/tokenhound":           "npx tokenhound",
		`C:\Users\a\AppData\Local\npm-cache\_npx\9f\node_modules\@tokenhound\win32-x64\th.exe`: "npx tokenhound",
		"/home/u/.cache/uv/archive-v0/x/bin/tokenhound":                                        "uvx tokenhound",
		`C:\Users\a\AppData\Local\uv\cache\archive-v0\x\Scripts\tokenhound.exe`:                "uvx tokenhound",
		"/tmp/go-build123/b001/exe/tokenhound":                                                 "",
		"/usr/local/bin/tokenhound":                                                            "",
		"/home/u/.local/share/uv/tools/tokenhound/bin/tokenhound":                              "",
		"": "",
	} {
		if got := RunnerCommand(p); got != want {
			t.Errorf("RunnerCommand(%q) = %q, want %q", p, got, want)
		}
	}
}

func TestQuote(t *testing.T) {
	for in, want := range map[string]string{
		"/usr/local/bin/tokenhound":                  "/usr/local/bin/tokenhound",
		"/Users/a b/bin/tokenhound":                  `"/Users/a b/bin/tokenhound"`,
		`/x/$HOME"q"/` + "`t`" + `\z`:                `"/x/\$HOME\"q\"/\` + "`t\\`" + `\\z"`,
		`C:\Program Files\TokenHound\tokenhound.exe`: `"C:\\Program Files\\TokenHound\\tokenhound.exe"`,
		"/opt/a;b/tokenhound":                        `"/opt/a;b/tokenhound"`,
		"":                                           `""`,
	} {
		if got := Quote(in); got != want {
			t.Errorf("Quote(%q) = %s, want %s", in, got, want)
		}
	}
}

func TestResolveCommand(t *testing.T) {
	npx := "/home/u/.npm/_npx/1/node_modules/.bin/tokenhound"
	tests := []struct {
		name    string
		exe     string
		onPath  []string
		want    string
		missing bool
	}{
		{"lasting binary", "/usr/local/bin/tokenhound", []string{"/other/tokenhound"}, "/usr/local/bin/tokenhound", false},
		{"quoted binary", "/Users/a b/tokenhound", nil, `"/Users/a b/tokenhound"`, false},
		{"ephemeral uses PATH", npx, []string{npx, "/home/u/.local/bin/tokenhound"}, "/home/u/.local/bin/tokenhound", false},
		{"ephemeral windows", `C:\Users\u\AppData\Local\npm-cache\_npx\1\tokenhound.exe`, []string{`C:\Users\u\bin\tokenhound.exe`}, `"C:\\Users\\u\\bin\\tokenhound.exe"`, false},
		{"ephemeral not on PATH", npx, []string{npx, ""}, "tokenhound", true},
		{"no executable", "", nil, "tokenhound", true},
	}
	for _, tt := range tests {
		got, missing := ResolveCommand(tt.exe, tt.onPath)
		if got != tt.want || missing != tt.missing {
			t.Errorf("%s: %q %v, want %q %v", tt.name, got, missing, tt.want, tt.missing)
		}
	}
}

func TestFindOnPath(t *testing.T) {
	name := "tokenhound"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	a, b, empty := t.TempDir(), t.TempDir(), t.TempDir()
	for _, d := range []string{a, b} {
		if err := os.WriteFile(filepath.Join(d, name), []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	list := strings.Join([]string{"", "rel", empty, b, a}, string(os.PathListSeparator))
	got := FindOnPath(list, "tokenhound")
	if len(got) != 2 || filepath.Dir(got[0]) != b || filepath.Dir(got[1]) != a {
		t.Errorf("got %q", got)
	}
}

func TestClaudeCodeDetection(t *testing.T) {
	reg, _, err := registry.Default()
	if err != nil {
		t.Fatal(err)
	}
	// home is a real directory of this machine, so it is resolved for this OS: a
	// Windows temp directory (C:\Users\...) is not an absolute linux path.
	home := t.TempDir()
	paths := ClaudeCodePaths(reg, runtime.GOOS, home, nil)
	want := []string{
		filepath.Join(home, ".claude", "settings.json"),
		filepath.Join(home, ".claude", "settings.local.json"),
		filepath.Join(home, ".claude.json"),
		filepath.Join(home, ".claude", "projects"),
	}
	if !slices.Equal(paths, want) {
		t.Errorf("paths %q\nwant %q", paths, want)
	}
	if ClaudeCodeFound(filepath.Join(home, ".claude"), paths) {
		t.Error("found in an empty home")
	}
	if err := os.WriteFile(filepath.Join(home, ".claude.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if !ClaudeCodeFound(filepath.Join(home, ".claude"), paths) {
		t.Error("~/.claude.json not detected")
	}
	home2 := t.TempDir()
	if err := os.Mkdir(filepath.Join(home2, ".claude"), 0o700); err != nil {
		t.Fatal(err)
	}
	if !ClaudeCodeFound(filepath.Join(home2, ".claude"), nil) {
		t.Error("~/.claude not detected")
	}
	win := ClaudeCodePaths(reg, "windows", `C:\Users\u`, func(string) string { return "" })
	if len(win) != 4 {
		t.Errorf("windows paths %q", win)
	}
}

// TestClaudeCodeConfigDir: CLAUDE_CONFIG_DIR moves ~/.claude/<rest> to
// $CLAUDE_CONFIG_DIR/<rest> and ~/.claude.json to $CLAUDE_CONFIG_DIR/.claude.json, as
// Claude Code resolves it; a relative value is ignored.
func TestClaudeCodeConfigDir(t *testing.T) {
	reg, _, err := registry.Default()
	if err != nil {
		t.Fatal(err)
	}
	home, moved := t.TempDir(), t.TempDir()
	env := func(v string) func(string) string {
		return func(k string) string {
			if k == "CLAUDE_CONFIG_DIR" {
				return v
			}
			return ""
		}
	}
	paths := ClaudeCodePaths(reg, runtime.GOOS, home, env(moved))
	want := []string{
		filepath.Join(moved, "settings.json"),
		filepath.Join(moved, "settings.local.json"),
		filepath.Join(moved, ".claude.json"),
		filepath.Join(moved, "projects"),
	}
	if !slices.Equal(paths, want) {
		t.Errorf("paths %q\nwant %q", paths, want)
	}
	if got := ClaudeCodeFiles(reg, runtime.GOOS, home, env(moved)); !slices.Equal(got, want[:3]) {
		t.Errorf("files %q\nwant %q", got, want[:3])
	}
	dir, ok := ClaudeDir(runtime.GOOS, home, env(moved))
	if dir != moved || !ok {
		t.Errorf("ClaudeDir = %q, %v; want %q, true", dir, ok, moved)
	}
	if !ClaudeCodeFound(dir, paths) {
		t.Error("an existing CLAUDE_CONFIG_DIR is not detected")
	}
	for _, v := range []string{"", "relative/claude", "  "} {
		dir, ok := ClaudeDir(runtime.GOOS, home, env(v))
		if dir != filepath.Join(home, ".claude") || ok {
			t.Errorf("CLAUDE_CONFIG_DIR=%q: ClaudeDir = %q, %v; want the default", v, dir, ok)
		}
	}
	win := ClaudeCodeFiles(reg, "windows", `C:\Users\u`, env(`D:\cfg\claude`))
	wantWin := []string{"D:/cfg/claude/settings.json", "D:/cfg/claude/settings.local.json", "D:/cfg/claude/.claude.json"}
	for i := range win {
		win[i] = filepath.ToSlash(win[i])
	}
	if !slices.Equal(win, wantWin) {
		t.Errorf("windows files %q\nwant %q", win, wantWin)
	}
}

func TestClaudeCodeFiles(t *testing.T) {
	reg, _, err := registry.Default()
	if err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	want := []string{
		filepath.Join(home, ".claude", "settings.json"),
		filepath.Join(home, ".claude", "settings.local.json"),
		filepath.Join(home, ".claude.json"),
	}
	if got := ClaudeCodeFiles(reg, runtime.GOOS, home, nil); !slices.Equal(got, want) {
		t.Errorf("files %q\nwant %q", got, want)
	}
	if got := ClaudeCodeFiles(reg, "windows", `C:\Users\u`, func(string) string { return "" }); len(got) != 3 {
		t.Errorf("windows files %q", got)
	}
	if got := ClaudeCodeFiles(&registry.Registry{}, "linux", home, nil); got != nil {
		t.Errorf("no surface: %q", got)
	}
}

func TestLines(t *testing.T) {
	e := ClaudeCodeEntries()[0]
	user := Target{File: "~/.claude/settings.json", Undo: "tokenhound hook uninstall --claude-code"}
	proj := Target{File: ".claude/settings.json", Where: ".claude/settings.json (project settings in this repo)", Undo: "tokenhound hook uninstall --claude-code --project"}
	tests := []struct {
		name string
		got  []string
		want []string
	}{
		{"wrote", InstallLines(user, Result{Created: true, Changes: []Change{{Entry: e, Kind: Added}}}), []string{
			"Wrote ~/.claude/settings.json: added the PreToolUse hook that checks Bash, Write, Edit, MultiEdit, NotebookEdit and MCP calls for AI keys.",
			"Undo: tokenhound hook uninstall --claude-code"}},
		{"project", InstallLines(proj, Result{Changes: []Change{{Entry: e, Kind: Added}}}), []string{
			"Updated .claude/settings.json (project settings in this repo): added the PreToolUse hook that checks Bash, Write, Edit, MultiEdit, NotebookEdit and MCP calls for AI keys.",
			"Undo: tokenhound hook uninstall --claude-code --project"}},
		{"stale", InstallLines(user, Result{Changes: []Change{{Entry: e, Kind: Updated, Field: FieldCommand}}}), []string{
			"Updated ~/.claude/settings.json: updated the PreToolUse hook command.", "Undo: tokenhound hook uninstall --claude-code"}},
		{"matcher", InstallLines(user, Result{Changes: []Change{{Entry: e, Kind: Updated, Field: FieldMatcher}}})[:1], []string{
			"Updated ~/.claude/settings.json: updated the PreToolUse hook matcher."}},
		{"dups", InstallLines(user, Result{Changes: []Change{{Entry: e, Kind: Updated, Field: FieldDuplicate}}})[:1], []string{
			"Updated ~/.claude/settings.json: removed duplicate PreToolUse hooks."}},
		{"already", InstallLines(user, Result{Changes: []Change{{Entry: e, Kind: Already}}}), []string{
			"Already installed: ~/.claude/settings.json runs tokenhound hook run --agent claude-code before each tool call."}},
		{"removed", UninstallLines(user, Result{Changes: []Change{{Entry: e, Kind: Removed}}}), []string{
			"Removed the TokenHound PreToolUse hook from ~/.claude/settings.json."}},
		{"not installed", UninstallLines(proj, Result{Changes: []Change{{Entry: e, Kind: NotInstalled}}}), []string{
			"Not installed: no TokenHound hook in .claude/settings.json."}},
		{"malformed json", []string{MalformedLine(user.File, &MalformedError{Line: 3, Col: 5})}, []string{
			"Cannot change ~/.claude/settings.json: not valid JSON (line 3, column 5). Fix the file, then run again."}},
		{"malformed key", []string{MalformedLine(user.File, &MalformedError{Problem: "hooks.PreToolUse is not a list"})}, []string{
			"Cannot change ~/.claude/settings.json: hooks.PreToolUse is not a list. Fix the file, then run again."}},
	}
	for _, tt := range tests {
		if !slices.Equal(tt.got, tt.want) {
			t.Errorf("%s:\n got %q\nwant %q", tt.name, tt.got, tt.want)
		}
	}
	if (&MalformedError{Problem: "x"}).Error() == "" {
		t.Error("empty error text")
	}
}

func TestResolveCommandPathLink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need privileges on Windows")
	}
	dir := t.TempDir()
	real := filepath.Join(dir, "Cellar", "tokenhound", "1.0.0", "bin", "tokenhound")
	link := filepath.Join(dir, "bin", "tokenhound")
	other := filepath.Join(dir, "other", "tokenhound")
	for _, p := range []string{real, other} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	// The PATH link to the running binary wins over the versioned path.
	if got, missing := ResolveCommand(real, []string{other, link}); got != link || missing {
		t.Errorf("got %q %v, want %q", got, missing, link)
	}
	// Another file on PATH does not replace the running binary.
	if got, _ := ResolveCommand(real, []string{other}); got != real {
		t.Errorf("got %q, want %q", got, real)
	}
	// A link inside a cache directory is not used.
	cached := filepath.Join(dir, "_npx", "1", "tokenhound")
	if err := os.MkdirAll(filepath.Dir(cached), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, cached); err != nil {
		t.Fatal(err)
	}
	if got, _ := ResolveCommand(real, []string{cached}); got != real {
		t.Errorf("cached link: got %q", got)
	}
}
