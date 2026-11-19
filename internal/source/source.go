package source

import (
	"context"
	"io"
	"io/fs"
	"math"

	"github.com/aiagentpro/tokenhound/internal/candidate"
	"github.com/aiagentpro/tokenhound/internal/gitx"
	"github.com/aiagentpro/tokenhound/internal/registry"
	"github.com/aiagentpro/tokenhound/internal/stagereg"
	"github.com/aiagentpro/tokenhound/pkg/model"
)

// Source is the source stage interface. Scan reads its target and calls emit once per
// chunk of content. emit returns false when the scan is stopping; Scan then returns
// ctx.Err() (the engine marks the source incomplete). Per-item failures go to warn and
// the scan continues; Scan returns a non-nil error only when it stopped early.
//
// Name is the display name used in warnings about the whole source (for example a
// timeout), and Target is the target every emitted Location carries.
type Source interface {
	Scan(ctx context.Context, emit func(candidate.Chunk) bool, warn func(model.Warning)) error
	Name() string
	Target() model.Target
}

// HistoryReporter is implemented by a source that walks git history. The engine reads
// it after the sources finish to fill Meta.HistoryScanned and Meta.CommitsScanned.
type HistoryReporter interface {
	// History reports whether the history walk actually ran (git started) and how many
	// commits it has walked so far. It is safe to call while Scan runs.
	History() (ran bool, commits int)
}

// PathPrefixReporter is implemented by a source whose Location paths are relative to
// its root. The engine copies the first reporting source's prefix into
// Meta.PathPrefix, so reporters that need repository paths (gha, SARIF) can join it.
type PathPrefixReporter interface {
	// PathPrefix returns the slash path of the source root relative to the top level
	// of the enclosing git work tree: "" at the top level or outside git.
	PathPrefix() string
}

// SurfaceReporter is implemented by a source that looks for agent surfaces. The engine
// reads it after the sources finish and merges the statuses of every source into
// Report.SurfacesChecked.
type SurfaceReporter interface {
	// Surfaces returns the status of every surface the source looks for, sorted by
	// surface id. It is safe to call while Scan runs.
	Surfaces() []model.SurfaceStatus
}

// Spec says what a source adapter reads.
type Spec struct {
	// Path is a directory or file (fs adapter).
	Path string
	// Name is the display name and Location path of a stream (stdin adapter).
	Name string
	// Reader is the stream to read (stdin adapter).
	Reader io.Reader
	// TargetID is the target id of a stream (stdin adapter); empty means "stdin".
	TargetID string
	// FS replaces the operating system file system rooted at Path (tests only).
	FS fs.FS
	// MaxBytes is the largest file or stream read; larger ones are skipped with a
	// file_too_large warning. 0 or less means DefaultMaxBytes.
	MaxBytes int64
	// Scope is "machine" or "project" (surface adapter): machine surfaces read the
	// per-user files under Home, project surfaces read files below Root.
	Scope string
	// Home is the home directory of a machine surface scan; empty means the OS home.
	Home string
	// Root is the scan root of a project surface scan; empty means Path.
	Root string
	// SurfaceID is the registry surface whose parse format and fields read Files
	// (files scope).
	SurfaceID string
	// Files are the files a files-scope surface scan reads, and nothing else.
	Files []string
	// MaxWalkEntries is the entry budget of one surface file walk (0: the default).
	MaxWalkEntries int
	// GOOS and Getenv replace runtime.GOOS and os.Getenv when resolving surface paths
	// (tests only).
	GOOS   string
	Getenv func(string) string
	// Registry supplies the surface entries (surface adapter); nil means the embedded
	// snapshot.
	Registry *registry.Registry
	// Share is the state the surface sources of one run share (walk budget and
	// dedupe of files); nil gives the source its own.
	Share *SurfaceShare
	// IncludeIgnored makes the fs adapter walk every file instead of listing what git
	// would commit when the root is inside a git work tree.
	IncludeIgnored bool
	// Since limits the git-history adapter to commits reachable from HEAD but not
	// from this ref; empty means the whole history. It is validated by the adapter.
	Since string
	// Until is the tip commit of the git-history adapter (empty: HEAD, or every ref
	// when Since is empty and ExcludeRemotes is false). It is validated by the adapter.
	Until string
	// ExcludeRemotes makes the git-history adapter leave out commits reachable from
	// refs/remotes/*.
	ExcludeRemotes bool
	// GitConfig is the proxy and CA configuration handed to git.
	GitConfig gitx.Config
}

// Surface scopes.
const (
	// ScopeMachine reads the per-user files of agents under the home directory.
	ScopeMachine = "machine"
	// ScopeProject reads the project-tier files of agents below the scan root.
	ScopeProject = "project"
	// ScopeFiles reads exactly the listed files with one surface's parser.
	ScopeFiles = "files"
)

// DefaultMaxBytes is the file size limit when Spec.MaxBytes is not set (10 MiB).
const DefaultMaxBytes = 10 << 20

// DetailSizeLimit is the detail code of a file_too_large warning.
const DetailSizeLimit = "size_limit"

// Limit returns s.MaxBytes, or DefaultMaxBytes when it is not set.
func (s Spec) Limit() int64 {
	if s.MaxBytes <= 0 {
		return DefaultMaxBytes
	}
	return s.MaxBytes
}

// ReadLimited reads r up to limit bytes. It reports tooLarge, with no data, when r
// holds more than limit bytes. A limit at or above math.MaxInt64 reads as
// math.MaxInt64 - 1 so that limit+1 cannot overflow.
func ReadLimited(r io.Reader, limit int64) (data []byte, tooLarge bool, err error) {
	if limit == math.MaxInt64 {
		limit = math.MaxInt64 - 1
	}
	data, err = io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, false, err
	}
	if int64(len(data)) > limit {
		return nil, true, nil
	}
	return data, false, nil
}

// Factory builds a Source from a Spec. It returns an error when the spec cannot be
// scanned at all (for example a path that does not exist).
type Factory func(Spec) (Source, error)

var adapters stagereg.Registry[Factory]

// Register adds a source adapter. Adapters call it from init().
func Register(name string, f Factory) { adapters.Register(name, f) }

// Lookup returns the source adapter registered under name.
func Lookup(name string) (Factory, bool) { return adapters.Lookup(name) }

// Stopped returns the error a Source returns when emit reported that the scan is
// stopping: ctx.Err(), or context.Canceled if ctx is not done yet.
func Stopped(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return context.Canceled
}
