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
	"strings"
	"sync"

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
// surface whose parse format has no parser in this binary. Every format the schema
// accepts has one today; the check stays so a format added to the schema first is
// skipped with a warning and not with a crash.
const DetailUnsupportedFormat = "unsupported_format"

// Details of other surface_parse_failed and file_unreadable warnings.
const (
	// DetailPartialParse: a tolerant parser (dotenv) skipped some lines and read the rest.
	DetailPartialParse = "partial_parse"
	// DetailWalkLimit: the search for files stopped at the entry budget.
	DetailWalkLimit = "walk_limit"
	// DetailNotRegularFile: a surface path exists but is a symlink or another file
	// type, which is never followed.
	DetailNotRegularFile = "not_regular_file"
)

// MaxWalkEntries is the most directory entries one walk (the project tier below the
// scan root, or one machine glob) visits before it stops with a walk_limit warning.
const MaxWalkEntries = 200000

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
	// walkLimit is the entry budget of one walk.
	walkLimit int
	// skip is true for a project scope whose root is the home directory: the machine
	// scope already reads it.
	skip bool

	mu     sync.Mutex
	status map[string]string // surface id -> model.Surface* status
}

// New returns the surface source for spec.Scope. Surfaces come from spec.Registry (the
// embedded snapshot when nil).
func New(spec source.Spec) (source.Source, error) {
	s := &Source{scope: spec.Scope, limit: spec.Limit(), env: Env{GOOS: spec.GOOS, Home: spec.Home, Getenv: spec.Getenv},
		walkLimit: spec.MaxWalkEntries, status: map[string]string{}}
	if s.walkLimit <= 0 {
		s.walkLimit = MaxWalkEntries
	}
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
		s.skip = isHome(abs, spec.Home)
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
	if !s.skip {
		for _, surf := range s.surfaces {
			if len(s.patterns(surf)) > 0 {
				s.status[surf.ID] = model.SurfaceNotInstalled
			}
		}
	}
	return s, nil
}

// isHome reports whether dir is the home directory (home, or the OS home when empty).
func isHome(dir, home string) bool {
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	if home == "" {
		return false
	}
	h, err := os.Stat(home)
	if err != nil {
		return false
	}
	d, err := os.Stat(dir)
	return err == nil && os.SameFile(h, d)
}

// mark records what was seen of a surface: found beats unreadable beats not installed.
func (s *Source) mark(id, status string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rank := func(st string) int {
		switch st {
		case model.SurfaceFound:
			return 2
		case model.SurfaceUnreadable:
			return 1
		}
		return 0
	}
	if cur, ok := s.status[id]; ok && rank(status) > rank(cur) {
		s.status[id] = status
	}
}

// Surfaces returns the status of every surface this scope looks for, sorted by id.
func (s *Source) Surfaces() []model.SurfaceStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]model.SurfaceStatus, 0, len(s.status))
	for id, st := range s.status {
		out = append(out, model.SurfaceStatus{SurfaceID: id, Status: st})
	}
	slices.SortFunc(out, func(a, b model.SurfaceStatus) int { return compareStr(a.SurfaceID, b.SurfaceID) })
	return out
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
	if s.skip {
		return nil
	}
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
	if root != nil {
		sc.index = s.projectIndex(ctx, root, warn)
	}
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
			if sc.anyFile(ctx, surf, pats) {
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
	// index holds the project files of each surface (project scope).
	index map[string][]file
}

// list returns the files of one pattern of surf, warning about walks that stopped at
// their budget and about literal paths that exist but cannot be read.
func (sc *scan) list(ctx context.Context, surf registry.Surface, p Pattern) []file {
	if p.Tier == TierProject {
		return sc.index[surf.ID]
	}
	lst := sc.machineFiles(ctx, p)
	for _, e := range lst.errs {
		sc.mark(surf.ID, model.SurfaceUnreadable)
		if errors.Is(e.err, errNotRegular) {
			sc.warn(warnx.From(warnx.WithDetail(model.CodeFileUnreadable, e.display, DetailNotRegularFile, nil)))
			continue
		}
		sc.warn(warnx.From(warnx.New(model.CodeFileUnreadable, e.display, e.err)))
	}
	if lst.limited {
		if len(lst.files) == 0 {
			sc.mark(surf.ID, model.SurfaceUnreadable)
		}
		loc := "~"
		if disp, ok := DisplayPath(p.Prefix+"/x", sc.env.Home, sc.env.GOOS == "windows"); ok {
			loc = strings.TrimSuffix(disp, "/x")
		}
		sc.warn(warnx.From(warnx.WithDetail(model.CodeSurfaceParseFailed, loc, DetailWalkLimit, nil)))
	}
	return lst.files
}

// anyFile reports whether any pattern lists at least one file, recording the status of
// surf (a surface whose files are not read here is found when one exists).
func (sc *scan) anyFile(ctx context.Context, surf registry.Surface, pats []Pattern) bool {
	found := false
	for _, p := range pats {
		if len(sc.list(ctx, surf, p)) > 0 {
			found = true
		}
	}
	if found {
		sc.mark(surf.ID, model.SurfaceFound)
	}
	return found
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
		files := slices.Clone(sc.list(ctx, surf, p))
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
		sc.mark(surf.ID, model.SurfaceUnreadable)
		sc.warn(warnx.From(warnx.New(model.CodeFileUnreadable, f.display, err)))
		return true
	}
	if rc == nil {
		return true // gone, or no longer a regular file
	}
	defer func() { _ = rc.Close() }()
	sc.mark(surf.ID, model.SurfaceFound)
	loc := model.Location{Target: sc.target, Kind: model.LocationSurface, Path: f.display, SurfaceID: surf.ID}
	if surf.Parse == registry.ParseJSONL {
		return sc.jsonl(rc, loc, sels)
	}
	var res parse.Result
	if surf.Parse == registry.ParseIPYNB {
		// A notebook is bounded by its retained text, not its raw size, so image
		// outputs do not count against the limit (up to NotebookRawLimit raw bytes).
		if size > parse.NotebookRawLimit(sc.limit) {
			sc.warn(warnx.From(warnx.WithDetail(model.CodeFileTooLarge, f.display, source.DetailSizeLimit, nil)))
			return true
		}
		root, truncated, err := parse.ParseIPYNBReader(rc, sc.limit, parse.NotebookRawLimit(sc.limit))
		switch {
		case errors.Is(err, parse.ErrNotebookTooLarge):
			sc.warn(warnx.From(warnx.WithDetail(model.CodeFileTooLarge, f.display, source.DetailSizeLimit, nil)))
			return true
		case err != nil:
			sc.warn(parseFailed(f.display))
			return true
		}
		if truncated {
			sc.warn(warnx.From(warnx.WithDetail(model.CodeFileTooLarge, f.display, source.DetailSizeLimit, nil)))
		}
		res = parse.Result{Roots: []*parse.Node{root}}
	} else {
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
		res, err = parse.ParseResult(surf.Parse, data)
		if err != nil {
			sc.warn(parseFailed(f.display))
			return true
		}
	}
	for _, root := range res.Roots {
		if surf.Parse == registry.ParseIPYNB {
			if !sc.notebook(loc, sels, root) {
				return false
			}
			continue
		}
		for _, m := range parse.Select(root, sels) {
			if ch, ok := sc.ck.matchChunk(loc, m, 1); ok && !sc.emit(ch) {
				return false
			}
		}
	}
	if res.Skipped > 0 {
		sc.warn(warnx.From(warnx.WithDetail(model.CodeSurfaceParseFailed, f.display, DetailPartialParse, nil)))
	}
	return true
}

// notebook emits the entries of a parsed notebook one cell at a time: the selectors run
// relative to each cell object (source[], outputs[]), so a Field is "source[3]" and
// the Location carries the 1-based cell index (the position in the notebook's cells,
// kept for empty and malformed cells too). The Line is the line within the cell.
func (sc *scan) notebook(loc model.Location, sels []parse.Selector, root *parse.Node) bool {
	if len(root.Kids) == 0 {
		return true
	}
	for i, n := range root.Kids[0].Kids { // root is {cells: [...]}
		if n.Kind != parse.KindObject {
			continue
		}
		cl := loc
		cl.Cell = i + 1
		for _, m := range parse.Select(n, sels) {
			if ch, ok := sc.ck.matchChunk(cl, m, 1); ok && !sc.emit(ch) {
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
