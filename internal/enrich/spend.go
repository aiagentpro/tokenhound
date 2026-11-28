package enrich

import (
	"context"
	"math/big"
	"slices"
	"strconv"
	"strings"

	"github.com/aiagentpro/tokenhound/internal/registry"
	"github.com/aiagentpro/tokenhound/pkg/model"
)

// Spend is the name of the adapter that prices exposure from the spend registry.
const Spend = "spend"

// Formula texts written to dollars_method.formula.
const (
	formulaMetered    = "min(limit_per_min x unit_price_usd x 1440 / price_unit_size, cap_usd_per_day)"
	formulaDead       = "dead key: 0"
	formulaDataAccess = "data-access provider: no metered model spend, 0"
)

const (
	sourceVerified = "verified"
	sourceDefault  = "default"
	sourceTier     = "tier"
	minutesPerDay  = 1440
	// maxLimitPerMin bounds a limit read from a response; it matches the spend schema.
	maxLimitPerMin = 1000000000000
)

func init() {
	Register(Spend, func(o Options) (Enricher, error) { return spendEnricher{reg: o.Registry}, nil })
}

type spendEnricher struct {
	reg *registry.Registry
}

// Enrich sets Tier, Scopes and Org from verify evidence plus the spend registry
// default, and the dollar fields from the spend registry. A suppressed finding, a
// provider without a spend entry, a detector whose pattern is unpriced or a missing
// registry leaves the finding as it is. It never writes a field another stage owns.
func (e spendEnricher) Enrich(_ context.Context, f *model.Finding) {
	if e.reg == nil || f.Suppressed {
		return
	}
	if d, ok := e.reg.Detector(f.Detector); ok && d.Pattern.Unpriced {
		return
	}
	sp, ok := e.reg.Spend(f.Provider)
	if !ok {
		return
	}
	ev := f.VerifyEvidence
	if ev == nil {
		ev = &model.VerifyEvidence{}
	}
	live := f.Status == model.StatusLive

	tier, tierSource, seen := pickTier(sp, ev.Tier)
	if live {
		f.Tier = seen
		if f.Tier == "" {
			f.Tier = tier.ID
		}
		f.Org = ev.Org
		f.Scopes = slices.Clone(ev.Scopes)
	}

	limit, limitSource := tier.LimitPerMin, sourceTier
	if live {
		if v, ok := evidenceLimit(ev.Limits, tier.LimitUnit); ok {
			limit, limitSource = v, sourceVerified
		}
	}
	m := &model.DollarsMethod{
		Formula:       formulaMetered,
		Tier:          tier.ID,
		TierSource:    tierSource,
		Assumed:       tierSource != sourceVerified,
		LimitPerMin:   limit,
		LimitSource:   limitSource,
		LimitUnit:     tier.LimitUnit,
		UnitPriceUSD:  model.USD(tier.UnitPriceUSD.Float()),
		PriceUnitSize: tier.UnitSize(),
		Model:         tier.Model,
		SpendAsOf:     sp.AsOf,
	}
	if tier.SpendCapUSDPerDay != nil {
		c := model.USD(tier.SpendCapUSDPerDay.Float())
		m.CapUSDPerDay = &c
	}
	f.DollarsMethod = m

	amount := model.USD(exposure(limit, tier).Float())
	switch {
	case sp.Kind() == registry.SpendDataAccess:
		m.Formula = formulaDataAccess
		amount = 0
	case f.Status == model.StatusDead:
		m.Formula = formulaDead
		amount = 0
	}
	switch f.Status.Class() {
	case model.ClassLive:
		f.DollarsAtRiskPerDay = &amount
	case model.ClassDead:
		zero := model.USD(0)
		f.DollarsAtRiskPerDay = &zero
	default:
		f.PotentialDollarsAtRiskPerDay = &amount
	}
}

// pickTier chooses the tier of a finding. seen is the tier text verification
// reported (the matched tier id, or the raw text when no tier matches); source is
// "verified" only when that text names a registry tier.
func pickTier(sp registry.Spend, seen string) (tier registry.SpendTier, source, seenOut string) {
	if seen != "" {
		want := normalizeTier(seen)
		for _, t := range sp.Tiers {
			if normalizeTier(t.ID) == want || normalizeTier(t.Name) == want {
				return t, sourceVerified, t.ID
			}
		}
	}
	t, _ := sp.Tier(sp.DefaultTier)
	return t, sourceDefault, seen
}

func normalizeTier(s string) string {
	return strings.Join(strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return r == ' ' || r == '-' || r == '_'
	}), "-")
}

// evidenceLimit reads a per-minute limit in unit from verify_evidence.limits: the
// first key (sorted) that mentions "limit" and the unit word (token or request) but
// not "remaining" or "reset" and holds a positive integer. Provider headers named
// like x-ratelimit-limit-tokens fit; the value is taken as per minute.
func evidenceLimit(limits map[string]string, unit string) (int64, bool) {
	word := strings.TrimSuffix(unit, "s")
	keys := make([]string, 0, len(limits))
	for k := range limits {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		lk := strings.ToLower(k)
		if !strings.Contains(lk, "limit") || !strings.Contains(lk, word) {
			continue
		}
		skip := false
		for _, bad := range []string{"remaining", "reset", "day", "hour", "week", "month"} {
			skip = skip || strings.Contains(lk, bad)
		}
		if skip {
			continue
		}
		v, err := strconv.ParseInt(strings.TrimSpace(limits[k]), 10, 64)
		if err == nil && v > 0 && v <= maxLimitPerMin {
			return v, true
		}
	}
	return 0, false
}

// exposure returns min(limit x price x 1440 / unit size, cap) in whole cents,
// rounded half away from zero, using exact integer arithmetic.
func exposure(limit int64, t registry.SpendTier) registry.Cents {
	r := new(big.Rat).SetInt64(limit)
	r.Mul(r, big.NewRat(int64(t.UnitPriceUSD)*minutesPerDay, t.UnitSize()))
	r.Add(r, big.NewRat(1, 2))
	cents := new(big.Int).Quo(r.Num(), r.Denom())
	if t.SpendCapUSDPerDay != nil && cents.Cmp(big.NewInt(int64(*t.SpendCapUSDPerDay))) > 0 {
		cents = big.NewInt(int64(*t.SpendCapUSDPerDay))
	}
	if !cents.IsInt64() {
		return registry.Cents(1<<63 - 1)
	}
	return registry.Cents(cents.Int64())
}
