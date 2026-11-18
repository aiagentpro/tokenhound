//go:build !benchmark

// The examples verify against a loopback TLS server; a benchmark build (-tags
// benchmark) has no real verify transport, so they run in default builds only.

package tokenhound_test

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aiagentpro/tokenhound/internal/netx/netxtest"
	"github.com/aiagentpro/tokenhound/internal/registry"
	"github.com/aiagentpro/tokenhound/pkg/tokenhound"
	"github.com/aiagentpro/tokenhound/tools/testkeys/keygen"
)

// The examples run against a generated fixture: a temporary home directory holding a
// shell history with one generated OpenAI test key and a temporary working directory
// holding a .env with another. Verification is answered by a loopback TLS server
// posing as api.openai.com, reached through a strict loopback proxy, so no example
// ever touches the real network. TestMain builds it and restores the environment and
// the working directory afterwards.

// exampleNetwork routes verification to the loopback server (set by TestMain).
var exampleNetwork tokenhound.NetworkOptions

func TestMain(m *testing.M) {
	os.Exit(runMain(m))
}

func runMain(m *testing.M) (code int) {
	tb := &mainTB{}
	defer tb.cleanup()
	defer func() {
		if r := recover(); r != nil {
			if _, ok := r.(mainTBFailure); !ok {
				panic(r)
			}
			_, _ = fmt.Fprintln(os.Stderr, "example fixture:", tb.msg)
			code = 2
		}
	}()
	if err := setupExampleFixture(tb); err != nil {
		_, _ = fmt.Fprintln(os.Stderr, "example fixture:", err)
		return 2
	}
	return m.Run()
}

// setupExampleFixture writes the fixture tree, points HOME (and USERPROFILE) at the
// fixture home, changes into the fixture working directory and starts the loopback
// verification server. tb.cleanup undoes all of it.
func setupExampleFixture(tb *mainTB) error {
	reg, _, err := registry.Default()
	if err != nil {
		return err
	}
	homeKey, err := keygen.Key(reg, "openai", 31)
	if err != nil {
		return err
	}
	projectKey, err := keygen.Key(reg, "openai", 32)
	if err != nil {
		return err
	}
	root, err := os.MkdirTemp("", "tokenhound-example-*")
	if err != nil {
		return err
	}
	tb.Cleanup(func() { _ = os.RemoveAll(root) })
	home, project := filepath.Join(root, "home"), filepath.Join(root, "project")
	for _, d := range []string{home, project} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return err
		}
	}
	if err := os.WriteFile(filepath.Join(home, ".zsh_history"), []byte("export OPENAI_API_KEY="+homeKey+"\n"), 0o600); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(project, ".env"), []byte("OPENAI_API_KEY="+projectKey+"\n"), 0o600); err != nil {
		return err
	}
	// On Windows surfaces also resolve %APPDATA% and %LOCALAPPDATA%: keep them in the
	// fixture home so no real profile file is read.
	fixtureEnv := map[string]string{
		"HOME":         home,
		"USERPROFILE":  home,
		"APPDATA":      filepath.Join(home, "AppData", "Roaming"),
		"LOCALAPPDATA": filepath.Join(home, "AppData", "Local"),
	}
	for _, name := range []string{"HOME", "USERPROFILE", "APPDATA", "LOCALAPPDATA"} {
		old, had := os.LookupEnv(name)
		tb.Cleanup(func() {
			if had {
				_ = os.Setenv(name, old)
			} else {
				_ = os.Unsetenv(name)
			}
		})
		if err := os.Setenv(name, fixtureEnv[name]); err != nil {
			return err
		}
	}
	wd, err := os.Getwd()
	if err != nil {
		return err
	}
	tb.Cleanup(func() { _ = os.Chdir(wd) })
	if err := os.Chdir(project); err != nil {
		return err
	}

	ca := netxtest.NewCA(tb)
	srv := netxtest.NewTLSServer(tb, ca, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("openai-organization", "org-example")
	}), "api.openai.com")
	proxy := netxtest.NewStrictProxy(tb, map[string]string{"api.openai.com:443": srv.Listener.Addr().String()}, "")
	exampleNetwork = tokenhound.NetworkOptions{HTTPSProxy: proxy.URL("", ""), CABundle: ca.PEM()}
	return nil
}

// mainTB is the testing.TB the netxtest helpers need, for use in TestMain where no
// *testing.T exists. A failure panics with mainTBFailure; cleanups run in reverse.
type mainTB struct {
	testing.TB
	cleanups []func()
	msg      string
}

type mainTBFailure struct{}

func (tb *mainTB) Helper()                      {}
func (tb *mainTB) Cleanup(f func())             { tb.cleanups = append(tb.cleanups, f) }
func (tb *mainTB) Fatal(args ...any)            { tb.msg = fmt.Sprint(args...); panic(mainTBFailure{}) }
func (tb *mainTB) Errorf(f string, args ...any) { tb.Fatalf(f, args...) }
func (tb *mainTB) Fatalf(f string, args ...any) {
	tb.msg = fmt.Sprintf(f, args...)
	panic(mainTBFailure{})
}

func (tb *mainTB) cleanup() {
	for i := len(tb.cleanups) - 1; i >= 0; i-- {
		tb.cleanups[i]()
	}
}

// Example_scan scans this machine's agent surfaces and the working directory, verifies
// every key found and prints the first fix step of each finding.
func Example_scan() {
	results, err := tokenhound.Scan(context.Background(), tokenhound.Options{
		Sources: []tokenhound.Source{tokenhound.AgentSurfaces(), tokenhound.Path(".")},
		// The fixture holds generated test keys, which are suppressed by default.
		IncludeTestKeys: true,
		// Verification goes to a loopback server here; omit Network in real use.
		Network: exampleNetwork,
		// Byte-identical Reports for the same input.
		Deterministic: true,
	})
	if err != nil {
		fmt.Println(err)
		return
	}
	for f := range results.Findings {
		plan := tokenhound.FixPlan(f)
		fmt.Println(f.Provider, f.Status, *f.DollarsAtRiskPerDay, plan.Steps[0].Title)
	}
	// Output:
	// openai live 28800 Revoke the key
	// openai live 28800 Revoke the key
}

// ExampleResults_Events prints progress while a scan runs, then the final count. Events
// are progress, never final, and carry only the redacted key.
func ExampleResults_Events() {
	results, err := tokenhound.Scan(context.Background(), tokenhound.Options{
		Sources:         []tokenhound.Source{tokenhound.Path(".")},
		IncludeTestKeys: true,
		Verify:          tokenhound.VerifyOptions{Disabled: true},
		Deterministic:   true,
	})
	if err != nil {
		fmt.Println(err)
		return
	}
	for e := range results.Events() {
		fmt.Println(e.Kind, e.Provider, e.Redacted)
	}
	fmt.Println(len(results.Wait().Findings), "finding")
	// Output:
	// finding-detected openai sk-pro...TEST (56)
	// 1 finding
}

// ExampleResults_Wait reads the final Report of a scan of a stream, with verification
// off.
func ExampleResults_Wait() {
	reg, _, err := registry.Default()
	if err != nil {
		fmt.Println(err)
		return
	}
	key, err := keygen.Key(reg, "anthropic", 7)
	if err != nil {
		fmt.Println(err)
		return
	}
	results, err := tokenhound.Scan(context.Background(), tokenhound.Options{
		Sources:         []tokenhound.Source{tokenhound.Reader("prompt.txt", strings.NewReader("ANTHROPIC_API_KEY="+key))},
		IncludeTestKeys: true,
		Verify:          tokenhound.VerifyOptions{Disabled: true},
		Deterministic:   true,
	})
	if err != nil {
		fmt.Println(err)
		return
	}
	report := results.Wait()
	for _, f := range report.Findings {
		fmt.Println(f.Provider, f.Status, f.StatusReason, f.Redacted, f.Locations[0].Path)
	}
	fmt.Println(report.Meta.Verification)
	// Output:
	// anthropic not-verified verification_off sk-ant...BTAA (108) prompt.txt
	// off
}

// ExampleFixPlan prints the fix plan of a finding built by hand. FixPlan uses the
// embedded registry and makes no network call.
func ExampleFixPlan() {
	f := tokenhound.Finding{
		ID:       "th_0123456789abcdef",
		Provider: "openai",
		Detector: "openai-project-key",
		Redacted: "sk-pro...a1b2 (51)",
		Status:   tokenhound.StatusLive,
		Locations: []tokenhound.Location{{
			Target: tokenhound.Target{Kind: tokenhound.TargetRepo, ID: "example"},
			Kind:   tokenhound.LocationFile, Path: ".env", Line: 1,
		}},
	}
	for _, step := range tokenhound.FixPlan(f).Steps {
		fmt.Println(step.N, step.Kind, step.Title)
	}
	// Output:
	// 1 revoke Revoke the key
	// 2 replace Replace the key everywhere it is used
	// 3 check_usage Check usage for abuse
	// 4 scopekeeper Replace the raw key with a ScopeKeeper credential
}
