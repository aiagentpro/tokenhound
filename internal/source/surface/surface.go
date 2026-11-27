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
	"bytes"
	"context"
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/aiagentpro/tokenhound/internal/candidate"
	"github.com/aiagentpro/tokenhound/internal/registry"
	"github.com/aiagentpro/tokenhound/internal/source"
	"github.com/aiagentpro/tokenhound/internal/source/fs"
	"github.com/aiagentpro/tokenhound/internal/source/surface/parse"
	"github.com/aiagentpro/tokenhound/internal/warnx"
	"github.com/aiagentpro/tokenhound/pkg/model"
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
	// DetailBudget: the surface files read so far reached the byte budget
	// (BytesBudgetFactor times the file size limit); the rest were not read.
	DetailBudget = "budget"
	// DetailNotRegularFile: a surface path exists but is a symlink or another file
	// type, which is never followed.
	DetailNotRegularFile = "not_regular_file"
	// DetailConfigDirRelative: CLAUDE_CONFIG_DIR is set but not an absolute path, so
	// the Claude Code files were read under ~/.claude instead (location
	// CLAUDE_CONFIG_DIR).
	DetailConfigDirRelative = "config_dir_relative"
)

// MaxWalkEntries is the most directory entries the walks of one run (the project tier
// below the scan root and every machine glob, all sharing one budget) visit before
// they stop with a walk_limit warning.
const MaxWalkEntries = 200000

// BytesBudgetFactor times limits.max_file_bytes is the most bytes one surface source
// reads in total (a derived constant, not a setting). Past it the remaining files are
// not read and one surface_parse_failed warning, detail budget, is reported.
const BytesBudgetFactor = 64

func init() { source.Register(Name, New) }

// Errors returned by New.
var (
	// ErrScope is returned for a scope that is not machine or project.
	ErrScope = errors.New("surface source: scope must be machine or project")
	// ErrNoRoot is returned for a project scope without a root directory.
	ErrNoRoot = errors.New("surface source: project scope needs a root")
	// ErrNoHome is returned when the home directory cannot be found.
	ErrNoHome = errors.New("surface source: no home directory")
	// ErrUnknownSurface is returned for a files scope naming no registry surface.
	ErrUnknownSurface = errors.New("surface source: unknown surface id")
	// ErrNoFiles is returned for a files scope without files.
	ErrNoFiles = errors.New("surface source: files scope needs files")
)

// MachineTarget is the target of every machine surface.
var MachineTarget = model.Target{Kind: model.TargetMachine, ID: "local", Visibility: model.VisibilityUnknown}

// Source reads the surfaces of one scope.
type Source struct {
	scope string
	root  string // project scope: absolute scan root
	// files are the files of the files scope, as absolute OS paths.
	files    []string
	env      Env
	surfaces []registry.Surface
	target   model.Target
	limit    int64
	// walkLimit is the entry budget of one walk.
	walkLimit int
	// share is the walk budget and file dedupe state of the run.
	share *source.SurfaceShare
	// bytesBudget is the most bytes Scan reads in total.
	bytesBudget int64
	// skip is true for a project scope whose root is the home directory: the machine
	// scope already reads it.
	skip bool

	binary atomic.Int64 // files skipped as binary

	mu     sync.Mutex
	status map[string]string // surface id -> model.Surface* status
	// limitWarned is true once the walk_limit warning was given.
	limitWarned bool
}

// New returns the surface source for spec.Scope. Surfaces come from spec.Registry (the
// embedded snapshot when nil).
func New(spec source.Spec) (source.Source, error) {
	s := &Source{scope: spec.Scope, limit: spec.Limit(), env: Env{GOOS: spec.GOOS, Home: spec.Home, Getenv: spec.Getenv},
		walkLimit: spec.MaxWalkEntries, status: map[string]string{}, share: spec.Share}
	if s.share == nil {
		s.share = source.NewSurfaceShare()
	}
	s.bytesBudget = BytesBudgetFactor * s.limit
	if s.limit > math.MaxInt64/BytesBudgetFactor {
		s.bytesBudget = math.MaxInt64
	}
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
	case source.ScopeFiles:
		s.target = MachineTarget
		if len(spec.Files) == 0 {
			return nil, ErrNoFiles
		}
		for _, f := range spec.Files {
			if f == "" {
				return nil, ErrNoFiles
			}
			abs, err := filepath.Abs(f)
			if err != nil {
				return nil, err
			}
			s.files = append(s.files, abs)
		}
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
	if spec.Scope == source.ScopeFiles {
		surf, ok := reg.Surface(spec.SurfaceID)
		if !ok {
			return nil, ErrUnknownSurface
		}
		s.surfaces = []registry.Surface{surf}
		s.status[surf.ID] = model.SurfaceNotVisited
		return s, nil
	}
	s.surfaces = reg.Surfaces()
	if !s.skip {
		for _, surf := range s.surfaces {
			if len(s.patterns(surf)) > 0 {
				s.status[surf.ID] = model.SurfaceNotVisited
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

// mark records what was seen of a surface: found beats unreadable beats not installed
// beats not visited (the seed).
func (s *Source) mark(id, status string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if cur, ok := s.status[id]; ok && model.SurfaceRank(status) > model.SurfaceRank(cur) {
		s.status[id] = status
	}
}

// BinarySkipped returns how many files were skipped as binary (a NUL byte in the first
// 8 KiB). It is safe to call while Scan runs.
func (s *Source) BinarySkipped() int { return int(s.binary.Load()) }

// walkCut reports whether a walk of this source stopped at the entry budget.
func (s *Source) walkCut() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.limitWarned
}

// firstLimit reports whether this is the first walk_limit of the source: it gives one
// warning, not one per walk.
func (s *Source) firstLimit() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	first := !s.limitWarned
	s.limitWarned = true
	return first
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

// Name returns the display name: "surfaces" for the machine scope, the surface id for
// the files scope, the scan root for the project scope.
func (s *Source) Name() string {
	switch s.scope {
	case source.ScopeMachine:
		return "surfaces"
	case source.ScopeFiles:
		return s.surfaces[0].ID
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
	if s.scope == source.ScopeFiles {
		return s.scanFiles(ctx, emit, warn)
	}
	var root *os.Root
	if s.scope == source.ScopeProject {
		r, err := os.OpenRoot(s.root)
		if err != nil {
			warn(warnx.From(warnx.New(model.CodeFileUnreadable, ".", err)))
			for _, surf := range s.surfaces {
				s.mark(surf.ID, model.SurfaceNotInstalled)
			}
			return nil
		}
		defer func() { _ = r.Close() }()
		root = r
	}
	if s.scope == source.ScopeMachine {
		s.warnConfigDir(warn)
	}
	sc := &scan{Source: s, root: root, emit: emit, warn: warn, ck: &chunker{}, cut: map[string]bool{}}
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

// warnConfigDir gives one surface_parse_failed warning, location CLAUDE_CONFIG_DIR and
// detail DetailConfigDirRelative, when that variable is set but is not an absolute
// path: Claude Code's files are then read under ~/.claude, which may not be where
// Claude Code keeps them.
func (s *Source) warnConfigDir(warn func(model.Warning)) {
	if strings.TrimSpace(s.env.Getenv(ClaudeConfigDirEnv)) == "" {
		return
	}
	if _, ok := ClaudeConfigDir(s.env); !ok {
		warn(warnx.From(warnx.WithDetail(model.CodeSurfaceParseFailed, ClaudeConfigDirEnv, DetailConfigDirRelative, nil)))
	}
}

// scanFiles reads exactly the files of the files scope with the one surface's parser.
// A missing file is skipped silently; nothing else is listed or walked.
func (s *Source) scanFiles(ctx context.Context, emit func(candidate.Chunk) bool, warn func(model.Warning)) error {
	surf := s.surfaces[0]
	sc := &scan{Source: s, emit: emit, warn: warn, ck: &chunker{}, cut: map[string]bool{}}
	if !parse.Supported(surf.Parse) {
		warn(warnx.From(warnx.WithDetail(model.CodeSurfaceParseFailed, surf.ID, DetailUnsupportedFormat, nil)))
		return nil
	}
	var sels []parse.Selector
	for _, f := range surf.Fields {
		if sel, err := parse.ParseSelector(f); err == nil {
			sels = append(sels, sel)
		}
	}
	seen := map[string]bool{}
	for _, abs := range s.files {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if seen[abs] {
			continue
		}
		seen[abs] = true
		f := file{display: filepath.ToSlash(abs), abs: abs}
		ok, err := regularLstat(abs)
		switch {
		case errors.Is(err, errNotRegular):
			s.mark(surf.ID, model.SurfaceUnreadable)
			warn(warnx.From(warnx.WithDetail(model.CodeFileUnreadable, f.display, DetailNotRegularFile, nil)))
			continue
		case err != nil:
			s.mark(surf.ID, model.SurfaceUnreadable)
			warn(warnx.From(warnx.New(model.CodeFileUnreadable, f.display, err)))
			continue
		case !ok:
			continue
		}
		if !sc.file(surf, sels, f) {
			return source.Stopped(ctx)
		}
	}
	if ctx.Err() == nil {
		s.mark(surf.ID, model.SurfaceNotInstalled)
	}
	return ctx.Err()
}

type scan struct {
	*Source
	root *os.Root
	emit func(candidate.Chunk) bool
	warn func(model.Warning)
	ck   *chunker
	// spent is the bytes of surface files read so far; over is true once the budget
	// was reached.
	spent int64
	over  bool
	// cut marks surfaces whose machine listing stopped at the walk budget: they were
	// not fully listed, so they are not reported as not installed.
	cut map[string]bool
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
		sc.cut[surf.ID] = true
		if len(lst.files) == 0 {
			sc.mark(surf.ID, model.SurfaceUnreadable)
		}
		loc := "~"
		if disp, ok := displayPath(p.Prefix+"/x", p, sc.env.Home, sc.env.GOOS == "windows"); ok {
			loc = strings.TrimSuffix(disp, "/x")
		}
		if sc.firstLimit() {
			sc.warn(warnx.From(warnx.WithDetail(model.CodeSurfaceParseFailed, loc, DetailWalkLimit, nil)))
		}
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
	sc.visited(ctx, surf)
	return found
}

// visited records that the patterns of surf were listed, unless the scan was stopped
// while listing: a surface with no file is then not installed, and one the scan never
// reached stays not visited.
func (sc *scan) visited(ctx context.Context, surf registry.Surface) {
	if ctx.Err() == nil && !sc.cut[surf.ID] && (sc.Source.root == "" || !sc.walkCut()) {
		sc.mark(surf.ID, model.SurfaceNotInstalled)
	}
}

// surface scans every file of one surface. It returns false when the scan is stopping.
func (sc *scan) surface(ctx context.Context, surf registry.Surface, pats []Pattern) bool {
	var sels []parse.Selector
	for _, f := range surf.Fields {
		if sel, err := parse.ParseSelector(f); err == nil {
			sels = append(sels, sel)
		}
	}
	lists := make([][]file, len(pats))
	for i, p := range pats {
		lists[i] = slices.Clone(sc.list(ctx, surf, p))
		slices.SortFunc(lists[i], func(a, b file) int { return compareStr(a.display, b.display) })
	}
	sc.visited(ctx, surf)
	seen := map[string]bool{}
	for _, files := range lists {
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

// readCloser reads from r and closes c.
type readCloser struct {
	io.Reader
	io.Closer
}

// claim reports whether this source is the first to read the file of f in the run,
// across surfaces and across the machine and project scopes: files are deduped by
// resolved path, so a symlinked second path or a root that reaches a machine file reads
// it once. The file is open as rc.
func (sc *scan) claim(f file, rc io.ReadCloser) bool {
	abs := f.abs
	if sc.root != nil {
		abs = filepath.Join(sc.Source.root, filepath.FromSlash(f.rel))
	}
	fh, ok := rc.(*os.File)
	if !ok {
		return true
	}
	info, err := fh.Stat()
	if err != nil {
		return true
	}
	return sc.share.First(abs, info)
}

// exceeds reports whether reading a file of the given size would pass the byte budget
// of the source. The first time it does, it gives one surface_parse_failed warning,
// detail budget; every later file is skipped without a warning. A file that is skipped
// for its size anyway costs nothing.
func (sc *scan) exceeds(f file, format string, size int64) bool {
	if sc.over {
		return true
	}
	cost := size
	switch {
	case format == registry.ParseIPYNB && size > parse.NotebookRawLimit(sc.limit):
		cost = 0
	case format != registry.ParseIPYNB && format != registry.ParseJSONL && size > sc.limit:
		cost = 0
	}
	if cost > sc.bytesBudget-sc.spent {
		sc.over = true
		loc := "~"
		if sc.Source.root != "" {
			loc = "."
		}
		sc.warn(warnx.From(warnx.WithDetail(model.CodeSurfaceParseFailed, loc, DetailBudget, nil)))
		return true
	}
	sc.spent += cost
	return false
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
	var head []byte
	if surf.Parse != registry.ParseIPYNB {
		// A NUL byte in the first 8 KiB makes a file binary: skipped and counted, no
		// warning, no dedupe claim and no budget charge. A notebook is parsed by the
		// notebook reader instead.
		var binary bool
		var err error
		head, binary, err = source.SniffBinary(rc)
		if err != nil {
			sc.warn(warnx.From(warnx.New(model.CodeReadFailed, f.display, err)))
			return true
		}
		if binary {
			sc.binary.Add(1)
			return true
		}
	}
	if sc.scope == source.ScopeFiles && surf.Parse == registry.ParseJSONL && size > sc.limit {
		// A files scope bounds a whole transcript, not only each line.
		sc.warn(warnx.From(warnx.WithDetail(model.CodeFileTooLarge, f.display, source.DetailSizeLimit, nil)))
		return true
	}
	if sc.exceeds(f, surf.Parse, size) || !sc.claim(f, rc) {
		return true
	}
	if surf.Parse != registry.ParseIPYNB {
		rc = readCloser{io.MultiReader(bytes.NewReader(head), rc), rc}
	}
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
