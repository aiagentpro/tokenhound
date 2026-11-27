package enrich

import (
	"context"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/aiagentpro/tokenhound/internal/ownership"
	"github.com/aiagentpro/tokenhound/internal/registry"
	"github.com/aiagentpro/tokenhound/pkg/model"
	regdata "github.com/aiagentpro/tokenhound/registry"
)

const testProvider = `id: acme
name: Acme
docs_url: https://acme.example.com/docs
revoke_url: https://acme.example.com/keys
rotate_doc: https://acme.example.com/rotate
usage_url: https://acme.example.com/usage
patterns:
  - name: key
    regex: '\bac-[a-z0-9]{32}\b'
    confidence: high
`

const testSpend = `provider: acme
as_of: "2026-11-13"
source_url: https://acme.example.com/pricing
default_tier: tier-2
tiers:
  - id: tier-1
    name: Tier 1
    limit_per_min: 1000000
    limit_unit: tokens
    model: "acme-big"
    unit_price_usd: 15.00
    price_unit_size: 1000000
    spend_cap_usd_per_day: 100.00
  - id: tier-2
    name: Tier 2
    limit_per_min: 200000
    limit_unit: tokens
    model: "acme-big"
    unit_price_usd: 10.00
    price_unit_size: 1000000
  - id: calls
    name: Calls
    limit_per_min: 7
    limit_unit: requests
    model: "acme-image"
    unit_price_usd: 0.05
  - id: odd
    name: Odd
    limit_per_min: 3
    limit_unit: requests
    model: "acme-odd"
    unit_price_usd: 0.33
`

const dataProvider = `id: logs
name: Logs
docs_url: https://logs.example.com/docs
revoke_url: https://logs.example.com/keys
rotate_doc: https://logs.example.com/rotate
usage_url: https://logs.example.com/usage
patterns:
  - name: key
    regex: '\blg-[a-z0-9]{32}\b'
    confidence: high
`

const dataSpend = `provider: logs
as_of: "2026-11-13"
source_url: https://logs.example.com/pricing
spend_kind: data-access
data_access_note: Stores traces only; no metered model spend.
default_tier: default
tiers:
  - id: default
    name: Default
    limit_per_min: 600
    limit_unit: requests
    model: "n/a"
    unit_price_usd: 0.00
`

func testRegistry(t *testing.T) *registry.Registry {
	t.Helper()
	read := func(name string) *fstest.MapFile {
		b, err := regdata.FS.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		return &fstest.MapFile{Data: b}
	}
	fsys := fstest.MapFS{
		"snapshot.yaml":        read("snapshot.yaml"),
		"schema/provider.json": read("schema/provider.json"),
		"schema/spend.json":    read("schema/spend.json"),
		"providers/acme.yaml":  {Data: []byte(testProvider)},
		"providers/logs.yaml":  {Data: []byte(dataProvider)},
		"providers/none.yaml":  {Data: []byte(testProvider[:0] + "id: none\n" + testProvider[len("id: acme\n"):])},
		"spend/acme.yaml":      {Data: []byte(testSpend)},
		"spend/logs.yaml":      {Data: []byte(dataSpend)},
	}
	reg, _, err := registry.Load(fsys)
	if err != nil {
		t.Fatal(err)
	}
	return reg
}

func enrichOne(t *testing.T, f model.Finding) model.Finding {
	t.Helper()
	e, err := mustFactory(t)(Options{Registry: testRegistry(t)})
	if err != nil {
		t.Fatal(err)
	}
	e.Enrich(context.Background(), &f)
	return f
}

func mustFactory(t *testing.T) Factory {
	t.Helper()
	f, ok := Lookup(Spend)
	if !ok {
		t.Fatal("spend enricher not registered")
	}
	return f
}

func liveFinding(provider string, ev *model.VerifyEvidence) model.Finding {
	return model.Finding{Provider: provider, Status: model.StatusLive, Verified: true, VerifyEvidence: ev}
}

func usd(v model.USD) *model.USD { return &v }

func TestEnrichTable(t *testing.T) {
	tests := []struct {
		name       string
		in         model.Finding
		wantDollar *model.USD
		wantPot    *model.USD
		wantTier   string
		wantSource string
		assumed    bool
		limit      int64
		limitSrc   string
		formula    string
		cap        *model.USD
	}{
		{
			name:       "verified tier",
			in:         liveFinding("acme", &model.VerifyEvidence{Tier: "tier-2"}),
			wantDollar: usd(2880), wantTier: "tier-2", wantSource: "verified", limit: 200000, limitSrc: "tier",
			formula: formulaMetered,
		},
		{
			name:       "verified tier matched by name with spaces",
			in:         liveFinding("acme", &model.VerifyEvidence{Tier: "Tier 1"}),
			wantDollar: usd(100), wantTier: "tier-1", wantSource: "verified", limit: 1000000, limitSrc: "tier",
			formula: formulaMetered, cap: usd(100),
		},
		{
			name:       "cap binds",
			in:         liveFinding("acme", &model.VerifyEvidence{Tier: "tier-1"}),
			wantDollar: usd(100), wantTier: "tier-1", wantSource: "verified", limit: 1000000, limitSrc: "tier",
			formula: formulaMetered, cap: usd(100),
		},
		{
			name:       "no evidence uses default tier and assumes",
			in:         liveFinding("acme", nil),
			wantDollar: usd(2880), wantTier: "tier-2", wantSource: "default", assumed: true, limit: 200000, limitSrc: "tier",
			formula: formulaMetered,
		},
		{
			name:       "unknown tier uses default tier and assumes",
			in:         liveFinding("acme", &model.VerifyEvidence{Tier: "platinum"}),
			wantDollar: usd(2880), wantTier: "tier-2", wantSource: "default", assumed: true, limit: 200000, limitSrc: "tier",
			formula: formulaMetered,
		},
		{
			name: "verified limit beats tier default",
			in: liveFinding("acme", &model.VerifyEvidence{
				Tier:   "tier-2",
				Limits: map[string]string{"x-ratelimit-limit-tokens": "100000", "x-ratelimit-remaining-tokens": "5", "x-ratelimit-limit-requests": "9"},
			}),
			wantDollar: usd(1440), wantTier: "tier-2", wantSource: "verified", limit: 100000, limitSrc: "verified",
			formula: formulaMetered,
		},
		{
			name:       "non numeric and wrong unit limits are ignored",
			in:         liveFinding("acme", &model.VerifyEvidence{Tier: "tier-2", Limits: map[string]string{"x-ratelimit-limit-tokens": "lots", "x-ratelimit-limit-requests": "9"}}),
			wantDollar: usd(2880), wantTier: "tier-2", wantSource: "verified", limit: 200000, limitSrc: "tier",
			formula: formulaMetered,
		},
		{
			name:       "request tier price per one unit",
			in:         liveFinding("acme", &model.VerifyEvidence{Tier: "calls"}),
			wantDollar: usd(504), wantTier: "calls", wantSource: "verified", limit: 7, limitSrc: "tier",
			formula: formulaMetered, // 7 x 0.05 x 1440
		},
		{
			name:       "rounding half away from zero at the cent",
			in:         liveFinding("acme", &model.VerifyEvidence{Tier: "odd"}),
			wantDollar: usd(1425.6), wantTier: "odd", wantSource: "verified", limit: 3, limitSrc: "tier",
			formula: formulaMetered, // 3 x 0.33 x 1440 = 1425.60
		},
		{
			name:       "dead key is zero",
			in:         model.Finding{Provider: "acme", Status: model.StatusDead, Verified: true},
			wantDollar: usd(0), wantTier: "tier-2", wantSource: "default", assumed: true, limit: 200000, limitSrc: "tier",
			formula: formulaDead,
		},
		{
			name:    "unverified gets potential only",
			in:      model.Finding{Provider: "acme", Status: model.StatusNotVerified},
			wantPot: usd(2880), wantTier: "tier-2", wantSource: "default", assumed: true, limit: 200000, limitSrc: "tier",
			formula: formulaMetered,
		},
		{
			name:    "rate limited is unverified",
			in:      model.Finding{Provider: "acme", Status: model.StatusRateLimited},
			wantPot: usd(2880), wantTier: "tier-2", wantSource: "default", assumed: true, limit: 200000, limitSrc: "tier",
			formula: formulaMetered,
		},
		{
			name:       "data-access live is zero",
			in:         liveFinding("logs", nil),
			wantDollar: usd(0), wantTier: "default", wantSource: "default", assumed: true, limit: 600, limitSrc: "tier",
			formula: formulaDataAccess,
		},
		{
			name:    "data-access unverified is zero potential",
			in:      model.Finding{Provider: "logs", Status: model.StatusUnknown},
			wantPot: usd(0), wantTier: "default", wantSource: "default", assumed: true, limit: 600, limitSrc: "tier",
			formula: formulaDataAccess,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := enrichOne(t, tt.in)
			if !eqUSD(got.DollarsAtRiskPerDay, tt.wantDollar) || !eqUSD(got.PotentialDollarsAtRiskPerDay, tt.wantPot) {
				t.Errorf("dollars = %v potential = %v, want %v and %v", show(got.DollarsAtRiskPerDay), show(got.PotentialDollarsAtRiskPerDay), show(tt.wantDollar), show(tt.wantPot))
			}
			m := got.DollarsMethod
			if m == nil {
				t.Fatal("no dollars_method")
			}
			if m.Tier != tt.wantTier || m.TierSource != tt.wantSource || m.Assumed != tt.assumed ||
				m.LimitPerMin != tt.limit || m.LimitSource != tt.limitSrc || m.Formula != tt.formula ||
				m.SpendAsOf != "2026-11-13" || m.Model == "" || m.LimitUnit == "" || m.PriceUnitSize < 1 {
				t.Errorf("method = %+v", *m)
			}
			if !eqUSD(m.CapUSDPerDay, tt.cap) {
				t.Errorf("cap = %v, want %v", show(m.CapUSDPerDay), show(tt.cap))
			}
		})
	}
}

func eqUSD(a, b *model.USD) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func show(v *model.USD) string {
	if v == nil {
		return "nil"
	}
	b, _ := v.MarshalJSON()
	return string(b)
}

func TestEvidenceLimitFilters(t *testing.T) {
	for name, tt := range map[string]struct {
		limits map[string]string
		want   int64
		ok     bool
	}{
		"mixed case key":   {map[string]string{"X-RateLimit-Limit-Tokens": "500"}, 500, true},
		"day window":       {map[string]string{"x-ratelimit-limit-tokens-day": "500"}, 0, false},
		"hour window":      {map[string]string{"x-ratelimit-limit-requests-hour": "500"}, 0, false},
		"above schema max": {map[string]string{"x-ratelimit-limit-tokens": "9000000000000000000"}, 0, false},
		"reset ignored":    {map[string]string{"x-ratelimit-reset-tokens-limit": "5"}, 0, false},
	} {
		unit := "tokens"
		if strings.Contains(name, "hour") {
			unit = "requests"
		}
		got, ok := evidenceLimit(tt.limits, unit)
		if got != tt.want || ok != tt.ok {
			t.Errorf("%s: got %d %v, want %d %v", name, got, ok, tt.want, tt.ok)
		}
	}
}

func TestEnrichSetsTierScopesOrgFromEvidenceOnlyForLive(t *testing.T) {
	ev := &model.VerifyEvidence{Tier: "tier-1", Org: "org-x", Scopes: []string{"read", "write"}}
	got := enrichOne(t, liveFinding("acme", ev))
	if got.Tier != "tier-1" || got.Org != "org-x" || len(got.Scopes) != 2 {
		t.Errorf("tier/org/scopes = %q %q %v", got.Tier, got.Org, got.Scopes)
	}
	got.Scopes[0] = "changed"
	if ev.Scopes[0] != "read" {
		t.Error("scopes alias the verify evidence")
	}
	// A live key with no tier evidence gets the registry default tier.
	if f := enrichOne(t, liveFinding("acme", &model.VerifyEvidence{})); f.Tier != "tier-2" {
		t.Errorf("default tier = %q", f.Tier)
	}
	// An unrecognised tier is kept as seen, while pricing uses the default.
	if f := enrichOne(t, liveFinding("acme", &model.VerifyEvidence{Tier: "platinum"})); f.Tier != "platinum" || f.DollarsMethod.Tier != "tier-2" {
		t.Errorf("tier = %q method tier = %q", f.Tier, f.DollarsMethod.Tier)
	}
	// Dead and unverified findings take nothing from evidence.
	d := enrichOne(t, model.Finding{Provider: "acme", Status: model.StatusDead, VerifyEvidence: ev})
	if d.Tier != "" || d.Org != "" || d.Scopes != nil {
		t.Errorf("dead finding got %q %q %v", d.Tier, d.Org, d.Scopes)
	}
}

func TestEnrichSkips(t *testing.T) {
	for name, f := range map[string]model.Finding{
		"suppressed":       {Provider: "acme", Status: model.StatusNotVerified, Suppressed: true},
		"no spend entry":   {Provider: "none", Status: model.StatusLive},
		"unknown provider": {Provider: "ghost", Status: model.StatusLive},
	} {
		t.Run(name, func(t *testing.T) {
			got := enrichOne(t, f)
			if got.DollarsMethod != nil || got.DollarsAtRiskPerDay != nil || got.PotentialDollarsAtRiskPerDay != nil || got.Tier != "" {
				t.Errorf("finding was enriched: %+v", got)
			}
		})
	}
	// Without a registry the stage changes nothing.
	e, _ := mustFactory(t)(Options{})
	f := liveFinding("acme", nil)
	e.Enrich(context.Background(), &f)
	if f.DollarsMethod != nil {
		t.Error("enriched without a registry")
	}
}

func TestSpendOwnership(t *testing.T) {
	e, err := mustFactory(t)(Options{Registry: testRegistry(t)})
	if err != nil {
		t.Fatal(err)
	}
	for _, status := range []model.Status{model.StatusLive, model.StatusDead, model.StatusNotVerified} {
		before := ownership.Full()
		before.Provider = "acme"
		before.Status = status
		before.Suppressed = false
		after := before
		e.Enrich(context.Background(), &after)
		if changed := ownership.Changed(before, after, ownership.Enrich); len(changed) != 0 {
			t.Errorf("status %s: enrich changed fields it does not own: %v", status, changed)
		}
	}
}

func TestEnrichEmbeddedEveryProvider(t *testing.T) {
	reg, _, err := registry.Default()
	if err != nil {
		t.Fatal(err)
	}
	e, _ := mustFactory(t)(Options{Registry: reg})
	for _, p := range reg.Providers() {
		f := model.Finding{Provider: p.ID, Status: model.StatusNotVerified}
		e.Enrich(context.Background(), &f)
		if f.PotentialDollarsAtRiskPerDay == nil || f.DollarsMethod == nil || f.DollarsMethod.Assumed != true {
			t.Errorf("%s: not priced: %+v", p.ID, f)
		}
	}
}

func TestExposureHandlesHugeLimits(t *testing.T) {
	got := exposure(1<<62, registry.SpendTier{UnitPriceUSD: 9999999, PriceUnitSize: 1})
	if got <= 0 {
		t.Errorf("exposure = %d", got)
	}
}

// TestEnrichUnpricedPatterns (Story 4.25): Claude Code OAuth tokens and Claude session
// keys have no metered API spend, so they get no dollars, whatever their status;
// Anthropic API keys and OpenAI sk-None- keys are still priced.
func TestEnrichUnpricedPatterns(t *testing.T) {
	reg, _, err := registry.Default()
	if err != nil {
		t.Fatal(err)
	}
	e, _ := mustFactory(t)(Options{Registry: reg})
	for _, det := range []string{"anthropic.oauth-token", "anthropic.session-key"} {
		for _, st := range []model.Status{model.StatusNotVerified, model.StatusLive, model.StatusDead} {
			f := model.Finding{Provider: "anthropic", Detector: det, Status: st}
			e.Enrich(context.Background(), &f)
			if f.DollarsMethod != nil || f.DollarsAtRiskPerDay != nil || f.PotentialDollarsAtRiskPerDay != nil || f.Tier != "" {
				t.Errorf("%s %s: priced: %+v", det, st, f)
			}
		}
	}
	for _, c := range [][2]string{{"anthropic", "anthropic.api-key"}, {"openai", "openai.none-key"}} {
		f := model.Finding{Provider: c[0], Detector: c[1], Status: model.StatusNotVerified}
		e.Enrich(context.Background(), &f)
		if f.PotentialDollarsAtRiskPerDay == nil || f.DollarsMethod == nil {
			t.Errorf("%s: not priced", c[1])
		}
	}
}
