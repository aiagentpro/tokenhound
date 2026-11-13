// Package git holds the git source adapters. "git-history" scans the added lines of
// every commit (git log -p) and "git-staged" the added lines of the index. Both emit
// one chunk per file per commit (or per staged file) whose line k is line k of the
// file's post-image, with lines that were not added left empty, so detection reports
// post-image line numbers and pairs multi-part credentials within the file. They run
// git only through internal/gitx. Commit messages, diff text and emails never leave
// this package.
package git

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/aiagentpro/tokenhound/internal/candidate"
	"github.com/aiagentpro/tokenhound/internal/gitx"
	"github.com/aiagentpro/tokenhound/internal/source"
	fssource "github.com/aiagentpro/tokenhound/internal/source/fs"
	"github.com/aiagentpro/tokenhound/internal/warnx"
	"github.com/aiagentpro/tokenhound/model"
)

// Adapter names.
const (
	// History is the adapter that scans the whole history, or a range of it.
	History = "git-history"
	// Staged is the adapter that scans the staged changes.
	Staged = "git-staged"
)

func init() {
	source.Register(History, NewHistory)
	source.Register(Staged, NewStaged)
}

// Errors returned by the adapter factories, for the front door to turn into messages.
var (
	// ErrNoPath: the spec has no repository path.
	ErrNoPath = errors.New("git source: no path")
	// ErrGitNotFound: no git binary on PATH.
	ErrGitNotFound = gitx.ErrNotFound
	// ErrNotRepo: the path is not inside a git work tree.
	ErrNotRepo = gitx.ErrNotRepo
	// ErrBadRef: the since ref is invalid or does not resolve to a commit.
	ErrBadRef = gitx.ErrBadRef
)

// Source is one git source.
type Source struct {
	g      *gitx.Git
	dir    string
	name   string
	since  string // resolved full commit id, history only
	staged bool
	target model.Target
	limit  int64
}

// NewHistory returns the git-history source for spec.Path, limited by spec.Since.
func NewHistory(spec source.Spec) (source.Source, error) { return build(spec, false) }

// NewStaged returns the git-staged source for spec.Path.
func NewStaged(spec source.Spec) (source.Source, error) { return build(spec, true) }

func build(spec source.Spec, staged bool) (source.Source, error) {
	if spec.Path == "" {
		return nil, ErrNoPath
	}
	abs, err := filepath.Abs(spec.Path)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(abs)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, ErrNotRepo
	}
	if !gitx.Available() {
		return nil, ErrGitNotFound
	}
	g := gitx.New(spec.GitConfig)
	ctx := context.Background()
	in, err := g.InRepo(ctx, abs)
	if err != nil {
		return nil, err
	}
	if !in {
		return nil, ErrNotRepo
	}
	s := &Source{g: g, dir: abs, name: filepath.ToSlash(spec.Path), staged: staged, limit: spec.Limit()}
	if !staged && spec.Since != "" {
		id, err := g.ValidateRef(ctx, abs, spec.Since)
		if err != nil {
			return nil, err
		}
		s.since = id
	}
	if s.target, err = fssource.RepoTarget(abs); err != nil {
		return nil, err
	}
	return s, nil
}

// Name returns the path as given, with forward slashes.
func (s *Source) Name() string { return s.name }

// Target returns the repo target, the same one the fs source reports.
func (s *Source) Target() model.Target { return s.target }

// Scan streams the added lines of the history or of the index. A stream that ends in
// a git failure is returned as a read_failed warning error.
func (s *Source) Scan(ctx context.Context, emit func(candidate.Chunk) bool, warn func(model.Warning)) error {
	stopped := false
	handle := func(e gitx.Entry) bool {
		if e.TooLarge {
			warn(warnx.From(warnx.WithDetail(model.CodeFileTooLarge, e.Path, source.DetailSizeLimit, nil)))
			return true
		}
		loc := model.Location{Target: s.target, Kind: model.LocationStaged, Path: e.Path}
		if !s.staged {
			loc.Kind, loc.Commit, loc.Author = model.LocationCommit, e.Commit, e.Author
			if !e.Date.IsZero() {
				loc.Date = model.Timestamp(e.Date.UTC().Truncate(time.Second))
			}
		}
		if !emit(candidate.Chunk{Location: loc, Data: e.Data}) {
			stopped = true
			return false
		}
		return true
	}
	var err error
	if s.staged {
		err = s.g.StreamStaged(ctx, s.dir, s.limit, handle)
	} else {
		err = s.g.StreamLog(ctx, s.dir, gitx.LogOptions{Since: s.since, MaxBytes: s.limit}, handle)
	}
	switch {
	case stopped:
		return source.Stopped(ctx)
	case ctx.Err() != nil:
		return ctx.Err()
	case err != nil:
		return warnx.New(model.CodeReadFailed, s.name, err)
	}
	return nil
}
