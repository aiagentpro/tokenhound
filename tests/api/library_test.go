package api_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aiagentpro/tokenhound/internal/gitx/gitxtest"
	"github.com/aiagentpro/tokenhound/internal/netx"
	"github.com/aiagentpro/tokenhound/internal/netx/netxtest"
	"github.com/aiagentpro/tokenhound/pkg/tokenhound"
)

// TestInvalidOptions: every invalid Options returns nil Results and an error matching
// ErrInvalidOptions plus the specific sentinel, naming the field and never a value.
func TestInvalidOptions(t *testing.T) {
	ok := []tokenhound.Source{tokenhound.Reader("-", strings.NewReader(""))}
	const secretish = "sk-proj-TOKENHOUNDTEST-value"
	cases := []struct {
		name  string
		opts  tokenhound.Options
		also  error
		field string
	}{
		{"empty", tokenhound.Options{}, tokenhound.ErrNoSources, ""},
		{"zero source", tokenhound.Options{Sources: []tokenhound.Source{{}}}, tokenhound.ErrInvalidSource, "source 0"},
		{"second source", tokenhound.Options{Sources: []tokenhound.Source{ok[0], tokenhound.Path("")}}, tokenhound.ErrInvalidSource, "source 1"},
		{"timeout", tokenhound.Options{Sources: ok, Timeout: -1}, nil, "Timeout"},
		{"verify concurrency", tokenhound.Options{Sources: ok, Verify: tokenhound.VerifyOptions{MaxConcurrency: -1}}, nil, "Verify.MaxConcurrency"},
		{"verify timeout", tokenhound.Options{Sources: ok, Verify: tokenhound.VerifyOptions{Timeout: -time.Second}}, nil, "Verify.Timeout"},
		{"grade", tokenhound.Options{Sources: ok, Grade: tokenhound.GradeOptions{FThresholdUSDPerDay: -0.5}}, nil, "Grade.FThresholdUSDPerDay"},
		{"max file bytes", tokenhound.Options{Sources: ok, Limits: tokenhound.Limits{MaxFileBytes: -1}}, nil, "Limits.MaxFileBytes"},
		{"archive bytes", tokenhound.Options{Sources: ok, Limits: tokenhound.Limits{ArchiveMaxBytes: -1}}, nil, "Limits.ArchiveMaxBytes"},
		{"archive depth", tokenhound.Options{Sources: ok, Limits: tokenhound.Limits{ArchiveMaxDepth: -1}}, nil, "Limits.ArchiveMaxDepth"},
		{"archive entries", tokenhound.Options{Sources: ok, Limits: tokenhound.Limits{ArchiveMaxEntries: -1}}, nil, "Limits.ArchiveMaxEntries"},
		{"decode depth", tokenhound.Options{Sources: ok, Limits: tokenhound.Limits{DecodeMaxDepth: -1}}, nil, "Limits.DecodeMaxDepth"},
		{"grade NaN", tokenhound.Options{Sources: ok, Grade: tokenhound.GradeOptions{FThresholdUSDPerDay: math.NaN()}}, nil, "Grade.FThresholdUSDPerDay"},
		{"grade Inf", tokenhound.Options{Sources: ok, Grade: tokenhound.GradeOptions{FThresholdUSDPerDay: math.Inf(1)}}, nil, "Grade.FThresholdUSDPerDay"},
		{"grade -Inf", tokenhound.Options{Sources: ok, Grade: tokenhound.GradeOptions{FThresholdUSDPerDay: math.Inf(-1)}}, nil, "Grade.FThresholdUSDPerDay"},
		{"ca bundle", tokenhound.Options{Sources: ok, Network: tokenhound.NetworkOptions{CABundle: []byte(secretish)}}, nil, "Network.CABundle"},
		{"proxy scheme", tokenhound.Options{Sources: ok, Network: tokenhound.NetworkOptions{HTTPSProxy: "socks5://" + secretish + "@proxy.example:1080"}}, nil, "Network.HTTPSProxy"},
		{"proxy host", tokenhound.Options{Sources: ok, Network: tokenhound.NetworkOptions{HTTPSProxy: "http://" + secretish + "@:8080"}}, nil, "Network.HTTPSProxy"},
		{"proxy parse", tokenhound.Options{Sources: ok, Network: tokenhound.NetworkOptions{HTTPSProxy: "http://" + secretish + "@[::1"}}, nil, "Network.HTTPSProxy"},
		{"ignore rule", tokenhound.Options{Sources: ok, Ignore: []tokenhound.IgnoreRule{{Kind: "regex", Pattern: secretish, Scope: tokenhound.IgnoreScopeProject}}}, tokenhound.ErrInvalidIgnoreRule, ""},
		{"baseline", tokenhound.Options{Sources: ok, Baseline: &tokenhound.Baseline{SchemaVersion: 1, Findings: []tokenhound.BaselineFinding{{ID: secretish}}}}, tokenhound.ErrInvalidBaseline, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			before := netx.Dials()
			res, err := tokenhound.Scan(context.Background(), c.opts)
			if res != nil {
				t.Error("non-nil Results")
			}
			if !errors.Is(err, tokenhound.ErrInvalidOptions) {
				t.Fatalf("err = %v, want ErrInvalidOptions", err)
			}
			if c.also != nil && !errors.Is(err, c.also) {
				t.Errorf("err = %v, want also %v", err, c.also)
			}
			if !strings.Contains(err.Error(), c.field) {
				t.Errorf("err = %q, want it to name %q", err, c.field)
			}
			if strings.Contains(err.Error(), secretish) || strings.Contains(err.Error(), "-1") {
				t.Errorf("err carries a value: %q", err)
			}
			if d := netx.Dials() - before; d != 0 {
				t.Errorf("%d dials", d)
			}
		})
	}
}

// TestCancelReturnsPartialReport: cancelling the context mid-scan gives a nil error
// and a partial Report with a timeout warning for the incomplete source.
func TestCancelReturnsPartialReport(t *testing.T) {
	pr, pw := io.Pipe() // never written: the read blocks until the scan stops
	t.Cleanup(func() { _ = pw.Close() })
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	key := gitKey(t, "openai", 41)
	results, err := tokenhound.Scan(ctx, tokenhound.Options{
		Verify:          tokenhound.VerifyOptions{Disabled: true},
		IncludeTestKeys: true,
		Sources: []tokenhound.Source{
			tokenhound.Reader("done", strings.NewReader("OPENAI_API_KEY="+key+"\n")),
			tokenhound.Reader("blocked", pr),
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	time.AfterFunc(100*time.Millisecond, cancel)
	report := waitWithin(t, results, 30*time.Second)
	var timeouts []string
	for _, w := range report.Warnings {
		if w.Code == tokenhound.CodeTimeout {
			timeouts = append(timeouts, w.Location)
		}
	}
	if !slices.Contains(timeouts, "blocked") {
		t.Errorf("warnings = %+v, want a timeout warning for the blocked source", report.Warnings)
	}
}

// waitWithin returns the Report or fails the test when Wait takes longer than d.
func waitWithin(t *testing.T, results *tokenhound.Results, d time.Duration) *tokenhound.Report {
	t.Helper()
	done := make(chan *tokenhound.Report, 1)
	go func() { done <- results.Wait() }()
	select {
	case r := <-done:
		return r
	case <-time.After(d):
		t.Fatalf("Wait did not return within %v", d)
		return nil
	}
}

// largeTree writes n files, each holding one of ten generated OpenAI keys, so a scan
// queues n progress events.
func largeTree(t *testing.T, n int) string {
	t.Helper()
	keys := make([]string, 10)
	for i := range keys {
		keys[i] = gitKey(t, "openai", uint64(100+i))
	}
	dir := t.TempDir()
	for i := range n {
		sub := filepath.Join(dir, fmt.Sprintf("d%03d", i/100))
		if i%100 == 0 {
			if err := os.Mkdir(sub, 0o700); err != nil {
				t.Fatal(err)
			}
		}
		body := fmt.Sprintf("# file %d\nOPENAI_API_KEY=%s\n", i, keys[i%len(keys)])
		if err := os.WriteFile(filepath.Join(sub, fmt.Sprintf("f%05d.env", i)), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// TestUnreadEventsNeverStallAScan: on a 10,000-file tree, a caller that never calls
// Events, or calls it and never receives, still gets the Report from Wait; so does a
// tiny Timeout, with a timeout warning and a nil error.
func TestUnreadEventsNeverStallAScan(t *testing.T) {
	if testing.Short() {
		t.Skip("10,000-file fixture")
	}
	const files = 10000
	dir := largeTree(t, files)
	opts := tokenhound.Options{
		Sources:         []tokenhound.Source{tokenhound.Path(dir)},
		Verify:          tokenhound.VerifyOptions{Disabled: true},
		IncludeTestKeys: true,
		Deterministic:   true,
	}
	const deadline = 60 * time.Second

	t.Run("events never called", func(t *testing.T) {
		results, err := tokenhound.Scan(context.Background(), opts)
		if err != nil {
			t.Fatal(err)
		}
		rep := waitWithin(t, results, deadline)
		if len(rep.Findings) != 10 || rep.Meta.FilesScanned != files {
			t.Errorf("findings = %d files = %d", len(rep.Findings), rep.Meta.FilesScanned)
		}
	})
	t.Run("events called never received", func(t *testing.T) {
		results, err := tokenhound.Scan(context.Background(), opts)
		if err != nil {
			t.Fatal(err)
		}
		_ = results.Events()
		rep := waitWithin(t, results, deadline)
		if len(rep.Findings) != 10 {
			t.Errorf("findings = %d", len(rep.Findings))
		}
		// The queued events are still delivered after the barrier, then the channel
		// closes.
		n := 0
		for range results.Events() {
			n++
		}
		if n != files {
			t.Errorf("events = %d, want %d", n, files)
		}
	})
	t.Run("tiny timeout", func(t *testing.T) {
		o := opts
		o.Timeout = time.Millisecond
		results, err := tokenhound.Scan(context.Background(), o)
		if err != nil {
			t.Fatal(err)
		}
		rep := waitWithin(t, results, deadline)
		if !slices.ContainsFunc(rep.Warnings, func(w tokenhound.Warning) bool { return w.Code == tokenhound.CodeTimeout }) {
			t.Errorf("warnings = %+v, want timeout", rep.Warnings)
		}
	})
}

// liveScan scans dir with verification answered live by a loopback api.openai.com
// through a strict proxy. It returns the events read while the scan ran.
func liveScan(t *testing.T, dir string, mod func(*tokenhound.Options)) (*tokenhound.Results, []tokenhound.Event, *netxtest.Proxy) {
	t.Helper()
	needsRealTransport(t)
	ca := netxtest.NewCA(t)
	srv := netxtest.NewTLSServer(t, ca, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("openai-organization", "org-lib")
	}), "api.openai.com")
	proxy := netxtest.NewStrictProxy(t, map[string]string{"api.openai.com:443": srv.Listener.Addr().String()}, "")
	opts := tokenhound.Options{
		Sources:         []tokenhound.Source{tokenhound.Path(dir)},
		IncludeTestKeys: true, Deterministic: true,
		Network: tokenhound.NetworkOptions{HTTPSProxy: proxy.URL("", ""), CABundle: ca.PEM()},
	}
	if mod != nil {
		mod(&opts)
	}
	results, err := tokenhound.Scan(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	var events []tokenhound.Event
	for e := range results.Events() {
		events = append(events, e)
	}
	return results, events, proxy
}

// TestEventsAreProgressOnly: only the three progress kinds are sent, each event's
// redacted key is the final Report's, and Findings yields the Report in order.
func TestEventsAreProgressOnly(t *testing.T) {
	dir := t.TempDir()
	key := gitKey(t, "openai", 51)
	for _, name := range []string{"a.env", "b.env"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("OPENAI_API_KEY="+key+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	results, events, _ := liveScan(t, dir, nil)
	rep := results.Wait()
	if len(rep.Findings) != 1 || rep.Findings[0].Status != tokenhound.StatusLive {
		t.Fatalf("findings = %+v", rep.Findings)
	}
	byID := map[string]tokenhound.Finding{}
	for _, f := range rep.Findings {
		byID[f.ID] = f
	}
	allowed := []tokenhound.EventKind{tokenhound.EventFindingDetected, tokenhound.EventLocationAdded, tokenhound.EventStatusUpdated}
	seen := map[tokenhound.EventKind]int{}
	for _, e := range events {
		if !slices.Contains(allowed, e.Kind) {
			t.Errorf("event kind %q", e.Kind)
		}
		seen[e.Kind]++
		f, ok := byID[e.ID]
		if !ok {
			t.Errorf("event %s for id %s not in the Report", e.Kind, e.ID)
			continue
		}
		if e.Redacted != f.Redacted || e.Provider != f.Provider {
			t.Errorf("event %+v disagrees with finding %s %s", e, f.Provider, f.Redacted)
		}
		if strings.Contains(fmt.Sprintf("%+v", e), key) {
			t.Error("event holds the key")
		}
	}
	for _, k := range allowed {
		if seen[k] == 0 {
			t.Errorf("no %s event (seen %v)", k, seen)
		}
	}
	var got []string
	for f := range results.Findings {
		got = append(got, f.ID)
	}
	var want []string
	for _, f := range rep.Findings {
		want = append(want, f.ID)
	}
	if !slices.Equal(got, want) {
		t.Errorf("Findings = %v, Report = %v", got, want)
	}
	// Breaking out of the range stops the iteration.
	n := 0
	for range results.Findings {
		n++
		break
	}
	if n != 1 {
		t.Errorf("break yielded %d", n)
	}
}

// TestProxyEnvIgnoredWithoutFromEnv: with HTTPS_PROXY set and FromEnv false, the
// environment proxy is never contacted; verification goes through Options.Network.
func TestProxyEnvIgnoredWithoutFromEnv(t *testing.T) {
	needsRealTransport(t)
	envProxy := netxtest.NewProxy(t, map[string]string{}, "")
	for _, name := range []string{"HTTPS_PROXY", "https_proxy", "ALL_PROXY", "all_proxy"} {
		t.Setenv(name, envProxy.URL("", ""))
	}
	t.Setenv("NO_PROXY", "")
	t.Setenv("no_proxy", "")
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte("OPENAI_API_KEY="+gitKey(t, "openai", 61)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	results, _, proxy := liveScan(t, dir, nil)
	rep := results.Wait()
	if len(rep.Findings) != 1 || rep.Findings[0].Status != tokenhound.StatusLive {
		t.Errorf("findings = %+v", rep.Findings)
	}
	if c := envProxy.Connects(); len(c) != 0 {
		t.Errorf("environment proxy contacted: %v", c)
	}
	if c := proxy.Connects(); len(c) == 0 {
		t.Error("Options.Network proxy not used")
	}
}

// TestSinceIsHistoryWithSince: Since(repo, ref) gives the same Report as
// History(repo, HistoryOptions{Since: ref}), and a bad ref is ErrInvalidRef.
func TestSinceIsHistoryWithSince(t *testing.T) {
	r := gitxtest.New(t)
	r.Write("old.env", "K="+gitKey(t, "openai", 71)+"\n")
	base := r.Commit("old", "A", gitDay0)
	r.Write("new.env", "K="+gitKey(t, "anthropic", 72)+"\n")
	r.Commit("new", "B", gitDay0.Add(time.Hour))

	since := tokenhound.Since(r.Dir, base)
	history := tokenhound.History(r.Dir, tokenhound.HistoryOptions{Since: base})
	if since != history || since.String() != history.String() {
		t.Errorf("Since %v != History %v", since, history)
	}
	a := scanGit(t, tokenhound.Options{Sources: []tokenhound.Source{since}})
	b := scanGit(t, tokenhound.Options{Sources: []tokenhound.Source{history}})
	if len(a.Findings) != 1 {
		t.Errorf("findings = %d, want 1", len(a.Findings))
	}
	assertSameJSON(t, a, b)

	_, err := tokenhound.Scan(context.Background(), tokenhound.Options{Sources: []tokenhound.Source{tokenhound.Since(r.Dir, "nonexistent")}})
	if !errors.Is(err, tokenhound.ErrInvalidRef) {
		t.Errorf("bad ref: %v", err)
	}
}

// TestAgentSurfacesIsMachineSurfaces: AgentSurfaces is the same Source as
// MachineSurfaces and gives the same Report.
func TestAgentSurfacesIsMachineSurfaces(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	// On Windows surfaces also resolve %APPDATA% and %LOCALAPPDATA%: keep them in the
	// fixture so no real profile file is read.
	t.Setenv("APPDATA", filepath.Join(home, "AppData", "Roaming"))
	t.Setenv("LOCALAPPDATA", filepath.Join(home, "AppData", "Local"))
	if err := os.WriteFile(filepath.Join(home, ".zsh_history"), []byte("export OPENAI_API_KEY="+gitKey(t, "openai", 81)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if tokenhound.AgentSurfaces() != tokenhound.MachineSurfaces() {
		t.Error("AgentSurfaces differs from MachineSurfaces")
	}
	scan := func(s tokenhound.Source) *tokenhound.Report {
		res, err := tokenhound.Scan(context.Background(), tokenhound.Options{
			Sources: []tokenhound.Source{s}, Verify: tokenhound.VerifyOptions{Disabled: true},
			IncludeTestKeys: true, Deterministic: true,
		})
		if err != nil {
			t.Fatal(err)
		}
		return res.Wait()
	}
	a, b := scan(tokenhound.AgentSurfaces()), scan(tokenhound.MachineSurfaces())
	if len(a.Findings) != 1 || a.Findings[0].Locations[0].Kind != tokenhound.LocationSurface {
		t.Errorf("findings = %+v", a.Findings)
	}
	assertSameJSON(t, a, b)
}

func assertSameJSON(t *testing.T, a, b *tokenhound.Report) {
	t.Helper()
	ja, err := json.Marshal(a)
	if err != nil {
		t.Fatal(err)
	}
	jb, err := json.Marshal(b)
	if err != nil {
		t.Fatal(err)
	}
	if string(ja) != string(jb) {
		t.Errorf("reports differ:\n%s\n%s", ja, jb)
	}
}
