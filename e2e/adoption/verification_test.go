//go:build e2e

package adoption_test

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/aiagentpro/tokenhound/internal/netx"
	"github.com/aiagentpro/tokenhound/pkg/tokenhound"
	"github.com/aiagentpro/tokenhound/tools/testkeys/keygen"
	"github.com/aiagentpro/tokenhound/tools/testkeys/leakcheck"
)

const blockerVerification = "Verification is scary"

// generationPaths are path fragments of provider endpoints that generate, spend or
// change something; a verify call must never reach one.
var generationPaths = []string{"completions", "/chat", "/messages", "/responses", "/embeddings", "/images", "/audio", "/generate", "/predict", "/keys/"}

// TestVerificationOnlyRegistryHosts: verification calls go only to the verify host the
// registry declares for each found key's provider, with read-only requests and no
// body; a provider with no verify block is never called.
func TestVerificationOnlyRegistryHosts(t *testing.T) {
	e := row(t, blockerVerification, "only registry-declared read-only verify hosts are contacted")
	keys := map[string]string{
		"openai":    e.key("openai", 121),
		"anthropic": e.key("anthropic", 122),
		"mistral":   e.key("mistral", 123),
		"groq":      e.key("groq", 124),
		"together":  e.key("together", 125), // detected only: no verify block in v1.0
	}
	r := e.repo()
	for p, k := range keys {
		r.Write("config/"+p+".env", strings.ToUpper(p)+"_API_KEY="+k+"\n")
	}
	rec := newRecorder(t, liveOpenAIOnly)

	res := e.release("scan", r.Dir, rec.vars(), "scan", ".", "--include-test-keys", "--format", "json")
	if res.Code != 1 {
		t.Fatalf("exit %d, want 1 (the OpenAI key is live)\n%s", res.Code, res.Stderr)
	}
	rep := e.report("scan", []byte(res.Stdout))
	var want []string
	for _, p := range []string{"openai", "anthropic", "mistral", "groq"} {
		h := rep.Providers[p].VerifyHost
		if h == "" {
			t.Fatalf("the Report declares no verify host for %s", p)
		}
		want = append(want, h)
	}
	slices.Sort(want)
	if rec.connects() == 0 {
		t.Fatal("the scan opened no connection through the recorder: the binary bypassed the proxy it was given")
	}
	if got := rec.hosts(); !slices.Equal(got, want) {
		t.Errorf("hosts contacted %v, want exactly the verify hosts of the found keys' providers %v", got, want)
	}
	registryHosts := verifyHosts(t)
	for _, h := range rec.hosts() {
		if !slices.Contains(registryHosts, h) {
			t.Errorf("contacted %s, which no registry verify block declares", h)
		}
	}
	for _, q := range rec.seen() {
		if q.Method != http.MethodGet && q.Method != http.MethodHead {
			t.Errorf("%s %s%s: verification must be GET or HEAD", q.Method, q.Host, q.Path)
		}
		if q.BodyBytes != 0 {
			t.Errorf("%s %s%s carried a %d byte body", q.Method, q.Host, q.Path, q.BodyBytes)
		}
		for _, g := range generationPaths {
			if strings.Contains(q.Path, g) {
				t.Errorf("%s %s%s looks like a generation or key management endpoint", q.Method, q.Host, q.Path)
			}
		}
	}
	for p, k := range keys {
		f := rep.Findings[e.finding(rep, k)]
		switch p {
		case "openai":
			if f.Status != "live" {
				t.Errorf("openai: status %q, want live", f.Status)
			}
		case "together":
			if f.Status != "not-verified" || f.StatusReason != "no_verify_spec" {
				t.Errorf("together: %s/%s, want not-verified/no_verify_spec (no call)", f.Status, f.StatusReason)
			}
		default:
			if f.Status != "dead" {
				t.Errorf("%s: status %q, want dead", p, f.Status)
			}
		}
	}
	// Negative control: the recorder logs and refuses a host no verify block declares,
	// so the host checks above would catch one.
	rec.probeDecoy(t)
}

// TestVerificationRateLimits: a provider answering 429 is retried at most three
// times, one call per key however many files hold it, and the key is reported as
// rate-limited, never guessed live or dead.
func TestVerificationRateLimits(t *testing.T) {
	e := row(t, blockerVerification, "verification is rate limited and backs off on 429")
	key := e.key("openai", 131)
	r := e.repo()
	for _, f := range []string{"a.env", "b/c.env", "d/e/f.env"} {
		r.Write(f, "OPENAI_API_KEY="+key+"\n")
	}
	rec := newRecorder(t, func(*http.Request) (int, http.Header) {
		return http.StatusTooManyRequests, http.Header{"Retry-After": {"0"}}
	})

	res := e.release("scan", r.Dir, rec.vars(), "scan", ".", "--include-test-keys", "--format", "json")
	if res.Code != 0 {
		t.Fatalf("exit %d, want 0 (a rate-limited key is not live)\n%s", res.Code, res.Stderr)
	}
	rep := e.report("scan", []byte(res.Stdout))
	f := rep.Findings[e.finding(rep, key)]
	if f.Status != "rate-limited" || f.StatusReason != "rate_limited" || f.Verified {
		t.Errorf("status %s/%s verified %v, want rate-limited/rate_limited, not verified", f.Status, f.StatusReason, f.Verified)
	}
	if n := len(rec.seen()); n != 4 {
		t.Errorf("%d requests for one key in three files, want 4 (one call, three retries)", n)
	}
	term := e.release("terminal", r.Dir, rec.vars(), "scan", ".", "--include-test-keys")
	if !strings.Contains(term.Stdout, "RATE-LTD") {
		t.Errorf("the terminal summary does not show RATE-LTD:\n%s", term.Stdout)
	}
}

// TestVerificationNoVerifyMakesZeroNetworkCalls: `--no-verify`, TOKENHOUND_VERIFY=false
// and the library's Verify.Disabled scan fully offline: the recorder sees no connection
// and the library process makes no dial.
func TestVerificationNoVerifyMakesZeroNetworkCalls(t *testing.T) {
	e := row(t, blockerVerification, "--no-verify makes zero network calls")
	key := e.key("openai", 141)
	r := e.repo()
	r.Write("app.env", "OPENAI_API_KEY="+key+"\n")
	r.Commit("add key", "Test Author", day0)
	rec := newRecorder(t, liveOpenAIOnly)

	id := ""
	for _, c := range []struct {
		label string
		extra []string
		args  []string
	}{
		{"--no-verify", nil, []string{"scan", ".", "--history", "--no-verify", "--include-test-keys", "--format", "json"}},
		{"TOKENHOUND_VERIFY=false", []string{"TOKENHOUND_VERIFY=false"}, []string{"scan", ".", "--include-test-keys", "--format", "json"}},
		{"report --no-verify", nil, []string{"report", ".", "--no-verify", "--include-test-keys", "--format", "sarif"}},
		{"fix --no-verify", nil, []string{"fix", "<id>", ".", "--no-verify", "--include-test-keys"}},
	} {
		if c.args[1] == "<id>" {
			c.args[1] = id
		}
		res := e.release(c.label, r.Dir, append(rec.vars(), c.extra...), c.args...)
		if res.Code == 2 {
			t.Fatalf("%s: exit 2\n%s", c.label, res.Stderr)
		}
		if c.args[0] == "scan" {
			rep := e.report(c.label, []byte(res.Stdout))
			f := rep.Findings[e.finding(rep, key)]
			if f.Status != "not-verified" || f.StatusReason != "verification_off" {
				t.Errorf("%s: %s/%s, want not-verified/verification_off", c.label, f.Status, f.StatusReason)
			}
			id = f.ID
		}
		if n := rec.connects(); n != 0 {
			t.Fatalf("%s: %d connections reached the egress recorder (%v), want 0", c.label, n, rec.hosts())
		}
	}

	// The public library API: the process itself makes no dial.
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte("OPENAI_API_KEY="+key+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	before := netx.Dials()
	scan, err := tokenhound.Scan(context.Background(), tokenhound.Options{
		Sources:         []tokenhound.Source{tokenhound.Path(dir)},
		IncludeTestKeys: true,
		Verify:          tokenhound.VerifyOptions{Disabled: true},
		Network:         tokenhound.NetworkOptions{HTTPSProxy: rec.proxy.URL("", ""), CABundle: mustRead(t, rec.caFile)},
	})
	if err != nil {
		t.Fatal(err)
	}
	lib := scan.Wait()
	if d := netx.Dials() - before; d != 0 {
		t.Errorf("library scan with Verify.Disabled made %d dials, want 0", d)
	}
	if len(lib.Findings) != 1 || lib.Findings[0].Status != tokenhound.StatusNotVerified {
		t.Errorf("library scan: %d findings, want the one key not verified", len(lib.Findings))
	}
	if n := rec.connects(); n != 0 {
		t.Errorf("library scan: %d connections reached the egress recorder", n)
	}
}

// TestVerificationNoFullKeyInAnyOutput: no output of any command, format, log level or
// written file holds more of a key than its redacted form (AD-3). Every output below
// is also checked raw and JSON-, URL- and base64-decoded by the suite's leak check.
func TestVerificationNoFullKeyInAnyOutput(t *testing.T) {
	e := row(t, blockerVerification, "no full key in any output")
	live := e.key("openai", 151)
	dead := e.key("anthropic", 152)
	old := e.key("groq", 153)
	truth := e.truth(truthEntry{key: live, provider: "openai", status: "live", tier: "tier-2"}, truthEntry{key: dead, provider: "anthropic", status: "dead"})
	r := e.repo()
	r.Write("history.env", "GROQ_API_KEY="+old+"\n")
	r.Commit("old key", "Test Author", day0)
	r.Remove("history.env")
	r.Commit("remove old key", "Test Author", day0)
	r.Write("app.env", "OPENAI_API_KEY="+live+"\nANTHROPIC_API_KEY="+dead+"\n")
	// The scanner decodes base64 values (docs/detection.md): the key is found there too.
	r.Write("encoded.json", `{"auth":"`+keygen.B64(live)+`"}`+"\n")
	write(t, e.home, ".claude.json", `{"env":{"OPENAI_API_KEY":"`+live+`"}}`)

	scan := []string{"--include-test-keys", "--history"}
	out := t.TempDir()
	steps := []struct {
		label string
		args  []string
	}{
		{"terminal debug text log", append([]string{"scan", ".", "-v", "--all"}, scan...)},
		{"terminal debug json log", append([]string{"scan", ".", "-v", "--log-format", "json", "--plain"}, scan...)},
		{"every format", append([]string{"scan", ".", "--format", "json,sarif,gha,badge,card,terminal", "-o", out}, scan...)},
		{"github actions", append([]string{"scan", ".", "--format", "gha"}, scan...)},
		{"report from json", []string{"report", "--from", filepath.Join(out, "tokenhound.json"), "--format", "terminal", "--all"}},
		{"agents", []string{"agents", "--include-test-keys", "--format", "json", "-v"}},
		{"bare command", []string{"--include-test-keys", "--quiet"}},
		{"baseline", []string{"baseline", ".", "--include-test-keys", "--format", "json"}},
	}
	for _, s := range steps {
		if res := e.bench(s.label, r.Dir, truth, nil, s.args...); res.Code == 2 {
			t.Fatalf("%s: exit 2\n%s", s.label, res.Stderr)
		}
	}
	entries, err := os.ReadDir(out)
	if err != nil || len(entries) < 5 {
		t.Fatalf("the -o directory holds %d files, want every format", len(entries))
	}
	for _, en := range entries {
		e.recordFile("file "+en.Name(), filepath.Join(out, en.Name()))
	}
	e.recordFile("baseline file", filepath.Join(r.Dir, ".tokenhound-baseline.json"))
	rep := e.report("json file", e.outputs["file tokenhound.json"])
	lf := rep.Findings[e.finding(rep, live)]
	id := lf.ID
	encoded := false
	for _, l := range lf.Locations {
		encoded = encoded || l.Path == "encoded.json"
	}
	if !encoded {
		t.Errorf("the base64-encoded copy of the live key in encoded.json was not found: locations %+v", lf.Locations)
	}
	for _, args := range [][]string{
		{"fix", id, ".", "--include-test-keys", "--history"},
		{"fix", id, "--from", filepath.Join(out, "tokenhound.json"), "--format", "json"},
	} {
		if res := e.bench(strings.Join(args[:2], " ")+" "+args[len(args)-1], r.Dir, truth, nil, args...); res.Code != 0 {
			t.Fatalf("%v: exit %d\n%s", args, res.Code, res.Stderr)
		}
	}
	// The outputs are about these keys: each shows its redacted form somewhere.
	all := ""
	for _, l := range e.order {
		all += string(e.outputs[l])
	}
	for _, k := range []string{live, dead, old} {
		if !strings.Contains(all, leakcheck.Redacted(k)) {
			t.Errorf("no output shows the redacted form %s", leakcheck.Redacted(k))
		}
	}
}

func mustRead(t *testing.T, p string) []byte {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
