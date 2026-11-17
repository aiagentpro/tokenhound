package report

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"math/big"
	"strconv"
	"strings"

	tokenhound "github.com/aiagentpro/tokenhound"
)

// formulaMetered is the dollars_method.formula of a metered figure, as the spend
// enricher writes it. Only a metered figure gets a How line; dead and data-access
// figures are 0 by rule.
const formulaMetered = "min(limit_per_min x unit_price_usd x 1440 / price_unit_size, cap_usd_per_day)"

// fixEnvelope is the JSON output of `tokenhound fix --format json`. The field order is
// fixed by this struct.
type fixEnvelope struct {
	SchemaVersion int                      `json:"schema_version"`
	ID            string                   `json:"id"`
	Provider      string                   `json:"provider"`
	Status        tokenhound.Status        `json:"status"`
	Redacted      string                   `json:"redacted"`
	FixPlan       tokenhound.FixPlanResult `json:"fix_plan"`
}

// RenderFix writes the fix plan of finding f (plan, as tokenhound.FixPlan returns it)
// in format: "terminal" prints a header (status word, provider, redacted key and
// dollars per day), the How line of a metered dollars figure and the numbered steps,
// with each command on its own unindented line; "json" prints fixEnvelope. r supplies
// the provider name and the verification mode. Every string from r, f and plan is
// reduced to printable ASCII, and only redacted forms are printed. Only opts.Color is
// read. The output is a pure function of its arguments.
func RenderFix(w io.Writer, format string, r *tokenhound.Report, f tokenhound.Finding, plan tokenhound.FixPlanResult, opts TerminalOptions) error {
	if r == nil {
		return ErrNilReport
	}
	var (
		b   []byte
		err error
	)
	switch format {
	case FormatJSON:
		b, err = fixJSON(f, plan)
	case FormatTerminal:
		b = []byte(fixTerminal(r, f, plan, palette{on: opts.Color}))
	default:
		return fmt.Errorf("%w: %q", ErrUnknownFormat, ascii(format))
	}
	if err != nil {
		return err
	}
	if _, err := w.Write(b); err != nil {
		return fmt.Errorf("%w: %w", ErrWrite, err)
	}
	return nil
}

func fixJSON(f tokenhound.Finding, plan tokenhound.FixPlanResult) ([]byte, error) {
	env := fixEnvelope{
		SchemaVersion: tokenhound.SchemaVersion,
		ID:            f.ID,
		Provider:      f.Provider,
		Status:        f.Status,
		Redacted:      f.Redacted,
		FixPlan:       plan,
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(env); err != nil {
		return nil, fmt.Errorf("report: encode json: %w", err)
	}
	return asciiJSON(unescapeHTML(buf.Bytes())), nil
}

// fixTerminal is the terminal fix plan:
//
//	LIVE  OpenAI  sk-pro...a1b2 (51)  $2,880/day
//	How: 200,000 tokens/min x $10 per 1,000,000 tokens x 1,440 = $2,880/day (tier-1, verified)
//
//	1. Revoke the key
//	   detail line
//	   https://...
//	   - path:line
//	command
func fixTerminal(r *tokenhound.Report, f tokenhound.Finding, plan tokenhound.FixPlanResult, c palette) string {
	var b strings.Builder
	line := func(s string) { b.WriteString(s + "\n") }

	word := statusWord(f.Status)
	if r.Meta.Verification == tokenhound.VerificationOff && f.Status == tokenhound.StatusNotVerified {
		word = fixWordOffline
	}
	head := c.status(f.Status, word) + "  " + providerName(r, f.Provider) + "  " + ascii(f.Redacted)
	if d := dollarsCell(f); d != "-" {
		head += "  " + d
	}
	line(head)
	if how := howLine(f); how != "" {
		line(how)
	}
	for _, s := range plan.Steps {
		line("")
		line(strconv.Itoa(s.N) + ". " + ascii(s.Title))
		if s.Detail != "" {
			for _, d := range strings.Split(s.Detail, "\n") {
				d = ascii(d)
				if strings.HasPrefix(d, "regex:") || strings.HasPrefix(d, "git ") {
					line(d)
				} else {
					line("   " + d)
				}
			}
		}
		if s.URL != "" {
			line("   " + ascii(s.URL))
		}
		for _, l := range s.Locations {
			line("   - " + locationText(l))
		}
		if s.Command != "" {
			line(ascii(s.Command))
		}
	}
	return b.String()
}

// howLine explains a metered dollars figure, for example
//
//	How: 200,000 tokens/min x $10 per 1,000,000 tokens x 1,440 = $2,880/day (tier-1, verified)
//
// It is "" unless f has a dollars_method with the metered formula and a dollars or
// potential dollars figure. The figure is the finding's own, prefixed "potential" for
// an unverified key; ", capped at $X/day" is added when the uncapped product exceeds
// the tier cap.
func howLine(f tokenhound.Finding) string {
	m := f.DollarsMethod
	if m == nil || m.Formula != formulaMetered {
		return ""
	}
	amount, prefix := f.DollarsAtRiskPerDay, ""
	if f.Status.Class() == tokenhound.ClassUnverified {
		amount, prefix = f.PotentialDollarsAtRiskPerDay, "potential "
	}
	if amount == nil {
		return ""
	}
	unit := ascii(m.LimitUnit)
	s := "How: " + thousandsInt(m.LimitPerMin) + " " + unit + "/min x $" + decimal(float64(m.UnitPriceUSD))
	if m.PriceUnitSize > 1 {
		s += " per " + thousandsInt(m.PriceUnitSize) + " " + unit
	}
	s += " x 1,440 = " + prefix + usd(cents(amount)) + "/day"
	if capped(m) {
		s += ", capped at " + usd(cents(m.CapUSDPerDay)) + "/day"
	}
	source := "verified"
	if m.Assumed {
		source = "assumed tier"
	}
	return s + " (" + ascii(m.Tier) + ", " + source + ")"
}

// capped reports whether limit x price x 1440 / size exceeds the tier cap.
func capped(m *tokenhound.DollarsMethod) bool {
	if m.CapUSDPerDay == nil {
		return false
	}
	price, ok1 := rat(float64(m.UnitPriceUSD))
	capRat, ok2 := rat(float64(*m.CapUSDPerDay))
	if !ok1 || !ok2 {
		return false
	}
	raw := new(big.Rat).Mul(new(big.Rat).SetInt64(m.LimitPerMin), big.NewRat(1440, 1))
	raw.Mul(raw, price)
	if m.PriceUnitSize > 1 {
		raw.Quo(raw, big.NewRat(m.PriceUnitSize, 1))
	}
	return raw.Cmp(capRat) > 0
}

// rat is the exact value of the shortest decimal that prints v.
func rat(v float64) (*big.Rat, bool) {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return nil, false
	}
	return new(big.Rat).SetString(strconv.FormatFloat(v, 'f', -1, 64))
}

// fixWordOffline replaces UNVER in the fix plan header of a run with verification
// off. The scan summary always prints UNVER.
const fixWordOffline = "NOT VERIFIED"

// decimal is v in its shortest decimal form with thousands separators, for example
// 10, 0.004 or 1,250.5.
func decimal(v float64) string {
	if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
		return "0"
	}
	whole, frac, _ := strings.Cut(strconv.FormatFloat(v, 'f', -1, 64), ".")
	s := groupDigits(whole)
	if frac != "" {
		s += "." + frac
	}
	return s
}

// thousandsInt is n with comma separators, for example 200,000.
func thousandsInt(n int64) string {
	if n < 0 {
		return "-" + groupDigits(strconv.FormatInt(-n, 10))
	}
	return groupDigits(strconv.FormatInt(n, 10))
}

// groupDigits puts a comma every three digits of a run of digits.
func groupDigits(digits string) string {
	var b strings.Builder
	for i, ch := range digits {
		if i > 0 && (len(digits)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(ch)
	}
	return b.String()
}
