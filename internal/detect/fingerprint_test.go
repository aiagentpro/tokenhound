package detect_test

import (
	"crypto/sha256"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/aiagentpro/tokenhound/internal/detect"
	"github.com/aiagentpro/tokenhound/internal/registry"
	"github.com/aiagentpro/tokenhound/tools/testkeys/keygen"
)

var update = flag.Bool("update", false, "rewrite golden files under testdata")

var idRE = regexp.MustCompile(`^th_[0-9a-f]{16}$`)

// reference reimplements the documented formula without sharing code with Fingerprint.
func reference(provider string, parts ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(append([]string{provider}, parts...), "\x00")))
	return "th_" + fmt.Sprintf("%x", sum[:8])
}

func embedded(t *testing.T) *registry.Registry {
	t.Helper()
	r, _, err := registry.Default()
	if err != nil {
		t.Fatalf("registry.Default: %v", err)
	}
	return r
}

func key(t *testing.T, r *registry.Registry, id string, seed uint64) string {
	t.Helper()
	k, err := keygen.Key(r, id, seed)
	if err != nil {
		t.Fatalf("keygen.Key(%s, %d): %v", id, seed, err)
	}
	return k
}

// TestFingerprintGolden pins the ids (never the keys) of generated keys for every
// embedded detector, plus a two-part credential. Rerun with -update when a detector
// is added or changed.
func TestFingerprintGolden(t *testing.T) {
	r := embedded(t)
	var b strings.Builder
	for _, d := range r.Detectors() {
		for _, seed := range []uint64{1, 2} {
			k := key(t, r, d.ID, seed)
			fmt.Fprintf(&b, "%s seed=%d %s\n", d.ID, seed, detect.Fingerprint(d.Provider, k))
		}
	}
	first, second := key(t, r, "openai", 1), key(t, r, "anthropic", 1)
	fmt.Fprintf(&b, "two-part seed=1 %s\n", detect.Fingerprint("example", first, second))
	got := b.String()

	path := filepath.Join("testdata", "fingerprint.golden")
	if *update {
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("missing golden %s; run go test ./internal/detect/... -update", path)
	}
	if got != string(want) {
		t.Errorf("fingerprints differ from %s; run with -update\ngot:\n%s", path, got)
	}
	if strings.Contains(string(want), keygen.Marker) {
		t.Error("golden contains key material")
	}
}

func TestFingerprintMatchesFormula(t *testing.T) {
	r := embedded(t)
	cases := [][]string{
		{"openai", key(t, r, "openai", 3)},
		{"anthropic", key(t, r, "anthropic", 3)},
		{"aws", "AKIA" + keygen.Marker, key(t, r, "openai", 4)},
		{"x"},
		{"", ""},
		{"p", "", ""},
	}
	for _, c := range cases {
		got := detect.Fingerprint(c[0], c[1:]...)
		if want := reference(c[0], c[1:]...); got != want {
			t.Errorf("Fingerprint(%q) = %s, want %s", c, got, want)
		}
		if !idRE.MatchString(got) {
			t.Errorf("Fingerprint(%q) = %s, not th_ + 16 lowercase hex", c, got)
		}
	}
}

func TestFingerprintSensitivity(t *testing.T) {
	r := embedded(t)
	a, b := key(t, r, "openai", 5), key(t, r, "openai", 6)
	base := detect.Fingerprint("openai", a, b)
	others := map[string]string{
		"provider":     detect.Fingerprint("anthropic", a, b),
		"part order":   detect.Fingerprint("openai", b, a),
		"first part":   detect.Fingerprint("openai", a+"x", b),
		"second part":  detect.Fingerprint("openai", a, b+"x"),
		"fewer parts":  detect.Fingerprint("openai", a),
		"joined parts": detect.Fingerprint("openai", a+b),
	}
	for name, id := range others {
		if id == base {
			t.Errorf("changing %s kept id %s", name, id)
		}
	}
	if detect.Fingerprint("openai", a, b) != base {
		t.Error("Fingerprint is not deterministic")
	}
}
