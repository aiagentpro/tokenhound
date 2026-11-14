package registry

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"math/big"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

// Paths and kinds of the spend registry.
const (
	spendDir        = "spend"
	spendSchemaFile = "schema/spend.json"
	spendSchemaURL  = "https://github.com/aiagentpro/tokenhound/registry/schema/spend.json"

	// SpendMetered is the default spend kind: model or API spend priced per unit.
	SpendMetered = "metered"
	// SpendDataAccess marks providers with no metered model spend; they price at zero.
	SpendDataAccess = "data-access"

	// LimitTokens and LimitRequests are the limit units a tier may use.
	LimitTokens   = "tokens"
	LimitRequests = "requests"
)

// Cents is an amount of US dollars kept as integer cents, so spend maths never
// touches a float. It is read from the number as written ("15.00", "0.5").
type Cents int64

var errCents = errors.New("registry: money is not a non-negative amount with at most two decimals")

// UnmarshalJSON reads a JSON number exactly. Anything with more than two decimals,
// a negative sign or an exponent that does not resolve to whole cents is an error.
func (c *Cents) UnmarshalJSON(b []byte) error {
	r, ok := new(big.Rat).SetString(string(bytes.TrimSpace(b)))
	if !ok || r.Sign() < 0 {
		return errCents
	}
	r.Mul(r, big.NewRat(100, 1))
	if !r.IsInt() || !r.Num().IsInt64() {
		return errCents
	}
	*c = Cents(r.Num().Int64())
	return nil
}

// MarshalJSON marshals c as a number with exactly two decimals.
func (c Cents) MarshalJSON() ([]byte, error) { return []byte(c.String()), nil }

// String formats c as dollars with two decimals, for example "15.00".
func (c Cents) String() string {
	s := strconv.FormatInt(int64(c), 10)
	if len(s) < 3 {
		s = strings.Repeat("0", 3-len(s)) + s
	}
	return s[:len(s)-2] + "." + s[len(s)-2:]
}

// Spend is one provider's spend registry file (registry/spend/<provider>.yaml).
type Spend struct {
	Provider  string `json:"provider"`
	AsOf      string `json:"as_of"`
	SourceURL string `json:"source_url"`
	// SpendKind is "metered" or "data-access"; empty means metered.
	SpendKind      string      `json:"spend_kind,omitempty"`
	DataAccessNote string      `json:"data_access_note,omitempty"`
	DefaultTier    string      `json:"default_tier"`
	Tiers          []SpendTier `json:"tiers"`
	// Source is the file the entry was loaded from.
	Source string `json:"-"`
}

// SpendTier is one rate limit tier of a provider.
type SpendTier struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	LimitPerMin int64  `json:"limit_per_min"`
	LimitUnit   string `json:"limit_unit"`
	// Model is the most expensive model reachable on the tier.
	Model string `json:"model"`
	// UnitPriceUSD is the price of PriceUnitSize limit units.
	UnitPriceUSD Cents `json:"unit_price_usd"`
	// PriceUnitSize is how many limit units UnitPriceUSD buys; 0 means 1.
	PriceUnitSize     int64  `json:"price_unit_size,omitempty"`
	SpendCapUSDPerDay *Cents `json:"spend_cap_usd_per_day,omitempty"`
}

// Kind returns the spend kind, "metered" when unset.
func (s Spend) Kind() string {
	if s.SpendKind == "" {
		return SpendMetered
	}
	return s.SpendKind
}

// Tier returns the tier with the given id.
func (s Spend) Tier(id string) (SpendTier, bool) {
	for _, t := range s.Tiers {
		if t.ID == id {
			return t, true
		}
	}
	return SpendTier{}, false
}

// UnitSize returns the number of limit units the tier price covers (at least 1).
func (t SpendTier) UnitSize() int64 {
	if t.PriceUnitSize < 1 {
		return 1
	}
	return t.PriceUnitSize
}

func (s Spend) clone() Spend {
	c := s
	c.Tiers = make([]SpendTier, len(s.Tiers))
	for i, t := range s.Tiers {
		c.Tiers[i] = t
		if t.SpendCapUSDPerDay != nil {
			v := *t.SpendCapUSDPerDay
			c.Tiers[i].SpendCapUSDPerDay = &v
		}
	}
	return c
}

// Spend returns the spend entry of a provider id or alias.
func (r *Registry) Spend(provider string) (Spend, bool) {
	if i, ok := r.byID[provider]; ok {
		provider = r.providers[i].ID
	}
	i, ok := r.spendByID[provider]
	if !ok {
		return Spend{}, false
	}
	return r.spend[i].clone(), true
}

// SpendEntries returns every spend entry, sorted by provider id.
func (r *Registry) SpendEntries() []Spend {
	out := make([]Spend, len(r.spend))
	for i, s := range r.spend {
		out[i] = s.clone()
	}
	return out
}

type loadedSpend struct {
	Spend
	file string
}

// loadSpend loads registry/spend/*.yaml when the spend directory exists. A file
// system without one (older or minimal registries) loads without spend data; the
// embedded snapshot is held to full coverage by a test.
func loadSpend(fsys fs.FS, providerIDs map[string]bool, iss *issues) []loadedSpend {
	entries, err := fs.ReadDir(fsys, spendDir)
	if err != nil {
		return nil
	}
	file := display(spendSchemaFile)
	data, ok := readFile(fsys, spendSchemaFile, file, iss)
	if !ok {
		return nil
	}
	sch, err := compileSchema(spendSchemaURL, data)
	if err != nil {
		iss.add(file, 1, rootField, "invalid JSON Schema")
		return nil
	}
	var names []string
	for _, e := range entries {
		n := e.Name()
		if e.IsDir() || strings.HasPrefix(n, "_") || strings.HasPrefix(n, ".") {
			continue
		}
		if ext := path.Ext(n); ext == ".yaml" || ext == ".yml" {
			names = append(names, path.Join(spendDir, n))
		}
	}
	slices.Sort(names)
	var out []loadedSpend
	owner := map[string]string{}
	for _, name := range names {
		s, ok := loadSpendFile(fsys, name, sch, providerIDs, iss)
		if !ok {
			continue
		}
		if f, dup := owner[s.Provider]; dup {
			iss.add(s.file, 1, "provider", "duplicate spend file for provider "+strconv.Quote(s.Provider)+" (already in "+f+")")
			continue
		}
		owner[s.Provider] = s.file
		out = append(out, s)
	}
	return out
}

func loadSpendFile(fsys fs.FS, name string, sch *jsonschema.Schema, providerIDs map[string]bool, iss *issues) (loadedSpend, bool) {
	file := display(name)
	data, ok := readFile(fsys, name, file, iss)
	if !ok {
		return loadedSpend{}, false
	}
	doc, ok := parseYAML(data, file, iss)
	if !ok {
		return loadedSpend{}, false
	}
	if !validate(sch, doc, file, iss) {
		return loadedSpend{}, false
	}
	var s Spend
	dec := json.NewDecoder(bytes.NewReader(doc.JSON))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&s); err != nil {
		iss.add(file, nodeLine(doc.Body), rootField, "value does not match the spend model")
		return loadedSpend{}, false
	}
	s.Source = file
	before := len(*iss)
	add := func(loc []string, msg string) {
		iss.add(file, locate(doc.Body, loc), fieldPath(doc.Val, loc), msg)
	}
	stem := strings.TrimSuffix(path.Base(name), path.Ext(name))
	if s.Provider != stem {
		add([]string{"provider"}, "provider "+strconv.Quote(s.Provider)+" must equal the file name "+strconv.Quote(stem))
	}
	if !providerIDs[s.Provider] {
		add([]string{"provider"}, "no provider file for "+strconv.Quote(s.Provider))
	}
	ids := map[string]bool{}
	for i, t := range s.Tiers {
		if ids[t.ID] {
			add([]string{"tiers", strconv.Itoa(i), "id"}, "duplicate tier id "+strconv.Quote(t.ID))
		}
		ids[t.ID] = true
	}
	if !ids[s.DefaultTier] {
		add([]string{"default_tier"}, "default_tier names no tier")
	}
	if s.Kind() == SpendDataAccess {
		if s.DataAccessNote == "" {
			add([]string{"spend_kind"}, "data-access requires data_access_note documenting the zero-dollar method")
		}
		for i, t := range s.Tiers {
			if t.UnitPriceUSD != 0 {
				add([]string{"tiers", strconv.Itoa(i), "unit_price_usd"}, "data-access tiers are priced at 0")
			}
		}
	} else if s.DataAccessNote != "" {
		add([]string{"data_access_note"}, "data_access_note requires spend_kind data-access")
	}
	if len(*iss) != before {
		return loadedSpend{}, false
	}
	return loadedSpend{Spend: s, file: file}, true
}

// Float returns c in dollars. Use it only at the boundary to model.USD; spend maths
// stays in integer cents.
func (c Cents) Float() float64 { return float64(c) / 100 }
