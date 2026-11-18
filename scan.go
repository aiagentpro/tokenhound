package tokenhound

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"math"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/aiagentpro/tokenhound/internal/engine"
	"github.com/aiagentpro/tokenhound/internal/gitx"
	"github.com/aiagentpro/tokenhound/internal/netx"
)

// Errors returned by Scan. Every error caused by the Options themselves (no sources,
// an invalid Source, a negative duration or limit, an invalid ignore rule or
// baseline) also matches ErrInvalidOptions with errors.Is, besides its specific
// sentinel. Error messages name the offending field or index, never a value.
var (
	// ErrInvalidOptions: the Options cannot be used. Scan checks them before it starts
	// any work; the error also matches the specific sentinel below when there is one
	// (ErrNoSources, ErrInvalidSource, ErrInvalidIgnoreRule, ErrInvalidBaseline).
	ErrInvalidOptions = errors.New("tokenhound: invalid options")
	// ErrNoSources: Options.Sources is empty.
	ErrNoSources = errors.New("tokenhound: no sources to scan")
	// ErrInvalidSource: a Source is the zero value, has no path or reader, or names a
	// path that cannot be scanned at all.
	ErrInvalidSource = errors.New("tokenhound: invalid source")
	// ErrRegistry: the embedded provider registry failed to load. It is a defect of the
	// build, not of the input.
	ErrRegistry = errors.New("tokenhound: registry failed to load")
	// ErrGitNotFound: a History or Staged source needs git and no git binary is on PATH.
	ErrGitNotFound = errors.New("tokenhound: git not found")
	// ErrNotGitRepo: the repository of a History or Staged source is not inside a git
	// work tree.
	ErrNotGitRepo = errors.New("tokenhound: not a git repository")
	// ErrInvalidRef: HistoryOptions.Since or HistoryOptions.Until is not an acceptable
	// ref or does not resolve to a commit.
	ErrInvalidRef = errors.New("tokenhound: invalid ref")
	// ErrInvalidIgnoreRule: an Options.Ignore rule is invalid. The error names the
	// rule's index, never its value.
	ErrInvalidIgnoreRule = errors.New("tokenhound: invalid ignore rule")
	// ErrInvalidBaseline: Options.Baseline has a SchemaVersion newer than
	// BaselineSchemaVersion or a finding id that is not th_ plus 16 lowercase hex
	// characters. The error names the finding's index, never its value.
	ErrInvalidBaseline = errors.New("tokenhound: invalid baseline")
)

// Options configures a scan.
type Options struct {
	// Sources lists what to scan, for example Path(".") and Stdin().
	Sources []Source
	// IncludeTestKeys keeps findings from generated test keys (those carrying the
	// TOKENHOUNDTEST marker) unsuppressed.
	IncludeTestKeys bool
	// Timeout stops the scan and returns partial results with a timeout warning per
	// incomplete source; 0 means no timeout.
	Timeout time.Duration
	// IncludeIgnored makes a Path source walk every file, including ones .gitignore
	// excludes. By default, inside a git work tree with git installed, a Path source
	// reads only what git would commit: tracked files plus untracked files that are not
	// ignored. Outside a work tree, and for a single file, it always reads everything.
	IncludeIgnored bool
	// Now pins Meta.GeneratedAt, and so the age_days of first_seen, when not zero.
	// The zero value means the wall clock (the Unix epoch under Deterministic).
	Now time.Time
	// Deterministic pins Meta.GeneratedAt to the Unix epoch and Meta.DurationMS to 0,
	// so the same input gives byte-identical Reports.
	Deterministic bool
	// ToolVersion is reported in Meta.ToolVersion ("dev" when empty).
	ToolVersion string

	// Verify configures verification.
	Verify VerifyOptions
	// FailOn is the policy that fails a run. Scan does not apply it; front doors do.
	FailOn FailOn
	// Grade configures grading.
	Grade GradeOptions
	// Limits bound what the scan reads.
	Limits Limits
	// Network configures outgoing HTTPS calls.
	Network NetworkOptions
	// Hook configures the git hook.
	Hook HookOptions
	// Alerts configures alerts.
	Alerts AlertsOptions
	// Ping allows the opt-in ping call.
	Ping bool
	// Warnings are added to the Report as they are (for example config warnings).
	Warnings []Warning
	// Ignore holds the ignore rules (docs/schema/ignore.v1.md) the suppress stage
	// applies. The config package parses ignore files into it; a library caller may
	// build rules itself. Scan returns ErrInvalidIgnoreRule for a rule with an unknown
	// kind or scope, a malformed id, an empty or whitespace detector, an invalid or
	// absolute glob, or a loc rule without a positive line.
	Ignore []IgnoreRule
	// NoInlineAllow makes inline tokenhound:allow markers suppress nothing. Ignore
	// rules, the baseline and the test marker still apply. Agent hooks set it, so
	// content an agent proposes cannot allow its own key.
	NoInlineAllow bool
	// Baseline is the accepted set of findings (docs/schema/baseline.v1.json). When
	// set, the suppress stage sets NewVsBaseline on every unsuppressed finding: false
	// when its final id is in the baseline, true otherwise. Nil leaves the field
	// absent. The config package reads the baseline file into it; a library caller
	// may build one. Scan returns ErrInvalidBaseline for a SchemaVersion above
	// BaselineSchemaVersion or a malformed id.
	Baseline *Baseline
}

// Source is one thing to scan. Build it with Path, Staged, History, Since,
// AgentSurfaces, MachineSurfaces, ProjectSurfaces, SurfaceFiles, Stdin or Reader; the
// zero value is invalid.
type Source struct {
	adapter string
	path    string
	name    string
	since   string
	until   string
	remotes bool
	scope   string
	// surface is the registry surface id of SurfaceFiles and files its nfiles files
	// joined with NUL (a byte no path holds), so Source stays comparable.
	surface string
	files   string
	nfiles  int
	r       io.Reader
	// target is the target id of a Reader source ("" means "stdin").
	target string
}

// Path scans the directory p as a working tree, or the single file p. The walk skips
// .git, never follows symlinks inside the tree and reads plain files only (no archive
// expansion); p itself is followed if it is a symlink.
func Path(p string) Source { return Source{adapter: engine.SourceFS, path: p} }

// Staged scans the added lines of the staged changes (the index against HEAD) of the git
// repository at repo, with locations of kind staged. repo is a directory inside a git
// work tree; its target is the one Path(repo) reports, so the locations merge. Scan
// returns ErrGitNotFound without git and ErrNotGitRepo outside a work tree.
func Staged(repo string) Source { return Source{adapter: engine.SourceGitStaged, path: repo} }

// HistoryOptions configures History.
type HistoryOptions struct {
	// Since limits the scan to commits reachable from Until (HEAD when empty) but not
	// from this ref (a hex commit id, branch or tag). Empty scans every commit of
	// every ref, unless Until or ExcludeRemotes is set. An invalid or unresolvable ref
	// makes Scan return ErrInvalidRef.
	Since string
	// Until is the tip commit the scan ends at (a hex commit id, branch or tag).
	// Empty means HEAD, or every ref when Since is empty and ExcludeRemotes is false.
	// With an empty Since it scans every ancestor of Until. An invalid or
	// unresolvable ref makes Scan return ErrInvalidRef.
	Until string
	// ExcludeRemotes also leaves out every commit reachable from a remote-tracking
	// ref (refs/remotes/*). With an empty Since it scans the commits of Until (HEAD
	// when empty) that no remote-tracking ref has, instead of every ref: the commits
	// a push of a new branch would add.
	ExcludeRemotes bool
}

// History scans the added lines of every commit of the git repository at repo (git log
// -p --all, or the range opts.Since, opts.Until and opts.ExcludeRemotes select), with locations of kind commit that carry
// the commit, author name and UTC date. The target is the one Path(repo) reports. Scan
// returns ErrGitNotFound without git and ErrNotGitRepo outside a work tree. Findings
// get first_seen and age_days from their earliest commit.
func History(repo string, opts HistoryOptions) Source {
	return Source{adapter: engine.SourceGitHistory, path: repo, since: opts.Since, until: opts.Until,
		remotes: opts.ExcludeRemotes}
}

// Since scans the added lines of the commits reachable from HEAD but not from ref in
// the git repository at repo: the same Source as History(repo, HistoryOptions{Since:
// ref}). An empty ref, as in History, means every commit of every ref. Scan returns ErrInvalidRef when ref is not acceptable or does not resolve to
// a commit.
func Since(repo, ref string) Source { return History(repo, HistoryOptions{Since: ref}) }

// AgentSurfaces scans the machine-wide agent surfaces in the user's home directory: the
// same Source as MachineSurfaces, under the name the library documentation uses.
func AgentSurfaces() Source { return MachineSurfaces() }

// MachineSurfaces scans the files coding agents keep in the user's home directory:
// Claude Code, Codex and Cursor settings, MCP config, auth files and transcripts, shell
// histories (bash, zsh, fish, PowerShell), and the per-user .npmrc, .yarnrc and
// .pypirc. Locations have kind surface and the machine target; Report.SurfacesChecked
// lists each agent as found, not installed or unreadable. The home directory comes from
// the operating system (HOME, or USERPROFILE on Windows).
func MachineSurfaces() Source {
	return Source{adapter: engine.SourceSurface, scope: engine.ScopeMachine}
}

// ProjectSurfaces scans the agent files below the directory root: .env files, project
// .npmrc, .yarnrc and .pypirc, and project agent config such as .cursor/mcp.json and
// .claude/settings.local.json. Files are opened only through root, so a symlink cannot
// leave it; .git and node_modules are skipped. The target is the one Path(root)
// reports, so a file that Path also reads (a .env) gives one location, of kind
// surface. A root that is the home directory is skipped: MachineSurfaces reads it.
func ProjectSurfaces(root string) Source {
	return Source{adapter: engine.SourceSurface, scope: engine.ScopeProject, path: root}
}

// SurfaceFiles scans exactly the given files, and nothing else, with the parse format
// and field selectors of the registry surface whose id is surface (for example
// "claude-code" or "claude-code-transcripts"). No directory is walked and no
// pattern is expanded. Locations have kind surface, the machine target and the
// file's absolute path with forward slashes. A file that does not exist is skipped
// silently; one that is not a regular file (a symlink is never followed) gives a
// file_unreadable warning. A jsonl file larger than Limits.MaxFileBytes is skipped
// with a file_too_large warning. Scan returns an error matching ErrInvalidOptions
// for an unknown surface id or a source without files.
func SurfaceFiles(surface string, files ...string) Source {
	return Source{adapter: engine.SourceSurface, scope: engine.ScopeFiles, surface: surface,
		files: strings.Join(files, "\x00"), nfiles: len(files)}
}

// fileList returns the files of a SurfaceFiles source.
func (s Source) fileList() []string {
	if s.nfiles == 0 {
		return nil
	}
	return strings.Split(s.files, "\x00")
}

// Stdin scans standard input. Its locations have path "-".
func Stdin() Source { return Reader("-", os.Stdin) }

// Reader scans the stream r, reported under name (path "-" when name is empty) with
// target stdin.
func Reader(name string, r io.Reader) Source {
	if name == "" {
		name = "-"
	}
	return Source{adapter: engine.SourceStdin, name: name, r: r}
}

// WithTargetID returns a copy of the Reader source s whose findings are reported under
// a stdin target with this id instead of "stdin", for example "hook:claude-code".
// Other sources are returned unchanged.
func (s Source) WithTargetID(id string) Source {
	if s.adapter == engine.SourceStdin {
		s.target = id
	}
	return s
}

// String returns the source's display name.
func (s Source) String() string {
	switch s.adapter {
	case engine.SourceFS, engine.SourceGitHistory, engine.SourceGitStaged:
		return s.path
	case engine.SourceSurface:
		switch s.scope {
		case engine.ScopeMachine:
			return "surfaces"
		case engine.ScopeFiles:
			return s.surface
		}
		return s.path
	}
	return s.name
}

func (s Source) spec() (engine.SourceSpec, bool) {
	switch {
	case s.adapter == engine.SourceFS && s.path != "":
	case (s.adapter == engine.SourceGitHistory || s.adapter == engine.SourceGitStaged) && s.path != "":
	case s.adapter == engine.SourceStdin && s.r != nil:
	case s.adapter == engine.SourceSurface && s.scope == engine.ScopeMachine:
	case s.adapter == engine.SourceSurface && s.scope == engine.ScopeProject && s.path != "":
	case s.adapter == engine.SourceSurface && s.scope == engine.ScopeFiles && s.surface != "" && s.nfiles > 0 &&
		len(s.fileList()) == s.nfiles && !slices.Contains(s.fileList(), ""):
	default:
		return engine.SourceSpec{}, false
	}
	return engine.SourceSpec{Adapter: s.adapter, Path: s.path, Name: s.name, Since: s.since, Until: s.until,
		ExcludeRemotes: s.remotes, Reader: s.r,
		Scope: s.scope, Root: s.path, TargetID: s.target,
		SurfaceID: s.surface, Files: s.fileList()}, true
}

// Results is a running scan, returned by Scan. Its methods are safe for concurrent use.
type Results struct {
	run *engine.Run
}

// Scan starts a scan of opts.Sources and returns at once. Read progress from
// Results.Events and the final Report from Results.Wait. The scan stops at
// opts.Timeout or when ctx is done; Wait then returns the partial Report with a
// timeout warning per incomplete source, and no error is returned for it.
//
// Scan checks opts before it starts any work. Invalid options return nil Results and
// an error matching ErrInvalidOptions (and the specific sentinel, if any). Scan reads
// no config file and no environment variable; the network is used only for
// verification, configured by opts.Network.
func Scan(ctx context.Context, opts Options) (*Results, error) {
	if err := validate(opts); err != nil {
		return nil, err
	}
	cfg := engine.Config{
		IncludeTestKeys: opts.IncludeTestKeys,
		IncludeIgnored:  opts.IncludeIgnored,
		Timeout:         opts.Timeout,
		Deterministic:   opts.Deterministic,
		Now:             opts.Now,
		ToolVersion:     opts.ToolVersion,
		MaxFileBytes:    opts.Limits.MaxFileBytes,
		DecodeMaxDepth:  opts.Limits.DecodeMaxDepth,
		ExtraWarnings:   slices.Clone(opts.Warnings),
		Ignore:          slices.Clone(opts.Ignore),
		Baseline:        cloneBaseline(opts.Baseline),

		VerifyEnabled:        !opts.Verify.Disabled,
		VerifyMaxConcurrency: opts.Verify.MaxConcurrency,
		VerifyTimeout:        opts.Verify.Timeout,
		VerifyDeadline:       opts.Verify.Deadline,
		NoInlineAllow:        opts.NoInlineAllow,
		Network: netx.Config{
			HTTPSProxy: opts.Network.HTTPSProxy,
			NoProxy:    opts.Network.NoProxy,
			CABundle:   slices.Clone(opts.Network.CABundle),
			FromEnv:    opts.Network.FromEnv,
		},
		AllowHosts: slices.Clone(opts.Network.AllowHosts),

		GradeFThresholdUSDPerDay: opts.Grade.FThresholdUSDPerDay,
	}
	for _, s := range opts.Sources {
		spec, _ := s.spec() // validate checked every source
		cfg.Sources = append(cfg.Sources, spec)
	}
	cleanup := func() {}
	if len(opts.Network.CABundle) > 0 && hasGitSource(cfg.Sources) {
		// git reads its CA bundle from a file; it lives only as long as the scan.
		path, rm, err := writeCAFile(opts.Network.CABundle)
		if err != nil {
			return nil, fmt.Errorf("%w: CA bundle", ErrInvalidSource)
		}
		cfg.Git.CAFile, cleanup = path, rm
	}
	cfg.Git.HTTPSProxy, cfg.Git.NoProxy = opts.Network.HTTPSProxy, opts.Network.NoProxy
	run, err := engine.Start(ctx, cfg)
	if err != nil {
		cleanup()
		return nil, startError(err)
	}
	go func() {
		run.Wait()
		cleanup()
	}()
	return &Results{run: run}, nil
}

// validate checks opts before any work starts. Errors name a field or an index, never
// a value, so they cannot carry key material.
func validate(opts Options) error {
	if len(opts.Sources) == 0 {
		return fmt.Errorf("%w: %w", ErrInvalidOptions, ErrNoSources)
	}
	for i, s := range opts.Sources {
		if _, ok := s.spec(); !ok {
			return fmt.Errorf("%w: %w: source %d", ErrInvalidOptions, ErrInvalidSource, i)
		}
	}
	negative := []struct {
		field string
		bad   bool
	}{
		{"Timeout", opts.Timeout < 0},
		{"Verify.MaxConcurrency", opts.Verify.MaxConcurrency < 0},
		{"Verify.Timeout", opts.Verify.Timeout < 0},
		{"Grade.FThresholdUSDPerDay", opts.Grade.FThresholdUSDPerDay < 0},
		{"Limits.MaxFileBytes", opts.Limits.MaxFileBytes < 0},
		{"Limits.ArchiveMaxBytes", opts.Limits.ArchiveMaxBytes < 0},
		{"Limits.ArchiveMaxDepth", opts.Limits.ArchiveMaxDepth < 0},
		{"Limits.ArchiveMaxEntries", opts.Limits.ArchiveMaxEntries < 0},
		{"Limits.DecodeMaxDepth", opts.Limits.DecodeMaxDepth < 0},
	}
	for _, n := range negative {
		if n.bad {
			return fmt.Errorf("%w: %s is negative", ErrInvalidOptions, n.field)
		}
	}
	if t := opts.Grade.FThresholdUSDPerDay; math.IsNaN(t) || math.IsInf(t, 0) {
		return fmt.Errorf("%w: Grade.FThresholdUSDPerDay is not finite", ErrInvalidOptions)
	}
	// The network rules mirror internal/netx, so a bad value fails here and not later
	// in the verify stage with an error that does not match ErrInvalidOptions.
	if len(opts.Network.CABundle) > 0 && !x509.NewCertPool().AppendCertsFromPEM(opts.Network.CABundle) {
		return fmt.Errorf("%w: Network.CABundle has no PEM certificate", ErrInvalidOptions)
	}
	if !validProxy(opts.Network.HTTPSProxy) {
		return fmt.Errorf("%w: Network.HTTPSProxy is not a valid proxy URL", ErrInvalidOptions)
	}
	return nil
}

// validProxy reports whether internal/netx accepts raw as a proxy URL: empty, or an
// http or https URL with a host, where a bare host:port means http.
func validProxy(raw string) bool {
	if raw == "" {
		return true
	}
	if !strings.Contains(raw, "://") {
		raw = "http://" + raw
	}
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != ""
}

// cloneBaseline copies b so the scan never shares the caller's slice.
func cloneBaseline(b *Baseline) *Baseline {
	if b == nil {
		return nil
	}
	c := *b
	c.Findings = slices.Clone(b.Findings)
	return &c
}

// hasGitSource reports whether any source runs git for its history or index.
func hasGitSource(specs []engine.SourceSpec) bool {
	return slices.ContainsFunc(specs, func(s engine.SourceSpec) bool {
		return s.Adapter == engine.SourceGitHistory || s.Adapter == engine.SourceGitStaged
	})
}

// writeCAFile writes pem to a private temporary file and returns its path and a
// function that removes it.
func writeCAFile(pem []byte) (path string, remove func(), err error) {
	f, err := os.CreateTemp("", "tokenhound-ca-*.pem")
	if err != nil {
		return "", nil, err
	}
	remove = func() { _ = os.Remove(f.Name()) }
	if _, err := f.Write(pem); err != nil {
		_ = f.Close()
		remove()
		return "", nil, err
	}
	if err := f.Close(); err != nil {
		remove()
		return "", nil, err
	}
	return f.Name(), remove, nil
}

// startError maps an engine start error to the public sentinels.
func startError(err error) error {
	switch {
	case errors.Is(err, gitx.ErrNotFound):
		return fmt.Errorf("%w: %w", ErrGitNotFound, err)
	case errors.Is(err, gitx.ErrNotRepo):
		return fmt.Errorf("%w: %w", ErrNotGitRepo, err)
	case errors.Is(err, gitx.ErrBadRef):
		return fmt.Errorf("%w: %w", ErrInvalidRef, err)
	case errors.Is(err, engine.ErrSource):
		return fmt.Errorf("%w: %w: %w", ErrInvalidOptions, ErrInvalidSource, err)
	case errors.Is(err, engine.ErrRegistry):
		return fmt.Errorf("%w: %w", ErrRegistry, err)
	case errors.Is(err, engine.ErrIgnoreRule):
		return fmt.Errorf("%w: %w: %w", ErrInvalidOptions, ErrInvalidIgnoreRule, err)
	case errors.Is(err, engine.ErrBaseline):
		return fmt.Errorf("%w: %w: %w", ErrInvalidOptions, ErrInvalidBaseline, err)
	}
	return err
}

// Events returns the progress event channel. Only three kinds are sent:
// EventFindingDetected the first time a credential is seen, EventLocationAdded for
// every later sighting and EventStatusUpdated when verification changes a status.
// Events are progress, never final: a finding may still be suppressed, merged or
// re-ranked before the barrier, so read results from Wait or Findings. Events carry
// the redacted key only, never key material.
//
// The first call starts delivery; every call returns the same channel. It closes
// after the final Report is built and every queued event was delivered. Events are
// queued without bound, so a caller that never calls Events, or stops receiving,
// never blocks or slows the scan.
func (r *Results) Events() <-chan Event { return r.run.Events() }

// Progress returns how many files and streams have reached detection so far and how
// many commits were scanned, for a progress display. It is safe to call while the
// scan runs.
func (r *Results) Progress() (files, commits int) { return r.run.Progress() }

// Wait blocks until the scan is done and returns the final Report, built once at the
// barrier after every source, verification and enrichment finished (or the scan
// stopped). Findings are in final sorted order. Every call returns the same Report;
// treat it as read-only. It never blocks on unread events.
func (r *Results) Wait() *Report { return r.run.Wait() }

// Findings yields the findings of the final Report in final order. It waits for the
// barrier (Wait) first, so it never yields a provisional finding. The method value
// results.Findings is an iter.Seq[Finding]: use it as
// for f := range results.Findings { ... }.
func (r *Results) Findings(yield func(Finding) bool) {
	for _, f := range r.Wait().Findings {
		if !yield(f) {
			return
		}
	}
}
