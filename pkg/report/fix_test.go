package report

import (
	"bytes"
	"encoding/json"
	"errors"
	"math"
	"strings"
	"testing"
	"time"

	tokenhound "github.com/aiagentpro/tokenhound/pkg/tokenhound"
)

// metered is the dollars_method of a metered figure.
func metered(tier string, assumed bool, limit int64, unit string, price float64, size int64, capUSD *tokenhound.USD) *tokenhound.DollarsMethod {
	src := "verified"
	if assumed {
		src = "default"
	}
	return &tokenhound.DollarsMethod{
		Formula: formulaMetered, Tier: tier, TierSource: src, Assumed: assumed,
		LimitPerMin: limit, LimitSource: "tier", LimitUnit: unit,
		UnitPriceUSD: tokenhound.USD(price), PriceUnitSize: size, Model: "m",
		CapUSDPerDay: capUSD, SpendAsOf: "2026-11-13",
	}
}

func commitLoc(path string, line int) tokenhound.Location {
	return tokenhound.Location{
		Target: repo, Kind: tokenhound.LocationCommit, Path: path, Line: line, Commit: "8c1e2f0",
		Author: "dev", Date: tokenhound.Timestamp(time.Unix(0, 0).UTC()),
	}
}

func fixReport(fs ...tokenhound.Finding) *tokenhound.Report {
	return &tokenhound.Report{
		Meta:    meta(1, 0),
		Targets: []tokenhound.Target{repo},
		Providers: map[string]tokenhound.ProviderInfo{
			"openai": {Name: "OpenAI", RevokeURL: "https://platform.openai.com/api-keys"},
			"groq":   {Name: "Groq"},
		},
		Findings: fs,
		Grade:    tokenhound.GradeD,
	}
}

// fixCases are findings for the fix renderer: a live verified figure with a commit
// location (purge command), an assumed tier, an unverified potential figure, a capped
// requests figure, a dead key and a generic finding without a revoke URL.
func fixCases() map[string]tokenhound.Finding {
	live := finding("th_0123456789abcdef", "openai", "sk-pro...TEST (56)", tokenhound.StatusLive,
		fileLoc(".env", 3), commitLoc(".env", 3), tokenhound.Location{Target: stdin, Kind: tokenhound.LocationStdin, Path: "-", Line: 2})
	live.Detector = "openai.project-key"
	live.DollarsAtRiskPerDay = usdp(2880)
	live.DollarsMethod = metered("tier-1", false, 200000, "tokens", 10, 1000000, nil)

	assumed := finding("th_1111111111111111", "openai", "sk-pro...TEST (56)", tokenhound.StatusLive, fileLoc("app/.env", 1))
	assumed.Detector = "openai.project-key"
	assumed.DollarsAtRiskPerDay = usdp(28800)
	assumed.DollarsMethod = metered("tier-2", true, 2000000, "tokens", 10, 1000000, nil)

	potential := finding("th_2222222222222222", "groq", "gsk_ab...TEST (56)", tokenhound.StatusNotVerified, fileLoc("groq.env", 2))
	potential.Detector = "groq.api-key"
	potential.PotentialDollarsAtRiskPerDay = usdp(95.04)
	potential.DollarsMethod = metered("free", true, 30, "requests", 0.0022, 1, nil)

	capped := finding("th_3333333333333333", "openai", "sk-pro...TEST (56)", tokenhound.StatusLive, fileLoc("c.env", 1))
	capped.Detector = "openai.project-key"
	capped.DollarsAtRiskPerDay = usdp(1500)
	capped.DollarsMethod = metered("tier-3", false, 500, "requests", 4.004, 1, usdp(1500))

	dead := finding("th_4444444444444444", "openai", "sk-pro...dead (56)", tokenhound.StatusDead, commitLoc("old/key.txt", 4))
	dead.Detector = "openai.project-key"
	dead.DollarsAtRiskPerDay = usdp(0)
	dead.DollarsMethod = metered("tier-1", true, 200000, "tokens", 10, 1000000, nil)
	dead.DollarsMethod.Formula = "dead key: 0"

	generic := finding("th_5555555555555555", "generic", "a8Kx2Q...m4Zt (32)", tokenhound.StatusNotVerified, commitLoc("src/config.py", 7))
	generic.Detector = "generic.high-entropy"
	return map[string]tokenhound.Finding{
		"live": live, "assumed": assumed, "potential": potential, "capped": capped, "dead": dead, "generic": generic,
	}
}

func renderFix(t *testing.T, format string, f tokenhound.Finding, color bool) string {
	t.Helper()
	var buf bytes.Buffer
	if err := RenderFix(&buf, format, fixReport(f), f, tokenhound.FixPlan(f), TerminalOptions{Color: color}); err != nil {
		t.Fatal(err)
	}
	return buf.String()
}

func TestRenderFixGoldens(t *testing.T) {
	for name, f := range fixCases() {
		t.Run(name, func(t *testing.T) {
			out := renderFix(t, FormatTerminal, f, false)
			golden(t, "fix-"+name+".txt.golden", out)
			assertASCIIOnly(t, out)
		})
	}
	live := fixCases()["live"]
	color := renderFix(t, FormatTerminal, live, true)
	golden(t, "fix-live-color.txt.golden", color)
	if !strings.HasPrefix(color, "\x1b[31mLIVE\x1b[0m  OpenAI") || strings.Count(color, "\x1b[") != 2 {
		t.Errorf("colour must be on the status word only:\n%q", color)
	}
	js := renderFix(t, FormatJSON, live, false)
	golden(t, "fix-live.json.golden", js)
	assertASCIIOnly(t, js)
}

// assertASCIIOnly fails on any byte outside printable ASCII and newline.
func assertASCIIOnly(t *testing.T, s string) {
	t.Helper()
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x7f || (s[i] < 0x20 && s[i] != '\n') {
			t.Fatalf("byte %d is 0x%02x", i, s[i])
		}
	}
}

func TestHowLine(t *testing.T) {
	cases := fixCases()
	tests := map[string]string{
		"live":      "How: 200,000 tokens/min x $10 per 1,000,000 tokens x 1,440 = $2,880/day (tier-1, verified)",
		"assumed":   "How: 2,000,000 tokens/min x $10 per 1,000,000 tokens x 1,440 = $28,800/day (tier-2, assumed tier)",
		"potential": "How: 30 requests/min x $0.0022 x 1,440 = potential $95.04/day (free, assumed tier)",
		"capped":    "How: 500 requests/min x $4.004 x 1,440 = $1,500/day, capped at $1,500/day (tier-3, verified)",
		"dead":      "",
		"generic":   "",
	}
	for name, want := range tests {
		if got := howLine(cases[name]); got != want {
			t.Errorf("%s:\n got: %q\nwant: %q", name, got, want)
		}
	}
	// The example of the spec: requests with a unit price under a cent.
	f := finding("th_6666666666666666", "openai", "x", tokenhound.StatusLive)
	f.DollarsAtRiskPerDay = usdp(2880)
	f.DollarsMethod = metered("tier-3", false, 500, "requests", 0.004, 1, nil)
	if got, want := howLine(f), "How: 500 requests/min x $0.004 x 1,440 = $2,880/day (tier-3, verified)"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	// Not capped when the product is at or under the cap.
	f.DollarsMethod.CapUSDPerDay = usdp(2880)
	if strings.Contains(howLine(f), "capped") {
		t.Errorf("capped at exactly the cap: %q", howLine(f))
	}
	// A limit whose product with 1,440 overflows int64 is still capped.
	f.DollarsMethod.LimitPerMin = math.MaxInt64 / 1000
	if !strings.Contains(howLine(f), ", capped at $2,880/day") {
		t.Errorf("huge limit not capped: %q", howLine(f))
	}
	f.DollarsMethod.LimitPerMin = 500
	// A data-access figure and a missing figure have no How line.
	f.DollarsMethod.Formula = "data-access provider: no metered model spend, 0"
	if howLine(f) != "" {
		t.Error("data-access figure has a How line")
	}
	f.DollarsMethod.Formula, f.DollarsAtRiskPerDay = formulaMetered, nil
	if howLine(f) != "" {
		t.Error("missing figure has a How line")
	}
}

func TestRenderFixLayout(t *testing.T) {
	out := renderFix(t, FormatTerminal, fixCases()["live"], false)
	for _, want := range []string{
		"\ngit filter-repo --replace-text tokenhound-purge-th_0123456789abcdef.txt\n",
		"\nregex:",
		"\n   - .env:3\n",
		"\n   - stdin:2\n",
		"\n\n2. Replace the key everywhere it is used\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, "$ git") {
		t.Error("command has a prompt prefix")
	}
	gen := renderFix(t, FormatTerminal, fixCases()["generic"], false)
	if revoke, _, _ := strings.Cut(gen, "\n2."); strings.Contains(revoke, "https://") {
		t.Errorf("generic revoke step has a URL:\n%s", gen)
	}
	if !strings.HasPrefix(gen, "UNVER  generic  a8Kx2Q...m4Zt (32)\n\n1. Revoke the key\n") {
		t.Errorf("generic header:\n%s", gen)
	}
}

func TestRenderFixJSONEnvelope(t *testing.T) {
	js := renderFix(t, FormatJSON, fixCases()["live"], false)
	dec := json.NewDecoder(strings.NewReader(js))
	var keys []string
	if _, err := dec.Token(); err != nil {
		t.Fatal(err)
	}
	for dec.More() {
		k, err := dec.Token()
		if err != nil {
			t.Fatal(err)
		}
		keys = append(keys, k.(string))
		var skip json.RawMessage
		if err := dec.Decode(&skip); err != nil {
			t.Fatal(err)
		}
	}
	if got := strings.Join(keys, ","); got != "schema_version,id,provider,status,redacted,fix_plan" {
		t.Errorf("keys = %s", got)
	}
	if !strings.HasPrefix(js, "{\n  \"schema_version\": 1,\n") || !strings.HasSuffix(js, "}\n") {
		t.Errorf("not 2-space indented: %q", js[:40])
	}
	// Non-ASCII text in a plan is escaped.
	f := fixCases()["live"]
	plan := tokenhound.FixPlan(f)
	plan.Steps[0].Title = "R\u00e9voke <now> & \x1b"
	var buf bytes.Buffer
	if err := RenderFix(&buf, FormatJSON, fixReport(f), f, plan, TerminalOptions{}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), `"title": "R\u00e9voke <now> & \u001b"`) {
		t.Errorf("escaping:\n%s", buf.String())
	}
}

func TestRenderFixErrors(t *testing.T) {
	f := fixCases()["live"]
	if err := RenderFix(&bytes.Buffer{}, "sarif", fixReport(f), f, tokenhound.FixPlan(f), TerminalOptions{}); !errors.Is(err, ErrUnknownFormat) {
		t.Errorf("unknown format: %v", err)
	}
	if err := RenderFix(&bytes.Buffer{}, FormatTerminal, nil, f, tokenhound.FixPlan(f), TerminalOptions{}); !errors.Is(err, ErrNilReport) {
		t.Errorf("nil report: %v", err)
	}
	if err := RenderFix(failWriter{}, FormatTerminal, fixReport(f), f, tokenhound.FixPlan(f), TerminalOptions{}); !errors.Is(err, ErrWrite) {
		t.Errorf("write: %v", err)
	}
}

func TestDecimalAndThousands(t *testing.T) {
	for v, want := range map[float64]string{10: "10", 0.004: "0.004", 1250.5: "1,250.5", 1e6: "1,000,000", -1: "0"} {
		if got := decimal(v); got != want {
			t.Errorf("decimal(%v) = %q, want %q", v, got, want)
		}
	}
	for n, want := range map[int64]string{0: "0", 999: "999", 1000: "1,000", -2000: "-2,000"} {
		if got := thousandsInt(n); got != want {
			t.Errorf("thousandsInt(%d) = %q, want %q", n, got, want)
		}
	}
}

// TestRenderFixStatusWords: the fix header uses the terminal summary's status words,
// with verification on or off.
func TestRenderFixStatusWords(t *testing.T) {
	for _, mode := range []string{tokenhound.VerificationOff, tokenhound.VerificationOn} {
		for st, want := range statusWords {
			f := finding("th_3333333333333333", "openai", "sk-pro...TEST (56)", st, fileLoc(".env", 1))
			r := fixReport(f)
			r.Meta.Verification = mode
			var buf bytes.Buffer
			if err := RenderFix(&buf, FormatTerminal, r, f, tokenhound.FixPlan(f), TerminalOptions{}); err != nil {
				t.Fatal(err)
			}
			if !strings.HasPrefix(buf.String(), want+"  OpenAI  ") || strings.Contains(buf.String(), "NOT VERIFIED") {
				t.Errorf("%s %s header:\n%s", mode, st, buf.String())
			}
		}
	}
}
