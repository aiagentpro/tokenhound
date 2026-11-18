// Package fs is the working tree source adapter ("fs"): it walks a directory, or reads
// one file, and emits each regular file as one chunk. A .ipynb file is emitted as one
// chunk per notebook cell source and cell outputs (see Source.notebook). It reads plain
// files only (no archive expansion), skips .git at any depth and never follows symlinks inside the
// tree; an explicitly named root path is followed.
//
// Inside a git work tree, with git available, it reads what git would commit (tracked
// files plus untracked files that are not ignored) instead of walking, unless
// Spec.IncludeIgnored is set.
package fs

import (
	"bytes"
	"context"
	"errors"
	"io"
	iofs "io/fs"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync/atomic"

	"github.com/aiagentpro/tokenhound/internal/candidate"
	"github.com/aiagentpro/tokenhound/internal/gitx"
	"github.com/aiagentpro/tokenhound/internal/source"
	"github.com/aiagentpro/tokenhound/internal/source/surface/parse"
	"github.com/aiagentpro/tokenhound/internal/warnx"
	"github.com/aiagentpro/tokenhound/pkg/model"
)

// Name is the adapter name.
const Name = "fs"

func init() { source.Register(Name, New) }

// ErrNoPath is returned for a spec without a path.
var ErrNoPath = errors.New("fs source: no path")

// Source walks one directory tree, or reads one file, under a target root.
type Source struct {
	fsys   iofs.FS
	only   string // when set, the single slash path to read instead of walking
	name   string
	target model.Target
	limit  int64

	// dir is the OS directory of the root; empty when spec.FS replaces the file system.
	dir            string
	includeIgnored bool
	git            *gitx.Git
	// binary counts the files skipped because of a NUL byte in their first 8 KiB.
	binary atomic.Int64
	// prefix is the slash path of the root relative to the enclosing git top level.
	prefix string
}

// New returns the fs source for spec.Path. With spec.FS set, that file system is the
// target root and spec.Path is only the display name. Otherwise a directory path is
// the root, and a file path is read alone with its parent directory as the root.
func New(spec source.Spec) (source.Source, error) {
	if spec.Path == "" {
		return nil, ErrNoPath
	}
	s := &Source{name: filepath.ToSlash(spec.Path), limit: spec.Limit(),
		includeIgnored: spec.IncludeIgnored, git: gitx.New(spec.GitConfig)}
	var (
		root string
		read func(string) ([]byte, error)
	)
	if spec.FS != nil {
		s.fsys = spec.FS
		root = spec.Path
		read = func(p string) ([]byte, error) {
			if filepath.IsAbs(p) || !iofs.ValidPath(p) {
				return nil, iofs.ErrNotExist
			}
			return iofs.ReadFile(spec.FS, p)
		}
	} else {
		abs, err := filepath.Abs(spec.Path)
		if err != nil {
			return nil, err
		}
		info, err := os.Stat(abs)
		if err != nil {
			return nil, err
		}
		root = abs
		if !info.IsDir() {
			root = filepath.Dir(abs)
			s.only = filepath.Base(abs)
		}
		s.fsys = os.DirFS(root)
		s.dir = root
		s.prefix = gitPrefix(root)
		read = func(p string) ([]byte, error) {
			if !filepath.IsAbs(p) {
				p = filepath.Join(root, filepath.FromSlash(p))
			}
			return os.ReadFile(p)
		}
	}
	s.target = repoTarget(read, root)
	return s, nil
}

// repoTarget names the repo target of the tree at root: the normalised origin remote,
// else the root directory name.
func repoTarget(read func(string) ([]byte, error), root string) model.Target {
	id := originID(read)
	if id == "" {
		id = filepath.Base(root)
	}
	return model.Target{Kind: model.TargetRepo, ID: id, Visibility: model.VisibilityUnknown}
}

// RepoTarget returns the target the fs source gives the working tree at the directory
// root, so other sources that read project files report the same repo.
func RepoTarget(root string) (model.Target, error) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return model.Target{}, err
	}
	return repoTarget(func(p string) ([]byte, error) {
		if !filepath.IsAbs(p) {
			p = filepath.Join(abs, filepath.FromSlash(p))
		}
		return os.ReadFile(p)
	}, abs), nil
}

// gitPrefix returns the slash path of dir relative to the top level of the git work
// tree that holds it: the nearest directory at or above dir with a .git entry (a
// directory, or a file for a worktree or submodule). It is "" when dir is that top
// level or no ancestor has a .git entry. It runs no git command.
func gitPrefix(dir string) string {
	for top := dir; ; {
		if _, err := os.Lstat(filepath.Join(top, ".git")); err == nil {
			rel, err := filepath.Rel(top, dir)
			if err != nil || rel == "." || !filepath.IsLocal(rel) {
				return ""
			}
			return filepath.ToSlash(rel)
		}
		parent := filepath.Dir(top)
		if parent == top {
			return ""
		}
		top = parent
	}
}

// PathPrefix returns the slash path of the root relative to the enclosing git top
// level ("" at the top level, outside git or for a Spec.FS tree). Location paths are
// relative to the root; joining the prefix gives the repository path.
func (s *Source) PathPrefix() string { return s.prefix }

// Name returns the path as given, with forward slashes.
func (s *Source) Name() string { return s.name }

// Target returns the repo target.
func (s *Source) Target() model.Target { return s.target }

// BinarySkipped returns how many files were skipped as binary (a NUL byte in the first
// 8 KiB). It is safe to call while Scan runs.
func (s *Source) BinarySkipped() int { return int(s.binary.Load()) }

// Scan emits every regular file under the root as one chunk (a notebook as chunks per
// cell).
func (s *Source) Scan(ctx context.Context, emit func(candidate.Chunk) bool, warn func(model.Warning)) error {
	if s.only != "" {
		if !s.file(s.only, emit, warn) {
			return source.Stopped(ctx)
		}
		return nil
	}
	if files, ok := s.gitFiles(ctx, warn); ok {
		for _, p := range files {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			// Tracked files that were deleted, symlinks and gitlinks are skipped
			// silently: only regular files that exist are read.
			if !s.regularNoSymlinks(p) {
				continue
			}
			if !s.file(p, emit, warn) {
				return source.Stopped(ctx)
			}
		}
		return nil
	}
	err := iofs.WalkDir(s.fsys, ".", func(p string, d iofs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			// The directory (or the root) could not be read; skip it and go on.
			warn(warnx.From(warnx.New(model.CodeFileUnreadable, p, err)))
			if d != nil && d.IsDir() && p != "." {
				return iofs.SkipDir
			}
			return nil
		}
		if d.Name() == ".git" && p != "." {
			if d.IsDir() {
				return iofs.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil // directories, symlinks, devices, sockets and pipes
		}
		if !s.file(p, emit, warn) {
			return source.Stopped(ctx)
		}
		return nil
	})
	return err
}

// regularNoSymlinks reports whether slash path p is a regular file and no component
// of it, parent directories included, is a symlink.
func (s *Source) regularNoSymlinks(p string) bool {
	parts := strings.Split(p, "/")
	for i := range parts {
		info, err := iofs.Lstat(s.fsys, strings.Join(parts[:i+1], "/"))
		if err != nil || info.Mode()&iofs.ModeSymlink != 0 {
			return false
		}
		if i == len(parts)-1 && !info.Mode().IsRegular() {
			return false
		}
	}
	return true
}

// gitFiles returns the files git would commit under the root when the root is inside a
// git work tree and git is available. ok is false when the caller must walk. Without
// git, a root that has a .git entry gives a git_not_found warning.
func (s *Source) gitFiles(ctx context.Context, warn func(model.Warning)) (files []string, ok bool) {
	if s.dir == "" || s.includeIgnored {
		return nil, false
	}
	if !gitx.Available() {
		if _, err := os.Lstat(filepath.Join(s.dir, ".git")); err == nil {
			warn(warnx.From(warnx.WithDetail(model.CodeGitNotFound, s.name, warnx.DetailNotFound, nil)))
		}
		return nil, false
	}
	in, err := s.git.InRepo(ctx, s.dir)
	if err != nil || !in {
		return nil, false
	}
	files, err = s.git.ListFiles(ctx, s.dir)
	if err != nil {
		return nil, false
	}
	return files, true
}

// file reads one file and emits it; a .ipynb file goes to the notebook reader. A file larger than the limit is skipped with a
// file_too_large warning, checked on its size before reading and again on what was
// read (it may grow). It returns false when the scan is stopping.
func (s *Source) file(p string, emit func(candidate.Chunk) bool, warn func(model.Warning)) bool {
	if strings.HasSuffix(strings.ToLower(p), ".ipynb") {
		return s.notebook(p, emit, warn)
	}
	return s.rawFile(p, emit, warn, false)
}

// rawFile reads one file and emits it whole as one file chunk.
//
// A notebook that failed to parse is read with skipSniff: a .ipynb is never NUL-sniffed,
// so the raw scan and the notebook_parse_failed warning both happen.
func (s *Source) rawFile(p string, emit func(candidate.Chunk) bool, warn func(model.Warning), skipSniff bool) bool {
	data, tooLarge, binary, err := s.read(p, skipSniff)
	if err != nil {
		warn(warnx.From(warnx.New(model.CodeFileUnreadable, p, err)))
		return true
	}
	if binary {
		s.binary.Add(1)
		return true
	}
	if tooLarge {
		warn(warnx.From(warnx.WithDetail(model.CodeFileTooLarge, p, source.DetailSizeLimit, nil)))
		return true
	}
	return emit(candidate.Chunk{
		Location: model.Location{Target: s.target, Kind: model.LocationFile, Path: p},
		Data:     data,
	})
}

// notebook reads a .ipynb file with the shared notebook reader and emits up to two
// chunks per cell: the cell source and the cell outputs, each a notebook location with
// the 1-based cell index (the line is set from the chunk text by detect). The limit
// applies to the retained text; the raw file may be up to parse.NotebookRawLimit bytes,
// since image and other binary outputs are never retained. A file that is not a readable
// notebook is scanned as plain text, with a notebook_parse_failed warning.
func (s *Source) notebook(p string, emit func(candidate.Chunk) bool, warn func(model.Warning)) bool {
	nb, err := s.readNotebook(p)
	switch {
	case errors.Is(err, parse.ErrNotebookTooLarge):
		warn(warnx.From(warnx.WithDetail(model.CodeFileTooLarge, p, source.DetailSizeLimit, nil)))
		return true
	case errors.Is(err, parse.ErrParse):
		warn(warnx.From(warnx.WithDetail(model.CodeNotebookParseFailed, p, warnx.DetailParseError, nil)))
		return s.rawFile(p, emit, warn, true)
	case err != nil:
		warn(warnx.From(warnx.New(model.CodeFileUnreadable, p, err)))
		return true
	}
	if nb.Truncated {
		warn(warnx.From(warnx.WithDetail(model.CodeFileTooLarge, p, source.DetailSizeLimit, nil)))
	}
	for i, c := range nb.Cells {
		for _, text := range []string{c.Source, c.Outputs} {
			if text == "" {
				continue
			}
			if !emit(candidate.Chunk{
				Location: model.Location{Target: s.target, Kind: model.LocationNotebook, Path: p, Cell: i + 1},
				Data:     []byte(text),
			}) {
				return false
			}
		}
	}
	return true
}

func (s *Source) readNotebook(p string) (parse.Notebook, error) {
	f, err := s.fsys.Open(p)
	if err != nil {
		return parse.Notebook{}, err
	}
	defer func() { _ = f.Close() }()
	raw := parse.NotebookRawLimit(s.limit)
	info, err := f.Stat()
	if err != nil {
		return parse.Notebook{}, err
	}
	if info.Size() > raw {
		return parse.Notebook{}, parse.ErrNotebookTooLarge
	}
	return parse.ReadNotebook(f, s.limit, raw)
}

// read reads the file at slash path p, bounded by the limit. The first 8 KiB are
// checked for a NUL byte before the size, so a huge binary file is a quiet skip
// (binary) and not a file_too_large warning.
func (s *Source) read(p string, skipSniff bool) (data []byte, tooLarge, binary bool, err error) {
	f, err := s.fsys.Open(p)
	if err != nil {
		return nil, false, false, err
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return nil, false, false, err
	}
	head, isBinary, err := source.SniffBinary(f)
	if err != nil {
		return nil, false, false, err
	}
	if isBinary && !skipSniff {
		return nil, false, true, nil
	}
	if info.Size() > s.limit {
		return nil, true, false, nil
	}
	data, tooLarge, err = source.ReadLimited(io.MultiReader(bytes.NewReader(head), f), s.limit)
	return data, tooLarge, false, err
}

// originID returns the normalised origin remote of the repository at the root, or ""
// when there is none. read takes a slash path relative to the root or an absolute OS
// path.
func originID(read func(string) ([]byte, error)) string {
	gitdir := ".git"
	if data, err := read(".git"); err == nil {
		// A .git file (worktree or submodule) names the real git directory.
		line, _, _ := strings.Cut(string(data), "\n")
		dir, ok := strings.CutPrefix(strings.TrimSpace(line), "gitdir:")
		if !ok {
			return ""
		}
		gitdir = filepath.ToSlash(strings.TrimSpace(dir))
	}
	if id := normalizeRemote(originURL(read, join(gitdir, "config"))); id != "" {
		return id
	}
	common, err := read(join(gitdir, "commondir"))
	if err != nil {
		return ""
	}
	dir := join(gitdir, filepath.ToSlash(strings.TrimSpace(string(common))))
	return normalizeRemote(originURL(read, join(dir, "config")))
}

// join joins rel to base unless rel is absolute.
func join(base, rel string) string {
	if filepath.IsAbs(rel) || path.IsAbs(rel) {
		return rel
	}
	if filepath.IsAbs(base) {
		return filepath.Join(base, filepath.FromSlash(rel))
	}
	return path.Join(base, rel)
}

// originURL returns the url of [remote "origin"] in the git config at p, or "".
func originURL(read func(string) ([]byte, error), p string) string {
	data, err := read(p)
	if err != nil {
		return ""
	}
	inOrigin := false
	for line := range strings.Lines(string(data)) {
		line = strings.TrimSpace(line)
		if line == "" || line[0] == '#' || line[0] == ';' {
			continue
		}
		if line[0] == '[' {
			inOrigin = isOriginSection(line)
			continue
		}
		if !inOrigin {
			continue
		}
		key, val, ok := strings.Cut(line, "=")
		if !ok || !strings.EqualFold(strings.TrimSpace(key), "url") {
			continue
		}
		val = strings.TrimSpace(val)
		if len(val) >= 2 && val[0] == '"' && val[len(val)-1] == '"' {
			val = val[1 : len(val)-1]
		}
		return val
	}
	return ""
}

// isOriginSection reports whether line is the section header [remote "origin"].
func isOriginSection(line string) bool {
	inner, ok := strings.CutPrefix(line, "[")
	if !ok {
		return false
	}
	inner, _, ok = strings.Cut(inner, "]")
	if !ok {
		return false
	}
	name, sub, ok := strings.Cut(strings.TrimSpace(inner), " ")
	return ok && strings.EqualFold(name, "remote") && strings.TrimSpace(sub) == `"origin"`
}

// normalizeRemote turns a git remote URL into "host/owner/repo": lowercase, no scheme,
// userinfo, port, query, fragment or ".git" suffix. scp-style "user@host:path" is
// handled. Local paths and file URLs give "".
func normalizeRemote(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	var host, p string
	if strings.Contains(raw, "://") {
		u, err := url.Parse(raw)
		if err != nil {
			return ""
		}
		host, p = u.Hostname(), u.Path
	} else {
		// scp-style: [user@]host:path, where the host part has no slash. A single
		// letter before the colon is a Windows drive, as git treats it.
		h, rest, ok := strings.Cut(raw, ":")
		if !ok || len(h) < 2 || strings.ContainsAny(h, `/\`) || strings.Contains(rest, `\`) {
			return ""
		}
		if i := strings.LastIndex(h, "@"); i >= 0 {
			h = h[i+1:]
		}
		rest, _, _ = strings.Cut(rest, "?")
		rest, _, _ = strings.Cut(rest, "#")
		host, p = h, rest
	}
	p = strings.Trim(p, "/")
	p = strings.TrimSuffix(p, ".git")
	p = strings.Trim(p, "/")
	if host == "" || p == "" {
		return ""
	}
	return strings.ToLower(host + "/" + p)
}
