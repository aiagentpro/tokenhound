package detect

import (
	"context"
	"crypto/md5"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"math/rand/v2"
	"regexp/syntax"
	"slices"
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

func TestIdentifierWords(t *testing.T) {
	if got := identWords([]byte("api_tokenSha256.v2-X")); !slices.Equal(got, []string{"api", "token", "sha256", "v2", "x"}) {
		t.Errorf("identWords = %q", got)
	}
	for name, want := range map[string]bool{
		"token_sha256": true, "TOKEN_SHA": true, "tokenChecksum": true, "secret_md5sum": true, "api_token_hashes": true,
		"etag_token": true, "commit_secret": true, "token_integrity": true, "token_digest": true,
		"SHARED_SECRET": false, "JWT_SECRET": false, "SESSION_SECRET": false, "DD_API_KEY": false, "token_shadow": false,
	} {
		if got := namesHash([]byte(name)); got != want {
			t.Errorf("namesHash(%s) = %v, want %v", name, got, want)
		}
	}
	for name, want := range map[string]bool{
		"token_id": true, "tokenId": true, "TOKEN_ID": true, "secretUuid": true, "api_key_guid": true, "clientuuid_token": true,
		"PINECONE_API_KEY": false, "HEROKU_API_KEY": false, "token_idle": false, "paid_token": false,
	} {
		if got := namesID([]byte(name)); got != want {
			t.Errorf("namesID(%s) = %v, want %v", name, got, want)
		}
	}
}

func TestIsHexDigest(t *testing.T) {
	for name, d := range digests() {
		always := len(d) == 56 || len(d) == 96 || len(d) == 128
		for _, v := range []string{d, strings.ToUpper(d)} {
			if got := isHexDigest([]byte("api_token"), []byte(v)); got != always {
				t.Errorf("%s under api_token: skipped %v, want %v", name, got, always)
			}
			if !isHexDigest([]byte("token_sha"), []byte(v)) {
				t.Errorf("%s under token_sha not skipped", name)
			}
		}
	}
	for _, n := range []int{20, 31, 33, 48, 63, 65, 127, 129} {
		if v := randFrom(uint64(n), "0123456789abcdef", n); isHexDigest([]byte("token_hash"), []byte(v)) {
			t.Errorf("%d hex chars recognised as a digest", n)
		}
	}
	if v := randFrom(9, "0123456789abcdef", 55) + "g"; isHexDigest([]byte("token_hash"), []byte(v)) {
		t.Error("non-hex 56 char value recognised as a digest")
	}
}

func TestPrefixShape(t *testing.T) {
	for _, tc := range []struct {
		regex, prefix string
		min           int
		class         bool
	}{
		{`\bsk-proj-[A-Za-z0-9_-]{20,200}T3BlbkFJ[A-Za-z0-9_-]{20,200}`, "sk-proj-", 56, true},
		{`\bgsk_[A-Za-z0-9]{52}\b`, "gsk_", 56, true},
		{`\bsk-ant-api03-[A-Za-z0-9_-]{93}AA`, "sk-ant-api03-", 108, true},
		{`\blsv2_(?:pt|sk)_[a-f0-9]{32}_[a-f0-9]{10}\b`, "lsv2_", 0, false},
		{`\bsk-ant-api03-[A-Za-z0-9_-]{93}AA`, "sk-", 0, false},
	} {
		tree, err := syntax.Parse(tc.regex, syntax.Perl)
		if err != nil {
			t.Fatal(err)
		}
		class := bodyClass(tree, tc.prefix)
		if (class != nil) != tc.class || tc.class && minLen(tree) != tc.min {
			t.Errorf("%s: class %v min %d", tc.regex, class, minLen(tree))
		}
	}
}

// TestNearMissPrefix: only a truncated, in-class body after a pattern's own prefix
// is a near miss.
func TestNearMissPrefix(t *testing.T) {
	reg := defaultRegistry(t)
	d := newDetector(t, reg)
	for _, id := range []string{"groq", "openai", "anthropic", "xai"} {
		key, err := keygen.Key(reg, id, 40)
		if err != nil {
			t.Fatal(err)
		}
		if d.isNearMissPrefix([]byte(key)) {
			t.Errorf("full %s key is a near miss", id)
		}
		if !d.isNearMissPrefix([]byte(key[:len(key)-8])) {
			t.Errorf("%s key cut short is not a near miss", id)
		}
	}
	for _, v := range []string{"gsk_", "sk_live_" + randFrom(42, alnum, 24), "gsk_" + randFrom(43, alnum, 10) + "-" + randFrom(44, alnum, 10), randFrom(41, alnum, 30)} {
		if d.isNearMissPrefix([]byte(v)) {
			t.Errorf("%q is a near miss", v)
		}
	}
}

// urlSafe returns n seeded URL-safe characters holding at least one - and one _.
func urlSafe(seed uint64, n int) string {
	v := randFrom(seed, alnum+"-_", n-2)
	return v[:n/3] + "-" + v[n/3:2*n/3] + "_" + v[2*n/3:]
}

func hexN(seed uint64, n int) string { return randFrom(seed, "0123456789abcdef", n) }

// TestGenericFalsePositiveRules covers the Story 4.21 recall-first rules: realistic
// secrets that share a shape with digests, ids or provider prefixes keep their
// generic finding; digests by name or length, id UUIDs and truncated provider key
// shapes do not.
func TestGenericFalsePositiveRules(t *testing.T) {
	reg := defaultRegistry(t)
	d := digests()
	found := map[string]string{
		"stripe live 24":      "secret_key=sk_live_" + randFrom(60, alnum, 24),
		"stripe live 99":      "secret_key=sk_live_" + randFrom(61, alnum, 99),
		"stripe test":         "STRIPE_SECRET_KEY=sk_test_" + randFrom(62, alnum, 30),
		"proxy sk-":           "LITELLM_API_KEY=sk-" + urlSafe(66, 48),
		"jwt secret 64 hex":   "JWT_SECRET=" + hexN(67, 64),
		"session secret 32":   "SESSION_SECRET=" + hexN(68, 32),
		"datadog 32 hex":      "DD_API_KEY=" + hexN(69, 32),
		"shared secret sha1":  "SHARED_SECRET=" + d["sha1"],
		"pinecone uuid":       "PINECONE_API_KEY=" + uuidShape(70, false),
		"heroku uuid":         "HEROKU_API_KEY=" + uuidShape(71, true),
		"ordinary":            `api_token = "` + genericValue(t, alnum, 26, genericHighEntropy, 9) + `"`,
		"hex odd length":      "token=" + hexN(72, 33) + keygen.Marker,
		"wrong charset gsk_":  "GROQ_API_KEY=gsk_" + urlSafe(73, 30),
		"prefix inside value": "api_key=" + randFrom(74, alnum, 6) + "sk-" + randFrom(75, alnum, 20),
		// A version prefix followed by more of a key is not a version.
		"version then key": "api_key=v1.2.3" + randFrom(83, alnum, 24),
	}
	for name, text := range found {
		t.Run("found/"+name, func(t *testing.T) {
			got := detectOne(t, newDetector(t, reg), chunk("f.env", text+"\n"))
			if len(got) != 1 || got[0].Finding.Detector != model.DetectorGenericHighEntropy {
				var ids []string
				for _, c := range got {
					ids = append(ids, c.Finding.Detector)
				}
				t.Errorf("candidates %v, want one generic finding", ids)
			}
		})
	}

	groq, err := keygen.Key(reg, "groq", 76)
	if err != nil {
		t.Fatal(err)
	}
	ant, err := keygen.Key(reg, "anthropic", 77)
	if err != nil {
		t.Fatal(err)
	}
	type tc struct{ name, text, value string }
	skipped := []tc{
		{"truncated sk-proj-", "api_key=", "sk-proj-" + urlSafe(78, 30)},
		{"truncated sk-ant-api03-", "ANTHROPIC_API_KEY=", ant[:40]},
		{"truncated gsk_", "GROQ_API_KEY=", groq[:30]},
		// Story 4.25: sk-ant-oat01- and sk-ant-sid01- are now registry prefixes, so a
		// body shorter than the pattern minimum (80 and 60) is a truncated token.
		{"truncated sk-ant-oat01-", "CLAUDE_CODE_OAUTH_TOKEN=", "sk-ant-oat01-" + urlSafe(63, 60)},
		{"truncated sk-ant-sid01-", "SESSION_TOKEN=", "sk-ant-sid01-" + urlSafe(91, 50)},
		{"token sha256", "token_sha256=", d["sha256"]},
		{"secret commit sha1", "secret_commit: ", d["sha1"]},
		{"api token md5", "api_token_md5 = ", strings.ToUpper(d["md5"])},
		{"token checksum", "tokenChecksum=", d["sha256"]},
		{"sha224 under token", "auth_token=", d["sha224"]},
		{"sha384 under token", "auth_token=", d["sha384"]},
		{"sha512 under token", "SECRET=", d["sha512"]},
		{"token id uuid", "token_id = ", uuidShape(79, false)},
		{"secretUuid", "secretUuid: ", uuidShape(80, true)},
		{"api key guid", "api_key_guid=", uuidShape(81, false)},
		// The first GitHub CI run: a release SBOM's CPE string names the product
		// tokenhound, so its Go pseudo-version looked like an assigned token.
		{"sbom cpe pseudo-version", "cpe:2.3:a:aiagentpro:tokenhound:", "v0.3.1-0.20261119130823-c753058aceb8"},
		{"snapshot version", "tokenhound_version=", "0.3.1-snapshot+c753058aceb8"},
		{"release candidate", "token_version: ", "v10.20.3-rc.1.build7"},
	}
	for _, c := range skipped {
		t.Run("skipped/"+c.name, func(t *testing.T) {
			acceptedByGeneric(t, c.text+c.value, c.value)
			if got := detectOne(t, newDetector(t, reg), chunk("s.env", c.text+c.value+"\n")); len(got) != 0 {
				t.Errorf("%d candidates (%s), want none", len(got), got[0].Finding.Detector)
			}
		})
	}
	// Story 4.25: Claude Code OAuth tokens and OpenAI sk-None- keys, which Story 4.21
	// left to the generic detector, now come from their provider patterns.
	byProvider := map[string]struct{ text, detector string }{
		"claude code oauth": {"CLAUDE_CODE_OAUTH_TOKEN=sk-ant-oat01-" + urlSafe(84, 95), "anthropic.oauth-token"},
		"openai sk-None":    {"OPENAI_API_TOKEN=sk-None-" + randFrom(64, alnum, 20) + "T3BlbkFJ" + randFrom(65, alnum, 20), "openai.none-key"},
		"claude session":    {"sessionKey=sk-ant-sid01-" + urlSafe(85, 93) + "AA", "anthropic.session-key"},
		// Bodies between the minimum and the observed 95 characters are still tokens:
		// the lengths are not documented.
		"claude code oauth 88": {"CLAUDE_CODE_OAUTH_TOKEN=sk-ant-oat01-" + urlSafe(88, 88), "anthropic.oauth-token"},
		"claude session 75":    {"sessionKey=sk-ant-sid01-" + urlSafe(89, 75), "anthropic.session-key"},
	}
	for name, c := range byProvider {
		t.Run("provider/"+name, func(t *testing.T) {
			got := detectOne(t, newDetector(t, reg), chunk("p.env", c.text+"\n"))
			if len(got) != 1 || got[0].Finding.Detector != c.detector || got[0].Finding.Confidence != model.ConfidenceHigh {
				t.Errorf("candidates %+v, want one high %s finding", got, c.detector)
			}
		})
	}
	// A token longer than the observed length is matched whole, so the redacted
	// form and the fingerprint come from the whole value.
	for _, n := range []int{100, 130} {
		v := "sk-ant-oat01-" + urlSafe(uint64(90+n), n)
		got := detectOne(t, newDetector(t, reg), chunk("l.env", "CLAUDE_CODE_OAUTH_TOKEN="+v+"\n"))
		if len(got) != 1 || got[0].Finding.Detector != "anthropic.oauth-token" || got[0].Key.Reveal() != v {
			t.Errorf("oauth body %d: candidates %+v, want the whole token", n, got)
		}
	}
	// Names without a credential word never reach the generic detector at all.
	for _, text := range []string{"sha256=" + d["sha256"], "commit_sha: " + d["sha1"], "request_id = " + uuidShape(82, false)} {
		if got := detectOne(t, newDetector(t, reg), chunk("n.env", text+"\n")); len(got) != 0 {
			t.Errorf("%d candidates, want none", len(got))
		}
	}
}

// uuidYAML is a keyword-gated provider whose keys are UUIDs.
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
// hex still finds them in keyword context, even under an id or hash name, and the
// generic detector is still listed in also_matched_by.
func TestProviderKeysShapedLikeFalsePositives(t *testing.T) {
	reg := loadRegistry(t, map[string]string{"providers/uuidco.yaml": uuidYAML})
	// A UUID has no run long enough for the AD-16 marker, so the key is a seeded
	// hand-made shape.
	key := uuidShape(50, false)
	got := detectOne(t, newDetector(t, reg), chunk("u.env", "UUIDCO_TOKEN_ID="+key+"\n"))
	if len(got) != 1 || got[0].Finding.Detector != "uuidco.api-key" || got[0].Key.Reveal() != key ||
		!slices.Contains(got[0].Finding.AlsoMatchedBy, model.DetectorGenericHighEntropy) {
		t.Fatalf("uuid provider: %d candidates", len(got))
	}

	def := defaultRegistry(t)
	// The generated Azure key carries the hex marker, whose low entropy keeps the
	// generic detector out, so a seeded random 32 hex key exercises the overlap.
	akey := hexN(83, 32)
	if !hasLetterAndDigit([]byte(akey)) || shannon([]byte(akey)) < genericMinEntropy {
		t.Fatal("seeded azure key is not a generic value")
	}
	var s sink
	newDetector(t, def).Detect(context.Background(), chunk("a.env", "AZURE_OPENAI_API_KEY="+akey+"\n"), s.emit, s.event)
	if len(s.cands) != 1 || s.cands[0].Finding.Provider != "azure-openai" || s.cands[0].Key.Reveal() != akey ||
		!slices.Contains(s.cands[0].Finding.AlsoMatchedBy, model.DetectorGenericHighEntropy) {
		t.Fatalf("azure: %d candidates", len(s.cands))
	}
}

// TestStory425TranscriptSessionKey: a Claude session key pasted into a Claude Code
// transcript line is an Anthropic session-key finding, and its truncated and
// placeholder forms are not provider findings.
func TestStory425TranscriptSessionKey(t *testing.T) {
	reg := defaultRegistry(t)
	key, err := keygen.Key(reg, "anthropic.session-key", 86)
	if err != nil {
		t.Fatal(err)
	}
	line := `{"type":"user","message":{"role":"user","content":"my claude.ai cookie is sessionKey=` + key + `, use it"}}`
	got := detectOne(t, newDetector(t, reg), chunk("s.jsonl", line+"\n"))
	if len(got) != 1 || got[0].Finding.Provider != "anthropic" || got[0].Finding.Detector != "anthropic.session-key" ||
		got[0].Finding.Confidence != model.ConfidenceHigh {
		t.Fatalf("candidates %+v, want one high anthropic.session-key finding", got)
	}
	for _, text := range []string{
		`{"content":"sessionKey=` + key[:40] + `"}`,
		`{"content":"sessionKey=sk-ant-sid01-your-session-key"}`,
		`CLAUDE_CODE_OAUTH_TOKEN=sk-ant-oat01-...`,
		`OPENAI_API_KEY=sk-None-your-key-here`,
	} {
		for _, c := range detectOne(t, newDetector(t, reg), chunk("n.jsonl", text+"\n")) {
			if c.Finding.Provider != model.ProviderGeneric {
				t.Errorf("%q: provider finding %s", text, c.Finding.Detector)
			}
		}
	}
}
