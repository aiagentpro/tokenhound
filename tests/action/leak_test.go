package action_test

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/aiagentpro/tokenhound/internal/registry"
	"github.com/aiagentpro/tokenhound/pkg/report"
	"github.com/aiagentpro/tokenhound/pkg/tokenhound"
	"github.com/aiagentpro/tokenhound/tools/testkeys/keygen"
	"github.com/aiagentpro/tokenhound/tools/testkeys/leakcheck"
)

// leakCorpusReport scans a directory holding two generated keys of every registry
// detector through the public API and returns the JSON Report and the keys (narrowed
// to the secret group where a detector has one).
func leakCorpusReport(t *testing.T) ([]byte, []string) {
	t.Helper()
	reg, _, err := registry.Default()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	var keys []string
	for _, d := range reg.Detectors() {
		for seed := uint64(1); seed <= 2; seed++ {
			key, err := keygen.Key(reg, d.ID, seed)
			if err != nil {
				t.Fatalf("%s seed %d: %v", d.ID, seed, err)
			}
			secret := key
			if sg := d.Pattern.SecretGroup; sg > 0 {
				if m := d.FindAllSubmatchIndex([]byte(key), 1); len(m) == 1 && 2*sg+1 < len(m[0]) && m[0][2*sg] >= 0 {
					secret = key[m[0][2*sg]:m[0][2*sg+1]]
				}
			}
			keys = append(keys, secret)
			name := strings.NewReplacer(".", "_", "-", "_").Replace(d.ID) + "_" + strconv.FormatUint(seed, 10)
			if err := os.WriteFile(filepath.Join(dir, name+".env"), []byte("API_KEY="+key+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	res, err := tokenhound.Scan(context.Background(), tokenhound.Options{
		Sources:         []tokenhound.Source{tokenhound.Path(dir)},
		Verify:          tokenhound.VerifyOptions{Disabled: true},
		IncludeTestKeys: true,
		Deterministic:   true,
		ToolVersion:     "0.0.0-test",
	})
	if err != nil {
		t.Fatal(err)
	}
	rep := res.Wait()
	if len(rep.Findings) < len(reg.Detectors()) {
		t.Fatalf("corpus gave %d findings for %d detectors", len(rep.Findings), len(reg.Detectors()))
	}
	var b bytes.Buffer
	if err := report.Render(&b, report.FormatJSON, rep); err != nil {
		t.Fatal(err)
	}
	return b.Bytes(), keys
}

// TestLeakActionOutputs: over a Report of the full generated corpus, no Action output
// (annotations and logs of every script, the PR comment payload, the step summary
// and the step outputs) holds more of any key than its redacted form (AD-3).
func TestLeakActionOutputs(t *testing.T) {
	requireTools(t)
	js, rawKeys := leakCorpusReport(t)
	keys := leakcheck.IDsFromReport(js, rawKeys)
	repo, base := prRepo(t)

	var hits []leakcheck.Hit
	check := func(label, file string, data string) {
		hits = append(hits, leakcheck.CheckOutput("action "+label, file, []byte(data), keys)...)
	}
	for _, headRepo := range []string{"o/r", "fork/r"} {
		e := newActionEnv(t, repo.Dir)
		e.writeEvent(base, 7, headRepo)
		p := filepath.Join(e.root, "corpus.json")
		writeFile(t, p, string(js), 0o600)
		e.vars["STUB_SCAN_JSON"] = slash(p)
		e.vars["STUB_SCAN_EXIT"] = "1"
		r := e.run("run.sh")
		if r.code != 0 || !strings.Contains(r.stdout, "::warning ") {
			t.Fatalf("run.sh code=%d stdout=%q stderr=%q", r.code, r.stdout, r.stderr)
		}
		e.vars["TH_SCAN_EXIT"] = e.outputs()["scan-exit"]
		e.vars["TH_SARIF_OUTCOME"] = "failure"
		f := e.run("finish.sh")
		if f.code != 1 {
			t.Fatalf("finish.sh code=%d stderr=%q", f.code, f.stderr)
		}
		label := headRepo
		check(label, "run.sh stdout", r.stdout)
		check(label, "run.sh stderr", r.stderr)
		check(label, "finish.sh stdout", f.stdout)
		check(label, "finish.sh stderr", f.stderr)
		check(label, "GITHUB_OUTPUT", readFile(t, e.output))
		check(label, "GITHUB_STEP_SUMMARY", readFile(t, e.summary))
		check(label, "comment payload", e.log("gh.payloads"))
		check(label, "comment.md", readFile(t, filepath.Join(e.runnerTemp, "tokenhound-action", "comment.md")))
		if headRepo == "o/r" && !strings.Contains(e.log("gh.payloads"), "tokenhound fix th_") {
			t.Error("the comment lists no finding; the leak check covers nothing")
		}
		if headRepo == "fork/r" && !strings.Contains(readFile(t, e.summary), "tokenhound fix th_") {
			t.Error("the step summary lists no finding; the leak check covers nothing")
		}
	}
	for _, h := range hits {
		t.Error(h)
	}
}
