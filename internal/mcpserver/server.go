// Package mcpserver is the `tokenhound mcp` front door: a stdio Model Context
// Protocol server with exactly four tools (scan, verify_status, fix_plan and report).
// It calls the public tokenhound API only, keeps the last Report of each session in
// memory and never returns file contents or a full key: results carry redacted keys,
// locations, ids, counts and dollars, as printable ASCII.
package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	tokenhound "github.com/aiagentpro/tokenhound/pkg/tokenhound"
)

// Tool names. These four are the whole tool surface.
const (
	toolScan         = "scan"
	toolVerifyStatus = "verify_status"
	toolFixPlan      = "fix_plan"
	toolReport       = "report"
)

// safetySentence is part of every tool description.
const safetySentence = "Call scan instead of opening files to look for keys; results never contain a full key."

// defaultProgressInterval is the shortest gap between two progress notifications.
const defaultProgressInterval = 250 * time.Millisecond

// Config wires the server to its environment.
type Config struct {
	// LoadOptions resolves the configuration of one scan rooted at root (the scan
	// directory). verify is false when the tool call asks for an offline scan, else
	// nil (config decides); newOnly is true for new_only, else nil. The CLI applies
	// --config and --no-verify (a ceiling: verify never turns it back on).
	LoadOptions func(root string, verify, newOnly *bool) (tokenhound.Options, error)
	// Scan starts a scan (tokenhound.Scan when nil).
	Scan func(ctx context.Context, opts tokenhound.Options) (*tokenhound.Results, error)
	// Getwd returns the server's working directory, the scan root when the client
	// declares no roots (os.Getwd when nil).
	Getwd func() (string, error)
	// Deterministic pins timestamps and durations of every Report.
	Deterministic bool
	// ToolVersion is reported in the Report meta and the server info.
	ToolVersion string
	// Logger receives log lines; it must write to stderr, never stdout (discarded when
	// nil).
	Logger *slog.Logger
	// ProgressInterval is the shortest gap between progress notifications (250 ms
	// when 0).
	ProgressInterval time.Duration
}

// toolError is a fixed one-line error result. These lines are the only error text a
// client sees: never Go, SDK or stack text (AD-3).
type toolError string

func (e toolError) Error() string { return string(e) }

// Fixed error results.
const (
	errPathOutsideRoots toolError = "Path is outside the client's roots (path_outside_roots). Scan a path inside a root."
	errScanInProgress   toolError = "A scan is already running in this session (scan_in_progress). Wait for it to finish."
	errNoScan           toolError = "No scan in this session. Call scan first."
	errUnknownID        toolError = "Unknown finding id; run scan first."
	errFormat           toolError = "Format not available over MCP. Use json, sarif, badge or card."
	errImage            toolError = "Image scans are not available in this version."
	errInvalidPath      toolError = "Path cannot be scanned (invalid_path). Check that it exists."
	errRootsUnavailable toolError = "The client's roots could not be read (roots_unavailable). Try again."
	errGitNotFound      toolError = "git is not installed (git_not_found). Scan without history, since or staged."
	errNotGitRepo       toolError = "Path is not inside a git repository (not_git_repo). Scan without history, since or staged."
	errInvalidRef       toolError = "The since ref does not resolve (invalid_ref). Use a commit id, branch or tag that exists."
	errConfig           toolError = "The configuration cannot be loaded (config_invalid). Run tokenhound scan in a terminal to see why."
	errScanFailed       toolError = "The scan failed (scan_failed). Try again."
	errCancelled        toolError = "The scan was cancelled (scan_cancelled). The last scan's results are kept."
	errRender           toolError = "The report could not be rendered (render_failed). Try again."
	errInvalidArguments toolError = "Invalid arguments for this tool (invalid_arguments). Check the tool's input schema."
)

// fixedErrors are the texts an error result may carry as they are.
var fixedErrors = func() map[string]bool {
	m := map[string]bool{}
	for _, e := range []toolError{
		errPathOutsideRoots, errScanInProgress, errNoScan, errUnknownID, errFormat, errImage,
		errInvalidPath, errRootsUnavailable, errGitNotFound, errNotGitRepo, errInvalidRef,
		errConfig, errScanFailed, errCancelled, errRender, errInvalidArguments,
	} {
		m[string(e)] = true
	}
	return m
}()

// findingIDPattern is the shape of a finding id; only an id of this shape is echoed.
var findingIDPattern = regexp.MustCompile(`^th_[0-9a-f]{16}$`)

// unknownIDText matches the one error text that carries an id.
var unknownIDText = regexp.MustCompile(`^Unknown finding id th_[0-9a-f]{16}; run scan first\.$`)

// unknownID is the error result for an id that is not in the last Report. The id is
// echoed only when it has the id shape: anything else may be a key.
func unknownID(id string) error {
	if findingIDPattern.MatchString(id) {
		return toolError("Unknown finding id " + id + "; run scan first.")
	}
	return errUnknownID
}

// session is the in-memory state of one client session. Nothing of it is written to
// disk; it is dropped when the session ends.
type session struct {
	mu      sync.Mutex
	report  *tokenhound.Report
	args    *scanArgs
	running bool
}

// begin marks a scan as running; it returns false when one already is.
func (s *session) begin() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.running {
		return false
	}
	s.running = true
	return true
}

// end clears the running flag and, when rep is not nil, replaces the last Report
// and the arguments that produced it.
func (s *session) end(rep *tokenhound.Report, args *scanArgs) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.running = false
	if rep != nil {
		s.report, s.args = rep, args
	}
}

// busy reports whether a scan is running.
func (s *session) busy() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.running
}

// last returns the last Report and its scan arguments (nil before any scan).
func (s *session) last() (*tokenhound.Report, *scanArgs) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.report, s.args
}

// server holds the configuration and the per-session state.
type server struct {
	cfg      Config
	log      *slog.Logger
	mu       sync.Mutex
	sessions map[*mcp.ServerSession]*session
}

// state returns the session state of ss, creating it on first use; the state is
// dropped when the session ends.
func (s *server) state(ss *mcp.ServerSession) *session {
	s.mu.Lock()
	defer s.mu.Unlock()
	if st, ok := s.sessions[ss]; ok {
		return st
	}
	st := &session{}
	s.sessions[ss] = st
	if ss != nil {
		go func() {
			_ = ss.Wait() // the session's end, not an error to report
			s.mu.Lock()
			delete(s.sessions, ss)
			s.mu.Unlock()
			s.log.Debug("mcp session state dropped")
		}()
	}
	return st
}

// sessionCount is the number of sessions with state, for tests.
func (s *server) sessionCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.sessions)
}

// New returns the MCP server with its four tools registered.
func New(cfg Config) *mcp.Server {
	srv, _ := newServer(cfg)
	return srv
}

func newServer(cfg Config) (*mcp.Server, *server) {
	if cfg.Scan == nil {
		cfg.Scan = tokenhound.Scan
	}
	if cfg.Getwd == nil {
		cfg.Getwd = os.Getwd
	}
	if cfg.ProgressInterval <= 0 {
		cfg.ProgressInterval = defaultProgressInterval
	}
	log := cfg.Logger
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	version := cfg.ToolVersion
	if version == "" {
		version = "dev"
	}
	h := &server{cfg: cfg, log: log, sessions: map[*mcp.ServerSession]*session{}}
	srv := mcp.NewServer(&mcp.Implementation{Name: "tokenhound", Title: "TokenHound", Version: version}, &mcp.ServerOptions{
		Instructions: "TokenHound finds leaked AI keys, verifies them read-only and prices the exposure. " + safetySentence,
		// The SDK's own log lines may carry protocol text; they are discarded.
		Logger:       slog.New(slog.DiscardHandler),
		Capabilities: &mcp.ServerCapabilities{Tools: &mcp.ToolCapabilities{}},
	})
	srv.AddReceivingMiddleware(fixedErrorsOnly)

	mcp.AddTool(srv, &mcp.Tool{
		Name:  toolScan,
		Title: "Scan for leaked AI keys",
		Description: "Scan a directory or file inside the client's roots (default: the first root) for leaked AI keys, " +
			"verify them read-only and price the exposure. Returns the headline, the grade and one row per finding " +
			"with its redacted key, dollars a day, first location and id. " + safetySentence,
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: ptr(true)},
	}, h.scan)
	mcp.AddTool(srv, &mcp.Tool{
		Name:  toolVerifyStatus,
		Title: "Verification status of findings",
		Description: "Return the verification status of findings from the last scan in this session (all " +
			"unsuppressed findings when ids is empty). refresh: true runs the last scan again first. " + safetySentence,
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: ptr(true)},
	}, h.verifyStatus)
	mcp.AddTool(srv, &mcp.Tool{
		Name:  toolFixPlan,
		Title: "Fix plan for a finding",
		Description: "Return the numbered steps to contain one finding of the last scan (revoke, replace, purge, " +
			"check usage), with plain-text commands. TokenHound never revokes a key itself. " + safetySentence,
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: ptr(false)},
	}, h.fixPlan)
	mcp.AddTool(srv, &mcp.Tool{
		Name:  toolReport,
		Title: "Render the last scan",
		Description: "Render the last scan of this session as json, sarif, badge (SVG) or card (PNG share card " +
			"with its alt text). Nothing is written to disk. " + safetySentence,
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: ptr(false)},
	}, h.report)
	return srv, h
}

func ptr[T any](v T) *T { return &v }

// fixedErrorsOnly replaces the text of any error result that is not one of this
// package's fixed lines (for example the SDK's argument validation text, which may
// echo an argument) with errInvalidArguments, and drops structured content from error
// results.
func fixedErrorsOnly(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		res, err := next(ctx, method, req)
		if err != nil && method == "tools/call" {
			// Protocol errors of tools/call carry SDK text (an unknown tool name, output
			// validation): a fixed line replaces them.
			return nil, &jsonrpc.Error{Code: jsonrpc.CodeInvalidParams, Message: string(errInvalidArguments)}
		}
		r, ok := res.(*mcp.CallToolResult)
		if err != nil || !ok || r == nil || !r.IsError {
			return res, err
		}
		text := ""
		if len(r.Content) == 1 {
			if tc, ok := r.Content[0].(*mcp.TextContent); ok {
				text = tc.Text
			}
		}
		if !fixedErrors[text] && !unknownIDText.MatchString(text) {
			text = string(errInvalidArguments)
		}
		r.Content = []mcp.Content{&mcp.TextContent{Text: text}}
		r.StructuredContent = nil
		return r, nil
	}
}

// Serve runs the server over in and out (stdin and stdout) until the client closes
// the connection or ctx is done. A clean end of input returns nil. Nothing but
// JSON-RPC messages is written to out.
func Serve(ctx context.Context, in io.Reader, out io.Writer, cfg Config) error {
	srv, h := newServer(cfg)
	h.log.Debug("mcp server started")
	err := srv.Run(ctx, &mcp.IOTransport{Reader: io.NopCloser(in), Writer: nopWriteCloser{fixedErrorWriter{out}}})
	switch {
	case err == nil, errors.Is(err, io.EOF), errors.Is(err, mcp.ErrConnectionClosed), ctx.Err() != nil:
		h.log.Debug("mcp server stopped")
		return nil
	}
	h.log.Error("mcp connection failed")
	return errServe
}

// errServe is the error Serve returns for a broken connection.
var errServe = errors.New("mcpserver: connection failed")

// nopWriteCloser leaves closing the writer (stdout) to its owner.
type nopWriteCloser struct{ io.Writer }

func (nopWriteCloser) Close() error { return nil }

// Fixed JSON-RPC error lines, by code, for errors the SDK builds itself (an unknown
// method, a malformed request, params that do not decode, an unknown prompt or
// resource). The SDK's own text may echo the method name or a parameter (AD-3).
const (
	errParse          = "Parse error (parse_error)."
	errInvalidRequest = "Invalid request (invalid_request)."
	errMethodNotFound = "Method not found (method_not_found)."
	errInvalidParams  = "Invalid params (invalid_params)."
	errInternal       = "Internal error (internal_error)."
)

// fixedErrorText returns the text a JSON-RPC error response may carry: one of this
// package's fixed lines as it is, else the fixed line of its code.
func fixedErrorText(code int64, msg string) string {
	if fixedErrors[msg] || unknownIDText.MatchString(msg) {
		return msg
	}
	switch code {
	case jsonrpc.CodeParseError:
		return errParse
	case jsonrpc.CodeInvalidRequest:
		return errInvalidRequest
	case jsonrpc.CodeMethodNotFound:
		return errMethodNotFound
	case jsonrpc.CodeInvalidParams:
		return errInvalidParams
	}
	return errInternal
}

// fixedErrorWriter rewrites the error of every JSON-RPC error response the server
// writes to its fixed line and drops the error's data, whatever method or SDK layer
// produced it. The transport writes one message (or one batch array) per Write;
// anything else passes through unchanged.
type fixedErrorWriter struct{ w io.Writer }

func (f fixedErrorWriter) Write(p []byte) (int, error) {
	body := bytes.TrimRight(p, "\n")
	var out []byte
	if bytes.HasPrefix(body, []byte("[")) {
		var batch []json.RawMessage
		if json.Unmarshal(body, &batch) == nil {
			changed := false
			for i, m := range batch {
				if fixed, ok := fixError(m); ok {
					batch[i], changed = fixed, true
				}
			}
			if changed {
				if b, err := json.Marshal(batch); err == nil {
					out = b
				}
			}
		}
	} else if fixed, ok := fixError(body); ok {
		out = fixed
	}
	if out == nil {
		return f.w.Write(p)
	}
	if _, err := f.w.Write(append(out, p[len(body):]...)); err != nil {
		return 0, err
	}
	return len(p), nil
}

// fixError returns msg with its error replaced by the fixed line, or false when msg
// is not an error response.
func fixError(msg []byte) ([]byte, bool) {
	var m map[string]json.RawMessage
	if json.Unmarshal(msg, &m) != nil || m["error"] == nil {
		return nil, false
	}
	var e struct {
		Code    int64  `json:"code"`
		Message string `json:"message"`
	}
	_ = json.Unmarshal(m["error"], &e)
	fixed, err := json.Marshal(struct {
		Code    int64  `json:"code"`
		Message string `json:"message"`
	}{e.Code, fixedErrorText(e.Code, e.Message)})
	if err != nil {
		return nil, false
	}
	m["error"] = fixed
	out, err := json.Marshal(m)
	if err != nil {
		return nil, false
	}
	return out, true
}

// ascii replaces every rune outside printable ASCII with '?'.
func ascii(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if r >= 0x20 && r < 0x7f {
			b.WriteRune(r)
		} else {
			b.WriteByte('?')
		}
	}
	return b.String()
}

// asciiLines is ascii that keeps newlines.
func asciiLines(s string) string {
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = ascii(l)
	}
	return strings.Join(lines, "\n")
}

// textResult is a result with one text block.
func textResult(text string) *mcp.CallToolResult {
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: asciiLines(text)}}}
}
