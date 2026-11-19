//go:build e2e

package adoption_test

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/aiagentpro/tokenhound/docs/schema"
	"github.com/aiagentpro/tokenhound/tools/testkeys/leakcheck"
)

const blockerInterop = "We already run gitleaks or TruffleHog"

// interopRepo is a repository with one live and one dead key in the working tree.
func interopRepo(e *env) (dir, truth, live, dead string) {
	live = e.key("openai", 171)
	dead = e.key("anthropic", 172)
	truth = e.truth(truthEntry{key: live, provider: "openai", status: "live", tier: "tier-2"}, truthEntry{key: dead, provider: "anthropic", status: "dead"})
	r := e.repo()
	r.Write("app.env", "OPENAI_API_KEY="+live+"\n")
	r.Write("svc/old.env", "ANTHROPIC_API_KEY="+dead+"\n")
	return r.Dir, truth, live, dead
}

// TestInteropSARIF: `--format sarif` is SARIF 2.1.0 that code scanning accepts: one
// rule per detector, one result per location with a repository-relative uri, line
// and a stable fingerprint, and the live key as an error.
func TestInteropSARIF(t *testing.T) {
	e := row(t, blockerInterop, "SARIF output for code scanning")
	dir, truth, live, _ := interopRepo(e)
	res := e.bench("sarif", dir, truth, nil, "scan", ".", "--include-test-keys", "--format", "sarif")
	if res.Code != 1 {
		t.Fatalf("exit %d, want 1\n%s", res.Code, res.Stderr)
	}
	var doc struct {
		Version string `json:"version"`
		Schema  string `json:"$schema"`
		Runs    []struct {
			Tool struct {
				Driver struct {
					Name  string `json:"name"`
					Rules []struct {
						ID string `json:"id"`
					} `json:"rules"`
				} `json:"driver"`
			} `json:"tool"`
			Results []struct {
				RuleID    string                `json:"ruleId"`
				Level     string                `json:"level"`
				Message   struct{ Text string } `json:"message"`
				Locations []struct {
					PhysicalLocation struct {
						ArtifactLocation struct {
							URI string `json:"uri"`
						} `json:"artifactLocation"`
						Region struct {
							StartLine int `json:"startLine"`
						} `json:"region"`
					} `json:"physicalLocation"`
				} `json:"locations"`
				Fingerprints map[string]string `json:"partialFingerprints"`
			} `json:"results"`
		} `json:"runs"`
	}
	if err := json.Unmarshal([]byte(res.Stdout), &doc); err != nil {
		t.Fatalf("not JSON: %v", err)
	}
	if doc.Version != "2.1.0" || !strings.Contains(doc.Schema, "sarif-schema-2.1.0") || len(doc.Runs) != 1 {
		t.Fatalf("version %q schema %q runs %d, want one SARIF 2.1.0 run", doc.Version, doc.Schema, len(doc.Runs))
	}
	run := doc.Runs[0]
	if run.Tool.Driver.Name != "TokenHound" || len(run.Tool.Driver.Rules) == 0 {
		t.Errorf("driver %q with %d rules", run.Tool.Driver.Name, len(run.Tool.Driver.Rules))
	}
	rules := map[string]bool{}
	for _, r := range run.Tool.Driver.Rules {
		rules[r.ID] = true
	}
	uris := map[string]string{}
	for _, r := range run.Results {
		if !rules[r.RuleID] {
			t.Errorf("result rule %q is not among the driver rules", r.RuleID)
		}
		if len(r.Locations) != 1 || r.Locations[0].PhysicalLocation.Region.StartLine != 1 || r.Fingerprints["tokenhound/v1"] == "" {
			t.Errorf("result %q: locations %+v fingerprints %v", r.RuleID, r.Locations, r.Fingerprints)
			continue
		}
		uris[r.Locations[0].PhysicalLocation.ArtifactLocation.URI] = r.Level
		if strings.Contains(r.Message.Text, leakcheck.Redacted(live)) && r.Level != "error" {
			t.Errorf("the live key is level %q, want error", r.Level)
		}
	}
	if uris["app.env"] != "error" || uris["svc/old.env"] == "" {
		t.Errorf("result uris and levels %v, want app.env (error) and svc/old.env", uris)
	}
}

// TestInteropJSON: `--format json` is the documented Report, valid against
// docs/schema/report.v1.json, ready for any pipeline that reads gitleaks or
// TruffleHog JSON today.
func TestInteropJSON(t *testing.T) {
	e := row(t, blockerInterop, "JSON output follows the published Report schema")
	dir, truth, live, dead := interopRepo(e)
	res := e.bench("json", dir, truth, nil, "scan", ".", "--include-test-keys", "--format", "json")
	if res.Code != 1 {
		t.Fatalf("exit %d, want 1\n%s", res.Code, res.Stderr)
	}
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(schema.ReportV1))
	if err != nil {
		t.Fatal(err)
	}
	c := jsonschema.NewCompiler()
	c.DefaultDraft(jsonschema.Draft2020)
	c.AssertFormat()
	if err := c.AddResource(schema.ReportV1ID, doc); err != nil {
		t.Fatal(err)
	}
	sch, err := c.Compile(schema.ReportV1ID)
	if err != nil {
		t.Fatal(err)
	}
	inst, err := jsonschema.UnmarshalJSON(strings.NewReader(res.Stdout))
	if err != nil {
		t.Fatalf("not JSON: %v", err)
	}
	if err := sch.Validate(inst); err != nil {
		t.Fatalf("the JSON Report does not validate against report.v1.json: %v", err)
	}
	rep := e.report("json", []byte(res.Stdout))
	if rep.Findings[e.finding(rep, live)].Status != "live" || rep.Findings[e.finding(rep, dead)].Status != "dead" {
		t.Error("the Report does not carry the verified statuses")
	}
}

// TestInteropGitHubAnnotations: `--format gha` prints one workflow command per
// location (error for a live key) with file, line and column, and a plain scan under
// GITHUB_ACTIONS=true annotates the pull request on its own.
func TestInteropGitHubAnnotations(t *testing.T) {
	e := row(t, blockerInterop, "GitHub Actions annotations")
	dir, truth, live, dead := interopRepo(e)
	res := e.bench("gha", dir, truth, nil, "scan", ".", "--include-test-keys", "--format", "gha")
	if res.Code != 1 {
		t.Fatalf("exit %d, want 1\n%s", res.Code, res.Stderr)
	}
	lines := strings.Split(strings.TrimSpace(res.Stdout), "\n")
	if len(lines) != 2 {
		t.Fatalf("%d annotation lines, want 2:\n%s", len(lines), res.Stdout)
	}
	wantLive := "::error file=app.env,line=1,col=16,title=Live OpenAI key ("
	if !strings.HasPrefix(lines[0], wantLive) || !strings.Contains(lines[0], "::"+leakcheck.Redacted(live)+". Fix: ") {
		t.Errorf("live annotation %q, want prefix %q and the redacted key", lines[0], wantLive)
	}
	if !strings.HasPrefix(lines[1], "::notice file=svc/old.env,line=1,") || !strings.Contains(lines[1], leakcheck.Redacted(dead)) {
		t.Errorf("dead annotation %q, want a notice on svc/old.env", lines[1])
	}
	plain := e.bench("plain under actions", dir, truth, []string{"GITHUB_ACTIONS=true"}, "scan", ".", "--include-test-keys")
	if !strings.Contains(plain.Stdout, wantLive) {
		t.Errorf("a plain scan with GITHUB_ACTIONS=true does not annotate:\n%s", plain.Stdout)
	}
}
