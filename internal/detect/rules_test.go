package detect

import (
	"context"
	"math"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/aiagentpro/tokenhound/internal/candidate"
	"github.com/aiagentpro/tokenhound/pkg/model"
	"github.com/aiagentpro/tokenhound/tools/testkeys/keygen"
)

// rulesYAML exercises the Story 1.8 rules: an entropy gate, keyword context, a
// requires_keywords pattern and prefixed versus prefix-less medium patterns.
const rulesYAML = `id: rules
name: Rules AI
docs_url: https://rules.example.com/docs
revoke_url: https://rules.example.com/keys
rotate_doc: https://rules.example.com/rotate
usage_url: https://rules.example.com/usage
patterns:
  - name: ent
    regex: '\b[a-h]{16}\b'
    confidence: high
    entropy: {min: 3}
  - name: bare
    regex: '\b[A-Z]{4}[0-9]{12}\b'
    confidence: medium
    keywords: [bareco]
    requires_keywords: true
  - name: med
    regex: '\bmed_[a-z0-9]{20}\b'
    confidence: medium
    prefix: med_
    keywords: [MEDCO]
  - name: plain
    regex: '\bzz[0-9a-f]{20}\b'
    confidence: medium
    keywords: [zzco]
`

func rulesDetector(t *testing.T) *Pattern {
	t.Helper()
	return newDetector(t, loadRegistry(t, map[string]string{"providers/rules.yaml": rulesYAML}))
}

func detectOne(t *testing.T, d *Pattern, c candidate.Chunk) []candidate.Candidate {
	t.Helper()
	var s sink
	d.Detect(context.Background(), c, s.emit, s.event)
	return s.cands
}

// b64Chunk returns a depth-1 decoded chunk of raw found base64 encoded in root at
// offset at, with the offset map the decode stage builds.
func b64Chunk(path, root, raw string, at int) candidate.Chunk {
	offs := make([]int32, len(raw))
	for i := range offs {
		offs[i] = int32(at + (4*i)/3)
	}
	c := chunk(path, raw)
	c.Origin = &candidate.Origin{Root: []byte(root), Offsets: offs, Depth: 1}
	return c
}

func TestShannon(t *testing.T) {
	for in, want := range map[string]float64{"": 0, "aaaa": 0, "abab": 1, "aabbccddeeffgghh": 3, "aaaabbbbccccdddd": 2} {
		if got := shannon([]byte(in)); math.Abs(got-want) > 1e-12 {
			t.Errorf("shannon(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestEntropyGate(t *testing.T) {
	d := rulesDetector(t)
	if got := detectOne(t, d, chunk("e", "v aaaabbbbccccdddd\n")); len(got) != 0 {
		t.Errorf("entropy 2.0 below min 3 kept: %d", len(got))
	}
	if got := detectOne(t, d, chunk("e", "v aabbccddeeffgghh\n")); len(got) != 1 || got[0].Finding.Detector != "rules.ent" {
		t.Errorf("entropy 3.0 at min 3 dropped: %d", len(got))
	}
}

func TestKeywordRaise(t *testing.T) {
	raw := "med_" + strings.Repeat("a1b2", 5)
	for text, want := range map[string]model.Confidence{
		"MEDCO_API_KEY\n" + raw:   model.ConfidenceHigh,
		raw + "\n# medco":         model.ConfidenceHigh,
		"nothing\n" + raw:         model.ConfidenceMedium,
		"medco\n\n" + raw:         model.ConfidenceMedium,
		"x " + raw + " y\nmedco ": model.ConfidenceHigh,
	} {
		got := detectOne(t, rulesDetector(t), chunk("k", text))
		if len(got) != 1 || got[0].Finding.Confidence != want {
			t.Errorf("%q: %d candidates, want confidence %s", text, len(got), want)
			continue
		}
		if got[0].Finding.Confidence != want {
			t.Errorf("%q: confidence %s, want %s", text, got[0].Finding.Confidence, want)
		}
	}
}

func TestRequiresKeywords(t *testing.T) {
	raw := "ABCD" + "123456789012"
	if got := detectOne(t, rulesDetector(t), chunk("r", "id: "+raw+"\n")); len(got) != 0 {
		t.Errorf("requires_keywords match without keyword context kept")
	}
	got := detectOne(t, rulesDetector(t), chunk("r", "# BareCo credentials\nid: "+raw+"\n"))
	if len(got) != 1 || got[0].Finding.Detector != "rules.bare" || got[0].Finding.Confidence != model.ConfidenceHigh {
		t.Errorf("requires_keywords match with keyword context: %d candidates", len(got))
	}
}

func TestDecodedConfidenceAndLocation(t *testing.T) {
	plain := "zz" + strings.Repeat("0a1b", 5)
	med := "med_" + strings.Repeat("c3d4", 5)
	cases := []struct {
		name, prefix, raw string
		want              model.Confidence
	}{
		{"prefix-less, no keyword", "a\nb\ncfg: ", plain, model.ConfidenceLow},
		{"prefix-less, keyword in the original", "a\nZZCO_KEY\ncfg: ", plain, model.ConfidenceMedium},
		{"prefixed, no keyword", "a\nb\ncfg: ", med, model.ConfidenceMedium},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := tc.prefix + keygen.B64(tc.raw) + "\n"
			got := detectOne(t, rulesDetector(t), b64Chunk("d.txt", root, tc.raw, len(tc.prefix)))
			if len(got) != 1 {
				t.Fatalf("%d candidates", len(got))
			}
			f := got[0].Finding
			if f.Confidence != tc.want {
				t.Errorf("confidence %s, want %s", f.Confidence, tc.want)
			}
			if l := f.Locations[0]; l.Line != 3 || l.Column != 6 || l.Path != "d.txt" {
				t.Errorf("location %d:%d, want 3:6 (the encoded span start)", l.Line, l.Column)
			}
		})
	}
}

// TestConfidenceOrderIndependent: a raw sighting with keyword context and a decoded
// sighting without give the same merged confidence in either order.
func TestConfidenceOrderIndependent(t *testing.T) {
	plain := "zz" + strings.Repeat("9e8f", 5)
	rawChunk := chunk("a.env", "ZZCO="+plain+"\n")
	root := "v: " + keygen.B64(plain)
	dec := b64Chunk("b.txt", root, plain, 3)
	var got []model.Finding
	for _, order := range [][]candidate.Chunk{{rawChunk, dec}, {dec, rawChunk}} {
		d := rulesDetector(t)
		var s sink
		for _, c := range order {
			d.Detect(context.Background(), c, s.emit, s.event)
		}
		m, ok := d.Merged(s.cands[0].Finding.ID)
		if !ok || len(s.cands) != 1 {
			t.Fatalf("%d candidates", len(s.cands))
		}
		got = append(got, m)
	}
	if got[0].Confidence != model.ConfidenceHigh || got[1].Confidence != model.ConfidenceHigh || len(got[0].Locations) != 2 {
		t.Errorf("merged confidence %s / %s, locations %d", got[0].Confidence, got[1].Confidence, len(got[0].Locations))
	}
}

func TestBrokenOriginSkipped(t *testing.T) {
	med := "med_" + strings.Repeat("e5f6", 5)
	c := b64Chunk("x", "v: "+keygen.B64(med), med, 3)
	short := c
	short.Origin = &candidate.Origin{Root: c.Origin.Root, Offsets: c.Origin.Offsets[:3], Depth: 1}
	outside := c
	offs := slices.Clone(c.Origin.Offsets)
	offs[2] = 9999
	outside.Origin = &candidate.Origin{Root: c.Origin.Root, Offsets: offs, Depth: 1}
	for _, bad := range []candidate.Chunk{short, outside} {
		if got := detectOne(t, rulesDetector(t), bad); len(got) != 0 {
			t.Errorf("chunk with a broken origin produced %d candidates", len(got))
		}
	}
}

// genericValue returns a seeded random value of n characters from alphabet followed
// by the test marker, whose entropy lies in [lo, hi).
func genericValue(t *testing.T, alphabet string, n int, lo, hi float64) string {
	t.Helper()
	for seed := uint64(1); seed < 1000; seed++ {
		rng := rand.New(rand.NewPCG(seed, 18))
		var b strings.Builder
		for range n {
			b.WriteByte(alphabet[rng.IntN(len(alphabet))])
		}
		b.WriteString(keygen.Marker)
		v := b.String()
		if h := shannon([]byte(v)); h >= lo && h < hi && hasLetterAndDigit([]byte(v)) {
			return v
		}
	}
	t.Fatal("no seed gives the wanted entropy")
	return ""
}

const alnum = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"

func TestGenericDetector(t *testing.T) {
	high := genericValue(t, alnum, 26, genericHighEntropy, 9)
	low := genericValue(t, "0123TOKEN", 26, genericMinEntropy, genericHighEntropy)
	flat := genericValue(t, "01TOKEN", 26, 0, genericMinEntropy)
	cases := []struct {
		name, text, value string
		want              model.Confidence // "" means no finding
	}{
		{"high entropy is medium", `api_token = "` + high + `"`, high, model.ConfidenceMedium},
		{"lower entropy is low", "SECRET_KEY: " + low, low, model.ConfidenceLow},
		{"apikey := form", "apiKey := '" + high + "'", high, model.ConfidenceMedium},
		{"json key", `{"client-secret": "` + high + `"}`, high, model.ConfidenceMedium},
		{"below min entropy", "token=" + flat, "", ""},
		{"no digit", "token=" + strings.Repeat("abcdefghij", 3), "", ""},
		{"no credential word", "password=" + high, "", ""},
		{"value too long", "token=" + strings.Repeat(high, 7), "", ""},
		{"value too short", "token=a1b2c3d4", "", ""},
		{"placeholder", "ANTHROPIC_API_KEY=sk-ant-api03-your-key-here", "", ""},
		{"placeholder in any case", "api_key: " + high[:10] + "REDACTED" + high[10:], "", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := detectOne(t, rulesDetector(t), chunk("g", tc.text))
			if tc.want == "" {
				if len(got) != 0 {
					t.Errorf("%d candidates, want none", len(got))
				}
				return
			}
			if len(got) != 1 {
				t.Fatalf("%d candidates, want 1", len(got))
			}
			f := got[0].Finding
			if f.Detector != model.DetectorGenericHighEntropy || f.Provider != model.ProviderGeneric || f.Confidence != tc.want ||
				got[0].Key.Len() != len(tc.value) || f.ID != Fingerprint(model.ProviderGeneric, tc.value) || !got[0].Ctx.TestMarker {
				t.Errorf("finding %s/%s conf %s", f.Provider, f.Detector, f.Confidence)
			}
		})
	}
	// In decoded content the generic confidence drops one level, never below low.
	for _, v := range []string{high, low} {
		text := "api_token=" + v
		got := detectOne(t, rulesDetector(t), b64Chunk("g", "x "+keygen.B64(text), text, 2))
		if len(got) != 1 || got[0].Finding.Confidence != model.ConfidenceLow {
			t.Errorf("decoded generic: %d candidates", len(got))
		}
	}
}

func TestGenericLosesToProvider(t *testing.T) {
	reg := defaultRegistry(t)
	key, err := keygen.Key(reg, "openai", 12)
	if err != nil {
		t.Fatal(err)
	}
	d := newDetector(t, reg)
	got := detectOne(t, d, chunk("a.env", "OPENAI_API_KEY="+key+"\n"))
	if len(got) != 1 {
		t.Fatalf("%d candidates", len(got))
	}
	f := got[0].Finding
	if f.Detector != "openai.project-key" || f.Provider != "openai" || !slices.Equal(f.AlsoMatchedBy, []string{model.DetectorGenericHighEntropy}) ||
		f.Confidence != model.ConfidenceHigh {
		t.Errorf("winner %s also %v conf %s", f.Detector, f.AlsoMatchedBy, f.Confidence)
	}
	// A generic sighting first, then the provider: the merged winner is the provider.
	d = newDetector(t, reg)
	var s sink
	d.Detect(context.Background(), chunk("g", "token: "+key[len("sk-proj-"):]), s.emit, s.event)
	d.Detect(context.Background(), chunk("h", "api_secret="+key), s.emit, s.event)
	if len(s.cands) != 2 {
		t.Fatalf("%d candidates, want 2 (different raw secrets)", len(s.cands))
	}
	m, _ := d.Merged(s.cands[1].Finding.ID)
	if m.Provider != "openai" || !slices.Contains(m.AlsoMatchedBy, model.DetectorGenericHighEntropy) {
		t.Errorf("merged %s also %v", m.Detector, m.AlsoMatchedBy)
	}
}

func TestRankOriginClassFirst(t *testing.T) {
	gen := rank{generic: true, keyword: true, confidence: model.ConfidenceHigh, id: "a"}
	reg := rank{confidence: model.ConfidenceLow, id: "z"}
	if !reg.better(gen) || gen.better(reg) {
		t.Error("a registry detector must beat the generic detector")
	}
}

func TestConfidenceTable(t *testing.T) {
	for _, tc := range []struct {
		declared         model.Confidence
		keyword, decoded bool
		want             model.Confidence
	}{
		{model.ConfidenceHigh, true, false, model.ConfidenceHigh},
		{model.ConfidenceHigh, false, true, model.ConfidenceMedium},
		{model.ConfidenceMedium, true, false, model.ConfidenceHigh},
		{model.ConfidenceMedium, false, true, model.ConfidenceLow},
		{model.ConfidenceMedium, true, true, model.ConfidenceMedium},
		{model.ConfidenceLow, false, true, model.ConfidenceLow},
		{"bogus", false, false, model.ConfidenceLow},
	} {
		if got := patternConfidence(tc.declared, tc.keyword, tc.decoded); got != tc.want {
			t.Errorf("patternConfidence(%s, %v, %v) = %s, want %s", tc.declared, tc.keyword, tc.decoded, got, tc.want)
		}
	}
	for _, tc := range []struct {
		entropy float64
		decoded bool
		want    model.Confidence
	}{
		{4.49, false, model.ConfidenceLow},
		{4.5, false, model.ConfidenceMedium},
		{6, true, model.ConfidenceLow},
		{3.6, true, model.ConfidenceLow},
	} {
		if got := genericConfidence(tc.entropy, tc.decoded); got != tc.want {
			t.Errorf("genericConfidence(%v, %v) = %s, want %s", tc.entropy, tc.decoded, got, tc.want)
		}
	}
}

// TestGenericSkipsEncodedProviderKey: a generic value that is the base64 or
// percent-encoding of a provider key is left to the decode stage, so one secret
// never gives a generic finding plus a provider finding.
func TestGenericSkipsEncodedProviderKey(t *testing.T) {
	reg := defaultRegistry(t)
	key, err := keygen.Key(reg, "openai", 14)
	if err != nil {
		t.Fatal(err)
	}
	for name, enc := range map[string]string{
		"base64 std":    keygen.B64(key),
		"base64 url":    keygen.B64URL(key),
		"base64 no pad": strings.TrimRight(keygen.B64(key), "="),
		"percent":       keygen.Pct(key),
	} {
		if got := detectOne(t, newDetector(t, reg), chunk("t.env", "TOKEN="+enc+"\n")); len(got) != 0 {
			t.Errorf("%s: %d candidates from the encoded text, want 0", name, len(got))
		}
	}
	if got := genericDecodings([]byte("a%4G%41")); len(got) != 1 || string(got[0]) != "a%4GA" {
		t.Errorf("percent decoding = %q", got)
	}
}

// TestGenericOverlapJoinsProvider: a generic value that overlaps a provider match but
// takes extra value bytes is listed in the provider's also_matched_by.
func TestGenericOverlapJoinsProvider(t *testing.T) {
	reg := defaultRegistry(t)
	key, err := keygen.Key(reg, "openai", 15)
	if err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{"OPENAI_API_KEY=" + key + ".", "api_token: " + key + "~x"} {
		got := detectOne(t, newDetector(t, reg), chunk("o.env", text+"\n"))
		if len(got) != 1 {
			t.Fatalf("%d candidates, want 1", len(got))
		}
		f := got[0].Finding
		if f.Provider != "openai" || !slices.Contains(f.AlsoMatchedBy, model.DetectorGenericHighEntropy) || got[0].Key.Reveal() != key {
			t.Errorf("finding %s also %v", f.Detector, f.AlsoMatchedBy)
		}
	}
}

// TestSharedRootIndex: a decoded chunk carrying the shared root index is located the
// same as one without it.
func TestSharedRootIndex(t *testing.T) {
	med := "med_" + strings.Repeat("a7b8", 5)
	root := "a\nb\ncfg: " + keygen.B64(med) + "\n"
	c := b64Chunk("i.txt", root, med, len("a\nb\ncfg: "))
	c.Origin.Index = candidate.NewRootIndex(c.Origin.Root)
	got := detectOne(t, rulesDetector(t), c)
	if len(got) != 1 || got[0].Finding.Locations[0].Line != 3 || got[0].Finding.Locations[0].Column != 6 {
		t.Fatalf("location with a shared index wrong: %d candidates", len(got))
	}
}
