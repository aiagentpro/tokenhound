package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/aiagentpro/tokenhound/internal/netx/netxtest"
	"github.com/aiagentpro/tokenhound/internal/registry"
	"github.com/aiagentpro/tokenhound/pkg/config"
	tokenhound "github.com/aiagentpro/tokenhound/pkg/tokenhound"
	"github.com/aiagentpro/tokenhound/tools/testkeys/keygen"
)

var updateGolden = flag.Bool("update", false, "rewrite golden files under testdata")

// verifyStatus is the HTTP status the fake verify server answers per host. Every
// other verify host is refused by the strict proxy (unknown) and never reaches the
// network.
var verifyStatus = map[string]int{
	"api.openai.com":    http.StatusOK,           // live
	"api.anthropic.com": http.StatusUnauthorized, // dead
}

// errNoUserDir skips the user config tier.
var errNoUserDir = errors.New("no user config dir")

// env is a test server configuration: verification reaches only a fake server
// through a strict proxy, generated test keys stay unsuppressed, and the injected
// scan can be wrapped per test.
type env struct {
	t     *testing.T
	cwd   string
	proxy string
	ca    []byte
	// userDir is the user config directory ("" skips the user tier).
	userDir string
	// noVerify is the server-level --no-verify.
	noVerify bool
	// wrap, when set, runs instead of tokenhound.Scan (after the network options are
	// set); it must call next.
	wrap func(ctx context.Context, opts tokenhound.Options, next func(context.Context, tokenhound.Options) (*tokenhound.Results, error)) (*tokenhound.Results, error)
	// interval is the progress interval (default 250 ms).
	interval time.Duration

	mu    sync.Mutex
	loads []loadCall
}

// loadCall records one LoadOptions call.
type loadCall struct {
	root            string
	verify, newOnly *bool
}

func newEnv(t *testing.T) *env {
	t.Helper()
	hosts := slices.Sorted(func(yield func(string) bool) {
		for h := range verifyStatus {
			if !yield(h) {
				return
			}
		}
	})
	ca := netxtest.NewCA(t)
	srv := netxtest.NewTLSServer(t, ca, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, _, err := net.SplitHostPort(r.Host)
		if err != nil {
			host = r.Host
		}
		w.Header().Set("openai-organization", "org-live")
		w.WriteHeader(verifyStatus[host])
	}), hosts...)
	addrs := map[string]string{}
	for _, h := range hosts {
		addrs[h+":443"] = srv.Listener.Addr().String()
	}
	proxy := netxtest.NewStrictProxy(t, addrs, "")
	return &env{t: t, cwd: t.TempDir(), proxy: proxy.URL("", ""), ca: ca.PEM()}
}

// config returns the server configuration of e.
func (e *env) config() Config {
	return Config{
		LoadOptions: func(root string, verify, newOnly *bool) (tokenhound.Options, error) {
			e.mu.Lock()
			e.loads = append(e.loads, loadCall{root: root, verify: verify, newOnly: newOnly})
			e.mu.Unlock()
			in := config.Input{
				Root:      root,
				LookupEnv: func(string) (string, bool) { return "", false },
				UserConfigDir: func() (string, error) {
					if e.userDir == "" {
						return "", errNoUserDir
					}
					return e.userDir, nil
				},
			}
			in.Flags.Verify = verify
			if e.noVerify {
				in.Flags.Verify = ptr(false)
			}
			in.Flags.NewOnly = newOnly
			return config.Load(in)
		},
		Scan: func(ctx context.Context, opts tokenhound.Options) (*tokenhound.Results, error) {
			opts.Network.HTTPSProxy = e.proxy
			opts.Network.CABundle = e.ca
			opts.Network.FromEnv = false
			opts.IncludeTestKeys = true
			if e.wrap != nil {
				return e.wrap(ctx, opts, tokenhound.Scan)
			}
			return tokenhound.Scan(ctx, opts)
		},
		Getwd:            func() (string, error) { return e.cwd, nil },
		Deterministic:    true,
		ToolVersion:      "1.2.3",
		ProgressInterval: e.interval,
	}
}

// lastLoad returns the last LoadOptions call.
func (e *env) lastLoad() loadCall {
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.loads) == 0 {
		e.t.Fatal("LoadOptions was not called")
	}
	return e.loads[len(e.loads)-1]
}

// clientOpts configures one test client.
type clientOpts struct {
	// noRoots makes the client declare no roots capability.
	noRoots bool
	// roots are directories the client lists as roots.
	roots []string
	// protocol pins the protocol version ("" is the SDK default negotiation).
	protocol string
	// progress receives progress notifications.
	progress func(*mcp.ProgressNotificationParams)
}

// connect connects a new in-memory client session to srv.
func connect(t *testing.T, srv *mcp.Server, o clientOpts) *mcp.ClientSession {
	t.Helper()
	ctx := context.Background()
	st, ct := mcp.NewInMemoryTransports()
	ss, err := srv.Connect(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ss.Close() })
	copts := &mcp.ClientOptions{}
	if o.noRoots {
		copts.Capabilities = &mcp.ClientCapabilities{}
	}
	if o.progress != nil {
		copts.ProgressNotificationHandler = func(_ context.Context, req *mcp.ProgressNotificationClientRequest) {
			o.progress(req.Params)
		}
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "0"}, copts)
	for _, r := range o.roots {
		client.AddRoots(&mcp.Root{URI: fileURI(r)}) //nolint:staticcheck // SA1019: the server's path boundary is the client's roots
	}
	var sopts *mcp.ClientSessionOptions
	if o.protocol != "" {
		sopts = &mcp.ClientSessionOptions{ProtocolVersion: o.protocol}
	}
	cs, err := client.Connect(ctx, ct, sopts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return cs
}

// fileURI is the file:// URI of the directory dir.
func fileURI(dir string) string {
	p := filepath.ToSlash(dir)
	if runtime.GOOS == "windows" {
		p = "/" + p
	}
	return "file://" + p
}

// call calls a tool and fails on a protocol error.
func call(t *testing.T, cs *mcp.ClientSession, name string, args any) *mcp.CallToolResult {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return res
}

// text returns the text blocks of res joined by newlines.
func text(res *mcp.CallToolResult) string {
	var parts []string
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			parts = append(parts, tc.Text)
		}
	}
	return strings.Join(parts, "\n")
}

// wantError fails unless res is an error result with exactly want.
func wantError(t *testing.T, res *mcp.CallToolResult, want string) {
	t.Helper()
	if !res.IsError || len(res.Content) != 1 || text(res) != want || res.StructuredContent != nil {
		t.Errorf("result = error %v %q structured %v, want error %q", res.IsError, text(res), res.StructuredContent, want)
	}
}

// structured decodes the structured content of res into v.
func structured(t *testing.T, res *mcp.CallToolResult, v any) {
	t.Helper()
	if res.IsError {
		t.Fatalf("error result: %q", text(res))
	}
	b, err := json.Marshal(res.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, v); err != nil {
		t.Fatal(err)
	}
}

// reg is the embedded registry.
func reg(t *testing.T) *registry.Registry {
	t.Helper()
	r, _, err := registry.Default()
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// testKey generates the key of detector id with seed (AD-16).
func testKey(t *testing.T, id string, seed uint64) string {
	t.Helper()
	k, err := keygen.Key(reg(t), id, seed)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

// writeFile writes content to dir/rel, creating directories.
func writeFile(t *testing.T, dir, rel, content string) {
	t.Helper()
	p := filepath.Join(dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// golden compares got with testdata/name, rewriting it under -update.
func golden(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join("testdata", name)
	if *updateGolden {
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (run go test -update)", err)
	}
	if string(want) != got {
		t.Errorf("%s mismatch (run go test -update to accept)\n--- got ---\n%s\n--- want ---\n%s", name, got, want)
	}
}
