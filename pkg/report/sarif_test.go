package report

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/aiagentpro/tokenhound/internal/registry"
	"github.com/aiagentpro/tokenhound/internal/secret"
	tokenhound "github.com/aiagentpro/tokenhound/pkg/tokenhound"
	"github.com/aiagentpro/tokenhound/tools/testkeys/keygen"
)

// compileSARIFSchema compiles the vendored OASIS SARIF 2.1.0 schema (draft-04).
func compileSARIFSchema(t *testing.T) *jsonschema.Schema {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "sarif-schema-2.1.0.json"))
	if err != nil {
		t.Fatal(err)
	}
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	c := jsonschema.NewCompiler()
	c.DefaultDraft(jsonschema.Draft4)
	c.AssertFormat()
	if err := c.AddResource(sarifSchema, doc); err != nil {
		t.Fatal(err)
	}
	sch, err := c.Compile(sarifSchema)
	if err != nil {
		t.Fatal(err)
	}
	return sch
}

func validSARIF(t *testing.T, sch *jsonschema.Schema, out string) {
	t.Helper()
	inst, err := jsonschema.UnmarshalJSON(strings.NewReader(out))
	if err != nil {
		t.Fatal(err)
	}
	if err := sch.Validate(inst); err != nil {
		t.Errorf("SARIF does not validate: %v", err)
	}
}

// sarifDoc is the part of a SARIF log the shape tests read.
type sarifDoc struct {
	Schema  string `json:"$schema"`
	Version string `json:"version"`
	Runs    []struct {
		Tool struct {
			Driver struct {
				Name    string `json:"name"`
				Version string `json:"version"`
				Rules   []struct {
					ID               string    `json:"id"`
					Name             string    `json:"name"`
					ShortDescription sarifText `json:"shortDescription"`
					HelpURI          string    `json:"helpUri"`
					Help             sarifText `json:"help"`
				} `json:"rules"`
			} `json:"driver"`
		} `json:"tool"`
		AutomationDetails *sarifAutomation `json:"automationDetails"`
		Results           []struct {
			RuleID              string            `json:"ruleId"`
			RuleIndex           int               `json:"ruleIndex"`
			Level               string            `json:"level"`
			Message             sarifText         `json:"message"`
			Locations           []json.RawMessage `json:"locations"`
			PartialFingerprints map[string]string `json:"partialFingerprints"`
			BaselineState       string            `json:"baselineState"`
			Suppressions        []sarifSuppress   `json:"suppressions"`
			Properties          map[string]any    `json:"properties"`
		} `json:"results"`
	} `json:"runs"`
}

func decodeSARIF(t *testing.T, out string) sarifDoc {
	t.Helper()
	var d sarifDoc
	if err := json.Unmarshal([]byte(out), &d); err != nil {
		t.Fatal(err)
	}
	return d
}

var (
	orgAPI   = tokenhound.Target{Kind: tokenhound.TargetOrgRepo, ID: "acme/api", Visibility: tokenhound.VisibilityPrivate}
	orgWeb   = tokenhound.Target{Kind: tokenhound.TargetOrgRepo, ID: "acme/web", Visibility: tokenhound.VisibilityPublic}
	orgInfra = tokenhound.Target{Kind: tokenhound.TargetOrgRepo, ID: "acme/infra", Visibility: tokenhound.VisibilityPrivate}
	machine  = tokenhound.Target{Kind: tokenhound.TargetMachine, ID: "local", Visibility: tokenhound.VisibilityUnknown}
)

func sarifProviders() (map[string]tokenhound.ProviderInfo, map[string]tokenhound.DetectorInfo) {
	return map[string]tokenhound.ProviderInfo{
		"openai":    {Name: "OpenAI", RevokeURL: "https://platform.openai.com/api-keys", RotateDoc: "https://platform.openai.com/docs/api-reference/authentication"},
		"anthropic": {Name: "Anthropic", RevokeURL: "https://console.anthropic.com/settings/keys", RotateDoc: "docs/rotate.md"},
		"groq":      {Name: "Groq"},
	}, map[string]tokenhound.DetectorInfo{
		"openai.key":    {Provider: "openai", Name: "project key"},
		"anthropic.key": {Provider: "anthropic", Name: "api key"},
		"groq.key":      {Provider: "groq"},
	}
}

// sarifSingle is one repo with every level, every file-like location kind and two
// suppressed findings. "mystery.key" is missing from Report.Detectors.
func sarifSingle() *tokenhound.Report {
	providers, detectors := sarifProviders()
	live := finding("th_0000000000000001", "openai", "sk-pro...a1b2 (51)", tokenhound.StatusLive,
		tokenhound.Location{Target: repo, Kind: tokenhound.LocationFile, Path: "config/.env", Line: 3, Column: 9},
		tokenhound.Location{Target: repo, Kind: tokenhound.LocationCommit, Path: "old/.env", Line: 1, Commit: "0123456789abcdef0123456789abcdef01234567"})
	live.DollarsAtRiskPerDay = usdp(2880)
	high := finding("th_0000000000000002", "anthropic", "sk-ant...x9Qa (108)", tokenhound.StatusNotVerified,
		tokenhound.Location{Target: repo, Kind: tokenhound.LocationStaged, Path: "src/app.py", Line: 12})
	high.PotentialDollarsAtRiskPerDay = usdp(95)
	low := finding("th_0000000000000003", "groq", "gsk_ab...cdef (56)", tokenhound.StatusUnknown,
		tokenhound.Location{Target: repo, Kind: tokenhound.LocationNotebook, Path: "nb/explore.ipynb", Line: 2, Cell: 4})
	low.Confidence = tokenhound.ConfidenceLow
	dead := finding("th_0000000000000004", "openai", "sk-pro...dead (51)", tokenhound.StatusDead,
		tokenhound.Location{Target: repo, Kind: tokenhound.LocationArchive, Path: "dist/bundle.zip!/app/.env", Line: 1})
	dead.DollarsAtRiskPerDay = usdp(0)
	inline := finding("th_0000000000000005", "openai", "sk-pro...inln (51)", tokenhound.StatusNotVerified,
		tokenhound.Location{Target: repo, Kind: tokenhound.LocationFile, Path: "my dir/100%.env"})
	inline.Suppressed, inline.SuppressionReason = true, "inline_allow"
	test := finding("th_0000000000000006", "mystery", "my-abc...wxyz (40)", tokenhound.StatusNotVerified,
		tokenhound.Location{Target: repo, Kind: tokenhound.LocationFile, Path: "test/fixture.txt", Line: 7})
	test.Suppressed, test.SuppressionReason = true, "test_key"
	return &tokenhound.Report{
		Meta: meta(9, 10), Targets: []tokenhound.Target{repo}, Providers: providers, Detectors: detectors,
		Findings: []tokenhound.Finding{live, high, low, dead, inline, test}, Grade: tokenhound.GradeD,
	}
}

// sarifMulti is an org scan: three org repos and this machine, with a key shared by
// acme/api and the machine, and surface and image locations.
func sarifMulti() *tokenhound.Report {
	providers, detectors := sarifProviders()
	shared := finding("th_00000000000000a1", "openai", "sk-pro...shrd (51)", tokenhound.StatusLive,
		tokenhound.Location{Target: orgAPI, Kind: tokenhound.LocationFile, Path: ".env", Line: 1},
		tokenhound.Location{Target: machine, Kind: tokenhound.LocationSurface, Path: "~/.codex/config.toml", Field: "env.OPENAI_API_KEY", SurfaceID: "codex", Line: 4},
		tokenhound.Location{Target: orgAPI, Kind: tokenhound.LocationFile, Path: "deploy/app.env", Line: 2})
	shared.DollarsAtRiskPerDay = usdp(1234.5)
	web := finding("th_00000000000000a2", "anthropic", "sk-ant...webb (108)", tokenhound.StatusNotVerified,
		tokenhound.Location{Target: orgWeb, Kind: tokenhound.LocationFile, Path: "src/index.js", Line: 40, Column: 12})
	infra := finding("th_00000000000000a3", "groq", "gsk_ab...infr (56)", tokenhound.StatusDead,
		tokenhound.Location{Target: orgInfra, Kind: tokenhound.LocationCommit, Path: "tf/main.tf", Line: 9, Commit: "fedcba9876543210fedcba9876543210fedcba98"})
	img := finding("th_00000000000000a4", "openai", "sk-pro...imag (51)", tokenhound.StatusNotVerified,
		tokenhound.Location{Target: machine, Kind: tokenhound.LocationImage, Path: "/app/.env", Layer: "sha256:abc123"},
		tokenhound.Location{Target: machine, Kind: tokenhound.LocationSurface, Path: "~/.cursor/mcp.json"})
	img.Confidence = tokenhound.ConfidenceMedium
	return &tokenhound.Report{
		Meta:    meta(40, 10),
		Targets: []tokenhound.Target{orgAPI, orgWeb, orgInfra, machine}, Providers: providers, Detectors: detectors,
		Findings: []tokenhound.Finding{shared, web, infra, img}, Grade: tokenhound.GradeF,
	}
}

func boolp(b bool) *bool { return &b }

// sarifBaseline has a new, an unchanged, a nil (suppressed) baseline finding.
func sarifBaseline() *tokenhound.Report {
	providers, detectors := sarifProviders()
	n := finding("th_00000000000000b1", "openai", "sk-pro...newk (51)", tokenhound.StatusLive, fileLoc("a.env", 1))
	n.NewVsBaseline, n.DollarsAtRiskPerDay = boolp(true), usdp(10)
	u := finding("th_00000000000000b2", "openai", "sk-pro...oldk (51)", tokenhound.StatusDead, fileLoc("b.env", 2))
	u.NewVsBaseline = boolp(false)
	s := finding("th_00000000000000b3", "groq", "gsk_ab...supp (56)", tokenhound.StatusNotVerified, fileLoc("c.env", 3))
	s.Suppressed, s.SuppressionReason = true, "test_key"
	return &tokenhound.Report{
		Meta: meta(3, 0), Targets: []tokenhound.Target{repo}, Providers: providers, Detectors: detectors,
		Findings: []tokenhound.Finding{n, u, s}, Grade: tokenhound.GradeD,
	}
}

func TestSARIFGoldens(t *testing.T) {
	sch := compileSARIFSchema(t)
	for name, r := range map[string]*tokenhound.Report{
		"sarif-single.sarif.golden":   sarifSingle(),
		"sarif-multi.sarif.golden":    sarifMulti(),
		"sarif-baseline.sarif.golden": sarifBaseline(),
		"sarif-empty.sarif.golden":    {Meta: meta(0, 0)},
	} {
		t.Run(name, func(t *testing.T) {
			out := render(t, FormatSARIF, r)
			golden(t, name, out)
			validSARIF(t, sch, out)
			if !strings.HasSuffix(out, "}\n") || !strings.HasPrefix(out, "{\n  \"$schema\": ") {
				t.Errorf("not two-space indented and newline-terminated:\n%s", out)
			}
			var direct bytes.Buffer
			if err := RenderSARIF(&direct, r); err != nil || direct.String() != out {
				t.Errorf("RenderSARIF differs from Render (%v)", err)
			}
		})
	}
	// The schema is live: a wrong version or a result without a message is rejected.
	for _, bad := range []string{
		strings.Replace(render(t, FormatSARIF, sarifSingle()), `"version": "2.1.0"`, `"version": "2.0.0"`, 1),
		strings.Replace(render(t, FormatSARIF, sarifSingle()), `"message": {`, `"nomessage": {`, 1),
	} {
		inst, err := jsonschema.UnmarshalJSON(strings.NewReader(bad))
		if err != nil {
			t.Fatal(err)
		}
		if sch.Validate(inst) == nil {
			t.Error("schema accepts an invalid SARIF log")
		}
	}
	// Reports the other goldens use validate too, including the invalid status.
	for _, r := range []*tokenhound.Report{findingsReport(), cleanReport(), {}} {
		validSARIF(t, sch, render(t, FormatSARIF, r))
	}
}

func TestSARIFSingle(t *testing.T) {
	d := decodeSARIF(t, render(t, FormatSARIF, sarifSingle()))
	if d.Version != "2.1.0" || d.Schema != sarifSchema || len(d.Runs) != 1 {
		t.Fatalf("header = %q %q, %d runs", d.Version, d.Schema, len(d.Runs))
	}
	run := d.Runs[0]
	if run.Tool.Driver.Name != "TokenHound" || run.Tool.Driver.Version != "1.2.3" {
		t.Errorf("driver = %+v", run.Tool.Driver)
	}
	if run.AutomationDetails == nil || run.AutomationDetails.ID != "tokenhound/repo/fixture-repo/" {
		t.Errorf("automationDetails = %+v", run.AutomationDetails)
	}
	var ids []string
	for _, r := range run.Tool.Driver.Rules {
		ids = append(ids, r.ID)
	}
	if strings.Join(ids, ",") != "anthropic.key,groq.key,mystery.key,openai.key" {
		t.Errorf("rules = %v", ids)
	}
	rules := run.Tool.Driver.Rules
	if r := rules[3]; r.Name != "project key" || r.ShortDescription.Text != "OpenAI key (project key)" ||
		r.HelpURI != "https://platform.openai.com/docs/api-reference/authentication" ||
		r.Help.Text != "Revoke: https://platform.openai.com/api-keys\nRotate: https://platform.openai.com/docs/api-reference/authentication" {
		t.Errorf("openai rule = %+v", r)
	}
	if r := rules[0]; r.HelpURI != "" || r.Help.Text != "Revoke: https://console.anthropic.com/settings/keys\nRotate: docs/rotate.md" {
		t.Errorf("relative rotate doc became helpUri: %+v", r)
	}
	if r := rules[1]; r.Name != "groq.key" || r.ShortDescription.Text != "Groq key (groq.key)" || r.Help.Text != "Revoke and rotate this key." {
		t.Errorf("groq rule = %+v", r)
	}
	if r := rules[2]; r.Name != "mystery.key" || r.ShortDescription.Text != "" || r.Help.Text != "" {
		t.Errorf("missing detector rule = %+v", r)
	}
	wantLevels := []string{"error", "warning", "note", "note", "warning", "warning"}
	for i, res := range run.Results {
		if res.Level != wantLevels[i] {
			t.Errorf("result %d level = %s, want %s", i, res.Level, wantLevels[i])
		}
		if ids[res.RuleIndex] != res.RuleID {
			t.Errorf("result %d ruleIndex %d does not match %s", i, res.RuleIndex, res.RuleID)
		}
		if id := res.Properties["finding_id"]; res.PartialFingerprints["tokenhound/v1"] != id || len(res.PartialFingerprints) != 1 {
			t.Errorf("result %d fingerprints = %v", i, res.PartialFingerprints)
		}
		if res.BaselineState != "" {
			t.Errorf("baselineState without a baseline: %q", res.BaselineState)
		}
	}
	if got := run.Results[0].Message.Text; got != "Live OpenAI key ($2,880/day at risk): sk-pro...a1b2 (51)" {
		t.Errorf("message = %q", got)
	}
	if p := run.Results[0].Properties; p["status"] != "live" || p["confidence"] != "high" || p["dollars_at_risk_per_day"] != 2880.0 || p["potential_dollars_at_risk_per_day"] != nil {
		t.Errorf("properties = %v", p)
	}
	if s := run.Results[4].Suppressions; len(s) != 1 || s[0].Kind != "inSource" || s[0].Justification != "inline_allow" {
		t.Errorf("inline suppression = %+v", s)
	}
	if s := run.Results[5].Suppressions; len(s) != 1 || s[0].Kind != "external" || s[0].Justification != "test_key" {
		t.Errorf("test_key suppression = %+v", s)
	}
	if run.Results[0].Suppressions != nil {
		t.Error("unsuppressed result has suppressions")
	}
	out := render(t, FormatSARIF, sarifSingle())
	for _, want := range []string{
		`"properties": {` + "\n" + `                "commit": "0123456789abcdef0123456789abcdef01234567"`,
		`"cell": 4`, `"uri": "dist/bundle.zip%21/app/.env"`, `"uri": "my%20dir/100%25.env"`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %s", want)
		}
	}
	for _, banned := range []string{"snippet", "contextRegion", "invocations", "1970-", "generated_at", "registry_snapshot"} {
		if strings.Contains(out, banned) {
			t.Errorf("output holds %s", banned)
		}
	}
}

func TestSARIFMulti(t *testing.T) {
	d := decodeSARIF(t, render(t, FormatSARIF, sarifMulti()))
	want := []string{"tokenhound/org-repo/acme/api/", "tokenhound/org-repo/acme/web/", "tokenhound/org-repo/acme/infra/", "tokenhound/machine/local/"}
	if len(d.Runs) != len(want) {
		t.Fatalf("%d runs, want %d", len(d.Runs), len(want))
	}
	counts := []int{1, 1, 1, 2}
	locs := []int{2, 1, 1, 1}
	for i, run := range d.Runs {
		if run.AutomationDetails == nil || run.AutomationDetails.ID != want[i] {
			t.Errorf("run %d automationDetails = %+v", i, run.AutomationDetails)
		}
		if len(run.Results) != counts[i] {
			t.Errorf("run %d has %d results, want %d", i, len(run.Results), counts[i])
			continue
		}
		if n := len(run.Results[0].Locations); n != locs[i] {
			t.Errorf("run %d first result has %d locations, want %d", i, n, locs[i])
		}
		if len(run.Tool.Driver.Rules) != len(map[string]bool{run.Results[0].RuleID: true, run.Results[len(run.Results)-1].RuleID: true}) {
			t.Errorf("run %d rules = %+v", i, run.Tool.Driver.Rules)
		}
	}
	api, mach := d.Runs[0].Results[0], d.Runs[3].Results[0]
	if api.PartialFingerprints["tokenhound/v1"] != "th_00000000000000a1" || mach.PartialFingerprints["tokenhound/v1"] != "th_00000000000000a1" {
		t.Errorf("shared fingerprints differ: %v %v", api.PartialFingerprints, mach.PartialFingerprints)
	}
	if !strings.Contains(string(mach.Locations[0]), `"fullyQualifiedName": "~/.codex/config.toml#env.OPENAI_API_KEY"`) ||
		strings.Contains(string(mach.Locations[0]), "physicalLocation") {
		t.Errorf("surface location = %s", mach.Locations[0])
	}
	img := d.Runs[3].Results[1]
	if got := string(img.Locations[0]); !strings.Contains(got, `"name": "sha256:abc123"`) || !strings.Contains(got, `"fullyQualifiedName": "/app/.env@sha256:abc123"`) ||
		!strings.Contains(got, `"kind": "resource"`) {
		t.Errorf("image location = %s", got)
	}
	if got := string(img.Locations[1]); !strings.Contains(got, `"name": "~/.cursor/mcp.json"`) || !strings.Contains(got, `"kind": "member"`) {
		t.Errorf("field-less surface location = %s", got)
	}
}

// TestSARIFTargets: a location target missing from Report.Targets gets its own run
// after the listed ones, and a Report without targets renders one bare run.
func TestSARIFTargets(t *testing.T) {
	r := sarifBaseline()
	extra := tokenhound.Location{Target: stdin, Kind: tokenhound.LocationStdin, Path: "-", Line: 2}
	r.Findings[0].Locations = append(r.Findings[0].Locations, extra)
	d := decodeSARIF(t, render(t, FormatSARIF, r))
	if len(d.Runs) != 2 || d.Runs[1].AutomationDetails.ID != "tokenhound/stdin/stdin/" || len(d.Runs[1].Results) != 1 {
		t.Fatalf("runs = %+v", d.Runs)
	}
	if got := string(d.Runs[1].Results[0].Locations[0]); !strings.Contains(got, `"name": "stdin"`) || strings.Contains(got, "physicalLocation") {
		t.Errorf("stdin location = %s", got)
	}
	out := render(t, FormatSARIF, &tokenhound.Report{Meta: meta(0, 0)})
	e := decodeSARIF(t, out)
	if len(e.Runs) != 1 || e.Runs[0].AutomationDetails != nil || !strings.Contains(out, `"results": []`) || !strings.Contains(out, `"rules": []`) {
		t.Errorf("empty report:\n%s", out)
	}
	// Targets with no findings still render a run with empty arrays.
	c := decodeSARIF(t, render(t, FormatSARIF, cleanReport()))
	if len(c.Runs) != 1 || c.Runs[0].AutomationDetails.ID != "tokenhound/repo/fixture-repo/" || c.Runs[0].Results == nil {
		t.Errorf("clean report runs = %+v", c.Runs)
	}
}

func TestSARIFBaseline(t *testing.T) {
	d := decodeSARIF(t, render(t, FormatSARIF, sarifBaseline()))
	var got []string
	for _, res := range d.Runs[0].Results {
		got = append(got, res.BaselineState)
	}
	if strings.Join(got, ",") != "new,unchanged,new" {
		t.Errorf("baselineState = %v", got)
	}
}

func TestSARIFLevelsAndTitles(t *testing.T) {
	r := &tokenhound.Report{Providers: map[string]tokenhound.ProviderInfo{"openai": {Name: "OpenAI"}}}
	tests := []struct {
		status     tokenhound.Status
		conf       tokenhound.Confidence
		dollars    *tokenhound.USD
		potential  *tokenhound.USD
		level, ttl string
	}{
		{tokenhound.StatusLive, tokenhound.ConfidenceHigh, usdp(2880), nil, "error", "Live OpenAI key ($2,880/day at risk)"},
		{tokenhound.StatusLive, tokenhound.ConfidenceLow, usdp(12.5), nil, "error", "Live OpenAI key ($12.50/day at risk)"},
		{tokenhound.StatusNotVerified, tokenhound.ConfidenceHigh, nil, usdp(95), "warning", "Unverified OpenAI key (potential $95/day)"},
		{tokenhound.StatusUnknown, tokenhound.ConfidenceHigh, nil, nil, "warning", "Unverified OpenAI key"},
		{tokenhound.StatusRateLimited, tokenhound.ConfidenceMedium, nil, usdp(1), "note", "Unverified OpenAI key (potential $1/day)"},
		{tokenhound.StatusNotVerified, tokenhound.ConfidenceLow, nil, nil, "note", "Unverified OpenAI key"},
		{tokenhound.StatusDead, tokenhound.ConfidenceHigh, usdp(0), nil, "note", "Dead OpenAI key"},
		{tokenhound.Status("weird"), tokenhound.ConfidenceHigh, nil, nil, "note", "OpenAI key"},
	}
	for _, tt := range tests {
		f := tokenhound.Finding{Provider: "openai", Status: tt.status, Confidence: tt.conf, DollarsAtRiskPerDay: tt.dollars, PotentialDollarsAtRiskPerDay: tt.potential}
		if got := sarifLevel(f); got != tt.level {
			t.Errorf("%s/%s level = %s, want %s", tt.status, tt.conf, got, tt.level)
		}
		if got := annotationTitle(r, f); got != tt.ttl {
			t.Errorf("%s title = %q, want %q", tt.status, got, tt.ttl)
		}
	}
	if got := annotationTitle(r, tokenhound.Finding{Provider: "x\x1b[31m", Status: tokenhound.StatusDead}); got != "Dead x?[31m key" {
		t.Errorf("provider fallback title = %q", got)
	}
}

func TestSARIFLocations(t *testing.T) {
	for in, want := range map[string]string{
		"config/.env":            "config/.env",
		"my dir/100%.env":        "my%20dir/100%25.env",
		"~/.codex/a b.toml":      "~/.codex/a%20b.toml",
		"dist/a.zip!/x?y#z":      "dist/a.zip%21/x%3Fy%23z",
		"c:/x":                   "c%3A/x",
		"caf\xc3\xa9/\x00\x7f.e": "caf%C3%A9/%00%7F.e",
		"":                       "",
	} {
		if got := uriPath(in); got != want {
			t.Errorf("uriPath(%q) = %q, want %q", in, got, want)
		}
	}
	// Line 0 has no region; a column without a line is dropped.
	l := sarifLoc(tokenhound.Location{Target: repo, Kind: tokenhound.LocationFile, Path: "a", Column: 5}, "")
	if l.PhysicalLocation == nil || l.PhysicalLocation.Region != nil || l.LogicalLocations != nil {
		t.Errorf("line 0 = %+v", l)
	}
	l = sarifLoc(tokenhound.Location{Target: repo, Kind: tokenhound.LocationStaged, Path: "a", Line: 3}, "")
	if r := l.PhysicalLocation.Region; r == nil || r.StartLine != 3 || r.StartColumn != 0 || l.Properties != nil {
		t.Errorf("staged = %+v", l)
	}
	// A stdin location keeps its source name; "-" and "" fall back to "stdin".
	for path, want := range map[string]string{"build.log": "build.log", "-": "stdin", "": "stdin"} {
		l := sarifLoc(tokenhound.Location{Target: stdin, Kind: tokenhound.LocationStdin, Path: path}, "")
		if len(l.LogicalLocations) != 1 || l.LogicalLocations[0].Name != want || l.LogicalLocations[0].Kind != "resource" {
			t.Errorf("stdin %q = %+v, want name %q", path, l, want)
		}
	}
	for _, k := range []tokenhound.LocationKind{tokenhound.LocationSurface, tokenhound.LocationImage, tokenhound.LocationStdin, "future"} {
		l := sarifLoc(tokenhound.Location{Kind: k, Path: "p", Line: 3}, "")
		if l.PhysicalLocation != nil || len(l.LogicalLocations) != 1 {
			t.Errorf("%s = %+v", k, l)
		}
	}
}

func TestSARIFErrors(t *testing.T) {
	if err := RenderSARIF(&bytes.Buffer{}, nil); !errors.Is(err, ErrNilReport) {
		t.Errorf("nil report: %v", err)
	}
	if err := RenderSARIF(failWriter{}, sarifSingle()); !errors.Is(err, ErrWrite) {
		t.Errorf("write failure: %v", err)
	}
	bad := sarifSingle()
	neg := tokenhound.USD(-1)
	bad.Findings[0].DollarsAtRiskPerDay = &neg
	var buf bytes.Buffer
	if err := RenderSARIF(&buf, bad); err == nil || buf.Len() != 0 {
		t.Errorf("unencodable report rendered: %v", err)
	}
}

// TestSARIFIsPure: the same Report renders the same bytes, is not modified, and the
// reporter source reads no environment, clock, network or registry.
func TestSARIFIsPure(t *testing.T) {
	for _, r := range []*tokenhound.Report{sarifSingle(), sarifMulti(), sarifBaseline()} {
		before, _ := json.Marshal(r)
		a, b := render(t, FormatSARIF, r), render(t, FormatSARIF, r)
		after, _ := json.Marshal(r)
		if a != b || !bytes.Equal(before, after) {
			t.Error("not pure")
		}
	}
	src, err := os.ReadFile("sarif.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, banned := range []string{"\"os\"", "\"time\"", "\"net/http\"", "internal/", "Getenv", "LookupEnv", "range r.Providers", "range r.Detectors"} {
		if strings.Contains(string(src), banned) {
			t.Errorf("sarif.go uses %s", banned)
		}
	}
}

// TestSARIFLeak: a finding built from a generated test key never puts more of the
// key into SARIF than its redacted form shows (AD-3).
func TestSARIFLeak(t *testing.T) {
	reg, _, err := registry.Default()
	if err != nil {
		t.Fatal(err)
	}
	r := sarifSingle()
	var keys []string
	for i, d := range reg.Detectors() {
		key, err := keygen.Key(reg, d.ID, uint64(i+1))
		if err != nil {
			t.Fatal(err)
		}
		if !keygen.HasMarker(key) {
			t.Fatalf("%s key lacks the test marker", d.ID)
		}
		keys = append(keys, key)
		f := finding(fmt.Sprintf("th_%016x", 0xc00+i), d.Provider, secret.New(key).Redacted(), tokenhound.StatusLive, fileLoc("k.env", i+1))
		f.Detector = d.ID
		f.CredentialParts = []tokenhound.CredentialPart{{Name: "key", Redacted: secret.New(key).Redacted()}}
		r.Findings = append(r.Findings, f)
	}
	out := render(t, FormatSARIF, r)
	for _, k := range keys {
		pre, suf := secret.Split(len([]rune(k)))
		window := pre + suf
		for i := 0; i+window+1 <= len(k); i++ {
			if w := k[i : i+window+1]; strings.Contains(out, w) {
				t.Fatalf("SARIF leaks key substring %q", w)
			}
		}
	}
}

// TestSARIFDetectorRevokeURL (Story 4.25): a detector with its own revoke URL (the
// registry pattern fix.revoke_url) shows it in the rule help instead of the
// provider's; other detectors of the provider keep the provider's.
func TestSARIFDetectorRevokeURL(t *testing.T) {
	rep := &tokenhound.Report{
		Providers: map[string]tokenhound.ProviderInfo{
			"anthropic": {Name: "Anthropic", RevokeURL: "https://console.anthropic.com/settings/keys"},
		},
		Detectors: map[string]tokenhound.DetectorInfo{
			"anthropic.api-key":     {Provider: "anthropic", Name: "api-key"},
			"anthropic.oauth-token": {Provider: "anthropic", Name: "oauth-token", RevokeURL: "https://claude.ai/settings"},
		},
	}
	for id, want := range map[string]string{
		"anthropic.api-key":     "Revoke: https://console.anthropic.com/settings/keys",
		"anthropic.oauth-token": "Revoke: https://claude.ai/settings",
	} {
		if got := sarifRuleOf(rep, id).Help.Text; got != want {
			t.Errorf("%s help = %q, want %q", id, got, want)
		}
	}
	if got := rep.RevokeURLOf("anthropic.oauth-token"); got != "https://claude.ai/settings" {
		t.Errorf("RevokeURLOf = %q", got)
	}
	if got := rep.RevokeURLOf("nope"); got != "" {
		t.Errorf("RevokeURLOf(unknown) = %q", got)
	}
}
