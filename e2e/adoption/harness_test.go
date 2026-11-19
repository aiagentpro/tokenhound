//go:build e2e

// Package adoption_test is the v1.0 adoption suite (Story 4.19, NFR11): one
// end-to-end test per adoption-blocker promise of the PRD that v1.0 ships, each
// driving the tokenhound binary built from this checkout (or the public library API)
// on fixtures generated at test time (AD-16). docs/release/v1-checklist.md links every
// row to its test here, and tools/checklistcheck fails if a cited test is missing.
//
// Two binaries are built once per run: the release build, and a benchmark build
// (-tags benchmark) whose verify requests are answered in process from a ground truth
// file, so a test that needs a live key gets one without any network. Tests of the
// network itself (verification hosts, rate limits, zero egress) use the release build
// behind an egress recorder: a strict CONNECT proxy on loopback that records every
// host the binary asks for and tunnels only to a local TLS server standing in for the
// registry's verify hosts.
//
// Run with `make e2e-adoption` (go test -tags e2e ./e2e/adoption/). The build tag keeps
// the suite out of `go test ./...`.
package adoption_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aiagentpro/tokenhound/internal/gitx/gitxtest"
	"github.com/aiagentpro/tokenhound/internal/registry"
	"github.com/aiagentpro/tokenhound/tools/testkeys/keygen"
	"github.com/aiagentpro/tokenhound/tools/testkeys/leakcheck"
)

// day0 is the fixed author date of fixture commits.
var day0 = time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)

var (
	// releaseBin is the default (release) build of cmd/tokenhound.
	releaseBin string
	// benchBin is the benchmark build: verify answers come from TOKENHOUND_BENCH_TRUTH.
	benchBin string
	// repoRoot is the repository root.
	repoRoot string
)

func TestMain(m *testing.M) {
	if msg := setup(); msg != "" {
		fmt.Fprintln(os.Stderr, "adoption suite: "+msg)
		os.Exit(1)
	}
	code := m.Run()
	_ = os.RemoveAll(filepath.Dir(releaseBin))
	os.Exit(code)
}

// setup builds both binaries. The suite never skips for a missing toolchain: a run
// without go or git cannot prove anything, so it fails.
func setup() string {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		return "cannot resolve the repository root"
	}
	repoRoot = root
	for _, tool := range []string{"go", "git"} {
		if _, err := exec.LookPath(tool); err != nil {
			return tool + " is not on PATH"
		}
	}
	dir, err := os.MkdirTemp("", "tokenhound-adoption")
	if err != nil {
		return "cannot create a temporary directory"
	}
	exe := ""
	if runtime.GOOS == "windows" {
		exe = ".exe"
	}
	releaseBin = filepath.Join(dir, "release", "tokenhound"+exe)
	benchBin = filepath.Join(dir, "bench", "tokenhound"+exe)
	for _, b := range []struct{ out, tags string }{{releaseBin, ""}, {benchBin, "benchmark"}} {
		args := []string{"build", "-trimpath", "-o", b.out}
		if b.tags != "" {
			args = append(args, "-tags", b.tags)
		}
		cmd := exec.Command("go", append(args, "./cmd/tokenhound")...)
		cmd.Dir = root
		if out, err := cmd.CombinedOutput(); err != nil {
			return "go build " + b.tags + " failed:\n" + string(out)
		}
	}
	return ""
}

// env is one test's isolated world: an empty home directory, an environment with no
// user, CI or proxy settings, the keys it generated and every output it captured
// (each checked for key material when the test ends).
type env struct {
	t       *testing.T
	blocker string
	promise string
	home    string
	vars    []string
	keys    []string
	outputs map[string][]byte
	order   []string
}

// row starts the test of one adoption-blocker row. A failing test names the row and
// the promise it broke, so the CI log reads as the checklist does.
func row(t *testing.T, blocker, promise string) *env {
	t.Helper()
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("ADOPTION ROW FAILED: %q: %s", blocker, promise)
		}
	})
	home := t.TempDir()
	e := &env{t: t, blocker: blocker, promise: promise, home: home, vars: cleanEnv(home), outputs: map[string][]byte{}}
	t.Cleanup(e.leakCheck)
	return e
}

// cleanEnv is the process environment without anything that changes what tokenhound
// or git does (home and config directories, TOKENHOUND_*, proxies, CI and GitHub
// Actions variables, git settings), with home as every home directory.
func cleanEnv(home string) []string {
	var out []string
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		u := strings.ToUpper(name)
		switch {
		case slices.Contains([]string{"HOME", "USERPROFILE", "XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_STATE_HOME", "XDG_CACHE_HOME",
			"APPDATA", "LOCALAPPDATA", "HTTPS_PROXY", "HTTP_PROXY", "ALL_PROXY", "NO_PROXY", "CI", "NO_COLOR", "COLUMNS", "TERM"}, u),
			strings.HasPrefix(u, "TOKENHOUND_"), strings.HasPrefix(u, "GITHUB_"), strings.HasPrefix(u, "RUNNER_"),
			strings.HasPrefix(u, "GIT_"), strings.HasPrefix(u, "PRE_COMMIT"):
			continue
		}
		out = append(out, kv)
	}
	return append(out,
		"HOME="+home, "USERPROFILE="+home,
		"XDG_CONFIG_HOME="+filepath.Join(home, ".config"),
		"APPDATA="+filepath.Join(home, "AppData", "Roaming"),
		"LOCALAPPDATA="+filepath.Join(home, "AppData", "Local"),
		"GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1", "GIT_TERMINAL_PROMPT=0",
		"TERM=dumb")
}

// with returns the test's environment plus extra NAME=value pairs (later wins).
func (e *env) with(extra ...string) []string {
	out := make([]string, 0, len(e.vars)+len(extra))
	names := map[string]bool{}
	for _, kv := range extra {
		n, _, _ := strings.Cut(kv, "=")
		names[strings.ToUpper(n)] = true
	}
	for _, kv := range e.vars {
		n, _, _ := strings.Cut(kv, "=")
		if !names[strings.ToUpper(n)] {
			out = append(out, kv)
		}
	}
	return append(out, extra...)
}

// key returns a generated test key of detector or provider id (AD-16), remembered for
// the leak check.
func (e *env) key(id string, seed uint64) string {
	e.t.Helper()
	reg, _, err := registry.Default()
	if err != nil {
		e.t.Fatal(err)
	}
	k, err := keygen.Key(reg, id, seed)
	if err != nil {
		e.t.Fatalf("keygen %s: %v", id, err)
	}
	e.keys = append(e.keys, k)
	return k
}

// repo is a fresh git repository with one clean commit on main.
func (e *env) repo() *gitxtest.Repo {
	e.t.Helper()
	r := gitxtest.New(e.t)
	r.Write("README.md", "fixture\n")
	r.Commit("init", "Test Author", day0)
	return r
}

// record keeps an output for the leak check.
func (e *env) record(label string, data []byte) {
	if _, ok := e.outputs[label]; !ok {
		e.order = append(e.order, label)
	}
	e.outputs[label] = data
}

// recordFile keeps a written file for the leak check and returns its content.
func (e *env) recordFile(label, path string) []byte {
	e.t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		e.t.Fatalf("%s: %s was not written", label, filepath.Base(path))
	}
	e.record(label, data)
	return data
}

// exec runs bin with args in dir with environment vars and stdin, and records both
// output streams under label.
func (e *env) exec(label, dir string, vars []string, stdin, bin string, args ...string) gitxtest.Result {
	e.t.Helper()
	r := gitxtest.Exec(e.t, dir, vars, stdin, bin, args...)
	e.record(label+" stdout", []byte(r.Stdout))
	e.record(label+" stderr", []byte(r.Stderr))
	return r
}

// release runs the release build in dir with the test's environment plus extra.
func (e *env) release(label, dir string, extra []string, args ...string) gitxtest.Result {
	e.t.Helper()
	return e.exec(label, dir, e.with(extra...), "", releaseBin, args...)
}

// bench runs the benchmark build in dir with ground truth file truth.
func (e *env) bench(label, dir, truth string, extra []string, args ...string) gitxtest.Result {
	e.t.Helper()
	return e.exec(label, dir, e.with(append([]string{"TOKENHOUND_BENCH_TRUTH=" + truth}, extra...)...), "", benchBin, args...)
}

// benchBanner is the first stderr line of every benchmark build command.
const benchBanner = "Benchmark build: verification answers come from ground truth.\n"

// stripBanner drops the benchmark build banner from a stderr capture.
func stripBanner(stderr string) string { return strings.TrimPrefix(stderr, benchBanner) }

// leakCheck fails the test if any captured output holds more of a generated key than
// its redacted form (AD-3), raw or JSON-, URL- or base64-encoded.
func (e *env) leakCheck() {
	keys := leakcheck.Keys(e.keys...)
	for _, label := range e.order {
		for _, h := range leakcheck.CheckOutput("adoption", label, e.outputs[label], keys) {
			e.t.Errorf("%s", h)
		}
	}
}

// truthEntry is one credential of a ground truth file.
type truthEntry struct {
	key, provider, status string
	tier                  string
}

// truth writes a ground truth file (docs/schema/bench-truth.v1.json) answering for
// entries and returns its path. It holds sha256 digests, never a key.
func (e *env) truth(entries ...truthEntry) string {
	e.t.Helper()
	type evidence struct {
		Tier string `json:"tier,omitempty"`
		Org  string `json:"org,omitempty"`
	}
	type cred struct {
		SHA      string    `json:"credential_sha256"`
		Provider string    `json:"provider"`
		Status   string    `json:"status"`
		Evidence *evidence `json:"evidence,omitempty"`
	}
	doc := struct {
		SchemaVersion int    `json:"schema_version"`
		Credentials   []cred `json:"credentials"`
	}{SchemaVersion: 1, Credentials: []cred{}}
	for _, en := range entries {
		sum := sha256.Sum256([]byte(en.key))
		c := cred{SHA: hex.EncodeToString(sum[:]), Provider: en.provider, Status: en.status}
		if en.status == "live" {
			c.Evidence = &evidence{Tier: en.tier, Org: "org-e2e"}
		}
		doc.Credentials = append(doc.Credentials, c)
	}
	data, err := json.Marshal(doc)
	if err != nil {
		e.t.Fatal(err)
	}
	p := filepath.Join(e.t.TempDir(), "truth.json")
	if err := os.WriteFile(p, data, 0o600); err != nil {
		e.t.Fatal(err)
	}
	return p
}

// Report is the part of a JSON Report (docs/schema/report.v1.json) the suite reads.
type Report struct {
	Meta struct {
		Verification string `json:"verification"`
	} `json:"meta"`
	Grade     string `json:"grade"`
	Providers map[string]struct {
		VerifyHost string `json:"verify_host"`
	} `json:"providers"`
	Findings []struct {
		ID            string  `json:"id"`
		Provider      string  `json:"provider"`
		Detector      string  `json:"detector"`
		Confidence    string  `json:"confidence"`
		Redacted      string  `json:"redacted"`
		Status        string  `json:"status"`
		StatusReason  string  `json:"status_reason"`
		Verified      bool    `json:"verified"`
		Suppressed    bool    `json:"suppressed"`
		NewVsBaseline *bool   `json:"new_vs_baseline"`
		Dollars       float64 `json:"dollars_at_risk_per_day"`
		FirstSeen     *struct {
			Commit string `json:"commit"`
			Author string `json:"author"`
			Date   string `json:"date"`
		} `json:"first_seen"`
		Locations []struct {
			Kind    string `json:"kind"`
			Path    string `json:"path"`
			Line    int    `json:"line"`
			Cell    int    `json:"cell"`
			Surface string `json:"surface_id"`
			Commit  string `json:"commit"`
			Author  string `json:"author"`
			Date    string `json:"date"`
			Target  struct {
				Kind string `json:"kind"`
			} `json:"target"`
		} `json:"locations"`
		FixPlan *struct {
			Steps []struct {
				Kind    string `json:"kind"`
				Title   string `json:"title"`
				URL     string `json:"url"`
				Command string `json:"command"`
			} `json:"steps"`
		} `json:"fix_plan"`
	} `json:"findings"`
}

// report parses a JSON Report or fails the test.
func (e *env) report(label string, data []byte) *Report {
	e.t.Helper()
	var r Report
	if err := json.Unmarshal(data, &r); err != nil {
		e.t.Fatalf("%s: not a JSON Report: %v\n%s", label, err, data)
	}
	return &r
}

// finding returns the unsuppressed finding whose redacted form is key's, or fails.
func (e *env) finding(r *Report, key string) int {
	e.t.Helper()
	red := leakcheck.Redacted(key)
	for i, f := range r.Findings {
		if f.Redacted == red {
			return i
		}
	}
	e.t.Fatalf("no finding %s in the Report", red)
	return -1
}

// write writes a file under dir, creating its directories.
func write(t *testing.T, dir, rel, content string) string {
	t.Helper()
	p := filepath.Join(dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// lookTool returns the path of a tool a row needs (sh, bash, jq). The suite never
// skips for a missing toolchain: a row that cannot run is not proven, so it fails,
// naming the tool and the row. Git for Windows and the GitHub runners ship all three.
func (e *env) lookTool(name string) string {
	e.t.Helper()
	p, err := exec.LookPath(name)
	if err != nil {
		e.t.Fatalf("%s is not on PATH, so adoption row %q (%s) cannot be proven; install it", name, e.blocker, e.promise)
	}
	return p
}

// shimDir holds an executable named tokenhound that runs bin with the hidden
// --include-test-keys on scan, so a hook framework that runs `tokenhound scan ...`
// keeps the generated keys unsuppressed. POSIX shells only (the shim is a script).
func shimDir(t *testing.T, bin, truth string) string {
	t.Helper()
	dir := t.TempDir()
	bin = filepath.ToSlash(bin)
	prefix := ""
	if truth != "" {
		prefix = "TOKENHOUND_BENCH_TRUTH='" + filepath.ToSlash(truth) + "' "
	}
	script := "#!/bin/sh\nif [ \"$1\" = scan ]; then " + prefix + "exec '" + bin + "' \"$@\" --include-test-keys; fi\n" +
		prefix + "exec '" + bin + "' \"$@\"\n"
	if err := os.WriteFile(filepath.Join(dir, "tokenhound"), []byte(script), 0o755); err != nil { //nolint:gosec // an executable test shim
		t.Fatal(err)
	}
	return dir
}

// pathWith returns PATH=dir:<the test's PATH>.
func (e *env) pathWith(dir string) string {
	for _, kv := range e.vars {
		if n, v, _ := strings.Cut(kv, "="); strings.EqualFold(n, "PATH") {
			return n + "=" + dir + string(os.PathListSeparator) + v
		}
	}
	return "PATH=" + dir
}

// gitCommit runs `git commit` in dir through the hooks with a pinned identity.
func (e *env) gitCommit(label, dir string, extra []string, args ...string) gitxtest.Result {
	e.t.Helper()
	date := day0.Format(time.RFC3339)
	vars := e.with(append([]string{
		"GIT_AUTHOR_NAME=Test Author", "GIT_AUTHOR_EMAIL=author@example.invalid", "GIT_AUTHOR_DATE=" + date,
		"GIT_COMMITTER_NAME=Test Author", "GIT_COMMITTER_EMAIL=author@example.invalid", "GIT_COMMITTER_DATE=" + date,
	}, extra...)...)
	return e.exec(label, dir, vars, "", "git", append([]string{"commit", "-q"}, args...)...)
}

// once caches the verify hosts of the registry, read from the binary itself.
var (
	hostsOnce sync.Once
	hosts     []string
	hostsErr  string
)

// verifyHosts returns every concrete verify host the release binary declares
// (`tokenhound providers --format json`), sorted. Templated hosts are left out.
func verifyHosts(t *testing.T) []string {
	t.Helper()
	hostsOnce.Do(func() {
		r := gitxtest.Exec(t, t.TempDir(), cleanEnv(t.TempDir()), "", releaseBin, "providers", "--format", "json")
		if r.Code != 0 {
			hostsErr = "providers --format json exited " + fmt.Sprint(r.Code)
			return
		}
		var doc struct {
			Providers []struct {
				ID         string `json:"id"`
				VerifyHost string `json:"verify_host"`
			} `json:"providers"`
		}
		if err := json.Unmarshal([]byte(r.Stdout), &doc); err != nil {
			hostsErr = "providers --format json is not JSON"
			return
		}
		for _, p := range doc.Providers {
			if h := p.VerifyHost; h != "" && !strings.ContainsAny(h, "<>") && !slices.Contains(hosts, h) {
				hosts = append(hosts, h)
			}
		}
		slices.Sort(hosts)
	})
	if hostsErr != "" {
		t.Fatal(hostsErr)
	}
	if len(hosts) == 0 {
		t.Fatal("the binary declares no verify host")
	}
	return hosts
}
