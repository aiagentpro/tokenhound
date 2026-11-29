package mcpserver

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	tokenhound "github.com/aiagentpro/tokenhound/pkg/tokenhound"
)

func TestListTools(t *testing.T) {
	srv := New(newEnv(t).config())
	cs := connect(t, srv, clientOpts{})
	res, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range res.Tools {
		names = append(names, tool.Name)
		if tool.InputSchema == nil || tool.OutputSchema == nil {
			t.Errorf("%s: input schema %v, output schema %v", tool.Name, tool.InputSchema != nil, tool.OutputSchema != nil)
		}
		if !strings.Contains(tool.Description, safetySentence) {
			t.Errorf("%s: description lacks the safety sentence: %q", tool.Name, tool.Description)
		}
	}
	slices.Sort(names)
	if want := []string{"fix_plan", "report", "scan", "verify_status"}; !slices.Equal(names, want) {
		t.Errorf("tools = %v, want %v", names, want)
	}
	b, err := json.MarshalIndent(res.Tools, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	assertPrintable(t, "tools/list", string(b))
	golden(t, "tools.golden", string(b)+"\n")
}

// assertPrintable fails unless s is printable ASCII (newlines allowed).
func assertPrintable(t *testing.T, label, s string) {
	t.Helper()
	for i, r := range s {
		if r != '\n' && (r < 0x20 || r >= 0x7f) {
			t.Errorf("%s: byte %d is not printable ASCII (%U)", label, i, r)
			return
		}
	}
}

// blockingReader blocks every Read until it is closed.
type blockingReader struct {
	r *io.PipeReader
	w *io.PipeWriter
}

func newBlockingReader() *blockingReader {
	r, w := io.Pipe()
	return &blockingReader{r: r, w: w}
}

func (b *blockingReader) Read(p []byte) (int, error) { return b.r.Read(p) }
func (b *blockingReader) Close()                     { _ = b.w.Close() }

// goldenCase is one fixture of the golden test.
type goldenCase struct {
	name  string
	files map[string]string
	scan  map[string]any
	// partial adds a source that never ends and a timeout. The source never ends, so the
	// timeout always fires; it is long enough that a slow runner (Windows CI) still
	// finishes the real files first, which the golden expects.
	partial bool
	// realTransport marks a case whose golden needs answers from the TLS test server.
	realTransport bool
}

func TestToolGoldens(t *testing.T) {
	live, dead := testKey(t, "openai", 1), testKey(t, "anthropic", 2)
	cases := []goldenCase{
		{name: "clean", files: map[string]string{"README.md": "nothing here\n"}},
		{name: "live", files: map[string]string{"app.env": "OPENAI_API_KEY=" + live + "\n", "src/main.py": "print('hi')\n"}, realTransport: true},
		{name: "dead", files: map[string]string{"old.env": "ANTHROPIC_API_KEY=" + dead + "\n"}, realTransport: true},
		{name: "offline", files: map[string]string{"app.env": "OPENAI_API_KEY=" + live + "\n"}, scan: map[string]any{"verify": false}},
		{name: "partial", files: map[string]string{"README.md": "nothing here\n"}, partial: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.realTransport {
				needsRealTransport(t)
			}
			e := newEnv(t)
			dir := filepath.Join(t.TempDir(), "repo")
			for rel, content := range tc.files {
				writeFile(t, dir, rel, content)
			}
			if tc.partial {
				blk := newBlockingReader()
				t.Cleanup(blk.Close)
				e.wrap = func(ctx context.Context, opts tokenhound.Options, next func(context.Context, tokenhound.Options) (*tokenhound.Results, error)) (*tokenhound.Results, error) {
					opts.Sources = append(opts.Sources, tokenhound.Reader("pipe", blk))
					opts.Timeout = 2 * time.Second
					return next(ctx, opts)
				}
			}
			cs := connect(t, New(e.config()), clientOpts{roots: []string{dir}})
			args := tc.scan
			if args == nil {
				args = map[string]any{}
			}
			var out strings.Builder
			record := func(label string, res *mcp.CallToolResult) {
				t.Helper()
				out.WriteString(renderResult(t, label, res))
			}
			res := call(t, cs, toolScan, args)
			record("scan", res)
			var sr ScanResult
			structured(t, res, &sr)
			if tc.partial != sr.Partial {
				t.Errorf("partial = %v", sr.Partial)
			}
			record("verify_status", call(t, cs, toolVerifyStatus, map[string]any{}))
			if len(sr.Findings) > 0 {
				record("fix_plan", call(t, cs, toolFixPlan, map[string]any{"id": sr.Findings[0].ID}))
			}
			for _, f := range []string{"json", "sarif", "badge", "card"} {
				record("report "+f, call(t, cs, toolReport, map[string]any{"format": f}))
			}
			resolved, err := filepath.EvalSymlinks(dir)
			if err != nil {
				t.Fatal(err)
			}
			golden(t, tc.name+".golden", normalize(out.String(), resolved))
		})
	}
}

// renderResult renders a tool result for a golden: the error flag, every text block,
// an image block's type and size, and the structured content.
func renderResult(t *testing.T, label string, res *mcp.CallToolResult) string {
	t.Helper()
	var b strings.Builder
	b.WriteString("=== " + label + " (error: " + strconv.FormatBool(res.IsError) + ")\n")
	for _, c := range res.Content {
		switch c := c.(type) {
		case *mcp.TextContent:
			assertPrintable(t, label, c.Text)
			b.WriteString("--- text\n" + strings.TrimRight(c.Text, "\n") + "\n")
		case *mcp.ImageContent:
			if !bytes.HasPrefix(c.Data, []byte("\x89PNG\r\n\x1a\n")) {
				t.Errorf("%s: image is not a PNG", label)
			}
			b.WriteString("--- image " + c.MIMEType + "\n")
		default:
			t.Errorf("%s: unexpected content %T", label, c)
		}
	}
	if res.StructuredContent != nil {
		raw, err := json.Marshal(res.StructuredContent)
		if err != nil {
			t.Fatal(err)
		}
		var v any
		if err := json.Unmarshal(raw, &v); err != nil {
			t.Fatal(err)
		}
		pretty, err := json.MarshalIndent(v, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		assertPrintable(t, label, string(pretty))
		b.WriteString("--- structured\n" + string(pretty) + "\n")
	}
	return b.String()
}

// normalize replaces the fixture directory (raw, slash and JSON-escaped forms) with
// $ROOT, so goldens hold no machine path.
func normalize(s, dir string) string {
	esc, _ := json.Marshal(dir)
	slash := filepath.ToSlash(dir)
	for _, v := range []string{strings.Trim(string(esc), `"`), dir, slash, strings.TrimPrefix(slash, "/")} {
		s = strings.ReplaceAll(s, v, "$ROOT")
	}
	return s
}

func TestScanTextAndCounts(t *testing.T) {
	needsRealTransport(t)
	e := newEnv(t)
	dir := t.TempDir()
	writeFile(t, dir, "a.env", "OPENAI_API_KEY="+testKey(t, "openai", 1)+"\nANTHROPIC_API_KEY="+testKey(t, "anthropic", 2)+"\n")
	writeFile(t, dir, "b.env", "XAI_API_KEY="+testKey(t, "xai", 3)+"\n")
	cs := connect(t, New(e.config()), clientOpts{roots: []string{dir}})
	res := call(t, cs, toolScan, map[string]any{})
	var sr ScanResult
	structured(t, res, &sr)
	if sr.Live != 1 || sr.Dead != 1 || sr.Unverified != 1 || len(sr.Findings) != 3 {
		t.Fatalf("counts live=%d dead=%d unverified=%d findings=%d", sr.Live, sr.Dead, sr.Unverified, len(sr.Findings))
	}
	lines := strings.Split(text(res), "\n")
	if !strings.HasPrefix(lines[0], "1 live key, $") || !strings.HasSuffix(lines[0], ", grade "+sr.Grade) {
		t.Errorf("headline = %q", lines[0])
	}
	row := regexp.MustCompile(`^[1-3]\. (LIVE|DEAD|UNKNOWN|RATE-LTD|UNVER) .+ \S+\.\.\.\S+ \(\d+\), (potential )?\$[0-9,.]+ a day, [ab]\.env:\d+, id th_[0-9a-f]{16}$`)
	for _, l := range lines[1:4] {
		if !row.MatchString(l) {
			t.Errorf("row %q", l)
		}
	}
	if !strings.HasPrefix(lines[1], "1. LIVE ") {
		t.Errorf("live key is not first: %q", lines[1])
	}
	if lines[4] != "Next: call fix_plan with an id for the steps to contain a key." || len(lines) != 5 {
		t.Errorf("tail = %q", lines[4:])
	}
}

func TestRoots(t *testing.T) {
	root, other := t.TempDir(), t.TempDir()
	writeFile(t, root, "sub/app.env", "OPENAI_API_KEY="+testKey(t, "openai", 1)+"\n")
	writeFile(t, other, "app.env", "OPENAI_API_KEY="+testKey(t, "openai", 2)+"\n")
	e := newEnv(t)
	e.cwd = other
	srv := New(e.config())

	for _, proto := range []string{"", "2025-11-25"} {
		cs := connect(t, srv, clientOpts{roots: []string{root}, protocol: proto})
		// Inside the root: absolute, relative to the root, and the default (the root).
		for _, p := range []string{filepath.Join(root, "sub"), "sub", filepath.Join("sub", "app.env"), ""} {
			res := call(t, cs, toolScan, map[string]any{"path": p})
			var sr ScanResult
			structured(t, res, &sr)
			if len(sr.Findings) != 1 {
				t.Errorf("proto %q path %q: %d findings", proto, p, len(sr.Findings))
			}
		}
		// Outside every root, including through .. and the server cwd.
		for _, p := range []string{other, filepath.Join("..", filepath.Base(other)), filepath.Join(root, "..")} {
			wantError(t, call(t, cs, toolScan, map[string]any{"path": p}), string(errPathOutsideRoots))
		}
		wantError(t, call(t, cs, toolScan, map[string]any{"path": filepath.Join(root, "missing")}), string(errInvalidPath))
	}
	// A config file path uses its parent directory as the config root.
	if got := e.lastLoad().root; got != canonicalT(t, root) {
		t.Errorf("config root = %q", got)
	}
	cs := connect(t, srv, clientOpts{roots: []string{root}})
	call(t, cs, toolScan, map[string]any{"path": filepath.Join("sub", "app.env")})
	if got := e.lastLoad().root; got != filepath.Join(canonicalT(t, root), "sub") {
		t.Errorf("config root of a file = %q", got)
	}

	// A symlink inside the root that leads out of it.
	if runtime.GOOS != "windows" {
		if err := os.Symlink(other, filepath.Join(root, "escape")); err != nil {
			t.Fatal(err)
		}
		wantError(t, call(t, cs, toolScan, map[string]any{"path": "escape"}), string(errPathOutsideRoots))
	}

	// Without the roots capability the server cwd is the only root.
	nr := connect(t, srv, clientOpts{noRoots: true})
	res := call(t, nr, toolScan, map[string]any{})
	var sr ScanResult
	structured(t, res, &sr)
	if len(sr.Findings) != 1 {
		t.Errorf("cwd scan: %d findings", len(sr.Findings))
	}
	wantError(t, call(t, nr, toolScan, map[string]any{"path": root}), string(errPathOutsideRoots))
}

func canonicalT(t *testing.T, p string) string {
	t.Helper()
	c, ok := canonical(p)
	if !ok {
		t.Fatalf("canonical(%q)", p)
	}
	return c
}

func TestNoScanAndUnknownID(t *testing.T) {
	e := newEnv(t)
	dir := t.TempDir()
	key := testKey(t, "openai", 1)
	writeFile(t, dir, "app.env", "OPENAI_API_KEY="+key+"\n")
	cs := connect(t, New(e.config()), clientOpts{roots: []string{dir}})
	wantError(t, call(t, cs, toolVerifyStatus, map[string]any{}), string(errNoScan))
	wantError(t, call(t, cs, toolVerifyStatus, map[string]any{"refresh": true}), string(errNoScan))
	wantError(t, call(t, cs, toolFixPlan, map[string]any{"id": "th_0123456789abcdef"}), string(errNoScan))
	wantError(t, call(t, cs, toolReport, map[string]any{"format": "json"}), string(errNoScan))

	call(t, cs, toolScan, map[string]any{})
	wantError(t, call(t, cs, toolFixPlan, map[string]any{"id": "th_0123456789abcdef"}), "Unknown finding id th_0123456789abcdef; run scan first.")
	for _, bad := range []string{key, "TH_0123456789ABCDEF", "th_0123", "th_0123456789abcdef\n"} {
		for _, res := range []*mcp.CallToolResult{
			call(t, cs, toolFixPlan, map[string]any{"id": bad}),
			call(t, cs, toolVerifyStatus, map[string]any{"ids": []string{bad}}),
		} {
			wantError(t, res, string(errUnknownID))
		}
	}
	// A key passed where the schema wants another type is not echoed either.
	for _, args := range []map[string]any{{"id": []string{key}}, {"id": 7}, {}} {
		res := call(t, cs, toolFixPlan, args)
		wantError(t, res, string(errInvalidArguments))
	}
	wantError(t, call(t, cs, toolScan, map[string]any{"path": map[string]any{"k": key}}), string(errInvalidArguments))
}

func TestFormatsAndImage(t *testing.T) {
	e := newEnv(t)
	dir := t.TempDir()
	cs := connect(t, New(e.config()), clientOpts{roots: []string{dir}})
	wantError(t, call(t, cs, toolScan, map[string]any{"image": "alpine:3"}), string(errImage))
	call(t, cs, toolScan, map[string]any{})
	for _, f := range []string{"terminal", "gha", "csv", "junit", "gitlab", "html", "slack", "teams", "webhook", ""} {
		wantError(t, call(t, cs, toolReport, map[string]any{"format": f}), string(errFormat))
	}
}

func TestVerifyAndNewOnlyArgs(t *testing.T) {
	needsRealTransport(t)
	dir := t.TempDir()
	writeFile(t, dir, "app.env", "OPENAI_API_KEY="+testKey(t, "openai", 1)+"\n")
	e := newEnv(t)
	cs := connect(t, New(e.config()), clientOpts{roots: []string{dir}})

	res := call(t, cs, toolScan, map[string]any{})
	if l := e.lastLoad(); l.verify != nil || l.newOnly != nil {
		t.Errorf("default: verify %v new_only %v", l.verify, l.newOnly)
	}
	if !strings.HasPrefix(text(res), "1 live key") {
		t.Errorf("default scan: %q", text(res))
	}
	res = call(t, cs, toolScan, map[string]any{"verify": false})
	if l := e.lastLoad(); l.verify == nil || *l.verify {
		t.Errorf("verify:false: verify %v", l.verify)
	}
	if !strings.HasPrefix(text(res), "No live keys confirmed. 1 key not verified") {
		t.Errorf("offline scan: %q", text(res))
	}

	// --no-verify on the server is a ceiling: verify:true does not lift it.
	off := newEnv(t)
	off.noVerify = true
	ocs := connect(t, New(off.config()), clientOpts{roots: []string{dir}})
	res = call(t, ocs, toolScan, map[string]any{"verify": true})
	if !strings.HasPrefix(text(res), "No live keys confirmed.") {
		t.Errorf("--no-verify with verify:true: %q", text(res))
	}

	// new_only without a baseline file: a baseline_missing warning, every finding listed.
	res = call(t, cs, toolScan, map[string]any{"new_only": true, "verify": false})
	var sr ScanResult
	structured(t, res, &sr)
	if l := e.lastLoad(); l.newOnly == nil || !*l.newOnly {
		t.Errorf("new_only: %v", l.newOnly)
	}
	if !slices.ContainsFunc(sr.Warnings, func(w WarningInfo) bool { return w.Code == "baseline_missing" }) || len(sr.Findings) != 1 {
		t.Errorf("new_only without baseline: warnings %v findings %d", sr.Warnings, len(sr.Findings))
	}

	// With a baseline holding the first key, new_only lists only the new one; the
	// headline still counts both.
	baseline := map[string]any{"schema_version": 1, "tool_version": "1.2.3", "registry_snapshot": "x",
		"findings": []any{map[string]any{"id": sr.Findings[0].ID, "provider": sr.Findings[0].Provider,
			"detector": "openai.project-key", "redacted": sr.Findings[0].Redacted}}}
	b, err := json.Marshal(baseline)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, dir, ".tokenhound-baseline.json", string(b))
	writeFile(t, dir, "new.env", "OPENAI_API_KEY="+testKey(t, "openai", 2)+"\n")
	res = call(t, cs, toolScan, map[string]any{"new_only": true, "verify": false})
	sr = ScanResult{}
	structured(t, res, &sr)
	if len(sr.Findings) != 1 || sr.Baselined != 1 || sr.Unverified != 2 || sr.Findings[0].NewVsBaseline == nil || !*sr.Findings[0].NewVsBaseline {
		t.Errorf("new_only with baseline: findings %+v baselined %d", sr.Findings, sr.Baselined)
	}
	if !strings.HasPrefix(text(res), "No live keys confirmed. 2 keys not verified") {
		t.Errorf("new_only headline: %q", text(res))
	}
}

func TestInvalidConfig(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "tokenhound.yaml", "version: 1\nfail_on:\n  status: [nope]\n")
	cs := connect(t, New(newEnv(t).config()), clientOpts{roots: []string{dir}})
	wantError(t, call(t, cs, toolScan, map[string]any{}), string(errConfig))
	wantError(t, call(t, cs, toolVerifyStatus, map[string]any{}), string(errNoScan))
}

func TestGitErrors(t *testing.T) {
	dir := t.TempDir()
	cs := connect(t, New(newEnv(t).config()), clientOpts{roots: []string{dir}})
	res := call(t, cs, toolScan, map[string]any{"history": true})
	if text(res) != string(errNotGitRepo) && text(res) != string(errGitNotFound) {
		t.Errorf("history outside a repo: %q", text(res))
	}
	wantError(t, res, text(res))
}

// gate holds an injected scan at its start until released.
type gate struct {
	started chan struct{}
	release chan struct{}
	once    sync.Once
}

func newGate() *gate { return &gate{started: make(chan struct{}, 8), release: make(chan struct{})} }

func (g *gate) open() { g.once.Do(func() { close(g.release) }) }

func TestScanInProgress(t *testing.T) {
	needsRealTransport(t)
	e := newEnv(t)
	dir := t.TempDir()
	writeFile(t, dir, "app.env", "OPENAI_API_KEY="+testKey(t, "openai", 1)+"\n")
	g := newGate()
	var mu sync.Mutex
	block := false
	e.wrap = func(ctx context.Context, opts tokenhound.Options, next func(context.Context, tokenhound.Options) (*tokenhound.Results, error)) (*tokenhound.Results, error) {
		mu.Lock()
		b := block
		mu.Unlock()
		if b {
			g.started <- struct{}{}
			<-g.release
		}
		return next(ctx, opts)
	}
	srv := New(e.config())
	cs := connect(t, srv, clientOpts{roots: []string{dir}})
	call(t, cs, toolScan, map[string]any{"verify": false}) // a Report to refresh
	mu.Lock()
	block = true
	mu.Unlock()
	t.Cleanup(g.open)

	done := make(chan *mcp.CallToolResult)
	go func() {
		res, _ := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: toolScan, Arguments: map[string]any{}})
		done <- res
	}()
	<-g.started
	wantError(t, call(t, cs, toolScan, map[string]any{}), string(errScanInProgress))
	wantError(t, call(t, cs, toolVerifyStatus, map[string]any{"refresh": true}), string(errScanInProgress))
	// Other tools read the last Report meanwhile.
	if res := call(t, cs, toolVerifyStatus, map[string]any{}); res.IsError {
		t.Errorf("verify_status during a scan: %q", text(res))
	}
	// Another session is not blocked by this one.
	other := connect(t, srv, clientOpts{roots: []string{dir}})
	g.open()
	if res := call(t, other, toolScan, map[string]any{}); res.IsError {
		t.Errorf("other session: %q", text(res))
	}
	res := <-done
	if res == nil || res.IsError || !strings.HasPrefix(text(res), "1 live key") {
		t.Fatalf("first scan: %+v", res)
	}
	// The flag is cleared: a refresh runs and replaces the Report.
	res = call(t, cs, toolVerifyStatus, map[string]any{"refresh": true})
	var vs VerifyStatusResult
	structured(t, res, &vs)
	if len(vs.Findings) != 1 || vs.Findings[0].Status != "live" {
		t.Errorf("refresh: %+v", vs)
	}
}

func TestCancellation(t *testing.T) {
	e := newEnv(t)
	dir := t.TempDir()
	writeFile(t, dir, "app.env", "OPENAI_API_KEY="+testKey(t, "openai", 1)+"\n")
	started := make(chan struct{}, 1)
	cancelled := make(chan struct{}, 1)
	var mu sync.Mutex
	block := false
	e.wrap = func(ctx context.Context, opts tokenhound.Options, next func(context.Context, tokenhound.Options) (*tokenhound.Results, error)) (*tokenhound.Results, error) {
		mu.Lock()
		b := block
		mu.Unlock()
		if !b {
			return next(ctx, opts)
		}
		started <- struct{}{}
		<-ctx.Done()
		cancelled <- struct{}{}
		// The scan starts with the cancelled context and stops at once.
		return next(ctx, opts)
	}
	srv := New(e.config())
	cs := connect(t, srv, clientOpts{roots: []string{dir}})
	call(t, cs, toolScan, map[string]any{"verify": false})
	mu.Lock()
	block = true
	mu.Unlock()

	ctx, cancel := context.WithCancel(context.Background())
	errc := make(chan error, 1)
	go func() {
		_, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: toolScan, Arguments: map[string]any{}})
		errc <- err
	}()
	<-started
	cancel()
	if err := <-errc; err == nil {
		t.Error("cancelled call returned no error")
	}
	select {
	case <-cancelled:
	case <-time.After(5 * time.Second):
		t.Fatal("the scan context was not cancelled")
	}
	mu.Lock()
	block = false
	mu.Unlock()
	// The running flag clears and the Report of the first (offline) scan is kept.
	deadline := time.Now().Add(5 * time.Second)
	for {
		res := call(t, cs, toolVerifyStatus, map[string]any{})
		var vs VerifyStatusResult
		structured(t, res, &vs)
		if len(vs.Findings) != 1 || vs.Findings[0].Status != "not-verified" {
			t.Fatalf("report replaced by a cancelled scan: %+v", vs)
		}
		res = call(t, cs, toolScan, map[string]any{})
		if !res.IsError {
			break
		}
		if text(res) != string(errScanInProgress) || time.Now().After(deadline) {
			t.Fatalf("scan after cancel: %q", text(res))
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestSessionsIsolated(t *testing.T) {
	e := newEnv(t)
	a, b := t.TempDir(), t.TempDir()
	keyA, keyB := testKey(t, "openai", 1), testKey(t, "anthropic", 2)
	writeFile(t, a, "a.env", "OPENAI_API_KEY="+keyA+"\n")
	writeFile(t, b, "b.env", "ANTHROPIC_API_KEY="+keyB+"\n")
	before := listTree(t, a, b, e.cwd)

	srv, h := newServer(e.config())
	ca := connect(t, srv, clientOpts{roots: []string{a}})
	cb := connect(t, srv, clientOpts{roots: []string{b}})
	var ra, rb ScanResult
	structured(t, call(t, ca, toolScan, map[string]any{}), &ra)
	structured(t, call(t, cb, toolScan, map[string]any{}), &rb)
	if len(ra.Findings) != 1 || len(rb.Findings) != 1 || ra.Findings[0].ID == rb.Findings[0].ID {
		t.Fatalf("findings a=%v b=%v", ra.Findings, rb.Findings)
	}
	for _, s := range []struct {
		cs        *mcp.ClientSession
		own, peer string
	}{{ca, ra.Findings[0].ID, rb.Findings[0].ID}, {cb, rb.Findings[0].ID, ra.Findings[0].ID}} {
		rep := text(call(t, s.cs, toolReport, map[string]any{"format": "json"}))
		if !strings.Contains(rep, s.own) || strings.Contains(rep, s.peer) {
			t.Errorf("report of a session holds own %v, peer %v", strings.Contains(rep, s.own), strings.Contains(rep, s.peer))
		}
		var vs VerifyStatusResult
		structured(t, call(t, s.cs, toolVerifyStatus, map[string]any{}), &vs)
		if len(vs.Findings) != 1 || vs.Findings[0].ID != s.own {
			t.Errorf("verify_status = %+v", vs)
		}
		wantError(t, call(t, s.cs, toolFixPlan, map[string]any{"id": s.peer}), "Unknown finding id "+s.peer+"; run scan first.")
	}
	if after := listTree(t, a, b, e.cwd); !slices.Equal(before, after) {
		t.Errorf("files changed: before %v after %v", before, after)
	}
	// Closing a session drops its state.
	if n := h.sessionCount(); n != 2 {
		t.Errorf("sessions = %d", n)
	}
	_ = ca.Close()
	_ = cb.Close()
	deadline := time.Now().Add(5 * time.Second)
	for h.sessionCount() != 0 {
		if time.Now().After(deadline) {
			t.Fatalf("session state kept after close: %d", h.sessionCount())
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// listTree lists every file below dirs.
func listTree(t *testing.T, dirs ...string) []string {
	t.Helper()
	var out []string
	for _, d := range dirs {
		err := filepath.WalkDir(d, func(p string, _ os.DirEntry, err error) error {
			out = append(out, p)
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return out
}

func TestProgress(t *testing.T) {
	e := newEnv(t)
	e.interval = 5 * time.Millisecond
	dir := t.TempDir()
	key := testKey(t, "openai", 1)
	writeFile(t, dir, "app.env", "OPENAI_API_KEY="+key+"\n")
	blk := newBlockingReader()
	t.Cleanup(blk.Close)
	e.wrap = func(ctx context.Context, opts tokenhound.Options, next func(context.Context, tokenhound.Options) (*tokenhound.Results, error)) (*tokenhound.Results, error) {
		opts.Sources = append(opts.Sources, tokenhound.Reader("pipe", blk))
		return next(ctx, opts)
	}
	var mu sync.Mutex
	var msgs []string
	var tokens []any
	got := make(chan struct{}, 1)
	cs := connect(t, New(e.config()), clientOpts{roots: []string{dir}, progress: func(p *mcp.ProgressNotificationParams) {
		mu.Lock()
		msgs = append(msgs, p.Message)
		tokens = append(tokens, p.ProgressToken)
		mu.Unlock()
		select {
		case got <- struct{}{}:
		default:
		}
	}})
	params := &mcp.CallToolParams{Name: toolScan, Arguments: map[string]any{"verify": false}}
	params.SetProgressToken("p1")
	done := make(chan *mcp.CallToolResult, 1)
	go func() {
		res, _ := cs.CallTool(context.Background(), params)
		done <- res
	}()
	<-got
	blk.Close()
	if res := <-done; res == nil || res.IsError {
		t.Fatalf("scan with progress: %+v", res)
	}
	mu.Lock()
	defer mu.Unlock()
	re := regexp.MustCompile(`^[0-9,]+ files?, [0-9,]+ commits?, [0-9,]+ keys? found so far$`)
	for _, m := range msgs {
		if !re.MatchString(m) {
			t.Errorf("progress message %q", m)
		}
	}

	// Without a progress token no notification is sent. Every notification names
	// the request's token, so one for the call below would carry no token or another
	// one. The client SDK runs notification handlers asynchronously: a late "p1"
	// notification of the scan above can still be handled after its result, so
	// counting notifications before and after this call is racy (seen on macOS CI).
	mu.Unlock()
	e.wrap = nil
	call(t, cs, toolScan, map[string]any{"verify": false})
	mu.Lock()
	for i, tok := range tokens {
		if tok != "p1" {
			t.Errorf("notification %q with token %v, want only the first call's p1", msgs[i], tok)
		}
	}
}

func TestServe(t *testing.T) {
	e := newEnv(t)
	// A clean EOF ends the server with nil and writes nothing.
	var out bytes.Buffer
	if err := Serve(context.Background(), strings.NewReader(""), &out, e.config()); err != nil {
		t.Errorf("EOF: %v", err)
	}
	if out.Len() != 0 {
		t.Errorf("stdout after EOF: %q", out.String())
	}
	// A session over the stdio framing writes JSON-RPC lines only, and ends cleanly
	// when the client closes its end.
	lines := []string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"0"}}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized","params":{}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"verify_status","arguments":{}}}`,
	}
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	served := make(chan error, 1)
	go func() {
		served <- Serve(context.Background(), inR, outW, e.config())
		_ = outW.Close()
	}()
	go func() {
		for _, l := range lines {
			_, _ = io.WriteString(inW, l+"\n")
		}
	}()
	ids := map[float64]bool{}
	var all strings.Builder
	sc := bufio.NewScanner(outR)
	sc.Buffer(nil, 1<<20)
	for !(ids[1] && ids[2] && ids[3]) && sc.Scan() {
		line := sc.Text()
		all.WriteString(line + "\n")
		var msg struct {
			JSONRPC string  `json:"jsonrpc"`
			ID      float64 `json:"id"`
		}
		if err := json.Unmarshal([]byte(line), &msg); err != nil || msg.JSONRPC != "2.0" {
			t.Fatalf("not a JSON-RPC line: %q", line)
		}
		ids[msg.ID] = true
	}
	_ = inW.Close()
	go func() { _, _ = io.Copy(io.Discard, outR) }()
	if err := <-served; err != nil {
		t.Errorf("session: %v", err)
	}
	if !ids[1] || !ids[2] || !ids[3] {
		t.Errorf("responses %v in %q", ids, all.String())
	}
	if !strings.Contains(all.String(), string(errNoScan)) {
		t.Errorf("verify_status answer missing: %q", all.String())
	}
}

func TestUnknownToolNotEchoed(t *testing.T) {
	key := testKey(t, "openai", 1)
	cs := connect(t, New(newEnv(t).config()), clientOpts{roots: []string{t.TempDir()}})
	_, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: key, Arguments: map[string]any{}})
	if err == nil {
		t.Fatal("unknown tool: no error")
	}
	if strings.Contains(err.Error(), key) || strings.Contains(err.Error(), key[:12]) {
		t.Errorf("unknown tool name echoed in the error")
	}
	if !strings.Contains(err.Error(), string(errInvalidArguments)) {
		t.Errorf("error is not the fixed line: %q", err.Error())
	}
}

func TestGitTopOutsideRoots(t *testing.T) {
	top := t.TempDir()
	if err := os.Mkdir(filepath.Join(top, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(top, "sub")
	writeFile(t, root, "app.env", "OPENAI_API_KEY="+testKey(t, "openai", 1)+"\n")
	cs := connect(t, New(newEnv(t).config()), clientOpts{roots: []string{root}})
	for _, args := range []map[string]any{{"history": true}, {"staged": true}, {"since": "main"}, {"history": true, "path": "app.env"}} {
		wantError(t, call(t, cs, toolScan, args), string(errPathOutsideRoots))
	}
	var sr ScanResult
	structured(t, call(t, cs, toolScan, map[string]any{"verify": false}), &sr)
	if len(sr.Findings) != 1 {
		t.Errorf("plain scan: %d findings", len(sr.Findings))
	}
}
