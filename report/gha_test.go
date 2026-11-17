package report

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	tokenhound "github.com/aiagentpro/tokenhound"
)

func fixPlan(title string) *tokenhound.FixPlanResult {
	return &tokenhound.FixPlanResult{Steps: []tokenhound.FixStep{
		{N: 1, Kind: tokenhound.FixRevoke, Title: title},
		{N: 2, Kind: tokenhound.FixReplace, Title: "Replace the key everywhere it is used"},
	}}
}

func boolp(b bool) *bool { return &b }

func ghaReport(fs ...tokenhound.Finding) *tokenhound.Report {
	return termReport(10, 2, tokenhound.GradeD, nil, fs...)
}

// ghaLive is a live OpenAI finding with $2,880 a day at risk at src/a.go:3 col 5.
func ghaLive() tokenhound.Finding {
	l := fileLoc("src/a.go", 3)
	l.Column = 5
	f := liveF("th_0000000000000001", "openai", 2880, l)
	f.Redacted = "sk-pro...a1b2 (51)"
	f.FixPlan = fixPlan("Revoke the key")
	return f
}

type ghaCase struct {
	r    *tokenhound.Report
	opts GHAOptions
}

// ghaCases are the gha reporter states with goldens (testdata/gha-<name>.txt.golden).
func ghaCases() map[string]ghaCase {
	unverHigh := unverF("th_0000000000000002", "groq", tokenhound.StatusNotVerified, 95, fileLoc(".env", 7))
	unverHigh.FixPlan = fixPlan("Revoke the key")
	unverLow := unverF("th_0000000000000003", "groq", tokenhound.StatusUnknown, 0, fileLoc("b.env", 1))
	unverLow.Confidence = tokenhound.ConfidenceLow
	unverLow.PotentialDollarsAtRiskPerDay = nil
	rate := unverF("th_0000000000000004", "groq", tokenhound.StatusRateLimited, 40, fileLoc("c.env", 0))
	rate.Confidence = tokenhound.ConfidenceMedium

	commit := liveF("th_0000000000000005", "openai", 50, tokenhound.Location{
		Target: repo, Kind: tokenhound.LocationCommit, Path: "config/old.env", Line: 9,
		Commit: "0123456789abcdef0123456789abcdef01234567",
	})
	commit.FixPlan = fixPlan("Revoke the key")

	staged := tokenhound.Location{Target: repo, Kind: tokenhound.LocationStaged, Path: "src/b.go", Line: 4}
	two := ghaLive()
	two.Locations = append(two.Locations, staged)

	other := liveF("th_0000000000000006", "anthropic", 220,
		tokenhound.Location{Target: repo, Kind: tokenhound.LocationSurface, Path: "~/.claude.json", SurfaceID: "claude-code", Field: "env"},
		tokenhound.Location{Target: repo, Kind: tokenhound.LocationImage, Path: "app/.env", Layer: "sha256:abc"},
		tokenhound.Location{Target: repo, Kind: tokenhound.LocationImage, Path: "app/.env"},
		tokenhound.Location{Target: repo, Kind: tokenhound.LocationArchive, Path: "dist.zip!/conf/.env", Line: 2},
		tokenhound.Location{Target: repo, Kind: tokenhound.LocationNotebook, Path: "nb.ipynb", Line: 5, Cell: 3},
		tokenhound.Location{Target: stdin, Kind: tokenhound.LocationStdin, Path: "-", Line: 1},
	)
	none := liveF("th_0000000000000007", "openai", 10)
	noDollars := liveF("th_0000000000000008", "openai", 0, fileLoc("d.env", 1))
	noDollars.DollarsAtRiskPerDay = nil

	sup := ghaLive()
	sup.Suppressed, sup.SuppressionReason = true, "test_key"

	esc := liveF("th_0000000000000009", "weird", 1234.5, fileLoc("we%ird:a,b\r\nc.env", 2))
	esc.Redacted = "we%ir...\r\n:, (12)"
	esc.FixPlan = fixPlan("Revoke 100% now:\nthen, \xc3\xa9 rotate")
	escR := ghaReport(esc)
	escR.Providers["weird"] = tokenhound.ProviderInfo{Name: "Acme, Inc: 100%"}

	baselined := ghaLive()
	baselined.NewVsBaseline = boolp(false)
	fresh := ghaLive()
	fresh.ID = "th_000000000000000a"
	fresh.NewVsBaseline = boolp(true)

	return map[string]ghaCase{
		"live":            {r: ghaReport(ghaLive())},
		"unverified-high": {r: ghaReport(unverHigh)},
		"unverified-low":  {r: ghaReport(unverLow, rate)},
		"dead":            {r: ghaReport(deadF("th_000000000000000b"))},
		"history":         {r: ghaReport(commit)},
		"two-locations":   {r: ghaReport(two)},
		"other-kinds":     {r: ghaReport(other, none, noDollars)},
		"suppressed":      {r: ghaReport(sup, ghaLive())},
		"escaping":        {r: escR},
		"new-only":        {r: ghaReport(baselined, fresh), opts: GHAOptions{NewOnly: true}},
		"new-only-off":    {r: ghaReport(baselined, fresh)},
		"findings":        {r: findingsReport()},
	}
}

func renderGHAT(t *testing.T, r *tokenhound.Report, opts GHAOptions) string {
	t.Helper()
	var buf bytes.Buffer
	if err := GHA(&buf, r, opts); err != nil {
		t.Fatal(err)
	}
	for i, c := range buf.Bytes() {
		if c >= 0x80 || c == 0x1b || (c < 0x20 && c != '\n') {
			t.Fatalf("byte %d is 0x%02x, want printable ASCII", i, c)
		}
	}
	return buf.String()
}

func TestGHAGoldens(t *testing.T) {
	for name, c := range ghaCases() {
		t.Run(name, func(t *testing.T) {
			golden(t, "gha-"+name+".txt.golden", renderGHAT(t, c.r, c.opts))
		})
	}
}

func TestGHALines(t *testing.T) {
	c := ghaCases()
	tests := []struct {
		name string
		want []string
	}{
		{"live", []string{"::error file=src/a.go,line=3,col=5,title=Live OpenAI key ($2%2C880/day at risk)::sk-pro...a1b2 (51). Fix: Revoke the key.\n"}},
		{"unverified-high", []string{"::warning file=.env,line=7,title=Unverified Groq key (potential $95/day)::gsk_ab...cdef (56). Fix: Revoke the key.\n"}},
		{"unverified-low", []string{
			"::notice file=b.env,line=1,title=Unverified Groq key::gsk_ab...cdef (56).\n",
			"::notice file=c.env,title=Unverified Groq key (potential $40/day)::gsk_ab...cdef (56).\n",
		}},
		{"dead", []string{"::notice file=old/key.txt,line=4,title=Dead OpenAI key::sk-pro...dead (164).\n"}},
		{"history", []string{"::error title=Live OpenAI key ($50/day at risk)::sk-pro...a1b2 (164) in commit 0123456789ab config/old.env:9. Fix: Revoke the key.\n"}},
		{"two-locations", []string{
			"::error file=src/a.go,line=3,col=5,title=Live OpenAI key ($2%2C880/day at risk)::sk-pro...a1b2 (51). Fix: Revoke the key.\n",
			"::error file=src/b.go,line=4,title=Live OpenAI key ($2%2C880/day at risk)::sk-pro...a1b2 (51). Fix: Revoke the key.\n",
		}},
		{"other-kinds", []string{
			"::error title=Live Anthropic key ($220/day at risk)::sk-pro...a1b2 (164) in surface claude-code ~/.claude.json.\n",
			"::error title=Live Anthropic key ($220/day at risk)::sk-pro...a1b2 (164) in image layer sha256:abc app/.env.\n",
			"::error title=Live Anthropic key ($220/day at risk)::sk-pro...a1b2 (164) in image app/.env.\n",
			"::error title=Live Anthropic key ($220/day at risk)::sk-pro...a1b2 (164) in dist.zip!/conf/.env:2.\n",
			"::error title=Live Anthropic key ($220/day at risk)::sk-pro...a1b2 (164) in nb.ipynb:5.\n",
			"::error title=Live Anthropic key ($220/day at risk)::sk-pro...a1b2 (164) in stdin:1.\n",
			"::error title=Live OpenAI key ($10/day at risk)::sk-pro...a1b2 (164).\n",
			"::error file=d.env,line=1,title=Live OpenAI key::sk-pro...a1b2 (164).\n",
		}},
		{"suppressed", []string{"::error file=src/a.go,line=3,col=5,title=Live OpenAI key ($2%2C880/day at risk)::sk-pro...a1b2 (51). Fix: Revoke the key.\n"}},
		{"escaping", []string{"::error file=we%25ird%3Aa%2Cb%0D%0Ac.env,line=2,title=Live Acme%2C Inc%3A 100%25 key ($1%2C234.50/day at risk)::we%25ir...%0D%0A:, (12). Fix: Revoke 100%25 now:%0Athen, ? rotate.\n"}},
		{"new-only", []string{
			"::notice file=src/a.go,line=3,col=5,title=Live OpenAI key ($2%2C880/day at risk)::sk-pro...a1b2 (51). Fix: Revoke the key.\n",
			"::error file=src/a.go,line=3,col=5,title=Live OpenAI key ($2%2C880/day at risk)::sk-pro...a1b2 (51). Fix: Revoke the key.\n",
		}},
		{"new-only-off", []string{
			"::error file=src/a.go,line=3,col=5,title=Live OpenAI key ($2%2C880/day at risk)::sk-pro...a1b2 (51). Fix: Revoke the key.\n",
			"::error file=src/a.go,line=3,col=5,title=Live OpenAI key ($2%2C880/day at risk)::sk-pro...a1b2 (51). Fix: Revoke the key.\n",
		}},
	}
	for _, tc := range tests {
		got := renderGHAT(t, c[tc.name].r, c[tc.name].opts)
		if want := strings.Join(tc.want, ""); got != want {
			t.Errorf("%s:\n got %q\nwant %q", tc.name, got, want)
		}
	}
}

// TestGHAColumnWithoutLine: col is written only with line.
func TestGHAColumnWithoutLine(t *testing.T) {
	l := fileLoc("e.env", 0)
	l.Column = 5
	got := renderGHAT(t, ghaReport(liveF("th_000000000000000c", "openai", 10, l)), GHAOptions{})
	if want := "::error file=e.env,title=Live OpenAI key ($10/day at risk)::sk-pro...a1b2 (164).\n"; got != want {
		t.Errorf("got %q\nwant %q", got, want)
	}
}

func TestGHAEmpty(t *testing.T) {
	sup := ghaLive()
	sup.Suppressed = true
	for name, r := range map[string]*tokenhound.Report{
		"clean": cleanReport(), "no-targets": {Meta: meta(0, 0)}, "all-suppressed": ghaReport(sup),
	} {
		if got := renderGHAT(t, r, GHAOptions{}); got != "" {
			t.Errorf("%s rendered %q", name, got)
		}
		var buf bytes.Buffer
		if err := Render(&buf, FormatGHA, r); err != nil || buf.Len() != 0 {
			t.Errorf("%s: Render = %q, %v", name, buf.String(), err)
		}
	}
}

func TestGHAErrors(t *testing.T) {
	var buf bytes.Buffer
	if err := GHA(&buf, nil, GHAOptions{}); !errors.Is(err, ErrNilReport) {
		t.Errorf("nil report: %v", err)
	}
	if err := GHA(failWriter{}, ghaReport(ghaLive()), GHAOptions{}); !errors.Is(err, ErrWrite) {
		t.Errorf("write failure: %v", err)
	}
	if err := Render(failWriter{}, FormatGHA, ghaReport(ghaLive())); !errors.Is(err, ErrWrite) {
		t.Errorf("Render write failure: %v", err)
	}
}

// TestGHARenderZeroOptions: Render and RenderWith use zero GHAOptions, so a baselined
// finding keeps its level.
func TestGHARenderZeroOptions(t *testing.T) {
	c := ghaCases()["new-only"]
	var a, b bytes.Buffer
	if err := Render(&a, FormatGHA, c.r); err != nil {
		t.Fatal(err)
	}
	if err := RenderWith(&b, FormatGHA, c.r, TerminalOptions{Plain: true, Color: true}); err != nil {
		t.Fatal(err)
	}
	want := renderGHAT(t, c.r, GHAOptions{})
	if a.String() != want || b.String() != want {
		t.Errorf("Render = %q, RenderWith = %q, want %q", a.String(), b.String(), want)
	}
}

func TestGHAPure(t *testing.T) {
	for name, c := range ghaCases() {
		before, err := json.Marshal(c.r)
		if err != nil {
			t.Fatal(err)
		}
		if a, b := renderGHAT(t, c.r, c.opts), renderGHAT(t, c.r, c.opts); a != b {
			t.Errorf("%s not deterministic", name)
		}
		if after, _ := json.Marshal(c.r); !bytes.Equal(before, after) {
			t.Errorf("%s: rendering changed the Report", name)
		}
	}
}

// TestGHALeak: the gha output never holds more of a key than its redacted form (AD-3).
func TestGHALeak(t *testing.T) {
	const key = "sk-proj-abcdefghijklmnopqrstuvwxyz0123456789TOKENHOUNDTEST"
	for name, c := range ghaCases() {
		for i := range c.r.Findings {
			c.r.Findings[i].Redacted = "sk-pro...TEST (58)"
		}
		out := renderGHAT(t, c.r, c.opts)
		for i := 0; i+11 <= len(key); i++ {
			if strings.Contains(out, key[i:i+11]) {
				t.Fatalf("%s leaks %q", name, key[i:i+11])
			}
		}
	}
}

func TestRenderWithPassesNewOnlyToGHA(t *testing.T) {
	r := ghaCases()["new-only"].r
	var plain, newOnly bytes.Buffer
	if err := RenderWith(&plain, FormatGHA, r, TerminalOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := RenderWith(&newOnly, FormatGHA, r, TerminalOptions{NewOnly: true}); err != nil {
		t.Fatal(err)
	}
	var want bytes.Buffer
	if _, err := want.WriteString(renderGHA(r, GHAOptions{NewOnly: true})); err != nil {
		t.Fatal(err)
	}
	if newOnly.String() != want.String() || plain.String() == newOnly.String() {
		t.Errorf("RenderWith did not pass NewOnly to the gha reporter")
	}
}
