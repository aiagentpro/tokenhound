package registry

import (
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"

	regdata "github.com/aiagentpro/tokenhound/registry"
)

const spendProvider = `id: foo
name: Foo
docs_url: https://foo.example.com/docs
revoke_url: https://foo.example.com/keys
rotate_doc: https://foo.example.com/rotate
usage_url: https://foo.example.com/usage
patterns:
  - name: key
    regex: '\bfo-[a-z0-9]{32}\b'
    confidence: high
`

const spendOK = `provider: foo
as_of: "2026-11-13"
source_url: https://foo.example.com/pricing
default_tier: pro
tiers:
  - id: free
    name: Free
    limit_per_min: 10
    limit_unit: requests
    model: "foo-small"
    unit_price_usd: 0.05
    spend_cap_usd_per_day: 1.00
  - id: pro
    name: Pro
    limit_per_min: 200000
    limit_unit: tokens
    model: "foo-big"
    unit_price_usd: 15.00
    price_unit_size: 1000000
`

func spendFS(t *testing.T, files map[string]string) fstest.MapFS {
	t.Helper()
	m := baseFS(t, map[string]string{"providers/foo.yaml": spendProvider})
	data, err := fs.ReadFile(regdata.FS, spendSchemaFile)
	if err != nil {
		t.Fatal(err)
	}
	m[spendSchemaFile] = &fstest.MapFile{Data: data}
	m[spendDir] = &fstest.MapFile{Mode: fs.ModeDir}
	for name, c := range files {
		m[name] = &fstest.MapFile{Data: []byte(c)}
	}
	return m
}

func TestSpendLoadsAndConvertsToCents(t *testing.T) {
	r, _, err := Load(spendFS(t, map[string]string{"spend/foo.yaml": spendOK}))
	if err != nil {
		t.Fatal(err)
	}
	s, ok := r.Spend("foo")
	if !ok || s.Kind() != SpendMetered || len(s.Tiers) != 2 {
		t.Fatalf("spend = %+v ok=%v", s, ok)
	}
	if got := s.Tiers[1].UnitPriceUSD; got != 1500 || got.String() != "15.00" {
		t.Errorf("pro price = %d (%s), want 1500 cents", got, got)
	}
	if got := s.Tiers[0].UnitPriceUSD; got != 5 || got.String() != "0.05" {
		t.Errorf("free price = %d (%s), want 5 cents", got, got)
	}
	if c := s.Tiers[0].SpendCapUSDPerDay; c == nil || *c != 100 {
		t.Errorf("free cap = %v", c)
	}
	if s.Tiers[0].UnitSize() != 1 || s.Tiers[1].UnitSize() != 1000000 {
		t.Errorf("unit sizes = %d, %d", s.Tiers[0].UnitSize(), s.Tiers[1].UnitSize())
	}
	// Lookups are copies.
	s.Tiers[0].Name = "changed"
	*s.Tiers[0].SpendCapUSDPerDay = 9
	again, _ := r.Spend("foo")
	if again.Tiers[0].Name != "Free" || *again.Tiers[0].SpendCapUSDPerDay != 100 {
		t.Error("Spend returned a reference into the registry")
	}
	if _, ok := r.Spend("missing"); ok {
		t.Error("found a spend entry for a missing provider")
	}
	if len(r.SpendEntries()) != 1 {
		t.Errorf("entries = %d", len(r.SpendEntries()))
	}
}

func TestSpendWithoutSpendDirectoryLoads(t *testing.T) {
	r, _, err := Load(baseFS(t, map[string]string{"providers/foo.yaml": spendProvider}))
	if err != nil {
		t.Fatal(err)
	}
	if len(r.SpendEntries()) != 0 {
		t.Error("spend entries without a spend directory")
	}
}

func TestSpendDataAccess(t *testing.T) {
	ok := strings.Replace(spendOK, "default_tier: pro", "spend_kind: data-access\ndata_access_note: Stores traces only.\ndefault_tier: pro", 1)
	ok = strings.ReplaceAll(ok, "unit_price_usd: 15.00", "unit_price_usd: 0.00")
	ok = strings.ReplaceAll(ok, "unit_price_usd: 0.05", "unit_price_usd: 0.00")
	r, _, err := Load(spendFS(t, map[string]string{"spend/foo.yaml": ok}))
	if err != nil {
		t.Fatal(err)
	}
	if s, _ := r.Spend("foo"); s.Kind() != SpendDataAccess {
		t.Errorf("kind = %q", s.Kind())
	}
}

func TestSpendIssues(t *testing.T) {
	rep := func(old, new string) string { return strings.Replace(spendOK, old, new, 1) }
	tests := []struct {
		name  string
		files map[string]string
		want  string
	}{
		{"missing required", map[string]string{"spend/foo.yaml": "provider: foo\n"}, "registry/spend/foo.yaml:1:"},
		{"three decimals", map[string]string{"spend/foo.yaml": rep("unit_price_usd: 15.00", "unit_price_usd: 15.001")}, "tiers[1].unit_price_usd"},
		{"negative price", map[string]string{"spend/foo.yaml": rep("unit_price_usd: 0.05", "unit_price_usd: -1.00")}, "tiers[0].unit_price_usd"},
		{"bad limit unit", map[string]string{"spend/foo.yaml": rep("limit_unit: tokens", "limit_unit: bytes")}, "tiers[1].limit_unit: value must be one of tokens, requests"},
		{"bad as_of", map[string]string{"spend/foo.yaml": rep(`"2026-11-13"`, `"13/11/2026"`)}, "as_of"},
		{"unknown field", map[string]string{"spend/foo.yaml": spendOK + "extra: 1\n"}, "extra"},
		{"default tier missing", map[string]string{"spend/foo.yaml": rep("default_tier: pro", "default_tier: gold")}, "default_tier: default_tier names no tier"},
		{"duplicate tier", map[string]string{"spend/foo.yaml": rep("id: free", "id: pro")}, "duplicate tier id \"pro\""},
		{"file name mismatch", map[string]string{"spend/bar.yaml": spendOK}, "provider \"foo\" must equal the file name \"bar\""},
		{"no provider", map[string]string{"spend/ghost.yaml": strings.Replace(spendOK, "provider: foo", "provider: ghost", 1)}, "no provider file for \"ghost\""},
		{"duplicate file", map[string]string{"spend/foo.yaml": spendOK, "spend/foo.yml": spendOK}, "duplicate spend file for provider \"foo\""},
		{"data access without note", map[string]string{"spend/foo.yaml": rep("default_tier: pro", "spend_kind: data-access\ndefault_tier: pro")}, "data-access requires data_access_note"},
		{"data access priced", map[string]string{"spend/foo.yaml": rep("default_tier: pro", "spend_kind: data-access\ndata_access_note: x\ndefault_tier: pro")}, "data-access tiers are priced at 0"},
		{"note without data access", map[string]string{"spend/foo.yaml": rep("default_tier: pro", "data_access_note: x\ndefault_tier: pro")}, "data_access_note requires spend_kind data-access"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, _, err := Load(spendFS(t, tt.files))
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("Load error = %v, want it to contain %q", err, tt.want)
			}
		})
	}
}

func TestCentsParsing(t *testing.T) {
	for in, want := range map[string]Cents{"0": 0, "15": 1500, "15.00": 1500, "0.5": 50, "1e1": 1000, "0.07": 7, "19.99": 1999} {
		var c Cents
		if err := c.UnmarshalJSON([]byte(in)); err != nil || c != want {
			t.Errorf("%s = %d, %v; want %d", in, c, err, want)
		}
	}
	for _, in := range []string{"0.001", "-1", "abc", "", "1e30"} {
		var c Cents
		if err := c.UnmarshalJSON([]byte(in)); err == nil {
			t.Errorf("%q parsed as %d", in, c)
		}
	}
	if b, _ := Cents(5).MarshalJSON(); string(b) != "0.05" {
		t.Errorf("marshal = %s", b)
	}
}
