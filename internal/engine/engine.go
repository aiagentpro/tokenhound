package engine

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/aiagentpro/tokenhound/internal/candidate"
	"github.com/aiagentpro/tokenhound/internal/decode"
	"github.com/aiagentpro/tokenhound/internal/detect"
	"github.com/aiagentpro/tokenhound/internal/enrich"
	"github.com/aiagentpro/tokenhound/internal/fixplan"
	"github.com/aiagentpro/tokenhound/internal/gitx"
	"github.com/aiagentpro/tokenhound/internal/grade"
	"github.com/aiagentpro/tokenhound/internal/netx"
	"github.com/aiagentpro/tokenhound/internal/registry"
	"github.com/aiagentpro/tokenhound/internal/source"
	"github.com/aiagentpro/tokenhound/internal/suppress"
	"github.com/aiagentpro/tokenhound/internal/verify"
	"github.com/aiagentpro/tokenhound/internal/warnx"
	"github.com/aiagentpro/tokenhound/pkg/model"

	// Source adapters register themselves at init().
	_ "github.com/aiagentpro/tokenhound/internal/source/fs"
	_ "github.com/aiagentpro/tokenhound/internal/source/git"
	_ "github.com/aiagentpro/tokenhound/internal/source/stdin"
	_ "github.com/aiagentpro/tokenhound/internal/source/surface"
)

// Source adapter names.
const (
	// SourceFS reads a working tree directory or one file.
	SourceFS = "fs"
	// SourceStdin reads one stream.
	SourceStdin = "stdin"
	// SourceSurface reads agent surface files (settings, allowlists, MCP config,
	// transcripts) of one scope.
	SourceSurface = "surface"
	// SourceGitHistory reads the added lines of a repository's history.
	SourceGitHistory = "git-history"
	// SourceGitStaged reads the added lines of a repository's index.
	SourceGitStaged = "git-staged"
)

// Surface source scopes (SourceSpec.Scope).
const (
	// ScopeMachine reads per-user agent files under the home directory.
	ScopeMachine = source.ScopeMachine
	// ScopeProject reads project-tier agent files below the scan root.
	ScopeProject = source.ScopeProject
	// ScopeFiles reads exactly SourceSpec.Files with one surface's parser.
	ScopeFiles = source.ScopeFiles
)

// DefaultToolVersion is Meta.ToolVersion when Config.ToolVersion is empty.
const DefaultToolVersion = "dev"

// SourceSpec is one source to scan: an adapter name and what it reads.
type SourceSpec struct {
	// Adapter is the source adapter name, for example SourceFS or SourceStdin.
	Adapter string
	// Path is the directory or file of an fs source, or the repository of a git source.
	Path string
	// Since limits a git-history source to commits reachable from HEAD but not from
	// this ref (empty: the whole history).
	Since string
	// Until is the tip of a git-history source (empty: HEAD, or every ref when Since
	// is empty and ExcludeRemotes is false).
	Until string
	// ExcludeRemotes leaves out commits reachable from refs/remotes/* (git-history).
	ExcludeRemotes bool
	// Name is the display name of a stream source ("-" when empty).
	Name string
	// Reader is the stream of a stream source.
	Reader io.Reader
	// FS replaces the operating system file system of an fs source (tests only).
	FS fs.FS
	// Scope is ScopeMachine, ScopeProject or ScopeFiles (surface source).
	Scope string
	// SurfaceID is the registry surface whose parser reads Files (ScopeFiles).
	SurfaceID string
	// Files are the files of a ScopeFiles surface source.
	Files []string
	// Home is the home directory of a machine surface scan; empty means the OS home.
	Home string
	// Root is the scan root of a project surface scan; empty means Path.
	Root string
	// TargetID is the target id of a stream source; empty means "stdin".
	TargetID string
}

// Adapters names the adapter of each stage. Empty fields select the defaults.
type Adapters struct {
	Decode, Detect, Suppress, Verify, Enrich, Grade, FixPlan string
}

// defaults are the adapters used for empty Adapters fields.
var defaults = Adapters{
	Decode:   decode.Standard,
	Detect:   detect.Patterns,
	Suppress: suppress.Default,
	Verify:   verify.Off,
	Enrich:   enrich.Spend,
	Grade:    grade.Default,
	FixPlan:  fixplan.Default,
}

// Config configures one scan.
type Config struct {
	Sources []SourceSpec
	// IncludeTestKeys keeps findings from generated test keys unsuppressed.
	IncludeTestKeys bool
	// Ignore are the ignore rules the suppress stage applies; an invalid rule makes
	// Start return ErrIgnoreRule.
	Ignore []model.IgnoreRule
	// Baseline is the accepted set of findings the suppress stage compares final ids
	// with (nil: no comparison); an invalid one makes Start return ErrBaseline.
	Baseline *model.Baseline
	// Timeout stops the scan and returns partial results; 0 means no timeout.
	Timeout time.Duration
	// Deterministic pins Meta.GeneratedAt to the Unix epoch and DurationMS to 0.
	Deterministic bool
	// Now pins Meta.GeneratedAt (and so the age of first_seen) when not zero; the zero
	// value means the wall clock, or the epoch under Deterministic.
	Now time.Time
	// IncludeIgnored makes fs sources walk every file, ignored ones too, instead of
	// listing what git would commit.
	IncludeIgnored bool
	// Git is the proxy and CA configuration handed to git.
	Git gitx.Config
	// ToolVersion is Meta.ToolVersion (DefaultToolVersion when empty).
	ToolVersion string
	// Registry is the provider registry; nil means the embedded snapshot, whose load
	// warnings are then added to the Report.
	Registry *registry.Registry
	// RegistryWarnings are added to the Report when Registry is set.
	RegistryWarnings []model.Warning
	// Adapters picks the stage adapters by name.
	Adapters Adapters
	// Workers is the number of workers per concurrent stage; 0 means GOMAXPROCS.
	Workers int
	// MaxFileBytes is the largest file or stream a source reads; larger ones are
	// skipped with a file_too_large warning. 0 or less means the source default.
	MaxFileBytes int64
	// ExtraWarnings are added to the Report as they are (config warnings).
	ExtraWarnings []model.Warning
	// DecodeMaxDepth bounds nested decoding (limits.decode_max_depth); 0 or less
	// means the decoder default (3).
	DecodeMaxDepth int
	// VerifyEnabled selects the live verify adapter when Adapters.Verify is empty; the
	// zero value keeps verification off.
	VerifyEnabled bool
	// VerifyMaxConcurrency caps concurrent verify calls (0: the verifier default, 8).
	VerifyMaxConcurrency int
	// VerifyTimeout bounds one verify call (0: the verifier default, 10s).
	VerifyTimeout time.Duration
	// VerifyDeadline bounds all verification from the start of the scan (0: none);
	// findings not verified by then are unknown with status_reason deadline.
	VerifyDeadline time.Duration
	// NoInlineAllow makes inline tokenhound:allow markers suppress nothing.
	NoInlineAllow bool
	// Network is the transport configuration of the verify client (proxy, CA bundle,
	// and the DialAddrs test hook, which only tests set).
	Network netx.Config
	// AllowHosts are extra hosts the verify client may reach.
	AllowHosts []string
	// GradeFThresholdUSDPerDay is the summed live dollars at risk per day at which a
	// target gets grade F (0: the grader default, 500).
	GradeFThresholdUSDPerDay float64
}

// Errors returned by Start.
var (
	// ErrNoSources: the config names no source.
	ErrNoSources = errors.New("engine: no sources")
	// ErrSource: a source cannot be scanned at all.
	ErrSource = errors.New("engine: invalid source")
	// ErrUnknownAdapter: no adapter is registered under a configured name.
	ErrUnknownAdapter = errors.New("engine: unknown adapter")
	// ErrRegistry: the embedded registry failed to load.
	ErrRegistry = errors.New("engine: registry failed to load")
	// ErrIgnoreRule: an ignore rule in Config.Ignore is invalid.
	ErrIgnoreRule = errors.New("engine: invalid ignore rule")
	// ErrBaseline: Config.Baseline is invalid.
	ErrBaseline = errors.New("engine: invalid baseline")
)

// loadDefaultRegistry loads the embedded registry when Config.Registry is nil.
// Tests replace it to simulate a broken snapshot.
var loadDefaultRegistry = registry.Default

// stages holds one instance of each stage adapter.
type stages struct {
	decoder  decode.Decoder
	detector detect.Detector
	supp     suppress.Suppressor
	verifier verify.Verifier
	enricher enrich.Enricher
	grader   grade.Grader
	planner  fixplan.FixPlanner
	// verifierOff is true when the verify adapter is the offline one (Meta.Verification).
	verifierOff bool
}

// srcState tracks whether a source finished and whether anything of it was dropped.
type srcState struct {
	done       atomic.Bool
	incomplete atomic.Bool
}

// Run is one running scan.
type Run struct {
	cfg      Config
	reg      *registry.Registry
	sources  []source.Source
	st       stages
	workers  int
	started  time.Time
	regWarns []model.Warning

	report *model.Report
	done   chan struct{}
	// files counts the chunks sources handed to detection (Meta.FilesScanned).
	files atomic.Int64

	evMu       sync.Mutex
	evQueue    []model.Event
	evClosed   bool
	evNotify   chan struct{}
	eventsOnce sync.Once
	events     chan model.Event
}

// Start validates cfg, builds every stage and source, and starts the scan. The scan
// stops at cfg.Timeout or when ctx is done, and then returns partial results.
func Start(ctx context.Context, cfg Config) (*Run, error) {
	if len(cfg.Sources) == 0 {
		return nil, ErrNoSources
	}
	r := &Run{cfg: cfg, started: time.Now(), done: make(chan struct{}), evNotify: make(chan struct{}, 1)}
	r.reg, r.regWarns = cfg.Registry, slices.Clone(cfg.RegistryWarnings)
	if r.reg == nil {
		reg, warns, err := loadDefaultRegistry()
		if err != nil {
			return nil, fmt.Errorf("%w: %w", ErrRegistry, err)
		}
		if reg == nil {
			return nil, ErrRegistry
		}
		r.reg, r.regWarns = reg, warns
	}
	if err := r.buildStages(); err != nil {
		return nil, err
	}
	share := source.NewSurfaceShare()
	for i, spec := range cfg.Sources {
		f, ok := source.Lookup(spec.Adapter)
		if !ok {
			return nil, fmt.Errorf("%w: source %d: %w", ErrSource, i, ErrUnknownAdapter)
		}
		s, err := f(source.Spec{
			Path: spec.Path, Name: spec.Name, Reader: spec.Reader, FS: spec.FS, MaxBytes: cfg.MaxFileBytes,
			Scope: spec.Scope, Home: spec.Home, Root: spec.Root, TargetID: spec.TargetID, Registry: r.reg,
			SurfaceID: spec.SurfaceID, Files: spec.Files,
			IncludeIgnored: cfg.IncludeIgnored, Since: spec.Since, Until: spec.Until,
			ExcludeRemotes: spec.ExcludeRemotes, GitConfig: cfg.Git, Share: share,
		})
		if err != nil {
			return nil, fmt.Errorf("%w: source %d: %w", ErrSource, i, err)
		}
		r.sources = append(r.sources, s)
	}
	r.workers = cfg.Workers
	if r.workers <= 0 {
		r.workers = runtime.GOMAXPROCS(0)
	}
	go r.run(ctx)
	return r, nil
}

// verifyDeadline is the absolute verification deadline, or the zero time for none.
func (r *Run) verifyDeadline() time.Time {
	if r.cfg.VerifyDeadline <= 0 {
		return time.Time{}
	}
	return r.started.Add(r.cfg.VerifyDeadline)
}

// verifyDefault is the verify adapter used when Adapters.Verify is empty.
func (r *Run) verifyDefault() string {
	if r.cfg.VerifyEnabled {
		return verify.Live
	}
	return defaults.Verify
}

func pick(name, def string) string {
	if name == "" {
		return def
	}
	return name
}

// lookup builds the adapter named name from a stage registry.
func lookup[F any, T any](stage, name string, find func(string) (F, bool), build func(F) (T, error)) (T, error) {
	var zero T
	f, ok := find(name)
	if !ok {
		return zero, fmt.Errorf("%w: %s %q", ErrUnknownAdapter, stage, name)
	}
	v, err := build(f)
	if err != nil {
		return zero, fmt.Errorf("engine: %s adapter %q: %w", stage, name, err)
	}
	return v, nil
}

func (r *Run) buildStages() error {
	a := r.cfg.Adapters
	var err error
	if r.st.decoder, err = lookup("decode", pick(a.Decode, defaults.Decode), decode.Lookup,
		func(f decode.Factory) (decode.Decoder, error) {
			return f(decode.Options{MaxDepth: r.cfg.DecodeMaxDepth})
		}); err != nil {
		return err
	}
	if r.st.detector, err = lookup("detect", pick(a.Detect, defaults.Detect), detect.Lookup,
		func(f detect.Factory) (detect.Detector, error) { return f(detect.Options{Registry: r.reg}) }); err != nil {
		return err
	}
	if r.st.supp, err = lookup("suppress", pick(a.Suppress, defaults.Suppress), suppress.Lookup,
		func(f suppress.Factory) (suppress.Suppressor, error) {
			return f(suppress.Options{
				IncludeTestKeys: r.cfg.IncludeTestKeys, Rules: r.cfg.Ignore, Baseline: r.cfg.Baseline,
				NoInlineAllow: r.cfg.NoInlineAllow,
			})
		}); err != nil {
		if errors.Is(err, suppress.ErrInvalidRule) {
			return fmt.Errorf("%w: %w", ErrIgnoreRule, err)
		}
		if errors.Is(err, suppress.ErrInvalidBaseline) {
			return fmt.Errorf("%w: %w", ErrBaseline, err)
		}
		return err
	}
	r.st.verifierOff = pick(a.Verify, r.verifyDefault()) == verify.Off
	if r.st.verifier, err = lookup("verify", pick(a.Verify, r.verifyDefault()), verify.Lookup,
		func(f verify.Factory) (verify.Verifier, error) {
			return f(verify.Options{
				Registry: r.reg, Network: r.cfg.Network, AllowHosts: r.cfg.AllowHosts,
				Timeout: r.cfg.VerifyTimeout, MaxConcurrency: r.cfg.VerifyMaxConcurrency,
				Deadline: r.verifyDeadline(),
			})
		}); err != nil {
		return err
	}
	if r.st.enricher, err = lookup("enrich", pick(a.Enrich, defaults.Enrich), enrich.Lookup,
		func(f enrich.Factory) (enrich.Enricher, error) { return f(enrich.Options{Registry: r.reg}) }); err != nil {
		return err
	}
	if r.st.grader, err = lookup("grade", pick(a.Grade, defaults.Grade), grade.Lookup,
		func(f grade.Factory) (grade.Grader, error) {
			return f(grade.Options{FThresholdUSDPerDay: r.cfg.GradeFThresholdUSDPerDay})
		}); err != nil {
		return err
	}
	r.st.planner, err = lookup("fixplan", pick(a.FixPlan, defaults.FixPlan), fixplan.Lookup,
		func(f fixplan.Factory) (fixplan.FixPlanner, error) { return f(fixplan.Options{Registry: r.reg}) })
	return err
}

// BuildFixPlan returns the fix plan of f built with the embedded registry: the same
// plan the default fixplan stage sets during a scan.
func BuildFixPlan(f model.Finding) (*model.FixPlan, error) {
	reg, _, err := loadDefaultRegistry()
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrRegistry, err)
	}
	if reg == nil {
		return nil, ErrRegistry
	}
	return fixplan.Build(f, reg), nil
}

type chunkItem struct {
	src   int
	chunk candidate.Chunk
}

type candItem struct {
	src  int
	cand candidate.Candidate
}

// run streams every source through the stages, waits at the barrier and builds the
// Report.
func (r *Run) run(parent context.Context) {
	var (
		ctx    context.Context
		cancel context.CancelFunc
	)
	if r.cfg.Timeout > 0 {
		ctx, cancel = context.WithTimeout(parent, r.cfg.Timeout)
	} else {
		ctx, cancel = context.WithCancel(parent)
	}
	defer cancel()

	states := make([]srcState, len(r.sources))
	var (
		mu       sync.Mutex
		warnings []model.Warning
		targets  = map[model.Target]bool{}
	)
	for _, s := range r.sources {
		targets[s.Target()] = true
	}
	warn := func(w model.Warning) {
		mu.Lock()
		warnings = append(warnings, w)
		mu.Unlock()
	}

	chunks := make(chan chunkItem, 2*r.workers)
	cands := make(chan candItem, 2*r.workers)
	finds := make(chan model.Finding, 2*r.workers)

	// Sources: one goroutine each. chunks is never closed, because a source blocked
	// past the timeout may still call emit later; workers stop on srcDone or ctx.
	var srcWG sync.WaitGroup
	for i, s := range r.sources {
		srcWG.Go(func() {
			emit := func(c candidate.Chunk) bool {
				mu.Lock()
				targets[c.Location.Target] = true
				mu.Unlock()
				select {
				case chunks <- chunkItem{src: i, chunk: c}:
					r.files.Add(1)
					return true
				case <-ctx.Done():
					states[i].incomplete.Store(true)
					return false
				}
			}
			err := s.Scan(ctx, emit, warn)
			switch {
			case err != nil && ctx.Err() != nil:
				states[i].incomplete.Store(true)
			case err != nil:
				warn(warnx.From(err))
			}
			states[i].done.Store(true)
		})
	}
	srcDone := make(chan struct{})
	go func() {
		srcWG.Wait()
		close(srcDone)
	}()

	// Decode and detect workers. Decoded chunks are not counted in files_scanned. One
	// detect Batch covers a source chunk and every chunk decoded from it, so parts of
	// a multi-part credential pair across them; End is always called and honours ctx.
	process := func(it chunkItem) {
		emitCand := func(cand candidate.Candidate) bool {
			select {
			case cands <- candItem{src: it.src, cand: cand}:
				return true
			case <-ctx.Done():
				states[it.src].incomplete.Store(true)
				return false
			}
		}
		b := r.st.detector.Begin()
		r.st.decoder.Decode(ctx, it.chunk, func(c candidate.Chunk) bool {
			b.Detect(ctx, c, emitCand, r.event)
			if ctx.Err() != nil {
				states[it.src].incomplete.Store(true)
				return false
			}
			return true
		}, warn)
		b.End(ctx, emitCand, r.event)
		if ctx.Err() != nil {
			states[it.src].incomplete.Store(true)
		}
	}
	var detWG sync.WaitGroup
	for range r.workers {
		detWG.Go(func() {
			for {
				select {
				case <-ctx.Done():
					return
				case it := <-chunks:
					process(it)
				case <-srcDone:
					// Every source has returned: finish what is buffered.
					for {
						select {
						case it := <-chunks:
							process(it)
						default:
							return
						}
					}
				}
			}
		})
	}
	go func() {
		detWG.Wait()
		// Chunks still buffered were dropped by the stop.
	drain:
		for {
			select {
			case it := <-chunks:
				states[it.src].incomplete.Store(true)
			default:
				break drain
			}
		}
		close(cands)
	}()

	// verifyEnrich runs verify and enrich on a decided candidate and hands the
	// finding to the barrier.
	verifyEnrich := func(it candItem, c candidate.Candidate) {
		f := r.st.verifier.Verify(ctx, c)
		// A not-verified result tells a reader nothing new, so only a result
		// verification actually produced is announced.
		if f.Status != model.StatusNotVerified && (f.Status != c.Finding.Status || f.Verified != c.Finding.Verified) {
			r.event(model.Event{Kind: model.EventStatusUpdated, ID: f.ID, Provider: f.Provider, Detector: f.Detector, Redacted: f.Redacted})
		}
		r.st.enricher.Enrich(ctx, &f)
		select {
		case finds <- f:
		case <-ctx.Done():
			states[it.src].incomplete.Store(true)
		}
	}

	// Suppress, verify and enrich workers. A candidate whose first location is
	// covered by a location-level fact (path or loc rule, inline allow) is held: a
	// later location may be uncovered, so it is neither verified nor enriched until
	// every source has finished detecting. Every other candidate streams on (AD-11):
	// its first location is uncovered, so it can never be fully covered.
	var (
		postWG sync.WaitGroup
		heldMu sync.Mutex
		held   []candItem
	)
	for range r.workers {
		postWG.Go(func() {
			for it := range cands {
				if ctx.Err() != nil {
					states[it.src].incomplete.Store(true)
					continue // drop and drain
				}
				c := it.cand
				if r.st.supp.Hold(c) {
					heldMu.Lock()
					held = append(held, it)
					heldMu.Unlock()
					continue
				}
				r.st.supp.Suppress(&c)
				verifyEnrich(it, c)
			}
		})
	}
	go func() {
		// cands closes only after detection is complete, so once every post worker
		// has returned the merged locations and facts of each held candidate are
		// final.
		postWG.Wait()
		r.decideHeld(ctx, held, states, verifyEnrich)
		close(finds)
	}()

	// The barrier: collect every finding that reached the end of the stream.
	collected := map[string]model.Finding{}
	for f := range finds {
		collected[f.ID] = f
	}

	stopErr := ctx.Err()
	mu.Lock()
	rep := r.build(collected, targets, warnings)
	mu.Unlock()
	if stopErr != nil {
		for i, s := range r.sources {
			if !states[i].done.Load() || states[i].incomplete.Load() {
				rep.Warnings = append(rep.Warnings, warnx.From(warnx.New(model.CodeTimeout, s.Name(), stopErr)))
			}
		}
	}
	sortWarnings(rep)
	r.report = rep

	r.evMu.Lock()
	r.evClosed = true
	r.evMu.Unlock()
	r.notify()
	close(r.done)
}

// decideHeld decides every held candidate on its merged locations and inline allow
// facts, then verifies and enriches it (a suppressed one takes verify's suppressed
// path, with no network call). Held candidates left when the scan stops are dropped
// and their source marked incomplete, like any candidate dropped by a stop.
func (r *Run) decideHeld(ctx context.Context, held []candItem, states []srcState, verifyEnrich func(candItem, candidate.Candidate)) {
	slices.SortFunc(held, func(a, b candItem) int { return cmp.Compare(a.cand.Finding.ID, b.cand.Finding.ID) })
	work := make(chan candItem)
	var wg sync.WaitGroup
	for range min(r.workers, max(len(held), 1)) {
		wg.Go(func() {
			for it := range work {
				if ctx.Err() != nil {
					states[it.src].incomplete.Store(true)
					continue
				}
				c := it.cand
				d := r.decision(c)
				c.Finding.Suppressed, c.Finding.SuppressionReason = d.Finding.Suppressed, d.Finding.SuppressionReason
				verifyEnrich(it, c)
			}
		})
	}
	for _, it := range held {
		work <- it
	}
	close(work)
	wg.Wait()
}

// decision returns c run through suppress with the merged detect-owned fields (final
// id, detector and every location) and the merged suppression context. The
// first-sight id stays in the context, so rules naming either id apply. c itself is
// not changed: the engine collects findings under their first-sight id.
func (r *Run) decision(c candidate.Candidate) candidate.Candidate {
	id := c.Finding.ID
	if m, ok := r.st.detector.Merged(id); ok {
		c.Finding.ID, c.Finding.Detector, c.Finding.Locations = m.ID, m.Detector, m.Locations
	}
	if mctx, ok := r.st.detector.MergedCtx(id); ok {
		c.Ctx = mctx
	}
	if c.Ctx.FirstID == "" {
		c.Ctx.FirstID = id
	}
	c.Finding.Suppressed, c.Finding.SuppressionReason = false, ""
	r.st.supp.Suppress(&c)
	return c
}

// recheck runs suppress again on a collected finding with its merged fields. Merged
// may pick a better winner after the finding streamed on, so its final id or detector
// can newly match an id or detector rule. Then the finding is suppressed and re-run
// through verify (its suppressed path: not-verified/suppressed) and enrich, with the
// enrich-owned fields cleared first so no spend is left. This is rare, and a verify
// call may already have been spent on the first-sight form. A finding is never
// unsuppressed here: that would need a verify call after the barrier.
func (r *Run) recheck(f *model.Finding) {
	m, ok := r.st.detector.Merged(f.ID)
	if !ok || (m.ID == f.ID && m.Detector == f.Detector) {
		return // the decision already saw this id and detector
	}
	d := r.decision(candidate.Candidate{Finding: *f})
	if !d.Finding.Suppressed || (f.Suppressed && f.SuppressionReason == d.Finding.SuppressionReason) {
		return
	}
	c := candidate.Candidate{Finding: *f}
	c.Finding.Suppressed, c.Finding.SuppressionReason = true, d.Finding.SuppressionReason
	c.Finding.Tier, c.Finding.Scopes, c.Finding.Org = "", nil, ""
	c.Finding.DollarsAtRiskPerDay, c.Finding.PotentialDollarsAtRiskPerDay, c.Finding.DollarsMethod = nil, nil, nil
	out := r.st.verifier.Verify(context.Background(), c)
	r.st.enricher.Enrich(context.Background(), &out)
	*f = out
}

// build runs the post-barrier steps: overlay of detect-owned fields, the baseline
// comparison, fix plans,
// targets, sorting, grades, providers, detectors, meta and warnings.
func (r *Run) build(collected map[string]model.Finding, targetSet map[model.Target]bool, srcWarnings []model.Warning) *model.Report {
	generatedAt := time.Now().UTC()
	switch {
	case !r.cfg.Now.IsZero():
		generatedAt = r.cfg.Now.UTC()
	case r.cfg.Deterministic:
		generatedAt = time.Unix(0, 0).UTC()
	}
	generatedAt = generatedAt.Truncate(time.Second) // the whole seconds meta.generated_at shows
	findings := make([]model.Finding, 0, len(collected))
	for id, f := range collected {
		r.recheck(&f)
		if m, ok := r.st.detector.Merged(id); ok {
			f.ID, f.Provider, f.Detector = m.ID, m.Provider, m.Detector
			f.AlsoMatchedBy, f.Confidence, f.Redacted, f.Locations = m.AlsoMatchedBy, m.Confidence, m.Redacted, m.Locations
			f.CredentialParts = m.CredentialParts
		}
		// The baseline is compared here, on the final id after the merge and recheck,
		// never on the streaming path: Merged can change the winning id, and the
		// baseline verb writes final ids.
		r.st.supp.Compare(&f)
		slices.SortFunc(f.Locations, compareLocation)
		// first_seen needs every Location, so it is set here, after the merge.
		enrich.ApplyFirstSeen(&f, generatedAt)
		r.st.planner.Plan(&f)
		findings = append(findings, f)
		for _, l := range f.Locations {
			targetSet[l.Target] = true
		}
	}
	slices.SortFunc(findings, compareFinding)

	targets := make([]model.Target, 0, len(targetSet))
	for t := range targetSet {
		targets = append(targets, t)
	}
	slices.SortFunc(targets, compareTarget)

	rep := &model.Report{
		Targets:   targets,
		Providers: map[string]model.ProviderInfo{},
		Detectors: map[string]model.DetectorInfo{},
		Findings:  findings,
	}
	// Every provider a finding or one of its detectors references, so the Report is
	// self-sufficient.
	addRegistryProvider := func(id string) {
		if p, ok := r.reg.Provider(id); ok {
			info := model.ProviderInfo{Name: p.Name, RevokeURL: p.RevokeURL, RotateDoc: p.RotateDoc}
			if len(p.EnvVars) > 0 {
				info.EnvVar = p.EnvVars[0]
			}
			if host, note, ok := verify.Describe(p); ok {
				info.VerifyHost, info.VerifyNote = host, note
			}
			rep.Providers[id] = info
		}
	}
	// The built-in generic detector has no registry entry, so its facts come from
	// the model constants.
	addProvider := func(id string) {
		if id == model.ProviderGeneric {
			rep.Providers[id] = model.ProviderInfo{Name: model.ProviderGenericName}
			return
		}
		addRegistryProvider(id)
	}
	for _, f := range findings {
		addProvider(f.Provider)
		for _, id := range append([]string{f.Detector}, f.AlsoMatchedBy...) {
			if id == model.DetectorGenericHighEntropy {
				rep.Detectors[id] = model.DetectorInfo{Provider: model.ProviderGeneric, Name: model.DetectorGenericHighEntropyName}
				addProvider(model.ProviderGeneric)
				continue
			}
			if d, ok := r.reg.Detector(id); ok {
				info := model.DetectorInfo{Provider: d.Provider, Name: d.Pattern.Name}
				if fx := d.Pattern.Fix; fx != nil {
					info.RevokeURL = fx.RevokeURL
					if len(fx.EnvVars) > 0 {
						info.EnvVar = fx.EnvVars[0]
					}
					// A pattern that rewrites the replace step without naming its own
					// variables does not belong in the provider's (fixplan does the same).
					info.NoEnvVar = fx.ReplaceNote != "" && len(fx.EnvVars) == 0
				}
				rep.Detectors[id] = info
				addProvider(d.Provider)
			}
		}
	}
	rep.Grades, rep.Grade, rep.GradeReasons = r.st.grader.Grade(findings, targets)
	rep.SurfacesChecked = r.surfaces()

	rep.Warnings = append(slices.Clone(r.regWarns), r.cfg.ExtraWarnings...)
	rep.Warnings = append(rep.Warnings, srcWarnings...)

	toolVersion := r.cfg.ToolVersion
	if toolVersion == "" {
		toolVersion = DefaultToolVersion
	}
	verification := model.VerificationOn
	if r.st.verifierOff {
		verification = model.VerificationOff
	}
	historyRan, commits := r.history()
	rep.Meta = model.Meta{
		SchemaVersion:    model.SchemaVersion,
		ToolVersion:      toolVersion,
		RegistrySnapshot: r.reg.Snapshot().Version,
		GeneratedAt:      model.Timestamp(generatedAt),
		DurationMS:       time.Since(r.started).Milliseconds(),
		FilesScanned:     int(r.files.Load()),
		Verification:     verification,
		HistoryScanned:   historyRan,
		CommitsScanned:   commits,
		BinarySkipped:    r.binarySkipped(),
		PathPrefix:       r.pathPrefix(),
	}
	if r.cfg.Deterministic {
		rep.Meta.DurationMS = 0
	}
	return rep
}

// sortWarnings sorts warnings by code, location and detail, dropping exact duplicates.
func sortWarnings(rep *model.Report) {
	slices.SortFunc(rep.Warnings, func(a, b model.Warning) int {
		return cmp.Or(cmp.Compare(a.Code, b.Code), cmp.Compare(a.Location, b.Location), cmp.Compare(a.DetailCode, b.DetailCode))
	})
	rep.Warnings = slices.Compact(rep.Warnings)
}

// history reports whether a git history source ran and the commits all history
// sources walked. It is safe to call while the scan runs.
func (r *Run) history() (ran bool, commits int) {
	for _, s := range r.sources {
		if h, ok := s.(source.HistoryReporter); ok {
			ok, n := h.History()
			ran = ran || ok
			commits += n
		}
	}
	return ran, commits
}

// pathPrefix is the path prefix of the first source that reports one (the fs
// source): the scan root relative to its git top level, "" when there is none.
func (r *Run) pathPrefix() string {
	for _, s := range r.sources {
		if p, ok := s.(source.PathPrefixReporter); ok {
			return p.PathPrefix()
		}
	}
	return ""
}

// binarySkipped sums the files every source skipped as binary.
func (r *Run) binarySkipped() int {
	n := 0
	for _, s := range r.sources {
		if b, ok := s.(source.BinaryReporter); ok {
			n += b.BinarySkipped()
		}
	}
	return n
}

// surfaces merges the statuses every surface source reports, per surface id across
// scopes, sorted by id. It returns nil when no source looked for surfaces.
func (r *Run) surfaces() []model.SurfaceStatus {
	best := map[string]string{}
	for _, s := range r.sources {
		rep, ok := s.(source.SurfaceReporter)
		if !ok {
			continue
		}
		for _, st := range rep.Surfaces() {
			if cur, seen := best[st.SurfaceID]; !seen || model.SurfaceRank(st.Status) > model.SurfaceRank(cur) {
				best[st.SurfaceID] = st.Status
			}
		}
	}
	if len(best) == 0 {
		return nil
	}
	out := make([]model.SurfaceStatus, 0, len(best))
	for id, st := range best {
		out = append(out, model.SurfaceStatus{SurfaceID: id, Status: st})
	}
	slices.SortFunc(out, func(a, b model.SurfaceStatus) int { return cmp.Compare(a.SurfaceID, b.SurfaceID) })
	return out
}

// Progress returns how many files and streams have reached detection so far and how
// many commits were scanned. It is safe to call while the scan runs.
func (r *Run) Progress() (files, commits int) {
	_, commits = r.history()
	return int(r.files.Load()), commits
}

// Wait blocks until the scan is done and returns the Report. Every call returns the
// same Report.
func (r *Run) Wait() *model.Report {
	<-r.done
	return r.report
}

// event queues a progress event. It never blocks the scan.
func (r *Run) event(e model.Event) {
	r.evMu.Lock()
	r.evQueue = append(r.evQueue, e)
	r.evMu.Unlock()
	r.notify()
}

func (r *Run) notify() {
	select {
	case r.evNotify <- struct{}{}:
	default:
	}
}

// Events returns the progress event channel. The first call starts delivery; the
// channel is closed after the barrier once every event has been delivered. A caller
// that never calls Events, or stops reading, never blocks the scan.
func (r *Run) Events() <-chan model.Event {
	r.eventsOnce.Do(func() {
		r.events = make(chan model.Event)
		go r.forward()
	})
	return r.events
}

func (r *Run) forward() {
	for {
		r.evMu.Lock()
		if len(r.evQueue) > 0 {
			e := r.evQueue[0]
			r.evQueue[0] = model.Event{}
			r.evQueue = r.evQueue[1:]
			r.evMu.Unlock()
			r.events <- e
			continue
		}
		closed := r.evClosed
		r.evMu.Unlock()
		if closed {
			close(r.events)
			return
		}
		<-r.evNotify
	}
}
