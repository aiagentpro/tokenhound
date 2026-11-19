//go:build e2e

package adoption_test

import (
	"encoding/json"
	"regexp"
	"strings"
	"testing"
)

const blockerWhatToDo = "It finds the leak but not what to do"

// TestWhatToDoFixPlan: `tokenhound fix <id>` gives a live key's plan: the dollars at
// risk with their arithmetic, the provider's revoke page, replacing the key at every
// location, and a ready git filter-repo purge for a key in history.
func TestWhatToDoFixPlan(t *testing.T) {
	e := row(t, blockerWhatToDo, "a fix plan with revoke, rotate, purge and dollars")
	key := e.key("openai", 161)
	truth := e.truth(truthEntry{key: key, provider: "openai", status: "live", tier: "tier-2"})
	r := e.repo()
	r.Write("app.env", "OPENAI_API_KEY="+key+"\n")
	r.Commit("add config", "Test Author", day0)

	res := e.bench("scan", r.Dir, truth, nil, "scan", ".", "--history", "--include-test-keys", "--format", "json")
	rep := e.report("scan", []byte(res.Stdout))
	f := rep.Findings[e.finding(rep, key)]
	if f.Status != "live" || f.Dollars <= 0 {
		t.Fatalf("finding %s: status %q dollars %v, want live with dollars at risk", f.ID, f.Status, f.Dollars)
	}

	res = e.bench("fix", r.Dir, truth, nil, "fix", f.ID, ".", "--history", "--include-test-keys")
	if res.Code != 0 {
		t.Fatalf("fix: exit %d\n%s", res.Code, res.Stderr)
	}
	out := res.Stdout
	for _, want := range []string{
		"LIVE  OpenAI",
		"How: ",
		"/day",
		"1. Revoke the key",
		"https://platform.openai.com/api-keys",
		"Replace the key everywhere it is used",
		"Store it in OPENAI_API_KEY.",
		"- app.env:1",
		"Purge the key from git history",
		"git filter-repo --replace-text tokenhound-purge-" + f.ID + ".txt",
		"Check usage for abuse",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("fix plan lacks %q:\n%s", want, out)
		}
	}
	if !regexp.MustCompile(`\$[0-9,]+/day`).MatchString(out) {
		t.Errorf("fix plan shows no dollars a day:\n%s", out)
	}

	res = e.bench("fix json", r.Dir, truth, nil, "fix", f.ID, ".", "--history", "--include-test-keys", "--format", "json")
	var plan struct {
		ID      string `json:"id"`
		Status  string `json:"status"`
		FixPlan struct {
			Steps []struct {
				N       int    `json:"n"`
				Kind    string `json:"kind"`
				URL     string `json:"url"`
				Command string `json:"command"`
			} `json:"steps"`
		} `json:"fix_plan"`
	}
	if err := json.Unmarshal([]byte(res.Stdout), &plan); err != nil || plan.ID != f.ID || plan.Status != "live" {
		t.Fatalf("fix --format json: %v id %q status %q", err, plan.ID, plan.Status)
	}
	kinds := map[string]bool{}
	for i, s := range plan.FixPlan.Steps {
		kinds[s.Kind] = true
		if s.N != i+1 {
			t.Errorf("step %d is numbered %d", i+1, s.N)
		}
	}
	for _, k := range []string{"revoke", "replace", "purge"} {
		if !kinds[k] {
			t.Errorf("fix plan has no %s step: %+v", k, plan.FixPlan.Steps)
		}
	}
	if plan.FixPlan.Steps[0].Kind != "revoke" || !strings.HasPrefix(plan.FixPlan.Steps[0].URL, "https://") {
		t.Errorf("the first step is %q (%q), want revoke with the provider's https page", plan.FixPlan.Steps[0].Kind, plan.FixPlan.Steps[0].URL)
	}
}
