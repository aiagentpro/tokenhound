package fs

import (
	"bytes"
	"context"
	"errors"
	iofs "io/fs"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"testing/fstest"

	"github.com/aiagentpro/tokenhound/internal/candidate"
	"github.com/aiagentpro/tokenhound/internal/source"
	"github.com/aiagentpro/tokenhound/internal/warnx"
	"github.com/aiagentpro/tokenhound/pkg/model"
)

// failFS fails to open the listed names with fs.ErrPermission.
type failFS struct {
	iofs.FS
	fail map[string]bool
}

func (f failFS) Open(name string) (iofs.File, error) {
	if f.fail[name] {
		return nil, &iofs.PathError{Op: "open", Path: name, Err: iofs.ErrPermission}
	}
	return f.FS.Open(name)
}

type collected struct {
	paths []string
	locs  []model.Location
	warns []model.Warning
}

func scan(t *testing.T, s source.Source) collected {
	t.Helper()
	var c collected
	err := s.Scan(context.Background(), func(ch candidate.Chunk) bool {
		c.paths = append(c.paths, ch.Location.Path)
		c.locs = append(c.locs, ch.Location)
		return true
	}, func(w model.Warning) { c.warns = append(c.warns, w) })
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	return c
}

func newFS(t *testing.T, spec source.Spec) source.Source {
	t.Helper()
	f, ok := source.Lookup(Name)
	if !ok {
		t.Fatal("fs adapter not registered")
	}
	s, err := f(spec)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestWalkRules(t *testing.T) {
	m := fstest.MapFS{
		".git/config":       {Data: []byte("[core]\n\tbare = false\n[remote \"origin\"]\n\turl = git@github.com:Acme/Repo.git\n\tfetch = +refs/heads/*:refs/remotes/origin/*\n")},
		".git/objects/x":    {Data: []byte("key in git dir")},
		"a.env":             {Data: []byte("A=1")},
		"b/c.txt":           {Data: []byte("c")},
		"sub/x.zip":         {Data: []byte("PK\x03\x04 not expanded")},
		"sub/.git/HEAD":     {Data: []byte("ref: refs/heads/main")},
		"sub/deeper/.git":   {Data: []byte("gitdir: elsewhere")},
		"link":              {Mode: iofs.ModeSymlink, Data: []byte("a.env")},
		"bad.txt":           {Data: []byte("x")},
		"locked/inside.txt": {Data: []byte("x")},
		"pipe":              {Mode: iofs.ModeNamedPipe},
	}
	s := newFS(t, source.Spec{Path: "repo", FS: failFS{FS: m, fail: map[string]bool{"bad.txt": true, "locked": true}}})
	want := model.Target{Kind: model.TargetRepo, ID: "github.com/acme/repo", Visibility: model.VisibilityUnknown}
	if s.Target() != want || s.Name() != "repo" {
		t.Errorf("target %+v name %q", s.Target(), s.Name())
	}
	c := scan(t, s)
	if wantPaths := []string{"a.env", "b/c.txt", "sub/x.zip"}; !slices.Equal(c.paths, wantPaths) {
		t.Errorf("paths = %v, want %v", c.paths, wantPaths)
	}
	for _, l := range c.locs {
		if l.Target != want || l.Kind != model.LocationFile || l.Line != 0 || l.Column != 0 {
			t.Errorf("location = %+v", l)
		}
	}
	wantWarns := []model.Warning{
		{Code: model.CodeFileUnreadable, Location: "bad.txt", DetailCode: warnx.DetailPermissionDenied},
		{Code: model.CodeFileUnreadable, Location: "locked", DetailCode: warnx.DetailPermissionDenied},
	}
	if !slices.Equal(c.warns, wantWarns) {
		t.Errorf("warnings = %v, want %v", c.warns, wantWarns)
	}
}

func TestNormalizeRemote(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"git@github.com:Acme/Repo.git", "github.com/acme/repo"},
		{"https://github.com/acme/repo.git", "github.com/acme/repo"},
		{"https://user:pass@GitHub.com:8443/Acme/Repo.git/?x=1#frag", "github.com/acme/repo"},
		{"ssh://git@gitlab.example.com:2222/group/sub/proj.git", "gitlab.example.com/group/sub/proj"},
		{"git://example.org/a/b", "example.org/a/b"},
		{"github.com:acme/repo.git?ref=main", "github.com/acme/repo"},
		{"file:///srv/git/repo.git", ""},
		{"/srv/git/repo.git", ""},
		{"../relative/repo", ""},
		{`C:\repos\x`, ""},
		{"https://github.com/", ""},
		{"", ""},
		{"https://bad host/%zz", ""},
	} {
		if got := normalizeRemote(tc.in); got != tc.want {
			t.Errorf("normalizeRemote(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestOriginSection(t *testing.T) {
	for _, tc := range []struct {
		cfg, want string
	}{
		{"[remote \"upstream\"]\nurl = https://github.com/up/x\n[remote \"origin\"]\n  URL = \"https://github.com/me/x\"\n", "github.com/me/x"},
		{"# comment\n; other\n[Remote \"origin\"]\n\tpushurl = x\n\turl=https://h.example/o/r\n", "h.example/o/r"},
		{"[remote \"upstream\"]\nurl = https://github.com/up/x\n", ""},
		{"[remote origin\nurl = https://github.com/up/x\n", ""},
		{"url = https://github.com/up/x\n", ""},
	} {
		m := fstest.MapFS{".git/config": {Data: []byte(tc.cfg)}, "f": {Data: []byte("x")}}
		s := newFS(t, source.Spec{Path: "dir/base", FS: m})
		want := tc.want
		if want == "" {
			want = "base"
		}
		if got := s.Target().ID; got != want {
			t.Errorf("config %q: target id %q, want %q", tc.cfg, got, want)
		}
	}
}

func TestGitFileAndCommondir(t *testing.T) {
	m := fstest.MapFS{
		".git":                                {Data: []byte("gitdir: gitdirs/main/worktrees/wt\n")},
		"gitdirs/main/worktrees/wt/HEAD":      {Data: []byte("ref: x")},
		"gitdirs/main/worktrees/wt/commondir": {Data: []byte("../..\n")},
		"gitdirs/main/config":                 {Data: []byte("[remote \"origin\"]\nurl = https://github.com/Org/WT.git\n")},
	}
	if got := newFS(t, source.Spec{Path: "wt", FS: m}).Target().ID; got != "github.com/org/wt" {
		t.Errorf("worktree target id = %q", got)
	}
	m2 := fstest.MapFS{".git": {Data: []byte("not a gitdir line")}}
	if got := newFS(t, source.Spec{Path: "x/plain", FS: m2}).Target().ID; got != "plain" {
		t.Errorf("bad .git file target id = %q", got)
	}
	m3 := fstest.MapFS{".git": {Data: []byte("gitdir: /abs/elsewhere")}}
	if got := newFS(t, source.Spec{Path: "abs", FS: m3}).Target().ID; got != "abs" {
		t.Errorf("absolute gitdir in an injected fs: target id = %q", got)
	}
}

func TestOSDirectory(t *testing.T) {
	dir := t.TempDir()
	write := func(rel, content string) {
		p := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(".git/config", "[remote \"origin\"]\n\turl = git@github.com:Acme/Repo.git\n")
	write(".git/keyed", "x")
	write("a.env", "A=1")
	write("b/c.txt", "c")
	symlinked := false
	if err := os.Symlink(filepath.Join(dir, "a.env"), filepath.Join(dir, "link.env")); err == nil {
		symlinked = true
	}
	s := newFS(t, source.Spec{Path: dir})
	if s.Target().ID != "github.com/acme/repo" {
		t.Errorf("target id = %q", s.Target().ID)
	}
	c := scan(t, s)
	if want := []string{"a.env", "b/c.txt"}; !slices.Equal(c.paths, want) {
		t.Errorf("paths = %v, want %v (symlink created: %v)", c.paths, want, symlinked)
	}

	// A file path scans that one file with its parent as the root.
	one := newFS(t, source.Spec{Path: filepath.Join(dir, "b", "c.txt")})
	if c := scan(t, one); !slices.Equal(c.paths, []string{"c.txt"}) {
		t.Errorf("single file paths = %v", c.paths)
	}
	if one.Target().ID != "b" {
		t.Errorf("single file target id = %q", one.Target().ID)
	}

	// Without a remote, the target id is the directory base name.
	plain := t.TempDir()
	if got := newFS(t, source.Spec{Path: plain}).Target().ID; got != filepath.Base(plain) {
		t.Errorf("no-remote target id = %q", got)
	}

	// A worktree .git file with an absolute gitdir.
	wt := t.TempDir()
	if err := os.WriteFile(filepath.Join(wt, ".git"), []byte("gitdir: "+filepath.Join(dir, ".git")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := newFS(t, source.Spec{Path: wt}).Target().ID; got != "github.com/acme/repo" {
		t.Errorf("absolute gitdir target id = %q", got)
	}
}

func TestNewErrors(t *testing.T) {
	if _, err := New(source.Spec{}); !errors.Is(err, ErrNoPath) {
		t.Errorf("New(empty) = %v", err)
	}
	if _, err := New(source.Spec{Path: filepath.Join(t.TempDir(), "missing")}); !errors.Is(err, iofs.ErrNotExist) {
		t.Errorf("New(missing) = %v", err)
	}
}

func TestStopping(t *testing.T) {
	m := fstest.MapFS{"a": {Data: []byte("a")}, "b": {Data: []byte("b")}}
	s := newFS(t, source.Spec{Path: "r", FS: m})
	n := 0
	err := s.Scan(context.Background(), func(candidate.Chunk) bool { n++; return false }, func(model.Warning) {})
	if !errors.Is(err, context.Canceled) || n != 1 {
		t.Errorf("emit false: err %v after %d emits", err, n)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := s.Scan(ctx, func(candidate.Chunk) bool { return true }, func(model.Warning) {}); !errors.Is(err, context.Canceled) {
		t.Errorf("canceled ctx: err %v", err)
	}

	dir := t.TempDir()
	f := filepath.Join(dir, "one.txt")
	if err := os.WriteFile(f, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	one := newFS(t, source.Spec{Path: f})
	if err := one.Scan(context.Background(), func(candidate.Chunk) bool { return false }, func(model.Warning) {}); !errors.Is(err, context.Canceled) {
		t.Errorf("single file emit false: err %v", err)
	}
	if err := os.Remove(f); err != nil {
		t.Fatal(err)
	}
	var warns []model.Warning
	if err := one.Scan(context.Background(), func(candidate.Chunk) bool { return true }, func(w model.Warning) { warns = append(warns, w) }); err != nil {
		t.Fatal(err)
	}
	if len(warns) != 1 || warns[0] != (model.Warning{Code: model.CodeFileUnreadable, Location: "one.txt", DetailCode: warnx.DetailNotFound}) {
		t.Errorf("vanished file warnings = %v", warns)
	}
}

// shrinkFS reports every file as 1 byte long, so the read-time check must catch a
// file that grew after its size was taken.
type shrinkFS struct{ iofs.FS }

type shrinkFile struct{ iofs.File }

type shrinkInfo struct{ iofs.FileInfo }

func (shrinkInfo) Size() int64 { return 1 }

func (f shrinkFile) Stat() (iofs.FileInfo, error) {
	info, err := f.File.Stat()
	if err != nil {
		return nil, err
	}
	return shrinkInfo{info}, nil
}

func (s shrinkFS) Open(name string) (iofs.File, error) {
	f, err := s.FS.Open(name)
	if err != nil {
		return nil, err
	}
	if info, err := f.Stat(); err == nil && info.IsDir() {
		return f, nil // keep ReadDir for the walk
	}
	return shrinkFile{f}, nil
}

func TestMaxBytes(t *testing.T) {
	files := fstest.MapFS{
		"big.txt":   {Data: bytes.Repeat([]byte("a"), 100)},
		"exact.txt": {Data: bytes.Repeat([]byte("a"), 64)},
		"small.txt": {Data: []byte("x")},
	}
	tooLarge := model.Warning{Code: model.CodeFileTooLarge, Location: "big.txt", DetailCode: source.DetailSizeLimit}
	for name, fsys := range map[string]iofs.FS{"stat": files, "grew": shrinkFS{files}} {
		t.Run(name, func(t *testing.T) {
			c := scan(t, newFS(t, source.Spec{Path: "repo", FS: fsys, MaxBytes: 64}))
			if !slices.Equal(c.paths, []string{"exact.txt", "small.txt"}) || !slices.Equal(c.warns, []model.Warning{tooLarge}) {
				t.Errorf("paths = %v warnings = %v", c.paths, c.warns)
			}
		})
	}
	// The default limit is 10 MiB.
	if (source.Spec{}).Limit() != source.DefaultMaxBytes || (source.Spec{MaxBytes: -1}).Limit() != 10<<20 {
		t.Error("default limit")
	}
	c := scan(t, newFS(t, source.Spec{Path: "repo", FS: files}))
	if len(c.paths) != 3 || len(c.warns) != 0 {
		t.Errorf("default limit: paths = %v warnings = %v", c.paths, c.warns)
	}
	// A single named file over the limit is skipped too.
	dir := t.TempDir()
	p := filepath.Join(dir, "one.txt")
	if err := os.WriteFile(p, bytes.Repeat([]byte("a"), 10), 0o600); err != nil {
		t.Fatal(err)
	}
	c = scan(t, newFS(t, source.Spec{Path: p, MaxBytes: 5}))
	if len(c.paths) != 0 || len(c.warns) != 1 || c.warns[0].Code != model.CodeFileTooLarge || c.warns[0].Location != "one.txt" {
		t.Errorf("single file: paths = %v warnings = %v", c.paths, c.warns)
	}
}

func TestBinaryFilesAreSkippedAndCounted(t *testing.T) {
	text := bytes.Repeat([]byte("a"), 9000)
	files := fstest.MapFS{
		// NUL at byte 100, text with a key after byte 9000: skipped.
		"early.bin": {Data: append(append(bytes.Repeat([]byte("a"), 100), 0), append(text, []byte("\nkey=late")...)...)},
		// First NUL at byte 9000: scanned as text.
		"late.txt": {Data: append(append([]byte{}, text...), 0, 'x')},
		// A binary file over the limit is a quiet skip, not file_too_large.
		"huge.bin":  {Data: append([]byte{0}, bytes.Repeat([]byte("a"), 200)...)},
		"plain.txt": {Data: []byte("hello")},
		// A notebook is parsed by the notebook reader, not sniffed.
		"nb.ipynb": {Data: []byte("{\"cells\": [{\"source\": \"x = 1\\u0000\"}]}")},
	}
	src := newFS(t, source.Spec{Path: "repo", FS: files, MaxBytes: 100000})
	c := scan(t, src)
	if !slices.Equal(c.paths, []string{"late.txt", "nb.ipynb", "plain.txt"}) || len(c.warns) != 0 {
		t.Errorf("paths = %v warnings = %v", c.paths, c.warns)
	}
	if n := src.(source.BinaryReporter).BinarySkipped(); n != 2 {
		t.Errorf("BinarySkipped = %d, want 2", n)
	}
	// Over the limit and binary: skipped as binary, no warning.
	src = newFS(t, source.Spec{Path: "repo", FS: files, MaxBytes: 64})
	c = scan(t, src)
	if len(c.warns) == 0 || src.(source.BinaryReporter).BinarySkipped() != 2 {
		t.Errorf("limit 64: warnings = %v, binary = %d", c.warns, src.(source.BinaryReporter).BinarySkipped())
	}
	for _, w := range c.warns {
		if w.Location == "huge.bin" || w.Location == "early.bin" {
			t.Errorf("binary file warned: %+v", w)
		}
	}
}

func TestCorruptNotebookWithNULIsNotSniffed(t *testing.T) {
	files := fstest.MapFS{"bad.ipynb": {Data: []byte("{\"cells\": [{\"source\": \"x\x00 broken")}}
	src := newFS(t, source.Spec{Path: "repo", FS: files})
	c := scan(t, src)
	if !slices.Equal(c.paths, []string{"bad.ipynb"}) || len(c.warns) != 1 || c.warns[0].Code != model.CodeNotebookParseFailed {
		t.Errorf("paths = %v warnings = %v", c.paths, c.warns)
	}
	if n := src.(source.BinaryReporter).BinarySkipped(); n != 0 {
		t.Errorf("BinarySkipped = %d, want 0", n)
	}
}

// TestPathPrefix: the root relative to the nearest ancestor with a .git entry (a
// directory or a worktree file), "" at that top level, outside git and for a
// Spec.FS tree.
func TestPathPrefix(t *testing.T) {
	top := t.TempDir()
	mk := func(p string) string {
		t.Helper()
		d := filepath.Join(top, filepath.FromSlash(p))
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		return d
	}
	mk(".git")
	sub := mk("sub/dir")
	wt := mk("wt/inner")
	if err := os.WriteFile(filepath.Join(top, "wt", ".git"), []byte("gitdir: ../.git/worktrees/wt\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "a.env"), []byte("x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	for _, tc := range []struct{ path, want string }{
		{top, ""},
		{sub, "sub/dir"},
		{filepath.Join(sub, "a.env"), "sub/dir"},
		{wt, "inner"},
		{outside, ""},
	} {
		src, err := New(source.Spec{Path: tc.path})
		if err != nil {
			t.Fatal(err)
		}
		if got := src.(*Source).PathPrefix(); got != tc.want {
			t.Errorf("PathPrefix(%s) = %q, want %q", tc.path, got, tc.want)
		}
	}
	src, err := New(source.Spec{Path: "x", FS: fstest.MapFS{}})
	if err != nil {
		t.Fatal(err)
	}
	if got := src.(*Source).PathPrefix(); got != "" {
		t.Errorf("Spec.FS prefix = %q", got)
	}
}
