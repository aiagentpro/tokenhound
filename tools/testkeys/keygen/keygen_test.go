package keygen_test

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"flag"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/aiagentpro/tokenhound/internal/registry"
	regdata "github.com/aiagentpro/tokenhound/registry"
	"github.com/aiagentpro/tokenhound/tools/testkeys/keygen"
)

var update = flag.Bool("update", false, "rewrite testdata/seed7.sha256")

// TestOutputPinnedAcrossOS pins the SHA-256 (never the keys) of the --seed 7 listing,
// "<detector-id> <key>" per detector in id order, so the cross-OS CI matrix proves
// byte-identical output. It changes whenever a detector is added or changed; rerun
// with -update.
func TestOutputPinnedAcrossOS(t *testing.T) {
	r := embedded(t)
	h := sha256.New()
	for _, d := range r.Detectors() {
		k, err := keygen.Key(r, d.ID, 7)
		if err != nil {
			t.Fatalf("Key(%s): %v", d.ID, err)
		}
		_, _ = h.Write([]byte(d.ID + " " + k + "\n"))
	}
	got := hex.EncodeToString(h.Sum(nil)) + "\n"
	golden := filepath.Join("testdata", "seed7.sha256")
	if *update {
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(golden, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatalf("missing %s; run go test ./tools/testkeys/keygen -update", golden)
	}
	if got != strings.ReplaceAll(string(want), "\r\n", "\n") {
		t.Errorf("seed 7 output hash = %s, want %s (run with -update if detectors changed)", strings.TrimSpace(got), strings.TrimSpace(string(want)))
	}
}

func embedded(t *testing.T) *registry.Registry {
	t.Helper()
	r, _, err := registry.Default()
	if err != nil {
		t.Fatalf("embedded registry: %v", err)
	}
	return r
}

// custom loads a registry holding one provider "custom" with the given patterns
// block (YAML list items, indented by two spaces).
func custom(t *testing.T, patterns string) *registry.Registry {
	t.Helper()
	m := fstest.MapFS{}
	for _, name := range []string{"snapshot.yaml", "schema/provider.json"} {
		data, err := fs.ReadFile(regdata.FS, name)
		if err != nil {
			t.Fatal(err)
		}
		m[name] = &fstest.MapFile{Data: data}
	}
	m["providers/custom.yaml"] = &fstest.MapFile{Data: []byte(`id: custom
name: Custom
aliases: [custom-old]
docs_url: https://custom.example.com/docs
revoke_url: https://custom.example.com/keys
rotate_doc: https://custom.example.com/rotate
usage_url: https://custom.example.com/usage
patterns:
` + patterns)}
	r, _, err := registry.Load(m)
	if err != nil {
		t.Fatalf("custom registry: %v", err)
	}
	return r
}

func TestKeyMatchesAndCarriesMarker(t *testing.T) {
	r := embedded(t)
	for _, d := range r.Detectors() {
		for seed := uint64(0); seed < 50; seed++ {
			k, err := keygen.Key(r, d.ID, seed)
			if err != nil {
				t.Fatalf("Key(%s, %d): %v", d.ID, seed, err)
			}
			if !d.MatchString(k) || !keygen.HasMarker(k) {
				t.Fatalf("Key(%s, %d) does not match or lacks the marker (len %d)", d.ID, seed, len(k))
			}
		}
	}
}

func TestKeyDeterministic(t *testing.T) {
	r := embedded(t)
	a, _ := keygen.Key(r, "openai.project-key", 7)
	b, _ := keygen.Key(r, "openai.project-key", 7)
	c, _ := keygen.Key(r, "openai.project-key", 8)
	if a != b {
		t.Error("same seed gave different keys")
	}
	if a == c {
		t.Error("different seeds gave the same key")
	}
	// A provider id means its first pattern in file order.
	p, _ := keygen.Key(r, "openai", 7)
	if p != a {
		t.Error(`Key("openai") is not Key("openai.project-key")`)
	}
}

func TestMarkerPosition(t *testing.T) {
	r := embedded(t)
	start, _ := keygen.Key(r, "anthropic.api-key", 1)
	if !strings.HasPrefix(start, "sk-ant-api03-"+keygen.Marker) {
		t.Error("position start: marker not at the start of the first run")
	}
	end, _ := keygen.Key(r, "openai.user-key", 1)
	if !strings.HasSuffix(end, keygen.Marker) {
		t.Error("position end: marker not at the end of the last run")
	}
}

func TestHexAlphabet(t *testing.T) {
	r := custom(t, `  - name: hex-key
    regex: '\b[0-9a-f]{64}\b'
    confidence: low
    test_marker: {encoding: hex}
  - name: upper-hex
    regex: '\bUH[0-9A-F]{40}\b'
    confidence: low
    test_marker: {position: start, encoding: hex}
`)
	h := hex.EncodeToString([]byte(keygen.Marker))
	k, err := keygen.Key(r, "custom.hex-key", 3)
	if err != nil {
		t.Fatal(err)
	}
	if len(k) != 64 || !strings.Contains(k, h) || !keygen.HasMarker(k) {
		t.Errorf("hex key wrong: len %d", len(k))
	}
	u, err := keygen.Key(r, "custom.upper-hex", 3)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(u, "UH"+strings.ToUpper(h)) || !keygen.HasMarker(u) {
		t.Error("uppercase hex marker not at start")
	}
	if got := keygen.MarkerFor(registry.Pattern{TestMarker: &registry.TestMarker{Encoding: "hex"}}); len(got) != 2 || got[0] != h {
		t.Errorf("MarkerFor(hex) = %v", got)
	}
	if keygen.HasMarker("plain") {
		t.Error("HasMarker on a string without marker")
	}
}

func TestRegexConstructs(t *testing.T) {
	r := custom(t, `  - name: mixed
    regex: '^(?:pre|PRE)_(?:ab){2}x?.[a-z]{2}(?i:Q)[A-Z0-9]{16,20}$'
    confidence: low
  - name: grouped
    regex: '\bG_([A-Z]{14,30})\b'
    confidence: low
    secret_group: 1
`)
	for _, id := range []string{"custom.mixed", "custom.grouped", "custom-old.grouped", "custom"} {
		for seed := uint64(0); seed < 30; seed++ {
			if _, err := keygen.Key(r, id, seed); err != nil {
				t.Fatalf("Key(%s, %d): %v", id, seed, err)
			}
		}
	}
}

func TestErrors(t *testing.T) {
	r := custom(t, `  - name: lower
    regex: 'lo_[a-z]{30}'
    confidence: low
  - name: short
    regex: 'sh_[A-Z]{4}'
    confidence: low
  - name: impossible
    regex: '[A-Z]{20}\bx'
    confidence: low
`)
	var ue *keygen.UnknownDetectorError
	if _, err := keygen.Key(r, "nope.key", 1); !errors.As(err, &ue) || ue.ID != "nope.key" || !errors.Is(err, keygen.ErrUnknownDetector) {
		t.Errorf("unknown id error = %v", err)
	}
	if _, err := keygen.Key(nil, "x", 1); !errors.Is(err, keygen.ErrUnknownDetector) {
		t.Errorf("nil registry error = %v", err)
	}
	if _, err := keygen.Key(r, "custom.lower", 1); !errors.Is(err, keygen.ErrNoMarkerSlot) {
		t.Errorf("lowercase-only error = %v", err)
	}
	if _, err := keygen.Key(r, "custom.short", 1); !errors.Is(err, keygen.ErrNoMarkerSlot) {
		t.Errorf("short run error = %v", err)
	}
	if _, err := keygen.Key(r, "custom.impossible", 1); !errors.Is(err, keygen.ErrNoMatch) {
		t.Errorf("impossible error = %v", err)
	}
	for tmpl, want := range map[string]error{
		`{{key "custom.lower"}}`:      keygen.ErrNoMarkerSlot,
		`{{key "custom.impossible"}}`: keygen.ErrNoMatch,
		`{{key "nope"}}`:              keygen.ErrUnknownDetector,
		`{{key "custom.short" 1 2}}`:  keygen.ErrTemplate,
		`{{key "custom.short" -1}}`:   keygen.ErrTemplate,
		`{{key`:                       keygen.ErrTemplate,
		`{{.Missing.Field}}`:          keygen.ErrTemplate,
	} {
		if _, err := keygen.Expand(r, tmpl, 1); !errors.Is(err, want) {
			t.Errorf("Expand(%q) error = %v, want %v", tmpl, err, want)
		}
	}
}

func TestExpand(t *testing.T) {
	r := embedded(t)
	tmpl := "OPENAI_API_KEY={{key \"openai\"}}\nA={{key \"openai.project-key\"}}\nB={{key \"openai.project-key\" 1}}\nC={{key \"anthropic.api-key\"}}\n"
	out, err := keygen.Expand(r, tmpl, 7)
	if err != nil {
		t.Fatal(err)
	}
	again, _ := keygen.Expand(r, tmpl, 7)
	if out != again {
		t.Error("Expand is not deterministic")
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 4 {
		t.Fatalf("lines = %d", len(lines))
	}
	val := func(i int) string { return lines[i][strings.Index(lines[i], "=")+1:] }
	if val(0) != val(1) {
		t.Error(`{{key "openai"}} and {{key "openai.project-key"}} differ`)
	}
	if val(1) == val(2) {
		t.Error("variant 1 equals variant 0")
	}
	d, _ := r.Detector("anthropic.api-key")
	if !d.MatchString(val(3)) {
		t.Error("anthropic key does not match")
	}
}

func TestEncodingFuncs(t *testing.T) {
	if got := keygen.B64("ab/c"); got != "YWIvYw==" {
		t.Errorf("B64 = %q", got)
	}
	if got := keygen.B64URL("\xfb\xff\xbf"); got != "-_-_" {
		t.Errorf("B64URL = %q", got)
	}
	if got := keygen.Pct("a-1"); got != "%61%2D%31" {
		t.Errorf("Pct = %q", got)
	}
	if got := keygen.JSONEsc("a-b_c/d"); got != "a"+`\`+"u002db"+`\`+"u005fc"+`\/d` {
		t.Errorf("JSONEsc = %q", got)
	}
	r := embedded(t)
	key, err := keygen.Key(r, "openai", 3)
	if err != nil {
		t.Fatal(err)
	}
	for tmpl, want := range map[string]string{
		`{{b64 (key "openai")}}`:         keygen.B64(key),
		`{{b64 (b64 (key "openai"))}}`:   keygen.B64(keygen.B64(key)),
		`{{b64url (key "openai")}}`:      keygen.B64URL(key),
		`{{pct (key "openai")}}`:         keygen.Pct(key),
		`x {{jsonesc (key "openai")}} y`: "x " + keygen.JSONEsc(key) + " y",
	} {
		got, err := keygen.Expand(r, tmpl, 3)
		if err != nil || got != want {
			t.Errorf("Expand(%s): err %v, output differs", tmpl, err)
		}
		if strings.Contains(got, "=") && strings.Contains(tmpl, "b64url") {
			t.Errorf("b64url output is padded")
		}
	}
}

func TestKeyPart(t *testing.T) {
	r := embedded(t)
	for _, c := range []struct{ provider, part, pattern string }{
		{"aws", "access_key_id", "aws.access-key-id"},
		{"aws", "secret_access_key", "aws.secret-access-key"},
		{"azure-openai", "api_key", "azure-openai.api-key"},
		{"azure-openai", "resource", "azure-openai.endpoint"},
	} {
		got, err := keygen.KeyPart(r, c.provider, c.part, 7)
		if err != nil {
			t.Fatalf("KeyPart(%s, %s): %v", c.provider, c.part, err)
		}
		want, _ := keygen.Key(r, c.pattern, 7)
		if got != want || !keygen.HasMarker(got) {
			t.Errorf("KeyPart(%s, %s) differs from Key(%s)", c.provider, c.part, c.pattern)
		}
	}
	out, err := keygen.Expand(r, `{{keypart "aws" "secret_access_key"}} {{keypart "aws" "secret_access_key" 1}} {{key "aws.secret-access-key" 1}}`, 7)
	if err != nil {
		t.Fatal(err)
	}
	f := strings.Fields(out)
	if len(f) != 3 || f[0] == f[1] || f[1] != f[2] {
		t.Error("keypart variants do not follow the key variant rules")
	}
	var ue *keygen.UnknownDetectorError
	for _, c := range [][2]string{{"aws", "nope"}, {"openai", "api_key"}, {"nope", "x"}} {
		if _, err := keygen.KeyPart(r, c[0], c[1], 1); !errors.As(err, &ue) || ue.ID != c[0]+"."+c[1] {
			t.Errorf("KeyPart(%s, %s) error = %v", c[0], c[1], err)
		}
	}
	if _, err := keygen.KeyPart(nil, "aws", "x", 1); !errors.Is(err, keygen.ErrUnknownDetector) {
		t.Errorf("nil registry error = %v", err)
	}
	for tmpl, want := range map[string]error{
		`{{keypart "aws" "nope"}}`:              keygen.ErrUnknownDetector,
		`{{keypart "aws" "access_key_id" 1 2}}`: keygen.ErrTemplate,
		`{{keypart "aws" "access_key_id" -1}}`:  keygen.ErrTemplate,
	} {
		if _, err := keygen.Expand(r, tmpl, 1); !errors.Is(err, want) {
			t.Errorf("Expand(%q) error = %v, want %v", tmpl, err, want)
		}
	}
}

// TestEmptyWidthAlternative checks that boundary groups add no character to a key.
func TestEmptyWidthAlternative(t *testing.T) {
	r := custom(t, `  - name: bounded
    regex: '(?:^|[^A-Za-z0-9])([A-Z0-9]{20})(?:$|[^A-Za-z0-9=])'
    confidence: low
    secret_group: 1
  - name: empty-alt
    regex: 'E_(?:|x)(?:\B|y)[A-Z]{16}'
    confidence: low
`)
	for seed := uint64(0); seed < 30; seed++ {
		k, err := keygen.Key(r, "custom.bounded", seed)
		if err != nil {
			t.Fatal(err)
		}
		if len(k) != 20 {
			t.Fatalf("seed %d: boundary groups added characters (len %d)", seed, len(k))
		}
		e, err := keygen.Key(r, "custom.empty-alt", seed)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(e, "E_") || len(e) != 18 {
			t.Fatalf("seed %d: empty alternative not preferred (len %d)", seed, len(e))
		}
	}
}
