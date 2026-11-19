package detect

import (
	"context"
	"crypto/md5"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/aiagentpro/tokenhound/pkg/model"
	"github.com/aiagentpro/tokenhound/tools/testkeys/keygen"
)

// randFrom returns n characters of alphabet from a seeded generator.
func randFrom(seed uint64, alphabet string, n int) string {
	rng := rand.New(rand.NewPCG(seed, 21))
	var b strings.Builder
	for range n {
		b.WriteByte(alphabet[rng.IntN(len(alphabet))])
	}
	return b.String()
}

// uuidShape returns a seeded 8-4-4-4-12 hex value in lower, upper or mixed case.
func uuidShape(seed uint64, upper bool) string {
	h := randFrom(seed, "0123456789abcdef", 32)
	if upper {
		h = strings.ToUpper(h)
	}
	return h[:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
}

// digests returns one hex digest of every standard length (md5 to sha512).
func digests() map[string]string {
	in := []byte("tokenhound generic false positive fixture")
	s1, s224, s256, s384, s512 := sha1.Sum(in), sha256.Sum224(in), sha256.Sum256(in), sha512.Sum384(in), sha512.Sum512(in)
	m5 := md5.Sum(in)
	return map[string]string{
		"md5": hex.EncodeToString(m5[:]), "sha1": hex.EncodeToString(s1[:]), "sha224": hex.EncodeToString(s224[:]),
		"sha256": hex.EncodeToString(s256[:]), "sha384": hex.EncodeToString(s384[:]), "sha512": hex.EncodeToString(s512[:]),
	}
}

// acceptedByGeneric fails the test unless genericMatches takes the whole value of
// text, so a "no finding" result comes from the new filters, not an older rule.
func acceptedByGeneric(t *testing.T, text, value string) {
	t.Helper()
	for _, g := range genericMatches([]byte(text)) {
		if text[g.start:g.end] == value {
			return
		}
	}
	t.Fatalf("fixture %q is not accepted by the generic value rules", text)
}

func TestIsUUID(t *testing.T) {
	for _, tc := range []struct {
		v    string
		want bool
	}{
		{uuidShape(1, false), true},
		{uuidShape(2, true), true},
		{strings.ToUpper(uuidShape(3, false)[:18]) + uuidShape(3, false)[18:], true},
		{uuidShape(4, false)[:35], false},
		{uuidShape(5, false) + "a", false},
		{strings.ReplaceAll(uuidShape(6, false), "-", "_"), false},
		{"g" + uuidShape(7, false)[1:], false},
		{strings.ReplaceAll(uuidShape(8, false), "-", ""), false},
	} {
		if got := isUUID([]byte(tc.v)); got != tc.want {
			t.Errorf("isUUID(%q) = %v, want %v", tc.v, got, tc.want)
		}
	}
}

func TestIsHexDigest(t *testing.T) {
	for name, d := range digests() {
		if !isHexDigest([]byte(d)) || !isHexDigest([]byte(strings.ToUpper(d))) {
			t.Errorf("%s digest not recognised", name)
		}
	}
	for _, n := range []int{20, 31, 33, 48, 63, 65, 127, 129} {
		if v := randFrom(uint64(n), "0123456789abcdef", n); isHexDigest([]byte(v)) {
			t.Errorf("%d hex chars recognised as a digest", n)
		}
	}
	if v := randFrom(9, "0123456789abcdef", 63) + "g"; isHexDigest([]byte(v)) {
		t.Error("non-hex 64 char value recognised as a digest")
	}
}

// TestGenericSkipsFalsePositiveShapes covers the Story 4.21 matrix rows for the
// generic detector: UUIDs, bare hex digests and near-miss provider prefixes give no
// finding; an ordinary generic secret still does.
func TestGenericSkipsFalsePositiveShapes(t *testing.T) {
	reg := defaultRegistry(t)
	type tc struct{ name, text, value string }
	var none []tc
	for i, upper := range []bool{false, true} {
		v := uuidShape(uint64(10+i), upper)
		none = append(none, tc{fmt.Sprintf("uuid upper=%v", upper), `api_key = "` + v + `"`, v})
	}
	mixed := uuidShape(12, false)
	mixed = strings.ToUpper(mixed[:13]) + mixed[13:]
	none = append(none, tc{"uuid mixed case", "client_secret: " + mixed, mixed})
	for name, d := range digests() {
		none = append(none, tc{"hex " + name, "token = " + d, d}, tc{"hex upper " + name, "TOKEN=" + strings.ToUpper(d), strings.ToUpper(d)})
	}
	body := randFrom(30, alnum, 40)
	for _, pre := range []string{"sk-", "gsk_", "sk-ant-", "sk-proj-", "hf_", "pcsk_", "xai-"} {
		v := pre + body
		none = append(none, tc{"near miss " + pre, "api_token=" + v, v})
	}
	for _, c := range none {
		t.Run(c.name, func(t *testing.T) {
			acceptedByGeneric(t, c.text, c.value)
			if got := detectOne(t, newDetector(t, reg), chunk("c.env", c.text+"\n")); len(got) != 0 {
				t.Errorf("%d candidates (%s), want none", len(got), got[0].Finding.Detector)
			}
		})
	}

	// Still found by the generic detector: an ordinary mixed-case value, a hex value
	// of a non-digest length, and a value that only contains a prefix later on.
	high := genericValue(t, alnum, 26, genericHighEntropy, 9)
	hex33 := randFrom(33, "0123456789abcdef", 33) + keygen.Marker
	for name, text := range map[string]string{
		"ordinary":       `api_token = "` + high + `"`,
		"hex odd length": "token=" + hex33,
		"prefix inside":  "api_key=" + high[:6] + "sk-" + high[6:],
	} {
		got := detectOne(t, newDetector(t, reg), chunk("o.env", text+"\n"))
		if len(got) != 1 || got[0].Finding.Detector != model.DetectorGenericHighEntropy {
			t.Errorf("%s: %d candidates, want one generic finding", name, len(got))
		}
	}
}

// uuidYAML is a keyword-gated provider whose keys are UUIDs, like several real
// providers' legacy formats.
const uuidYAML = `id: uuidco
name: UUID Co
docs_url: https://uuid.example.com/docs
revoke_url: https://uuid.example.com/keys
rotate_doc: https://uuid.example.com/rotate
usage_url: https://uuid.example.com/usage
patterns:
  - name: api-key
    regex: '\b[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\b'
    confidence: medium
    keywords: [uuidco]
    requires_keywords: true
`

// TestProviderKeysShapedLikeFalsePositives: a provider whose keys are UUIDs or bare
// hex still finds them in keyword context; only the generic detector skips them.
func TestProviderKeysShapedLikeFalsePositives(t *testing.T) {
	reg := loadRegistry(t, map[string]string{"providers/uuidco.yaml": uuidYAML})
	// A UUID has no run long enough for the AD-16 marker, so the key is a seeded
	// hand-made shape.
	key := uuidShape(50, false)
	got := detectOne(t, newDetector(t, reg), chunk("u.env", "UUIDCO_API_KEY="+key+"\n"))
	if len(got) != 1 || got[0].Finding.Detector != "uuidco.api-key" || got[0].Key.Reveal() != key {
		t.Fatalf("uuid provider: %d candidates", len(got))
	}

	def := defaultRegistry(t)
	akey := part(t, def, "azure-openai", "api_key", 3)
	if !isHexDigest([]byte(akey)) {
		t.Fatalf("generated azure key is not 32 hex (len %d)", len(akey))
	}
	var s sink
	newDetector(t, def).Detect(context.Background(), chunk("a.env", "AZURE_OPENAI_API_KEY="+akey+"\n"), s.emit, s.event)
	if len(s.cands) != 1 || s.cands[0].Finding.Provider != "azure-openai" || s.cands[0].Key.Reveal() != akey {
		t.Fatalf("azure: %d candidates", len(s.cands))
	}
}

// TestNearMissNeedsEveryOwnerToFail: a value starting with a prefix that a pattern
// of an owning provider matches is not a near miss.
func TestNearMissNeedsEveryOwnerToFail(t *testing.T) {
	reg := defaultRegistry(t)
	d := newDetector(t, reg)
	for _, id := range []string{"groq", "openai", "deepseek", "anthropic"} {
		key, err := keygen.Key(reg, id, 40)
		if err != nil {
			t.Fatal(err)
		}
		if d.isNearMissPrefix([]byte(key)) {
			t.Errorf("%s key is a near miss", id)
		}
		if !d.isNearMissPrefix([]byte(key[:len(key)-8])) {
			t.Errorf("%s key cut short is not a near miss", id)
		}
	}
	if d.isNearMissPrefix([]byte(randFrom(41, alnum, 30))) {
		t.Error("value with no registry prefix is a near miss")
	}
}
