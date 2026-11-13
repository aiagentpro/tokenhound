// Package surface is the agent surface source adapter ("surface"): it reads the files
// coding agents keep on disk (settings, allowlists, MCP config, transcripts) as the
// registry describes them, parses each with the format's structure-aware parser and
// emits one chunk per extracted entry with a Location of kind surface (surface id,
// path, field) so that credentials in one entry pair under same-surface-entry.
//
// Machine scope reads per-user files by absolute path under the home directory;
// project scope reads **/ patterns below the scan root, opened only through os.Root.
// A missing agent gives no output and no warning.
package surface

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"

	"github.com/aiagentpro/tokenhound/internal/candidate"
	"github.com/aiagentpro/tokenhound/internal/registry"
	"github.com/aiagentpro/tokenhound/internal/source"
	"github.com/aiagentpro/tokenhound/internal/source/fs"
	"github.com/aiagentpro/tokenhound/internal/source/surface/parse"
	"github.com/aiagentpro/tokenhound/internal/warnx"
	"github.com/aiagentpro/tokenhound/model"
)

// Name is the adapter name.
const Name = "surface"

// DetailUnsupportedFormat is the detail of a surface_parse_failed warning for a
// surface whose parse format has no parser in this binary yet.
const DetailUnsupportedFormat = "unsupported_format"

func init() { source.Register(Name, New) }

// Errors returned by New.
var (
	// ErrScope is returned for a scope that is not machine or project.
	ErrScope = errors.New("surface source: scope must be machine or project")
	// ErrNoRoot is returned for a project scope without a root directory.
	ErrNoRoot = errors.New("surface source: project scope needs a root")
	// ErrNoHome is returned when the home directory cannot be found.
	ErrNoHome = errors.New("surface source: no home directory")
)

// MachineTarget is the target of every machine surface.
var MachineTarget = model.Target{Kind: model.TargetMachine, ID: "local", Visibility: model.VisibilityUnknown}

// Source reads the surfaces of one scope.
type Source struct {
	scope    string
	root     string // project scope: absolute scan root
	env      Env
	surfaces []registry.Surface
	target   model.Target
	limit    int64
}

// New returns the surface source for spec.Scope. Surfaces come from spec.Registry (the
// embedded snapshot when nil).
func New(spec source.Spec) (source.Source, error) {
	s := &Source{scope: spec.Scope, limit: spec.Limit(), env: Env{GOOS: spec.GOOS, Home: spec.Home, Getenv: spec.Getenv}}
	if s.env.GOOS == "" {
		s.env.GOOS = runtime.GOOS
	}
	if s.env.Getenv == nil {
		s.env.Getenv = os.Getenv
	}
	switch spec.Scope {
	case source.ScopeMachine:
		s.target = MachineTarget
		if s.env.Home == "" {
			home, err := os.UserHomeDir()
			if err != nil || home == "" {
				return nil, ErrNoHome
			}
			s.env.Home = home
		}
		s.env.Home = cleanBase(s.env.Home, s.env.GOOS == "windows")
	case source.ScopeProject:
		root := spec.Root
		if root == "" {
			root = spec.Path
		}
		if root == "" {
			return nil, ErrNoRoot
		}
		abs, err := filepath.Abs(root)
		if err != nil {
			return nil, err
		}
		info, err := os.Stat(abs)
		if err != nil {
			return nil, err
		}
		if !info.IsDir() {
			return nil, ErrNoRoot
		}
		s.root = abs
		if s.target, err = fs.RepoTarget(abs); err != nil {
			return nil, err
		}
	default:
		return nil, ErrScope
	}
	reg := spec.Registry
	if reg == nil {
		var err error
		if reg, _, err = registry.Default(); err != nil || reg == nil {
			return nil, errors.New("surface source: registry unavailable")
		}
	}
	s.surfaces = reg.Surfaces()
	return s, nil
}

// Name returns the display name: "surfaces" for the machine scope, the scan root for
// the project scope.
func (s *Source) Name() string {
	if s.scope == source.ScopeMachine {
		return "surfaces"
	}
	return filepath.ToSlash(s.root)
}

// Target returns the target of the scope's Locations.
func (s *Source) Target() model.Target { return s.target }

// patterns returns the resolved patterns of one surface that belong to this scope.
func (s *Source) patterns(surf registry.Surface) []Pattern {
	want := TierMachine
	if s.scope == source.ScopeProject {
		want = TierProject
	}
	var out []Pattern
	for _, raw := range surf.Paths.For(s.env.GOOS) {
		if p, ok := Resolve(raw, s.env); ok && p.Tier == want {
			out = append(out, p)
		}
	}
	return out
}

// Scan reads every surface file of the scope and emits the extracted entries. Every
// per-file failure is a warning and the scan continues.
func (s *Source) Scan(ctx context.Context, emit func(candidate.Chunk) bool, warn func(model.Warning)) error {
	var root *os.Root
	if s.scope == source.ScopeProject {
		r, err := os.OpenRoot(s.root)
		if err != nil {
			warn(warnx.From(warnx.New(model.CodeFileUnreadable, ".", err)))
			return nil
		}
		defer func() { _ = r.Close() }()
		root = r
	}
	sc := &scan{Source: s, root: root, emit: emit, warn: warn, ck: &chunker{}}
	for _, surf := range s.surfaces {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		pats := s.patterns(surf)
		if len(pats) == 0 {
			continue
		}
		if !parse.Supported(surf.Parse) {
			// Only a surface that has a file here warns, so a missing agent stays silent.
			if sc.anyFile(ctx, pats) {
				warn(warnx.From(warnx.WithDetail(model.CodeSurfaceParseFailed, surf.ID, DetailUnsupportedFormat, nil)))
			}
			continue
		}
		if !sc.surface(ctx, surf, pats) {
			return source.Stopped(ctx)
		}
	}
	return ctx.Err()
}

type scan struct {
	*Source
	root *os.Root
	emit func(candidate.Chunk) bool
	warn func(model.Warning)
	ck   *chunker
}

// anyFile reports whether any pattern lists at least one file.
func (sc *scan) anyFile(ctx context.Context, pats []Pattern) bool {
	for _, p := range pats {
		if p.Tier == TierProject {
			if len(sc.projectFiles(ctx, sc.root, p)) > 0 {
				return true
			}
		} else if files, _ := sc.machineFiles(ctx, p); len(files) > 0 {
			return true
		}
	}
	return false
}

// surface scans every file of one surface. It returns false when the scan is stopping.
func (sc *scan) surface(ctx context.Context, surf registry.Surface, pats []Pattern) bool {
	var sels []parse.Selector
	for _, f := range surf.Fields {
		if sel, err := parse.ParseSelector(f); err == nil {
			sels = append(sels, sel)
		}
	}
	seen := map[string]bool{}
	for _, p := range pats {
		var files []file
		if p.Tier == TierProject {
			files = sc.projectFiles(ctx, sc.root, p)
		} else {
			var errs []file
			files, errs = sc.machineFiles(ctx, p)
			for _, e := range errs {
				sc.warn(warnx.From(warnx.New(model.CodeFileUnreadable, e.display, e.err)))
			}
		}
		slices.SortFunc(files, func(a, b file) int { return compareStr(a.display, b.display) })
		for _, f := range files {
			if ctx.Err() != nil {
				return false
			}
			if seen[f.display] {
				continue
			}
			seen[f.display] = true
			if !sc.file(surf, sels, f) {
				return false
			}
		}
	}
	return ctx.Err() == nil
}

func compareStr(a, b string) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

// file reads, parses and emits one file. It returns false when the scan is stopping.
func (sc *scan) file(surf registry.Surface, sels []parse.Selector, f file) bool {
	rc, size, err := sc.open(f, sc.root)
	if err != nil {
		sc.warn(warnx.From(warnx.New(model.CodeFileUnreadable, f.display, err)))
		return true
	}
	if rc == nil {
		return true // gone, or no longer a regular file
	}
	defer func() { _ = rc.Close() }()
	loc := model.Location{Target: sc.target, Kind: model.LocationSurface, Path: f.display, SurfaceID: surf.ID}
	if surf.Parse == registry.ParseJSONL {
		return sc.jsonl(rc, loc, sels)
	}
	if size > sc.limit {
		sc.warn(warnx.From(warnx.WithDetail(model.CodeFileTooLarge, f.display, source.DetailSizeLimit, nil)))
		return true
	}
	data, tooLarge, err := source.ReadLimited(rc, sc.limit)
	if err != nil {
		sc.warn(warnx.From(warnx.New(model.CodeReadFailed, f.display, err)))
		return true
	}
	if tooLarge {
		sc.warn(warnx.From(warnx.WithDetail(model.CodeFileTooLarge, f.display, source.DetailSizeLimit, nil)))
		return true
	}
	roots, err := parse.Parse(surf.Parse, data)
	if err != nil {
		sc.warn(parseFailed(f.display))
		return true
	}
	for _, root := range roots {
		for _, m := range parse.Select(root, sels) {
			if ch, ok := sc.ck.matchChunk(loc, m, 1); ok && !sc.emit(ch) {
				return false
			}
		}
	}
	return true
}

// jsonl streams a transcript: each record is parsed alone and nothing but the current
// line is held. One warning per file reports lines that were too long, and one more
// reports lines that were not valid JSON.
func (sc *scan) jsonl(r io.Reader, loc model.Location, sels []parse.Selector) bool {
	stopped := false
	res, err := parse.ScanJSONL(r, sc.limit, func(line int, root *parse.Node) bool {
		for _, m := range parse.Select(root, sels) {
			if ch, ok := sc.ck.matchChunk(loc, m, line); ok && !sc.emit(ch) {
				stopped = true
				return false
			}
		}
		return true
	})
	if stopped {
		return false
	}
	if err != nil {
		sc.warn(warnx.From(warnx.New(model.CodeReadFailed, loc.Path, err)))
	}
	if res.TooLong > 0 {
		sc.warn(warnx.From(warnx.WithDetail(model.CodeFileTooLarge, loc.Path, source.DetailSizeLimit, nil)))
	}
	if res.Malformed > 0 {
		sc.warn(parseFailed(loc.Path))
	}
	return true
}

func parseFailed(location string) model.Warning {
	return warnx.From(warnx.WithDetail(model.CodeSurfaceParseFailed, location, warnx.DetailParseError, nil))
}
