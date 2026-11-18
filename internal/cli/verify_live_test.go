//go:build !benchmark

// A benchmark build (-tags benchmark) has no real verify transport, so these tests
// of it run in default builds only.

package cli

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/aiagentpro/tokenhound"
	"github.com/aiagentpro/tokenhound/internal/netx"
	"github.com/aiagentpro/tokenhound/internal/netx/netxtest"
	"github.com/aiagentpro/tokenhound/tools/testkeys/keygen"
)

// liveEnv serves every verify host of the corpus from one TLS server, reached through
// the netxtest proxy (public Options only: HTTPSProxy and CABundle), and counts calls.
type liveEnv struct {
	calls  atomic.Int32
	status int
}

func newLiveEnv(t *testing.T, hosts ...string) (*liveEnv, deps) {
	t.Helper()
	env := &liveEnv{status: 200}
	ca := netxtest.NewCA(t)
	srv := netxtest.NewTLSServer(t, ca, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		env.calls.Add(1)
		w.Header().Set("openai-organization", "org-live")
		w.WriteHeader(env.status)
	}), hosts...)
	addrs := map[string]string{}
	for _, h := range hosts {
		addrs[h+":443"] = srv.Listener.Addr().String()
	}
	proxy := netxtest.NewProxy(t, addrs, "")
	d := scanDeps(t)
	d.scan = func(ctx context.Context, opts tokenhound.Options) (*tokenhound.Report, error) {
		opts.Network.HTTPSProxy = proxy.URL("", "")
		opts.Network.CABundle = ca.PEM()
		opts.Network.FromEnv = false
		return scanReport(ctx, opts)
	}
	return env, d
}

func TestLiveScanReportAndLogsNeverLeak(t *testing.T) {
	reg := embeddedRegistry(t)
	oai, err := keygen.Key(reg, "openai", 4)
	if err != nil {
		t.Fatal(err)
	}
	ant, err := keygen.Key(reg, "anthropic", 4)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte("OPENAI_API_KEY="+oai+"\nANTHROPIC_API_KEY="+ant+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	env, d := newLiveEnv(t, "api.openai.com", "api.anthropic.com")
	before := netx.Dials()
	r := runWith(t, d, "scan", dir, "-v", "--include-test-keys", "--format", "json")
	if r.code != ExitFindings && r.code != ExitOK {
		t.Fatalf("code=%d stderr=%q", r.code, r.stderr)
	}
	if netx.Dials() == before || env.calls.Load() != 2 {
		t.Fatalf("dials %d calls %d, want a live verification of both keys", netx.Dials()-before, env.calls.Load())
	}
	for _, want := range []string{
		`"status": "live"`, `"verified": true`, `"org": "org-live"`,
		`"verify_host": "api.openai.com"`, `"verify_note": "read-only GET call to api.openai.com (models)"`,
		`"verify_host": "api.anthropic.com"`,
	} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("report lacks %s:\n%s", want, r.stdout)
		}
	}
	if !strings.Contains(r.stderr, "verify") {
		t.Errorf("-v shows no verify log line: %q", r.stderr)
	}
	for where, s := range map[string]string{"stdout": r.stdout, "stderr": r.stderr} {
		if w, ok := leaks(s, []string{oai, ant}); ok {
			t.Errorf("%s leaks key substring %q", where, w)
		}
	}
}

func TestLiveScanSuppressedMakesNoCall(t *testing.T) {
	reg := embeddedRegistry(t)
	oai, _ := keygen.Key(reg, "openai", 4)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte("OPENAI_API_KEY="+oai+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	env, d := newLiveEnv(t, "api.openai.com")
	r := runWith(t, d, "scan", dir, "--format", "json") // no --include-test-keys
	if env.calls.Load() != 0 {
		t.Errorf("suppressed key verified (%d calls): %s", env.calls.Load(), r.stdout)
	}
}

func TestNoVerifyAndConfigAndEnvMakeZeroDials(t *testing.T) {
	reg := embeddedRegistry(t)
	oai, _ := keygen.Key(reg, "openai", 5)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte("OPENAI_API_KEY="+oai+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	userDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(userDir, "tokenhound"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(userDir, "tokenhound", "config.yaml"), []byte("verify: false\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cases := map[string]struct {
		args    []string
		env     map[string]string
		userDir string
	}{
		"flag":        {[]string{"--no-verify"}, nil, ""},
		"env":         {nil, map[string]string{"TOKENHOUND_VERIFY": "false"}, ""},
		"user config": {nil, nil, userDir},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			env, d := newLiveEnv(t, "api.openai.com")
			d.lookupEnv = func(k string) (string, bool) { v, ok := tc.env[k]; return v, ok }
			if tc.userDir != "" {
				d.userConfigDir = func() (string, error) { return tc.userDir, nil }
			}
			args := append([]string{"scan", dir, "--include-test-keys", "--format", "json"}, tc.args...)
			before := netx.Dials()
			r := runWith(t, d, args...)
			if r.code != ExitOK && r.code != ExitFindings {
				t.Fatalf("code=%d stderr=%q", r.code, r.stderr)
			}
			if netx.Dials() != before || env.calls.Load() != 0 {
				t.Errorf("verification off dialled %d times", netx.Dials()-before)
			}
			if !strings.Contains(r.stdout, `"status_reason": "verification_off"`) {
				t.Errorf("findings are not verification_off:\n%s", r.stdout)
			}
		})
	}
}
