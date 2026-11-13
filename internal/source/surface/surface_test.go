package surface_test

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/aiagentpro/tokenhound/internal/candidate"
	"github.com/aiagentpro/tokenhound/internal/registry"
	"github.com/aiagentpro/tokenhound/internal/source"
	"github.com/aiagentpro/tokenhound/internal/source/surface"
	"github.com/aiagentpro/tokenhound/model"
	regdata "github.com/aiagentpro/tokenhound/registry"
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
	s, err := surface.New(spec)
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
	s, err := surface.New(source.Spec{Scope: source.ScopeMachine, Home: home})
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

// registryWith returns the embedded registry with extra files added.
func registryWith(t *testing.T, extra map[string]string) *registry.Registry {
	t.Helper()
	m := fstest.MapFS{}
	err := fs.WalkDir(regdata.FS, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := fs.ReadFile(regdata.FS, p)
		m[p] = &fstest.MapFile{Data: b}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	for p, c := range extra {
		m[p] = &fstest.MapFile{Data: []byte(c)}
	}
	r, _, err := registry.Load(m)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestUnsupportedFormatWarns(t *testing.T) {
	unixOnly(t)
	reg := registryWith(t, map[string]string{
		"surfaces/shell-test.yaml": `id: shell-test
name: Shell test
paths:
  macos: ["~/.hist"]
  linux: ["~/.hist"]
  windows: ['%USERPROFILE%\.hist']
parse: ipynb
fields: []
docs_url: https://example.com/h
`,
	})
	empty := scan(t, source.Spec{Scope: source.ScopeMachine, Home: t.TempDir(), Registry: reg})
	if len(empty.warns) != 0 {
		t.Errorf("a missing agent warned: %+v", empty.warns)
	}
	home := t.TempDir()
	write(t, filepath.Join(home, ".hist"), "x")
	out := scan(t, source.Spec{Scope: source.ScopeMachine, Home: home, Registry: reg})
	want := model.Warning{Code: model.CodeSurfaceParseFailed, Location: "shell-test", DetailCode: surface.DetailUnsupportedFormat}
	if len(out.warns) != 1 || out.warns[0] != want {
		t.Errorf("warnings = %+v, want %+v", out.warns, want)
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
		if _, err := surface.New(spec); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	s, err := surface.New(source.Spec{Scope: source.ScopeProject, Root: t.TempDir()})
	if err != nil || s.Target().Kind != model.TargetRepo {
		t.Errorf("project source: %v %+v", err, s)
	}
	m, err := surface.New(source.Spec{Scope: source.ScopeMachine, Home: t.TempDir()})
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
	s, err := surface.New(source.Spec{Scope: source.ScopeMachine, Home: home})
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
	s, err := surface.New(spec)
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
	write(t, filepath.Join(home, ".zsh_history"), ": 1700000000:0;cd /tmp/work\n: 1700000001:0;export OPENAI_API_KEY=sk-test-abcdefgh\nBAD LINE\x00 x\n")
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
