package hook

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	tokenhound "github.com/aiagentpro/tokenhound/pkg/tokenhound"
)

// EventSessionEnd is the Claude Code hook event of the session-end scan.
const EventSessionEnd = "SessionEnd"

// Surfaces whose parsers read the session-end files.
const (
	surfaceSettings    = "claude-code"
	surfaceTranscripts = "claude-code-transcripts"
)

// Warning codes the session-end scan records besides the internal failures
// (CodePayloadInvalid, CodeConfigInvalid, CodeScanFailed, CodeInternalPanic).
const (
	// CodeTimeout: the scan was cut short (partial results).
	CodeTimeout = tokenhound.CodeTimeout
	// CodeFileTooLarge: a file was over the size limit and skipped.
	CodeFileTooLarge = tokenhound.CodeFileTooLarge
	// CodeFileUnreadable: a session file exists but was not read (for example a
	// symlink, which is never followed).
	CodeFileUnreadable = tokenhound.CodeFileUnreadable
	// CodeStateInvalid: a state file cannot be parsed, read or written.
	CodeStateInvalid = "state_invalid"
	// CodeTranscriptOutside: the payload's transcript_path is not a .jsonl file under
	// ~/.claude/projects/ (or $CLAUDE_CONFIG_DIR/projects/), so it was not read.
	CodeTranscriptOutside = "transcript_outside_surface"
	// CodeConfigDirRelative: CLAUDE_CONFIG_DIR is set but not an absolute path, so the
	// ~/.claude files were read instead (Claude Code expects an absolute path).
	CodeConfigDirRelative = "config_dir_relative"
)

// Timing and limits of one session-end run. The whole run returns within 5 seconds.
const (
	// SessionScanTimeout is Options.Timeout of the scan.
	SessionScanTimeout = 4 * time.Second
	// SessionBackstop is when the run returns at the latest, scan finished or not.
	SessionBackstop = 4700 * time.Millisecond
	// SessionMaxFileBytes is the largest file read (a whole transcript included).
	SessionMaxFileBytes = 64 << 20
)

// printedCodes are the warning codes that also print a stderr line; the others are
// only recorded in LastSessionFile.
var printedCodes = map[string]bool{
	CodePayloadInvalid: true,
	CodeConfigInvalid:  true,
	CodeScanFailed:     true,
	CodeInternalPanic:  true,
	CodeStateInvalid:   true,
	// A relative CLAUDE_CONFIG_DIR means the scan may have read the wrong files.
	CodeConfigDirRelative: true,
}

// SessionPayload is the part of a Claude Code SessionEnd payload the scan reads.
type SessionPayload struct {
	SessionID      string `json:"session_id"`
	TranscriptPath string `json:"transcript_path"`
	Cwd            string `json:"cwd"`
	// Reason is why the session ended (clear, resume, logout, prompt_input_exit,
	// other); it does not change the scan.
	Reason string `json:"reason"`
}

// errSessionPayload is a payload that is not a SessionEnd payload. Its text is never
// shown.
var errSessionPayload = errors.New("hook: invalid Claude Code SessionEnd payload")

// ParseSessionEnd reads a Claude Code SessionEnd payload. hook_event_name must be
// "SessionEnd".
func ParseSessionEnd(r io.Reader) (SessionPayload, error) {
	data, err := io.ReadAll(io.LimitReader(r, MaxPayloadBytes+1))
	if err != nil || len(data) > MaxPayloadBytes {
		return SessionPayload{}, errSessionPayload
	}
	var p struct {
		SessionPayload
		HookEventName *string `json:"hook_event_name"`
	}
	if json.Unmarshal(data, &p) != nil || p.HookEventName == nil || *p.HookEventName != EventSessionEnd {
		return SessionPayload{}, errSessionPayload
	}
	return p.SessionPayload, nil
}

// SessionPlan is what one session-end run reads.
type SessionPlan struct {
	// Settings are the Claude Code settings files: the user's, then the project's under
	// the payload cwd (missing files are skipped by the scan).
	Settings []string
	// Transcript is the session's transcript, resolved; empty when it is not read.
	Transcript string
	// Warnings are recorded warning codes (CodeTranscriptOutside).
	Warnings []string
}

// PlanSessionFiles decides the files of one run: homeFiles (the literal machine paths
// of the claude-code surface), <cwd>/.claude/settings.local.json and
// <cwd>/.claude/settings.json when cwd is an absolute directory, and the transcript
// when it is an absolute .jsonl path that, symlinks resolved, lies under
// <claudeDir>/projects/ (claudeDir is ~/.claude or CLAUDE_CONFIG_DIR). Nothing else
// is read.
func PlanSessionFiles(claudeDir string, homeFiles []string, p SessionPayload) SessionPlan {
	var plan SessionPlan
	seen := map[string]bool{}
	add := func(f string) {
		f = filepath.Clean(f)
		if !seen[f] {
			seen[f] = true
			plan.Settings = append(plan.Settings, f)
		}
	}
	for _, f := range homeFiles {
		add(f)
	}
	if p.Cwd != "" && filepath.IsAbs(p.Cwd) {
		if info, err := os.Stat(p.Cwd); err == nil && info.IsDir() {
			add(filepath.Join(p.Cwd, ".claude", "settings.local.json"))
			add(filepath.Join(p.Cwd, ".claude", "settings.json"))
		}
	}
	if p.TranscriptPath == "" {
		return plan
	}
	t, outside := transcriptFile(claudeDir, p.TranscriptPath)
	if outside {
		plan.Warnings = append(plan.Warnings, CodeTranscriptOutside)
	}
	plan.Transcript = t
	return plan
}

// transcriptFile resolves the payload transcript path. It returns "" with outside
// false for a transcript that does not exist (skipped silently), and "" with outside
// true for one that is not read because it is not a .jsonl file under
// <claudeDir>/projects/.
func transcriptFile(claudeDir, path string) (file string, outside bool) {
	if claudeDir == "" || !filepath.IsAbs(path) || !strings.HasSuffix(path, ".jsonl") {
		return "", true
	}
	projects := filepath.Join(claudeDir, "projects")
	realProjects := projects
	if r, err := filepath.EvalSymlinks(projects); err == nil {
		realProjects = r
	}
	if !inside(filepath.Clean(path), projects) && !inside(filepath.Clean(path), realProjects) {
		return "", true
	}
	real, err := filepath.EvalSymlinks(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return "", false
	case err != nil:
		return "", true
	}
	if !inside(real, realProjects) || !strings.HasSuffix(real, ".jsonl") {
		return "", true
	}
	return real, false
}

// inside reports whether path lies below dir.
func inside(path, dir string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && filepath.IsLocal(rel)
}

// SessionConfig configures one session-end run.
type SessionConfig struct {
	// Disabled (hook.session_scan false) makes the run do nothing.
	Disabled bool
	// ConfigInvalid makes the run a config_invalid failure before anything is read.
	ConfigInvalid bool
	// Options are the base scan options (user tier and environment only).
	Options tokenhound.Options
	// Scan runs the scan.
	Scan ScanFunc
	// Home is the user's home directory.
	Home string
	// ClaudeDir is Claude Code's configuration directory (<home>/.claude, or the one
	// CLAUDE_CONFIG_DIR names); the transcript must lie under its projects/. Empty
	// means <Home>/.claude.
	ClaudeDir string
	// ConfigDirRelative: CLAUDE_CONFIG_DIR is set but not an absolute path, so
	// ClaudeDir is <Home>/.claude; the run records CodeConfigDirRelative.
	ConfigDirRelative bool
	// HomeFiles are the literal machine paths of the claude-code surface.
	HomeFiles []string
	// StateDir is the state directory (StateDir of the user config directory); empty
	// when it is unknown, so nothing can be recorded.
	StateDir string
	// Now is the clock of scanned_at (time.Now when nil).
	Now func() time.Time
	// Backstop, Timeout and VerifyDeadline replace SessionBackstop,
	// SessionScanTimeout and VerifyDeadline when positive (tests).
	Backstop, Timeout, VerifyDeadline time.Duration
}

// sessionRun is the state of one run.
type sessionRun struct {
	cfg     SessionConfig
	stderr  io.Writer
	payload SessionPayload
	// warnings are the recorded codes, in order, without repeats.
	warnings []string
	printed  map[string]bool
	// found are the new findings of this run, for LastSessionFile.
	found []SessionFinding
}

// RunSessionEnd runs one Claude Code session-end scan: it reads the SessionEnd
// payload from in, scans the session's Claude Code files, prints a notice of at most
// two lines on stderr when keys are new since the last run, and records the state.
// It never writes stdout and never fails: every failure is one stderr line
// "TokenHound session scan warning: <code>." and a recorded code. The caller exits 0.
func RunSessionEnd(ctx context.Context, stderr io.Writer, in io.Reader, cfg SessionConfig) {
	r := &sessionRun{cfg: cfg, stderr: stderr, printed: map[string]bool{}}
	defer func() {
		if rec := recover(); rec != nil {
			r.warn(CodeInternalPanic)
			r.recordSafely()
		}
	}()
	if cfg.ConfigInvalid {
		r.warn(CodeConfigInvalid)
		r.record()
		return
	}
	if cfg.Disabled {
		return
	}
	p, err := ParseSessionEnd(in)
	if err != nil {
		r.warn(CodePayloadInvalid)
		r.record()
		return
	}
	r.payload = p
	r.scanAndReport(ctx)
	r.record()
}

// scanAndReport scans the planned files and prints the notice of new findings.
func (r *sessionRun) scanAndReport(ctx context.Context) {
	claudeDir := r.cfg.ClaudeDir
	if claudeDir == "" && r.cfg.Home != "" {
		claudeDir = filepath.Join(r.cfg.Home, ".claude")
	}
	plan := PlanSessionFiles(claudeDir, r.cfg.HomeFiles, r.payload)
	if r.cfg.ConfigDirRelative {
		r.warn(CodeConfigDirRelative)
	}
	for _, w := range plan.Warnings {
		r.warn(w)
	}
	var prev *tokenhound.Baseline
	if r.cfg.StateDir != "" {
		b, err := ReadStateBaseline(r.cfg.StateDir)
		if err != nil {
			r.warn(CodeStateInvalid)
		}
		prev = b
	}
	var sources []tokenhound.Source
	if len(plan.Settings) > 0 {
		sources = append(sources, tokenhound.SurfaceFiles(surfaceSettings, plan.Settings...))
	}
	if plan.Transcript != "" {
		sources = append(sources, tokenhound.SurfaceFiles(surfaceTranscripts, plan.Transcript))
	}
	if len(sources) == 0 {
		return
	}
	opts := r.options(sources, prev)
	rep, code := r.scan(ctx, opts)
	if code != "" {
		r.warn(code)
	}
	if rep == nil {
		return
	}
	for _, w := range rep.Warnings {
		if w.Code == CodeTimeout || w.Code == CodeFileTooLarge || w.Code == CodeFileUnreadable {
			r.warn(w.Code)
		}
	}
	var fresh []tokenhound.Finding
	for _, f := range rep.Findings {
		if !f.Suppressed && f.NewVsBaseline != nil && *f.NewVsBaseline {
			fresh = append(fresh, f)
		}
	}
	for _, f := range fresh {
		r.found = append(r.found, SessionFinding{ID: f.ID, Provider: f.Provider, Status: string(f.Status),
			Redacted: f.Redacted, Location: r.location(f)})
	}
	for _, line := range SessionNotice(fresh, rep, r.location) {
		_, _ = io.WriteString(r.stderr, line+"\n")
	}
	if r.cfg.StateDir == "" {
		r.warn(CodeStateInvalid)
		return
	}
	if err := WriteStateBaseline(r.cfg.StateDir, MergeBaseline(prev, rep)); err != nil {
		r.warn(CodeStateInvalid)
	}
}

// options are the scan options of the run: the base options with the sources, the
// state baseline (an empty one on the first run, so every finding is new), the verify
// deadline, the scan timeout and the file size limit. Inline tokenhound:allow stays
// honoured: these are files, not proposals.
func (r *sessionRun) options(sources []tokenhound.Source, prev *tokenhound.Baseline) tokenhound.Options {
	opts := r.cfg.Options
	opts.Sources = sources
	opts.NoInlineAllow = false
	opts.Limits.MaxFileBytes = SessionMaxFileBytes
	opts.Verify.Deadline = positive(r.cfg.VerifyDeadline, VerifyDeadline)
	opts.Timeout = positive(r.cfg.Timeout, SessionScanTimeout)
	base := tokenhound.Baseline{SchemaVersion: tokenhound.BaselineSchemaVersion, Findings: []tokenhound.BaselineFinding{}}
	if prev != nil {
		base = *prev
	}
	opts.Baseline = &base
	return opts
}

func positive(d, def time.Duration) time.Duration {
	if d > 0 {
		return d
	}
	return def
}

// scan runs the scan until it ends or the backstop passes. The code is CodeTimeout
// when the backstop passed, CodeScanFailed or CodeInternalPanic when the scan failed.
func (r *sessionRun) scan(ctx context.Context, opts tokenhound.Options) (*tokenhound.Report, string) {
	if r.cfg.Scan == nil {
		return nil, CodeScanFailed
	}
	ctx, cancel := context.WithTimeout(ctx, positive(r.cfg.Backstop, SessionBackstop))
	defer cancel()
	type outcome struct {
		rep  *tokenhound.Report
		code string
	}
	done := make(chan outcome, 1)
	go func() {
		defer func() {
			if rec := recover(); rec != nil {
				done <- outcome{code: CodeInternalPanic}
			}
		}()
		rep, err := r.cfg.Scan(ctx, opts)
		if err != nil || rep == nil {
			done <- outcome{code: CodeScanFailed}
			return
		}
		done <- outcome{rep: rep}
	}()
	select {
	case o := <-done:
		return o.rep, o.code
	case <-ctx.Done():
		return nil, CodeTimeout
	}
}

// location is the display location of f's first location (see DisplayLocation).
func (r *sessionRun) location(f tokenhound.Finding) string {
	if len(f.Locations) == 0 {
		return ""
	}
	return DisplayLocation(f.Locations[0], r.payload.Cwd, r.cfg.Home)
}

// DisplayLocation names a location's file relative to cwd when it is inside cwd,
// with a "~/" prefix when it is inside home, else by its absolute path; forward
// slashes, and ":<line>" when the line is known. Symbolic links of cwd and home are
// resolved too, so a resolved path still reads short.
func DisplayLocation(loc tokenhound.Location, cwd, home string) string {
	path := filepath.FromSlash(loc.Path)
	out := filepath.ToSlash(path)
	if rel, ok := below(path, cwd); ok {
		out = rel
	} else if rel, ok := below(path, home); ok {
		out = "~/" + rel
	}
	if loc.Line > 0 {
		out += ":" + strconv.Itoa(loc.Line)
	}
	return oneLine(out)
}

// below returns path relative to dir (or dir with symlinks resolved), with forward
// slashes, when it lies inside it.
func below(path, dir string) (string, bool) {
	if dir == "" || !filepath.IsAbs(dir) {
		return "", false
	}
	bases := []string{filepath.Clean(dir)}
	if real, err := filepath.EvalSymlinks(dir); err == nil && real != bases[0] {
		bases = append(bases, real)
	}
	for _, b := range bases {
		if rel, err := filepath.Rel(b, path); err == nil && filepath.IsLocal(rel) {
			return filepath.ToSlash(rel), true
		}
	}
	return "", false
}

// SessionNotice renders the notice of the new findings fresh (nil when there are
// none): one line for one key, two lines for more, naming the first in Report order.
// It shows only redacted keys.
func SessionNotice(fresh []tokenhound.Finding, rep *tokenhound.Report, location func(tokenhound.Finding) string) []string {
	if len(fresh) == 0 {
		return nil
	}
	f := fresh[0]
	word, article := "unverified", "an"
	switch f.Status.Class() {
	case tokenhound.ClassLive:
		word, article = "live", "a"
	case tokenhound.ClassDead:
		word, article = "dead", "a"
	}
	provider := f.Provider
	if rep != nil {
		if p, ok := rep.Providers[f.Provider]; ok && p.Name != "" {
			provider = p.Name
		}
	}
	loc := location(f)
	if len(fresh) == 1 {
		return []string{oneLine(fmt.Sprintf("TokenHound: 1 new %s %s key in %s (%s). Run: tokenhound fix %s",
			word, provider, loc, f.Redacted, f.ID))}
	}
	return []string{
		oneLine(fmt.Sprintf("TokenHound: %d new keys in Claude Code files after this session, first %s %s %s key in %s (%s).",
			len(fresh), article, word, provider, loc, f.Redacted)),
		oneLine("Run: tokenhound fix " + f.ID + ", or tokenhound agents to see all."),
	}
}

// warn records code once; a failure code also prints its stderr line once.
func (r *sessionRun) warn(code string) {
	if !slices.Contains(r.warnings, code) {
		r.warnings = append(r.warnings, code)
	}
	if printedCodes[code] && !r.printed[code] {
		r.printed[code] = true
		_, _ = io.WriteString(r.stderr, SessionWarningLine(code)+"\n")
	}
}

// SessionWarningLine is the stderr line of a session-end failure.
func SessionWarningLine(code string) string {
	return oneLine("TokenHound session scan warning: " + code + ".")
}

// record merges this run's new findings into LastSessionFile and replaces its
// warnings. When the file cannot be written the state_invalid line is printed.
func (r *sessionRun) record() {
	dir := r.cfg.StateDir
	if dir == "" {
		r.warn(CodeStateInvalid)
		return
	}
	ls, _, err := ReadLastSession(dir)
	if err != nil {
		// An unreadable file is replaced; its findings cannot be kept.
		r.warn(CodeStateInvalid)
		ls = LastSession{}
	}
	have := map[string]bool{}
	for _, f := range ls.Findings {
		have[f.ID] = true
	}
	for _, f := range r.found {
		if !have[f.ID] {
			have[f.ID] = true
			ls.Findings = append(ls.Findings, f)
		}
	}
	ls.SessionID = r.payload.SessionID
	now := time.Now
	if r.cfg.Now != nil {
		now = r.cfg.Now
	}
	ls.ScannedAt = now().UTC().Format(time.RFC3339)
	ls.Warnings = slices.Clone(r.warnings)
	if err := WriteLastSession(dir, ls); err != nil {
		r.warn(CodeStateInvalid)
	}
}

// recordSafely is record after a panic: a second panic is swallowed.
func (r *sessionRun) recordSafely() {
	defer func() { _ = recover() }()
	r.record()
}
