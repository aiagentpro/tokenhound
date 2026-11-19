//go:build e2e

package adoption_test

import (
	"crypto/sha256"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const blockerFalsePositives = "Too many false positives, CI goes red on day one"

// TestFalsePositivesVerificationByDefault: verification is on by default, so a dead
// key is reported but does not fail the build, and only a live key does.
func TestFalsePositivesVerificationByDefault(t *testing.T) {
	e := row(t, blockerFalsePositives, "verification by default: a dead key does not fail CI, a live key does")
	dead := e.key("anthropic", 11)
	live := e.key("openai", 12)
	truth := e.truth(truthEntry{key: dead, provider: "anthropic", status: "dead"}, truthEntry{key: live, provider: "openai", status: "live", tier: "tier-1"})
	r := e.repo()
	r.Write("old.env", "ANTHROPIC_API_KEY="+dead+"\n")

	res := e.bench("dead only", r.Dir, truth, nil, "scan", ".", "--include-test-keys", "--format", "json")
	if res.Code != 0 {
		t.Fatalf("a dead key failed the scan: exit %d\n%s", res.Code, res.Stderr)
	}
	rep := e.report("dead only", []byte(res.Stdout))
	if rep.Meta.Verification != "on" {
		t.Errorf("meta.verification %q, want on (verification is the default)", rep.Meta.Verification)
	}
	if f := rep.Findings[e.finding(rep, dead)]; f.Status != "dead" || !f.Verified {
		t.Errorf("dead key: status %q verified %v, want dead and verified", f.Status, f.Verified)
	}

	r.Write("app.env", "OPENAI_API_KEY="+live+"\n")
	res = e.bench("dead and live", r.Dir, truth, nil, "scan", ".", "--include-test-keys", "--format", "json")
	if res.Code != 1 {
		t.Fatalf("a live key did not fail the scan: exit %d", res.Code)
	}
	rep = e.report("dead and live", []byte(res.Stdout))
	if f := rep.Findings[e.finding(rep, live)]; f.Status != "live" || !f.Verified {
		t.Errorf("live key: status %q verified %v, want live and verified", f.Status, f.Verified)
	}
}

// TestFalsePositivesConfidence: every finding carries a confidence, so a reviewer can
// tell a provider key (high) from an entropy guess (medium) and a key id without its
// secret (low); none of them fails the default gate unless it is live.
func TestFalsePositivesConfidence(t *testing.T) {
	e := row(t, blockerFalsePositives, "confidence levels separate provider keys from guesses")
	provider := e.key("openai", 21)
	keyID := e.key("aws.access-key-id", 22)
	sum := sha256.Sum256([]byte("adoption confidence fixture"))
	guess := strings.NewReplacer("+", "x", "/", "y").Replace(base64.RawStdEncoding.EncodeToString(sum[:]))
	e.keys = append(e.keys, guess)
	r := e.repo()
	r.Write("app.env", "OPENAI_API_KEY="+provider+"\n")
	r.Write("conf.txt", "aws_id="+keyID+"\napi_key = \""+guess+"\"\n")
	truth := e.truth()

	res := e.bench("scan", r.Dir, truth, nil, "scan", ".", "--include-test-keys", "--format", "json")
	if res.Code != 0 {
		t.Fatalf("exit %d, want 0 (nothing is live)\n%s", res.Code, res.Stderr)
	}
	rep := e.report("scan", []byte(res.Stdout))
	want := map[string]string{"openai.project-key": "high", "openai.user-key": "high", "generic.high-entropy": "medium", "aws.access-key-id": "low"}
	seen := map[string]bool{}
	for _, f := range rep.Findings {
		if f.Confidence == "" {
			t.Errorf("finding %s has no confidence", f.ID)
		}
		if c, ok := want[f.Detector]; ok {
			seen[strings.SplitN(f.Detector, ".", 2)[0]] = true
			if f.Confidence != c {
				t.Errorf("%s: confidence %q, want %q", f.Detector, f.Confidence, c)
			}
		}
		if f.Detector == "aws.access-key-id" && f.StatusReason != "unpaired" {
			t.Errorf("a key id without its secret: status_reason %q, want unpaired", f.StatusReason)
		}
	}
	for _, p := range []string{"openai", "generic", "aws"} {
		if !seen[p] {
			t.Errorf("no %s finding in the Report", p)
		}
	}
}

// TestFalsePositivesIgnoreFile: a .tokenhound-ignore rule silences an accepted
// finding, which is then neither verified nor counted, so the build stays green.
func TestFalsePositivesIgnoreFile(t *testing.T) {
	e := row(t, blockerFalsePositives, ".tokenhound-ignore suppresses an accepted finding")
	live := e.key("openai", 31)
	truth := e.truth(truthEntry{key: live, provider: "openai", status: "live", tier: "tier-1"})
	r := e.repo()
	r.Write("fixtures/demo.env", "OPENAI_API_KEY="+live+"\n")

	if res := e.bench("before ignore", r.Dir, truth, nil, "scan", ".", "--include-test-keys", "--quiet"); res.Code != 1 {
		t.Fatalf("before the ignore rule: exit %d, want 1 (the key is live)", res.Code)
	}
	r.Write(".tokenhound-ignore", "# demo fixtures are accepted\npath:fixtures/**\n")
	res := e.bench("after ignore", r.Dir, truth, nil, "scan", ".", "--include-test-keys", "--format", "json")
	if res.Code != 0 {
		t.Fatalf("after the ignore rule: exit %d, want 0\n%s", res.Code, res.Stderr)
	}
	rep := e.report("after ignore", []byte(res.Stdout))
	if f := rep.Findings[e.finding(rep, live)]; !f.Suppressed || f.Verified {
		t.Errorf("ignored finding: suppressed %v verified %v, want suppressed and never verified", f.Suppressed, f.Verified)
	}
	term := e.bench("terminal", r.Dir, truth, nil, "scan", ".", "--include-test-keys")
	if !strings.Contains(term.Stdout, "1 suppressed") {
		t.Errorf("the terminal summary does not count the suppressed finding:\n%s", term.Stdout)
	}
}

// TestFalsePositivesInlineAllow: a tokenhound:allow comment on the line (or the line
// above) silences that location.
func TestFalsePositivesInlineAllow(t *testing.T) {
	e := row(t, blockerFalsePositives, "inline tokenhound:allow suppresses one location")
	same := e.key("openai", 41)
	above := e.key("anthropic", 42)
	truth := e.truth(truthEntry{key: same, provider: "openai", status: "live", tier: "tier-1"},
		truthEntry{key: above, provider: "anthropic", status: "live", tier: "tier-1"})
	r := e.repo()
	r.Write("docs/example.py", "KEY = \""+same+"\"  # tokenhound:allow documented example\n"+
		"# tokenhound:allow next line is a revoked sample\nOTHER = \""+above+"\"\n")

	res := e.bench("scan", r.Dir, truth, nil, "scan", ".", "--include-test-keys", "--format", "json")
	if res.Code != 0 {
		t.Fatalf("exit %d, want 0: both live keys carry tokenhound:allow\n%s", res.Code, res.Stderr)
	}
	rep := e.report("scan", []byte(res.Stdout))
	for _, k := range []string{same, above} {
		if f := rep.Findings[e.finding(rep, k)]; !f.Suppressed {
			t.Errorf("%s is not suppressed by tokenhound:allow", f.Redacted)
		}
	}
}

// TestFalsePositivesBaseline: `tokenhound baseline` records today's findings without
// any key material, byte-identical on an unchanged repository, and later scans mark
// those findings as not new.
func TestFalsePositivesBaseline(t *testing.T) {
	e := row(t, blockerFalsePositives, "a baseline file records existing findings")
	old := e.key("openai", 51)
	truth := e.truth(truthEntry{key: old, provider: "openai", status: "live", tier: "tier-1"})
	r := e.repo()
	r.Write("legacy/app.env", "OPENAI_API_KEY="+old+"\n")
	r.Commit("legacy config", "Test Author", day0)

	res := e.bench("baseline", r.Dir, truth, nil, "baseline", ".", "--include-test-keys")
	if res.Code != 0 || !strings.HasPrefix(res.Stdout, "Wrote 1 finding") {
		t.Fatalf("baseline: exit %d stdout %q stderr %q", res.Code, res.Stdout, res.Stderr)
	}
	path := filepath.Join(r.Dir, ".tokenhound-baseline.json")
	first := e.recordFile("baseline file", path)
	if res = e.bench("baseline again", r.Dir, truth, nil, "baseline", ".", "--include-test-keys"); res.Code != 0 {
		t.Fatalf("baseline again: exit %d", res.Code)
	}
	if again, _ := os.ReadFile(path); string(again) != string(first) {
		t.Error("the baseline of an unchanged repository is not byte-identical")
	}
	res = e.bench("scan", r.Dir, truth, nil, "scan", ".", "--include-test-keys", "--format", "json")
	rep := e.report("scan", []byte(res.Stdout))
	if f := rep.Findings[e.finding(rep, old)]; f.NewVsBaseline == nil || *f.NewVsBaseline || f.Status != "live" {
		t.Errorf("baselined finding: new_vs_baseline %v status %q, want false and still verified live", f.NewVsBaseline, f.Status)
	}
}

// TestFalsePositivesNewOnlyKeepsCIGreen: with a committed baseline, `scan --new-only`
// passes on day one even though an old key is live, and still fails on a new one.
func TestFalsePositivesNewOnlyKeepsCIGreen(t *testing.T) {
	e := row(t, blockerFalsePositives, "--new-only keeps CI green on day one and fails on a new leak")
	old := e.key("openai", 61)
	added := e.key("anthropic", 62)
	truth := e.truth(truthEntry{key: old, provider: "openai", status: "live", tier: "tier-1"},
		truthEntry{key: added, provider: "anthropic", status: "live", tier: "tier-1"})
	r := e.repo()
	r.Write("legacy/app.env", "OPENAI_API_KEY="+old+"\n")
	if res := e.bench("baseline", r.Dir, truth, nil, "baseline", ".", "--include-test-keys"); res.Code != 0 {
		t.Fatalf("baseline: exit %d", res.Code)
	}
	r.Commit("adopt tokenhound with a baseline", "Test Author", day0)

	if res := e.bench("plain scan", r.Dir, truth, nil, "scan", ".", "--include-test-keys", "--quiet"); res.Code != 1 {
		t.Fatalf("without --new-only the old live key must still fail: exit %d", res.Code)
	}
	res := e.bench("day one", r.Dir, truth, []string{"CI=true"}, "scan", ".", "--include-test-keys", "--new-only")
	if res.Code != 0 {
		t.Fatalf("day one with --new-only: exit %d, want 0\n%s", res.Code, res.Stdout)
	}
	if !strings.Contains(res.Stdout, "1 baselined finding not counted for failure (--new-only)") {
		t.Errorf("the summary does not say the baselined finding was not counted:\n%s", res.Stdout)
	}
	r.Write("src/client.env", "ANTHROPIC_API_KEY="+added+"\n")
	res = e.bench("new leak", r.Dir, truth, []string{"CI=true"}, "scan", ".", "--include-test-keys", "--new-only", "--format", "json")
	if res.Code != 1 {
		t.Fatalf("a new live key with --new-only: exit %d, want 1", res.Code)
	}
	rep := e.report("new leak", []byte(res.Stdout))
	if f := rep.Findings[e.finding(rep, added)]; f.NewVsBaseline == nil || !*f.NewVsBaseline {
		t.Errorf("the new key is not marked new_vs_baseline")
	}
}
