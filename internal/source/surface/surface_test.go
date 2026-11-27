package surface_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/aiagentpro/tokenhound/internal/candidate"
	"github.com/aiagentpro/tokenhound/internal/source"
	"github.com/aiagentpro/tokenhound/internal/source/surface"
	"github.com/aiagentpro/tokenhound/pkg/model"
)

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// scanOut is what a surface scan produced.
type scanOut struct {
	chunks []candidate.Chunk
	warns  []model.Warning
}

func scan(t *testing.T, spec source.Spec) scanOut {
	t.Helper()
	s, err := newSurface(spec)
	if err != nil {
		t.Fatal(err)
	}
	var out scanOut
	err = s.Scan(context.Background(), func(c candidate.Chunk) bool { out.chunks = append(out.chunks, c); return true },
		func(w model.Warning) { out.warns = append(out.warns, w) })
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// lineOf returns the file line a byte of a chunk reports, the way detect computes it.
func lineOf(c candidate.Chunk, i int) int {
	if c.Origin == nil {
		return strings.Count(string(c.Data[:i]), "\n") + 1
	}
	nl := c.Origin.Index.Newlines()
	return sort.SearchInts(nl, int(c.Origin.Offsets[i])) + 1
}

func unixOnly(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("uses unix paths")
	}
}

func TestMachineChunks(t *testing.T) {
	unixOnly(t)
	home := t.TempDir()
	write(t, filepath.Join(home, ".claude", "settings.json"), `{
  "permissions": {"allow": ["Bash(x)", "Bash(curl https://example.invalid/a-long-command)"]},
  "env": {"FIRST": "one-value",
          "SECOND": "two-value", "EMPTY": ""},
  "apiKeyHelper": "multi\nline\nhelper"
}`)
	out := scan(t, source.Spec{Scope: source.ScopeMachine, Home: home})
	if len(out.warns) != 0 {
		t.Fatalf("warnings = %+v", out.warns)
	}
	type row struct {
		field, data string
		line        []int // file line of each data line
	}
	var got []row
	for _, c := range out.chunks {
		if c.Location.Target != surface.MachineTarget || c.Location.Kind != model.LocationSurface ||
			c.Location.SurfaceID != "claude-code" || c.Location.Path != "~/.claude/settings.json" {
			t.Errorf("location = %+v", c.Location)
		}
		var perLine []int
		start := 0
		for i := 0; i <= len(c.Data); i++ {
			if i == len(c.Data) || c.Data[i] == '\n' {
				perLine = append(perLine, lineOf(c, start))
				start = i + 1
			}
		}
		got = append(got, row{c.Location.Field, string(c.Data), perLine})
	}
	want := []row{
		{"permissions.allow[1]", "Bash(curl https://example.invalid/a-long-command)", []int{2}},
		{"env", "FIRST=one-value\nSECOND=two-value", []int{3, 4}},
		{"apiKeyHelper", "multi line helper", []int{5}},
	}
	if len(got) != len(want) {
		t.Fatalf("chunks = %+v", got)
	}
	for i := range want {
		if got[i].field != want[i].field || got[i].data != want[i].data || !slices.Equal(got[i].line, want[i].line) {
			t.Errorf("chunk %d = %+v, want %+v", i, got[i], want[i])
		}
	}
	if len(out.chunks[0].Origin.Root) > 0 && strings.Trim(string(out.chunks[0].Origin.Root), "\n") != "" {
		t.Error("the shared root holds content, not only newlines")
	}
}

// TestMachineConfigDir: with CLAUDE_CONFIG_DIR outside home the Claude Code files are
// read there (settings, .claude.json and transcripts) and named
// $CLAUDE_CONFIG_DIR/...; the files under ~/.claude are not read.
func TestMachineConfigDir(t *testing.T) {
	unixOnly(t)
	home, moved := t.TempDir(), t.TempDir()
	write(t, filepath.Join(home, ".claude", "settings.json"), `{"env": {"OLD": "old-home-value"}}`)
	write(t, filepath.Join(moved, "settings.json"), `{"env": {"NEW": "moved-value"}}`)
	write(t, filepath.Join(moved, ".claude.json"), `{"mcpServers": {"s": {"env": {"K": "moved-json"}}}}`)
	write(t, filepath.Join(moved, "projects", "p", "s.jsonl"), `{"message":{"content":"moved transcript"}}`)
	getenv := func(k string) string {
		if k == surface.ClaudeConfigDirEnv {
			return moved
		}
		return ""
	}
	out := scan(t, source.Spec{Scope: source.ScopeMachine, Home: home, Getenv: getenv})
	if len(out.warns) != 0 {
		t.Fatalf("warnings = %+v", out.warns)
	}
	var got []string
	for _, c := range out.chunks {
		got = append(got, c.Location.Path+" "+string(c.Data))
	}
	slices.Sort(got)
	want := []string{
		"$CLAUDE_CONFIG_DIR/.claude.json K=moved-json",
		"$CLAUDE_CONFIG_DIR/projects/p/s.jsonl moved transcript",
		"$CLAUDE_CONFIG_DIR/settings.json NEW=moved-value",
	}
	if !slices.Equal(got, want) {
		t.Errorf("chunks = %q\nwant %q", got, want)
	}
	// A config dir below home keeps the "~/" form.
	inHome := filepath.Join(home, ".claude-work")
	write(t, filepath.Join(inHome, "settings.json"), `{"env": {"W": "work-value"}}`)
	out = scan(t, source.Spec{Scope: source.ScopeMachine, Home: home, Getenv: func(k string) string {
		if k == surface.ClaudeConfigDirEnv {
			return inHome
		}
		return ""
	}})
	if len(out.chunks) != 1 || out.chunks[0].Location.Path != "~/.claude-work/settings.json" {
		t.Errorf("chunks = %+v", out.chunks)
	}
}

func TestMachineSkipsMissingAndNonRegular(t *testing.T) {
	unixOnly(t)
	home := t.TempDir()
	if out := scan(t, source.Spec{Scope: source.ScopeMachine, Home: home}); len(out.chunks) != 0 || len(out.warns) != 0 {
		t.Errorf("empty home: %+v", out)
	}
	// ~/.claude is a directory where a file is expected, and ~/.claude.json is a symlink.
	write(t, filepath.Join(home, ".claude", "settings.json", "inner"), "x")
	target := filepath.Join(t.TempDir(), "real.json")
	write(t, target, `{"mcpServers": {"s": {"env": {"K": "a-long-secret-ish-value"}}}}`)
	if err := os.Symlink(target, filepath.Join(home, ".claude.json")); err != nil {
		t.Skip("symlinks are not available")
	}
	// Neither is read. Both exist, so each gets a file_unreadable warning and the
	// surface is reported unreadable rather than not installed.
	out := scan(t, source.Spec{Scope: source.ScopeMachine, Home: home})
	want := []model.Warning{
		{Code: model.CodeFileUnreadable, Location: "~/.claude.json", DetailCode: surface.DetailNotRegularFile},
		{Code: model.CodeFileUnreadable, Location: "~/.claude/settings.json", DetailCode: surface.DetailNotRegularFile},
	}
	sort.Slice(out.warns, func(i, j int) bool { return out.warns[i].Location < out.warns[j].Location })
	if len(out.chunks) != 0 || !slices.Equal(out.warns, want) {
		t.Errorf("non-regular files: %+v", out)
	}
	s, err := newSurface(source.Spec{Scope: source.ScopeMachine, Home: home})
	if err != nil {
		t.Fatal(err)
	}
	_ = s.Scan(context.Background(), func(candidate.Chunk) bool { return true }, func(model.Warning) {})
	if got := statusOf(s.(source.SurfaceReporter), "claude-code"); got != model.SurfaceUnreadable {
		t.Errorf("status = %q", got)
	}
}

// statusOf returns the status a source reports for a surface id.
func statusOf(r source.SurfaceReporter, id string) string {
	for _, st := range r.Surfaces() {
		if st.SurfaceID == id {
			return st.Status
		}
	}
	return ""
}

func TestMachineTranscriptsAreStreamedPerLine(t *testing.T) {
	unixOnly(t)
	home := t.TempDir()
	long := strings.Repeat("x", 400)
	write(t, filepath.Join(home, ".claude", "projects", "a", "s.jsonl"),
		`{"message":{"content":"first record value"}}`+"\n"+
			`{"message":{"content":"`+long+`"}}`+"\n"+
			"garbage\n"+
			"garbage again\n"+
			`{"message":{"content":["last record value"]}}`)
	write(t, filepath.Join(home, ".claude", "projects", "a", "notes.txt"), `{"message":{"content":"not a transcript"}}`)
	out := scan(t, source.Spec{Scope: source.ScopeMachine, Home: home, MaxBytes: 200})
	var fields []string
	for _, c := range out.chunks {
		fields = append(fields, c.Location.Field+"@"+string(rune('0'+lineOf(c, 0))))
	}
	if want := []string{"message.content@1", "message.content[0]@5"}; !slices.Equal(fields, want) {
		t.Errorf("chunks = %v, want %v", fields, want)
	}
	var codes []string
	for _, w := range out.warns {
		codes = append(codes, w.Code+" "+w.Location+" "+w.DetailCode)
	}
	p := "~/.claude/projects/a/s.jsonl"
	want := []string{"file_too_large " + p + " size_limit", "surface_parse_failed " + p + " parse_error"}
	if !slices.Equal(codes, want) {
		t.Errorf("warnings = %v, want %v", codes, want)
	}
}

func TestWindowsWithoutVariablesIsSilent(t *testing.T) {
	out := scan(t, source.Spec{Scope: source.ScopeMachine, GOOS: "windows", Home: `C:\Users\nobody-here`, Getenv: func(string) string { return "" }})
	if len(out.chunks) != 0 || len(out.warns) != 0 {
		t.Errorf("out = %+v", out)
	}
}

// notebookRows renders the chunks of a notebook scan as "cell/line field: data".
func notebookRows(out scanOut) []string {
	var rows []string
	for _, c := range out.chunks {
		rows = append(rows, fmt.Sprintf("%d/%d %s %s: %s", c.Location.Cell, lineOf(c, 0), c.Location.SurfaceID, c.Location.Field, c.Data))
	}
	return rows
}

func TestNotebookCheckpointCells(t *testing.T) {
	root := t.TempDir()
	cp := filepath.Join(root, "proj", "sub", ".ipynb_checkpoints")
	write(t, filepath.Join(cp, "a-checkpoint.ipynb"), `{"cells": [
  {"cell_type": "markdown", "source": ["# title line\n"]},
  {"cell_type": "code", "source": "x = 1", "outputs": []},
  {"cell_type": "code", "source": ["import os\n", "key = 'AAAAAAAAAAAA'\n"], "outputs": []},
  {"cell_type": "code", "source": "a1234567\nb1234567", "outputs": []},
  {"cell_type": "code", "source": [], "outputs": [
    {"output_type": "stream", "name": "stdout", "text": ["first\n", "out: BBBBBBBBBBBB\n"]},
    {"output_type": "error", "traceback": ["tb line CCCCCCCCCCCC"]}]}
], "nbformat": 4}`)
	// A normal notebook, not a checkpoint, is not read by this surface.
	write(t, filepath.Join(root, "proj", "sub", "a.ipynb"), `{"cells": [{"source": "plain notebook value"}]}`)
	out := scan(t, source.Spec{Scope: source.ScopeProject, Root: root})
	if len(out.warns) != 0 {
		t.Fatalf("warnings = %+v", out.warns)
	}
	want := []string{
		"1/1 jupyter source[0]: # title line",
		"3/1 jupyter source[0]: import os",
		"3/2 jupyter source[1]: key = 'AAAAAAAAAAAA'",
		"4/1 jupyter source[0]: a1234567",
		"4/2 jupyter source[1]: b1234567",
		"5/2 jupyter outputs[1]: out: BBBBBBBBBBBB",
		"5/3 jupyter outputs[2]: tb line CCCCCCCCCCCC",
	}
	if got := notebookRows(out); !slices.Equal(got, want) {
		t.Errorf("rows:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	for _, c := range out.chunks {
		if c.Location.Kind != model.LocationSurface || c.Location.Path != "proj/sub/.ipynb_checkpoints/a-checkpoint.ipynb" {
			t.Errorf("location = %+v", c.Location)
		}
	}
}

func TestNotebookOddAndCorrupt(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, ".ipynb_checkpoints", "odd-checkpoint.ipynb"),
		`{"cells": [7, {"source": 5, "outputs": "x"}, null, {"source": ["keepme-12345"], "outputs": [3, {"text": 4}]}]}`)
	write(t, filepath.Join(root, "sub", ".ipynb_checkpoints", "bad-checkpoint.ipynb"), `{"cells": [{"source": "truncated-value-123`)
	write(t, filepath.Join(root, "sub", ".ipynb_checkpoints", "nocells-checkpoint.ipynb"), `{"metadata": {}}`)
	out := scan(t, source.Spec{Scope: source.ScopeProject, Root: root})
	if got, want := notebookRows(out), []string{"4/1 jupyter source[0]: keepme-12345"}; !slices.Equal(got, want) {
		t.Errorf("rows = %v, want %v", got, want)
	}
	var warns []string
	for _, w := range out.warns {
		warns = append(warns, w.Code+" "+w.Location+" "+w.DetailCode)
	}
	want := []string{
		"surface_parse_failed sub/.ipynb_checkpoints/bad-checkpoint.ipynb parse_error",
		"surface_parse_failed sub/.ipynb_checkpoints/nocells-checkpoint.ipynb parse_error",
	}
	if !slices.Equal(warns, want) {
		t.Errorf("warnings = %v, want %v", warns, want)
	}
}

func TestNotebookSizeLimit(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, ".ipynb_checkpoints", "big-checkpoint.ipynb"), `{"cells": [{"source": "`+strings.Repeat("x", 300)+`"}]}`)
	out := scan(t, source.Spec{Scope: source.ScopeProject, Root: root, MaxBytes: 200})
	if len(out.chunks) != 0 || len(out.warns) != 1 || out.warns[0].Code != model.CodeFileTooLarge {
		t.Errorf("out = %+v", out)
	}
}

// TestMachineDesktopSurfaces reads one file of each new machine surface under a fake
// home, with comments in the jsonc ones, and checks the surface id, path, field and line.
func TestMachineDesktopSurfaces(t *testing.T) {
	unixOnly(t)
	home := t.TempDir()
	claude, code := ".config/Claude", ".config/Code/User"
	if runtime.GOOS == "darwin" {
		claude, code = "Library/Application Support/Claude", "Library/Application Support/Code/User"
	}
	write(t, filepath.Join(home, claude, "claude_desktop_config.json"), `{"mcpServers": {"s": {
  "args": ["--key", "arg-value-12345"],
  "env": {"K": "env-value-12345"}}}}`)
	write(t, filepath.Join(home, code, "mcp.json"), "// c\n{\n  /* c */ \"servers\": {\"x\": {\"headers\": {\"A\": \"hdr-value-12345\"},},},\n}")
	write(t, filepath.Join(home, code, "settings.json"), `{"mcp": {"servers": {"y": {"env": {"K": "set-value-12345"}}}}, "other": {"servers": {"z": {"env": {"K": "ignored-12345"}}}}}`)
	write(t, filepath.Join(home, ".gemini", "settings.json"), `{"mcpServers": {"g": {"env": {"K": "gem-value-12345"}}}}`)
	write(t, filepath.Join(home, ".gemini", ".env"), "A=1\nGEMINI_KEY=genv-value-12345\n")
	write(t, filepath.Join(home, ".codeium", "windsurf", "mcp_config.json"), `{"mcpServers": {"w": {"headers": {"K": "wind-value-12345"}}}}`)
	write(t, filepath.Join(home, ".jupyter", "jupyter_server_config.json"), `{"ServerApp": {"token": "tok-value-12345"}}`)
	write(t, filepath.Join(home, ".jupyter", "notes.txt"), `{"ServerApp": {"token": "not-json-config"}}`)
	out := scan(t, source.Spec{Scope: source.ScopeMachine, Home: home})
	if len(out.warns) != 0 {
		t.Fatalf("warnings = %+v", out.warns)
	}
	got := map[string]string{}
	for _, c := range out.chunks {
		got[c.Location.SurfaceID+" "+c.Location.Field] = strings.NewReplacer(
			"~/Library/Application Support/Claude", "~/.config/Claude", "~/Library/Application Support/Code", "~/.config/Code").
			Replace(c.Location.Path) + ":" + strconv.Itoa(lineOf(c, 0)) + ":" + string(c.Data)
	}
	want := map[string]string{
		"claude-desktop mcpServers.s.args[1]": "~/.config/Claude/claude_desktop_config.json:2:arg-value-12345",
		"claude-desktop mcpServers.s.env":     "~/.config/Claude/claude_desktop_config.json:3:K=env-value-12345",
		"vscode-mcp servers.x.headers":        "~/.config/Code/User/mcp.json:3:A=hdr-value-12345",
		"vscode-mcp mcp.servers.y.env":        "~/.config/Code/User/settings.json:1:K=set-value-12345",
		"gemini-cli mcpServers.g.env":         "~/.gemini/settings.json:1:K=gem-value-12345",
		"gemini-cli-env ":                     "~/.gemini/.env:1:A=1\nGEMINI_KEY=genv-value-12345",
		"windsurf mcpServers.w.headers":       "~/.codeium/windsurf/mcp_config.json:1:K=wind-value-12345",
		"jupyter-config ServerApp.token":      "~/.jupyter/jupyter_server_config.json:1:tok-value-12345",
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %q, want %q", k, got[k], v)
		}
	}
	if len(got) != len(want) {
		t.Errorf("chunks = %v", got)
	}
}

func TestNewErrors(t *testing.T) {
	for name, spec := range map[string]source.Spec{
		"no scope":       {},
		"bad scope":      {Scope: "x"},
		"no root":        {Scope: source.ScopeProject},
		"missing root":   {Scope: source.ScopeProject, Root: filepath.Join(t.TempDir(), "nope")},
		"root is a file": {Scope: source.ScopeProject, Root: writeFile(t)},
	} {
		if _, err := newSurface(spec); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	s, err := newSurface(source.Spec{Scope: source.ScopeProject, Root: t.TempDir()})
	if err != nil || s.Target().Kind != model.TargetRepo {
		t.Errorf("project source: %v %+v", err, s)
	}
	m, err := newSurface(source.Spec{Scope: source.ScopeMachine, Home: t.TempDir()})
	if err != nil || m.Target() != (model.Target{Kind: model.TargetMachine, ID: "local", Visibility: model.VisibilityUnknown}) {
		t.Errorf("machine source: %v %+v", err, m)
	}
}

func writeFile(t *testing.T) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "f")
	write(t, p, "x")
	return p
}

func TestStopsWhenEmitReturnsFalse(t *testing.T) {
	unixOnly(t)
	home := t.TempDir()
	write(t, filepath.Join(home, ".claude", "settings.json"), `{"permissions":{"allow":["long command one","long command two"]}}`)
	s, err := newSurface(source.Spec{Scope: source.ScopeMachine, Home: home})
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	err = s.Scan(context.Background(), func(candidate.Chunk) bool { n++; return false }, func(model.Warning) {})
	if err == nil || n != 1 {
		t.Errorf("err = %v after %d chunks", err, n)
	}
}

func TestSymlinkedGlobPrefixOutsideHomeIsNotRead(t *testing.T) {
	unixOnly(t)
	home := t.TempDir()
	outside := t.TempDir()
	write(t, filepath.Join(outside, "a", "s.jsonl"), `{"message":{"content":"a value outside home"}}`+"\n")
	if err := os.MkdirAll(filepath.Join(home, ".claude"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(home, ".claude", "projects")); err != nil {
		t.Skip("symlinks are not available")
	}
	out := scan(t, source.Spec{Scope: source.ScopeMachine, Home: home})
	if len(out.chunks) != 0 || len(out.warns) != 0 {
		t.Errorf("read through a symlink out of home: %+v", out)
	}
}

// runSource scans with a source and returns what it reported, statuses included.
func runSource(t *testing.T, spec source.Spec) (scanOut, map[string]string) {
	t.Helper()
	s, err := newSurface(spec)
	if err != nil {
		t.Fatal(err)
	}
	var out scanOut
	if err := s.Scan(context.Background(), func(c candidate.Chunk) bool { out.chunks = append(out.chunks, c); return true },
		func(w model.Warning) { out.warns = append(out.warns, w) }); err != nil {
		t.Fatal(err)
	}
	st := map[string]string{}
	for _, x := range s.(source.SurfaceReporter).Surfaces() {
		st[x.SurfaceID] = x.Status
	}
	return out, st
}

func TestStatuses(t *testing.T) {
	unixOnly(t)
	home := t.TempDir()
	// Before any scan every machine surface is not installed; the project-only dotenv is
	// not listed for the machine scope.
	_, st := runSource(t, source.Spec{Scope: source.ScopeMachine, Home: home})
	if st["codex"] != model.SurfaceNotInstalled || st["shell-history-zsh"] != model.SurfaceNotInstalled {
		t.Errorf("empty home statuses = %v", st)
	}
	if _, ok := st["dotenv"]; ok {
		t.Errorf("dotenv listed for the machine scope: %v", st)
	}
	// A corrupt file and an oversized one are still found.
	write(t, filepath.Join(home, ".codex", "config.toml"), "not = [valid\n")
	write(t, filepath.Join(home, ".codex", "auth.json"), strings.Repeat(" ", 4096)+"{}")
	out, st := runSource(t, source.Spec{Scope: source.ScopeMachine, Home: home, MaxBytes: 1024})
	if st["codex"] != model.SurfaceFound || st["codex-auth"] != model.SurfaceFound || len(out.warns) != 2 {
		t.Errorf("statuses = %v, warnings = %+v", st, out.warns)
	}
	// A directory where a file is expected: unreadable. A glob that matches a file: found.
	write(t, filepath.Join(home, ".zsh_history", "inner"), "x")
	write(t, filepath.Join(home, ".codex", "sessions", "a", "s.jsonl"), `{"payload":{"x":"abcdefghijklmnop"}}`+"\n")
	_, st = runSource(t, source.Spec{Scope: source.ScopeMachine, Home: home})
	if st["shell-history-zsh"] != model.SurfaceUnreadable || st["codex-transcripts"] != model.SurfaceFound {
		t.Errorf("statuses = %v", st)
	}
}

func TestPermissionDeniedIsUnreadable(t *testing.T) {
	unixOnly(t)
	if os.Geteuid() == 0 {
		t.Skip("root reads every file")
	}
	home := t.TempDir()
	p := filepath.Join(home, ".bash_history")
	write(t, p, "ls\n")
	if err := os.Chmod(p, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(p, 0o600) })
	out, st := runSource(t, source.Spec{Scope: source.ScopeMachine, Home: home})
	want := model.Warning{Code: model.CodeFileUnreadable, Location: "~/.bash_history", DetailCode: "permission_denied"}
	if st["shell-history-bash"] != model.SurfaceUnreadable || len(out.warns) != 1 || out.warns[0] != want {
		t.Errorf("status = %v, warnings = %+v", st, out.warns)
	}
}

func TestShellHistoryChunks(t *testing.T) {
	unixOnly(t)
	home := t.TempDir()
	write(t, filepath.Join(home, ".zsh_history"), ": 1700000000:0;cd /tmp/work\n: 1700000001:0;export OPENAI_API_KEY=sk-test-abcdefgh\n")
	out, st := runSource(t, source.Spec{Scope: source.ScopeMachine, Home: home})
	if len(out.warns) != 0 || st["shell-history-zsh"] != model.SurfaceFound {
		t.Fatalf("warnings = %+v, statuses = %v", out.warns, st)
	}
	var fields []string
	for _, c := range out.chunks {
		fields = append(fields, c.Location.Field+"@"+strconv.Itoa(lineOf(c, 0))+":"+c.Location.SurfaceID)
	}
	want := []string{"commands[0]@1:shell-history-zsh", "commands[1]@2:shell-history-zsh"}
	if !slices.Equal(fields, want) {
		t.Errorf("chunks = %v, want %v", fields, want)
	}
	if string(out.chunks[1].Data) != "export OPENAI_API_KEY=sk-test-abcdefgh" {
		t.Errorf("chunk data = %q", out.chunks[1].Data)
	}
}

func TestDotenvPartialParseWarnsOnce(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, ".env"), "FOO\nBAR\nKEY=some-long-value-1\nlone='open\n")
	write(t, filepath.Join(root, "sub", ".env.local"), "OK=another-long-value\n")
	out, st := runSource(t, source.Spec{Scope: source.ScopeProject, Root: root, Home: t.TempDir()})
	want := []model.Warning{{Code: model.CodeSurfaceParseFailed, Location: ".env", DetailCode: surface.DetailPartialParse}}
	if !slices.Equal(out.warns, want) {
		t.Errorf("warnings = %+v, want %+v", out.warns, want)
	}
	if len(out.chunks) != 2 || st["dotenv"] != model.SurfaceFound || st["codex"] != "" {
		t.Errorf("chunks = %d, statuses = %v", len(out.chunks), st)
	}
	if string(out.chunks[0].Data) != "KEY=some-long-value-1" {
		t.Errorf("data = %q", out.chunks[0].Data)
	}
}

func TestProjectWalkSkipsNodeModulesAndStopsAtBudget(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, "node_modules", "pkg", ".env"), "A=value-in-node-modules\n")
	write(t, filepath.Join(root, "deep", "node_modules", ".npmrc"), "x=value-in-node-modules\n")
	write(t, filepath.Join(root, ".git", ".env"), "A=value-in-dot-git-dir\n")
	write(t, filepath.Join(root, "app", ".env"), "A=value-in-the-app-dir\n")
	out, _ := runSource(t, source.Spec{Scope: source.ScopeProject, Root: root, Home: t.TempDir()})
	if len(out.chunks) != 1 || out.chunks[0].Location.Path != "app/.env" || len(out.warns) != 0 {
		t.Errorf("chunks = %+v warnings = %+v", out.chunks, out.warns)
	}
	// A budget below the tree size stops the walk with one warning.
	for i := range 20 {
		write(t, filepath.Join(root, "bulk", strconv.Itoa(i), "f.txt"), "x")
	}
	out, _ = runSource(t, source.Spec{Scope: source.ScopeProject, Root: root, Home: t.TempDir(), MaxWalkEntries: 5})
	want := []model.Warning{{Code: model.CodeSurfaceParseFailed, Location: ".", DetailCode: surface.DetailWalkLimit}}
	if !slices.Equal(out.warns, want) {
		t.Errorf("warnings = %+v, want %+v", out.warns, want)
	}
}

func TestMachineWalkStopsAtBudget(t *testing.T) {
	unixOnly(t)
	home := t.TempDir()
	for i := range 20 {
		write(t, filepath.Join(home, ".codex", "sessions", strconv.Itoa(i), "s.jsonl"), `{"payload":{"x":"abcdefghijklmnop"}}`+"\n")
	}
	out, _ := runSource(t, source.Spec{Scope: source.ScopeMachine, Home: home, MaxWalkEntries: 6})
	want := model.Warning{Code: model.CodeSurfaceParseFailed, Location: "~/.codex/sessions", DetailCode: surface.DetailWalkLimit}
	if len(out.warns) != 1 || out.warns[0] != want || len(out.chunks) == 0 || len(out.chunks) >= 20 {
		t.Errorf("chunks = %d, warnings = %+v", len(out.chunks), out.warns)
	}
}

func TestProjectRootAtHomeIsSkipped(t *testing.T) {
	home := t.TempDir()
	write(t, filepath.Join(home, ".env"), "A=value-in-the-home-dir\n")
	for name, spec := range map[string]source.Spec{
		"explicit home": {Scope: source.ScopeProject, Root: home, Home: home},
	} {
		out, st := runSource(t, spec)
		if len(out.chunks) != 0 || len(out.warns) != 0 || len(st) != 0 {
			t.Errorf("%s: chunks=%d warns=%v statuses=%v", name, len(out.chunks), out.warns, st)
		}
	}
	// Another root under the same home is still read.
	sub := filepath.Join(home, "proj")
	write(t, filepath.Join(sub, ".env"), "A=value-in-the-sub-dir\n")
	if out, _ := runSource(t, source.Spec{Scope: source.ScopeProject, Root: sub, Home: home}); len(out.chunks) != 1 {
		t.Errorf("sub root chunks = %d", len(out.chunks))
	}
}

// TestMachineConfigDirRelativeWarns: a relative CLAUDE_CONFIG_DIR gives one
// surface_parse_failed warning (location CLAUDE_CONFIG_DIR, detail
// config_dir_relative) and the ~/.claude files are read.
func TestMachineConfigDirRelativeWarns(t *testing.T) {
	unixOnly(t)
	home := t.TempDir()
	write(t, filepath.Join(home, ".claude", "settings.json"), `{"env": {"A": "home-value"}}`)
	getenv := func(k string) string {
		if k == surface.ClaudeConfigDirEnv {
			return "relative/claude"
		}
		return ""
	}
	out := scan(t, source.Spec{Scope: source.ScopeMachine, Home: home, Getenv: getenv})
	if len(out.warns) != 1 || out.warns[0].Code != model.CodeSurfaceParseFailed ||
		out.warns[0].Location != surface.ClaudeConfigDirEnv || out.warns[0].DetailCode != surface.DetailConfigDirRelative {
		t.Errorf("warnings = %+v", out.warns)
	}
	if len(out.chunks) != 1 || out.chunks[0].Location.Path != "~/.claude/settings.json" {
		t.Errorf("chunks = %+v", out.chunks)
	}
	// Unset or absolute: no warning.
	out = scan(t, source.Spec{Scope: source.ScopeMachine, Home: home})
	if len(out.warns) != 0 {
		t.Errorf("unset: warnings = %+v", out.warns)
	}
}
