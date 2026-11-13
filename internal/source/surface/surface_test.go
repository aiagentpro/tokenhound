package surface_test

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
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
	if out := scan(t, source.Spec{Scope: source.ScopeMachine, Home: home}); len(out.chunks) != 0 || len(out.warns) != 0 {
		t.Errorf("non-regular files were read: %+v", out)
	}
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
parse: shell-history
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
