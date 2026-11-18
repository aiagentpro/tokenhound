package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/aiagentpro/tokenhound/internal/netx/netxtest"
	tokenhound "github.com/aiagentpro/tokenhound/pkg/tokenhound"
	"github.com/aiagentpro/tokenhound/tools/testkeys/leakcheck"
)

// skillVerifyServer is the fake verify server of the transcript test: OpenAI answers
// 200 (live) until revoke is called, then 401 (dead); Anthropic answers 401 (dead).
type skillVerifyServer struct {
	mu      sync.Mutex
	status  map[string]int
	revoked bool
}

func (s *skillVerifyServer) revoke() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.status["api.openai.com"] = http.StatusUnauthorized
	s.revoked = true
}

func (s *skillVerifyServer) statusOf(host string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.status[host]
}

// newSkillEnv returns scan deps whose verification reaches only the fake server
// (the newGateEnv pattern, with a status the test can change) and that keep
// generated test keys unsuppressed, as the agent's real keys would be.
func newSkillEnv(t *testing.T) (deps, *skillVerifyServer) {
	t.Helper()
	needsRealTransport(t)
	fake := &skillVerifyServer{status: map[string]int{
		"api.openai.com":    http.StatusOK,
		"api.anthropic.com": http.StatusUnauthorized,
	}}
	hosts := []string{"api.anthropic.com", "api.openai.com"}
	ca := netxtest.NewCA(t)
	srv := netxtest.NewTLSServer(t, ca, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, _, err := net.SplitHostPort(r.Host)
		if err != nil {
			host = r.Host
		}
		w.Header().Set("openai-organization", "org-live")
		w.WriteHeader(fake.statusOf(host))
	}), hosts...)
	addrs := map[string]string{}
	for _, h := range hosts {
		addrs[h+":443"] = srv.Listener.Addr().String()
	}
	proxy := netxtest.NewStrictProxy(t, addrs, "")
	d := scanDeps(t)
	d.scan = func(ctx context.Context, opts tokenhound.Options) (*tokenhound.Report, error) {
		opts.Network.HTTPSProxy = proxy.URL("", "")
		opts.Network.CABundle = ca.PEM()
		opts.Network.FromEnv = false
		opts.IncludeTestKeys = true
		return scanReport(ctx, opts)
	}
	d.scanProgress = nil
	return withEnv(d, map[string]string{}), fake
}

// TestLeakSkillTranscript runs the skill's CLI commands, in document order, against a
// fixture repository with a live OpenAI key and a dead Anthropic key: scan, fix the
// first live finding, revoke it at the fake provider, scan again. The live finding is
// listed first and ends dead, and no output holds more of a key than its redacted
// form.
func TestLeakSkillTranscript(t *testing.T) {
	doc, problems := parseSkill(readSkill(t))
	if len(problems) > 0 {
		t.Fatalf("skill does not parse: %q", problems)
	}
	var commands []string
	for _, c := range doc.commands {
		if c.fenced {
			commands = append(commands, c.text)
		}
	}

	live, dead := cliKey(t, "openai", 931), cliKey(t, "anthropic", 932)
	dir := filepath.Join(t.TempDir(), "skill-repo")
	writeFile(t, filepath.Join(dir, "app.env"), "OPENAI_API_KEY="+live+"\nANTHROPIC_API_KEY="+dead+"\n")
	keys := leakcheck.Keys(secretsOf(t, []string{live, dead})...)
	d, fake := newSkillEnv(t)

	var verbs []string
	var liveID string
	var lastScan tokenhound.Report
	for i, text := range commands {
		args := skillArgs(text)
		if !strings.Contains(" "+strings.Join(args, " ")+" ", " --format json ") {
			t.Errorf("command %d %q has no --format json", i, text)
		}
		for j, a := range args {
			switch a {
			case "<path>":
				args[j] = dir
			case "<id>":
				if liveID == "" {
					t.Fatalf("command %d %q needs an id before any scan found a live key", i, text)
				}
				args[j] = liveID
			}
		}
		verb := args[0]
		verbs = append(verbs, verb)
		if verb == "scan" && slices.Contains(verbs[:len(verbs)-1], "fix") {
			// The user revoked the key on the provider's page.
			fake.revoke()
		}
		var out, errOut bytes.Buffer
		code := run(args, &out, &errOut, d)
		r := result{code: code, stdout: out.String(), stderr: errOut.String()}
		assertASCII(t, args, r)
		if code != ExitOK && code != ExitFindings {
			t.Fatalf("%q: code=%d stderr=%q", args, code, r.stderr)
		}
		for _, h := range leakcheck.CheckOutput("skill-"+verb, "stdout", out.Bytes(), keys) {
			t.Errorf("%q: %s", args, h)
		}
		for _, h := range leakcheck.CheckOutput("skill-"+verb, "stderr", errOut.Bytes(), keys) {
			t.Errorf("%q: %s", args, h)
		}

		switch verb {
		case "scan":
			rep := decodeReport(t, r.stdout)
			if liveID == "" {
				if len(rep.Findings) == 0 || rep.Findings[0].Status != tokenhound.StatusLive || rep.Findings[0].Provider != "openai" {
					t.Fatalf("first scan does not list the live OpenAI key first:\n%s", r.stdout)
				}
				if !slices.ContainsFunc(rep.Findings, func(f tokenhound.Finding) bool {
					return f.Provider == "anthropic" && f.Status == tokenhound.StatusDead
				}) {
					t.Errorf("first scan has no dead Anthropic key:\n%s", r.stdout)
				}
				liveID = rep.Findings[0].ID
			}
			lastScan = rep
		case "fix":
			var plan struct {
				ID      string `json:"id"`
				Status  string `json:"status"`
				FixPlan struct {
					Steps []struct {
						Kind string `json:"kind"`
					} `json:"steps"`
				} `json:"fix_plan"`
			}
			if err := json.Unmarshal(out.Bytes(), &plan); err != nil {
				t.Fatalf("fix output is not JSON: %v\n%s", err, r.stdout)
			}
			if plan.ID != liveID || plan.Status != string(tokenhound.StatusLive) || len(plan.FixPlan.Steps) == 0 ||
				plan.FixPlan.Steps[0].Kind != "revoke" {
				t.Errorf("fix plan is not the live finding's plan starting with revoke:\n%s", r.stdout)
			}
		}
	}

	if want := []string{"scan", "fix", "scan"}; !slices.Equal(verbs, want) {
		t.Fatalf("skill command sequence = %q, want %q", verbs, want)
	}
	if !fake.revoked {
		t.Fatal("the key was never revoked before the last scan")
	}
	i := slices.IndexFunc(lastScan.Findings, func(f tokenhound.Finding) bool { return f.ID == liveID })
	if i < 0 {
		t.Fatalf("last scan has no finding %s", liveID)
	}
	if got := lastScan.Findings[i].Status; got != tokenhound.StatusDead {
		t.Errorf("after revoke the finding is %s, want dead", got)
	}
}
