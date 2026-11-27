// Package hook runs TokenHound as a coding agent pre-tool hook. One Adapter per agent
// parses the agent's payload into a Proposal (the content the agent wants to run or
// write) and speaks the agent's hook protocol; one shared policy (Decide) turns the
// scan of that content into allow, warn or block, so every adapter blocks and warns
// on exactly the same findings.
//
// The pre-tool hook scans only the proposed content, through the public tokenhound
// API, as a Reader source. It never reads history, transcripts or other files.
//
// RunSessionEnd is the Claude Code session-end scan: it reads only that session's
// Claude Code settings files and transcript (tokenhound.SurfaceFiles), reports keys
// new since its last run on stderr and keeps its state in the user tier (state.go).
package hook

import (
	"context"
	"fmt"
	"io"
	"strings"
	"time"

	tokenhound "github.com/aiagentpro/tokenhound/pkg/tokenhound"
)

// Modes of hook.mode.
const (
	// ModeBlock blocks live and high-confidence unverified keys (the default).
	ModeBlock = "block"
	// ModeWarn turns every block into a warning.
	ModeWarn = "warn"
)

// Values of hook.on_error.
const (
	// OnErrorWarnAllow lets the tool call through with a visible warning (the default).
	OnErrorWarnAllow = "warn-allow"
	// OnErrorBlock blocks the tool call on an internal failure.
	OnErrorBlock = "block"
)

// Warning codes of internal failures. Messages carry only these, never foreign error
// text (AD-3).
const (
	// CodePayloadInvalid: the agent's payload could not be read or parsed.
	CodePayloadInvalid = "payload_invalid"
	// CodeConfigInvalid: the user configuration or a hook flag is invalid.
	CodeConfigInvalid = "config_invalid"
	// CodeInternalPanic: the hook panicked.
	CodeInternalPanic = "internal_panic"
	// CodeScanFailed: the scan failed, did not finish within the backstop, or could
	// not read the whole proposal.
	CodeScanFailed = "scan_failed"
)

// errorText is the short phrase of each warning code.
var errorText = map[string]string{
	CodePayloadInvalid: "payload invalid",
	CodeConfigInvalid:  "config invalid",
	CodeInternalPanic:  "internal error",
	CodeScanFailed:     "scan failed",
}

// Tool kinds named in messages.
const (
	KindBash      = "Bash command"
	KindFileWrite = "file write"
	KindFileEdit  = "file edit"
	KindMCP       = "MCP call"
)

// Timing of one hook run.
const (
	// VerifyDeadline ends verification, measured from the start of the scan; keys not
	// verified by then are unknown with status_reason deadline.
	VerifyDeadline = 3 * time.Second
	// Backstop bounds the whole scan; reaching it is a scan_failed internal failure.
	Backstop = 3400 * time.Millisecond
)

// Proposal is what an agent proposes to do.
type Proposal struct {
	// Tool is the agent's tool name, for example "Bash" or "mcp__github__create_issue".
	Tool string
	// Kind is the tool kind named in messages (KindBash, ...); empty means the tool
	// is not one the hook checks, and the call is allowed without a scan.
	Kind string
	// Content is the proposed content to scan: only what the call would run or write.
	Content string
}

// Adapter speaks one agent's hook protocol.
type Adapter interface {
	// Name is the agent id, for example "claude-code". The scan target id is
	// "hook:" plus Name.
	Name() string
	// Parse reads the agent's payload and extracts the proposal.
	Parse(r io.Reader) (Proposal, error)
	// Allow lets the call through silently: the agent's own permission flow applies.
	Allow()
	// Warn lets the call through with msg shown to the user. It never grants
	// permission, so the user's own prompt still appears.
	Warn(msg string)
	// Block denies the call with msg.
	Block(msg string)
	// Error reports an internal failure that lets the call through (on_error
	// warn-allow), with msg shown to the user.
	Error(msg string)
	// Notice writes a diagnostic line that is not part of the decision (stderr).
	Notice(msg string)
	// ExitCode is the process exit code after the decision was written.
	ExitCode() int
}

// ScanFunc runs one scan with opts and returns its final Report.
type ScanFunc func(ctx context.Context, opts tokenhound.Options) (*tokenhound.Report, error)

// Config configures one hook run.
type Config struct {
	// Mode is ModeBlock (also when empty) or ModeWarn.
	Mode string
	// OnError is OnErrorWarnAllow (also when empty) or OnErrorBlock.
	OnError string
	// ConfigInvalid makes the run a config_invalid failure before anything is read.
	ConfigInvalid bool
	// Notices are written through Adapter.Notice before the decision.
	Notices []string
	// Options are the base scan options (from config); Run sets the source, the
	// verify deadline and NoInlineAllow (see ScanOptions).
	Options tokenhound.Options
	// Scan runs the scan.
	Scan ScanFunc
	// Backstop replaces the Backstop constant when positive (tests).
	Backstop time.Duration
	// VerifyDeadline replaces the VerifyDeadline constant when positive (tests).
	VerifyDeadline time.Duration
}

// MaxPayloadBytes bounds the payload read from the agent.
const MaxPayloadBytes = 64 << 20

// ScanOptions returns base set up to scan content as the hook does: one Reader
// source named and targeted "hook:<agent>", inline tokenhound:allow ignored,
// verification ending at deadline, and no scan timeout of its own (the hook's
// backstop bounds it).
func ScanOptions(base tokenhound.Options, agent string, content io.Reader, deadline time.Duration) tokenhound.Options {
	id := "hook:" + agent
	base.Sources = []tokenhound.Source{tokenhound.Reader(id, content).WithTargetID(id)}
	base.NoInlineAllow = true
	base.Verify.Deadline = deadline
	base.Timeout = 0
	return base
}

// Run reads the agent's payload from in, scans the proposal and writes the decision
// through a. It returns a.ExitCode(). Every internal failure follows cfg.OnError.
func Run(ctx context.Context, a Adapter, in io.Reader, cfg Config) (code int) {
	defer func() {
		if r := recover(); r != nil {
			fail(a, cfg.OnError, CodeInternalPanic)
			code = a.ExitCode()
		}
	}()
	for _, n := range cfg.Notices {
		a.Notice(n)
	}
	if cfg.ConfigInvalid {
		fail(a, cfg.OnError, CodeConfigInvalid)
		return a.ExitCode()
	}
	p, err := a.Parse(io.LimitReader(in, MaxPayloadBytes+1))
	if err != nil {
		fail(a, cfg.OnError, CodePayloadInvalid)
		return a.ExitCode()
	}
	if p.Kind == "" {
		a.Allow()
		return a.ExitCode()
	}
	rep, failure := scan(ctx, a.Name(), p.Content, cfg)
	if failure != "" {
		fail(a, cfg.OnError, failure)
		return a.ExitCode()
	}
	d := Decide(rep, cfg.Mode)
	switch d.Action {
	case ActionBlock:
		a.Block(Message(d, p.Kind, rep))
	case ActionWarn:
		a.Warn(Message(d, p.Kind, rep))
	default:
		a.Allow()
	}
	return a.ExitCode()
}

// incompleteCodes are Report warnings that mean part of the proposal went unscanned.
var incompleteCodes = map[string]bool{
	tokenhound.CodeTimeout:       true,
	tokenhound.CodeFileTooLarge:  true,
	tokenhound.CodeReadFailed:    true,
	tokenhound.CodeInternalError: true,
}

// scan runs the scan within the backstop. It returns a failure code instead of a
// Report when the scan errs, panics, is cut short or does not finish in time.
func scan(ctx context.Context, agent, content string, cfg Config) (*tokenhound.Report, string) {
	backstop := cfg.Backstop
	if backstop <= 0 {
		backstop = Backstop
	}
	deadline := cfg.VerifyDeadline
	if deadline <= 0 {
		deadline = VerifyDeadline
	}
	if cfg.Scan == nil {
		return nil, CodeScanFailed
	}
	ctx, cancel := context.WithTimeout(ctx, backstop)
	defer cancel()
	type outcome struct {
		rep  *tokenhound.Report
		code string
	}
	done := make(chan outcome, 1)
	go func() {
		defer func() {
			if r := recover(); r != nil {
				done <- outcome{code: CodeInternalPanic}
			}
		}()
		opts := ScanOptions(cfg.Options, agent, strings.NewReader(content), deadline)
		rep, err := cfg.Scan(ctx, opts)
		if err != nil || rep == nil {
			done <- outcome{code: CodeScanFailed}
			return
		}
		done <- outcome{rep: rep}
	}()
	select {
	case o := <-done:
		if o.code != "" {
			return nil, o.code
		}
		for _, w := range o.rep.Warnings {
			if incompleteCodes[w.Code] {
				return nil, CodeScanFailed
			}
		}
		return o.rep, ""
	case <-ctx.Done():
		return nil, CodeScanFailed
	}
}

// fail writes the internal failure code following onError.
func fail(a Adapter, onError, code string) {
	if onError == OnErrorBlock {
		a.Block(ErrorMessage(code, true))
		return
	}
	a.Error(ErrorMessage(code, false))
}

// ErrorMessage is the one-line message of an internal failure.
func ErrorMessage(code string, blocked bool) string {
	text, ok := errorText[code]
	if !ok {
		text = "internal error"
	}
	outcome := "allowed"
	if blocked {
		outcome = "blocked"
	}
	return fmt.Sprintf("TokenHound hook error: %s (%s). Tool call %s.", text, code, outcome)
}

// Action is a policy decision.
type Action int

// Actions, least severe first.
const (
	ActionAllow Action = iota
	ActionWarn
	ActionBlock
)

// String returns "allow", "warn" or "block".
func (a Action) String() string {
	switch a {
	case ActionWarn:
		return "warn"
	case ActionBlock:
		return "block"
	}
	return "allow"
}

// Decision is the outcome of the policy for one Report.
type Decision struct {
	Action Action
	// Finding is the most severe acting finding (nil for allow).
	Finding *tokenhound.Finding
	// More counts the other findings that warn or block.
	More int
}

// Classify applies the policy to one finding. Suppressed findings, and findings the
// baseline already accepts, are silent. Live keys and high-confidence unverified keys
// (not-verified, unknown, rate-limited) block; dead keys and lower-confidence
// unverified keys warn. ModeWarn turns every block into a warning.
func Classify(f tokenhound.Finding, mode string) Action {
	if f.Suppressed || (f.NewVsBaseline != nil && !*f.NewVsBaseline) {
		return ActionAllow
	}
	act := ActionWarn
	switch f.Status.Class() {
	case tokenhound.ClassLive:
		act = ActionBlock
	case tokenhound.ClassUnverified:
		if f.Confidence == tokenhound.ConfidenceHigh {
			act = ActionBlock
		}
	case tokenhound.ClassDead:
		act = ActionWarn
	default:
		// An unknown status is treated as unverified: block when high confidence.
		if f.Confidence == tokenhound.ConfidenceHigh {
			act = ActionBlock
		}
	}
	if act == ActionBlock && mode == ModeWarn {
		act = ActionWarn
	}
	return act
}

// Decide applies the policy to every finding of rep. The decision names the most
// severe finding: block before warn, then live before other statuses, then Report
// order.
func Decide(rep *tokenhound.Report, mode string) Decision {
	var d Decision
	if rep == nil {
		return d
	}
	bestLive := false
	acting := 0
	for i := range rep.Findings {
		f := &rep.Findings[i]
		act := Classify(*f, mode)
		if act == ActionAllow {
			continue
		}
		acting++
		live := f.Status.Class() == tokenhound.ClassLive
		if d.Finding == nil || act > d.Action || (act == d.Action && live && !bestLive) {
			d.Action, d.Finding, bestLive = act, f, live
		}
	}
	if acting > 0 {
		d.More = acting - 1
	}
	return d
}

// Message renders the one-line message of a warn or block decision for a proposal of
// kind, for example "Blocked: this Bash command contains a live OpenAI key
// (sk-pro...a1b2 (51)). Use $OPENAI_API_KEY instead and keep the key in your shell env
// or a secret manager." It shows only the redacted form of the key.
func Message(d Decision, kind string, rep *tokenhound.Report) string {
	if d.Finding == nil {
		return ""
	}
	f := d.Finding
	prefix := "Warning:"
	if d.Action == ActionBlock {
		prefix = "Blocked:"
	}
	status := "an unverified"
	switch f.Status.Class() {
	case tokenhound.ClassLive:
		status = "a live"
	case tokenhound.ClassDead:
		status = "a dead"
	}
	provider, env, noEnv := f.Provider, "", false
	if rep != nil {
		if p, ok := rep.Providers[f.Provider]; ok && p.Name != "" {
			provider = p.Name
		}
		// The detector's own variable first (a Claude Code OAuth token belongs in
		// CLAUDE_CODE_OAUTH_TOKEN, not ANTHROPIC_API_KEY), else the provider's.
		env = rep.EnvVarOf(f.Detector, f.Provider)
		noEnv = env == "" && rep.Detectors[f.Detector].NoEnvVar
	}
	more := ""
	if d.More > 0 {
		more = fmt.Sprintf(" (+%d more)", d.More)
	}
	if noEnv {
		// A browser session key belongs in no environment variable.
		return oneLine(fmt.Sprintf("%s this %s contains %s %s key (%s)%s. Remove it and keep the key out of commands, files and chats.",
			prefix, kind, status, provider, f.Redacted, more))
	}
	use := "an environment variable"
	if env != "" {
		use = "$" + env
	}
	return oneLine(fmt.Sprintf("%s this %s contains %s %s key (%s)%s. Use %s instead and keep the key in your shell env or a secret manager.",
		prefix, kind, status, provider, f.Redacted, more, use))
}

// oneLine keeps printable ASCII only: control characters (newlines included) become
// spaces and other runes '?', so a message is always one ASCII line.
func oneLine(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch {
		case r >= 0x20 && r < 0x7f:
			b.WriteRune(r)
		case r < 0x20 || r == 0x7f:
			b.WriteByte(' ')
		default:
			b.WriteByte('?')
		}
	}
	return b.String()
}
