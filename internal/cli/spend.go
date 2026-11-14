package cli

import (
	"bytes"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/aiagentpro/tokenhound/internal/registry"
)

// spendRow is one tier of one provider in `tokenhound providers --spend`. Money is
// dollars with two decimals; UnitPriceUSD is the price of PriceUnitSize limit units.
type spendRow struct {
	Provider          string          `json:"provider"`
	Kind              string          `json:"spend_kind"`
	Tier              string          `json:"tier"`
	Default           bool            `json:"default_tier"`
	Name              string          `json:"name"`
	LimitPerMin       int64           `json:"limit_per_min"`
	LimitUnit         string          `json:"limit_unit"`
	Model             string          `json:"model"`
	UnitPriceUSD      registry.Cents  `json:"unit_price_usd"`
	PriceUnitSize     int64           `json:"price_unit_size"`
	SpendCapUSDPerDay *registry.Cents `json:"spend_cap_usd_per_day,omitempty"`
	AsOf              string          `json:"as_of"`
	SourceURL         string          `json:"source_url"`
}

type spendOutput struct {
	Spend []spendRow `json:"spend"`
}

// spendRows lists every tier of every provider, sorted by provider id then tier id.
func spendRows(reg *registry.Registry) []spendRow {
	rows := []spendRow{}
	for _, s := range reg.SpendEntries() { // sorted by provider id
		start := len(rows)
		for _, t := range s.Tiers {
			rows = append(rows, spendRow{
				Provider: s.Provider, Kind: s.Kind(), Tier: t.ID, Default: t.ID == s.DefaultTier,
				Name: t.Name, LimitPerMin: t.LimitPerMin, LimitUnit: t.LimitUnit, Model: t.Model,
				UnitPriceUSD: t.UnitPriceUSD, PriceUnitSize: t.UnitSize(),
				SpendCapUSDPerDay: t.SpendCapUSDPerDay, AsOf: s.AsOf, SourceURL: s.SourceURL,
			})
		}
		part := rows[start:]
		sortSpend(part)
	}
	return rows
}

func sortSpend(rows []spendRow) {
	slices.SortFunc(rows, func(a, b spendRow) int { return strings.Compare(a.Tier, b.Tier) })
}

func (a *app) writeSpend(reg *registry.Registry) error {
	rows := spendRows(reg)
	if a.format == formatJSON {
		return writeJSON(a.stdout, spendOutput{Spend: rows})
	}
	var buf bytes.Buffer
	tw := tabwriter.NewWriter(&buf, 0, 0, 2, ' ', 0)
	writeRow := func(cells ...string) {
		for i, c := range cells {
			cells[i] = asciiText(strings.NewReplacer("\t", " ", "\n", " ").Replace(c))
		}
		_, _ = tw.Write([]byte(strings.Join(cells, "\t") + "\n"))
	}
	writeRow("PROVIDER", "TIER", "LIMIT/MIN", "UNIT", "MODEL", "PRICE USD", "PER", "CAP USD/DAY", "AS OF")
	for _, r := range rows {
		tier := r.Tier
		if r.Default {
			tier += "*"
		}
		capText := "-"
		if r.SpendCapUSDPerDay != nil {
			capText = r.SpendCapUSDPerDay.String()
		}
		writeRow(r.Provider, tier, strconv.FormatInt(r.LimitPerMin, 10), r.LimitUnit, r.Model,
			r.UnitPriceUSD.String(), strconv.FormatInt(r.PriceUnitSize, 10), capText, r.AsOf)
	}
	_ = tw.Flush() // writes to a bytes.Buffer, which never fails
	buf.WriteString("* default tier. Prices and limits are unconfirmed estimates; see docs/spend.md.\n")
	return writeOut(a.stdout, buf.Bytes())
}
