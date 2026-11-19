package corpus

import (
	"encoding/hex"
	"math/rand/v2"
	"regexp"
	"strings"
	"testing"
)

func TestNeutralizeUsesThePatternAlphabet(t *testing.T) {
	hexMarker := hex.EncodeToString([]byte(Marker))
	cases := []struct {
		key  string
		re   string
		want string // regexp the neutral key must fully match
	}{
		{"AKIAVG" + Marker, `\bAKIA[A-Z2-7]{16}\b`, `^AKIA[A-Z2-7]{16}$`},
		{"zz" + "_x_16df" + hexMarker + "_6425", `\bzz_x_[0-9a-f]{32}_[0-9a-f]{4}\b`, `^zz_x_[0-9a-f]{32}_6425$`},
		{"https://" + hexMarker + ".example.test", `https://([a-z0-9-]{1,63})\.example\.test`, `^https://[a-z0-9]{28}\.example\.test$`},
		{"X" + strings.ToUpper(hexMarker), `X[0-9A-F]{28}`, `^X[0-9A-F]{28}$`},
	}
	for _, c := range cases {
		re := regexp.MustCompile(c.re)
		got, err := Neutralize(c.key, re, rand.New(rand.NewPCG(1, 2)))
		if err != nil {
			t.Fatalf("%s: %v", c.key, err)
		}
		if HasMarker(got) || len(got) != len(c.key) || !regexp.MustCompile(c.want).MatchString(got) {
			t.Errorf("Neutralize(%q) = %q", c.key, got)
		}
		again, _ := Neutralize(c.key, re, rand.New(rand.NewPCG(1, 2)))
		if again != got {
			t.Error("not deterministic for one seed")
		}
	}
	if _, err := Neutralize("nomatch", regexp.MustCompile(`^AKIA`), rand.New(rand.NewPCG(1, 2))); err == nil {
		t.Error("a key that does not match its pattern was accepted")
	}
}

// TestNeutralizeTerminates: a position that accepts only the marker's own
// character cannot be neutralized; Neutralize returns ErrNeutralize, not a loop.
func TestNeutralizeTerminates(t *testing.T) {
	re := regexp.MustCompile(`K` + Marker)
	if _, err := Neutralize("K"+Marker, re, rand.New(rand.NewPCG(1, 2))); err != ErrNeutralize {
		t.Fatalf("err = %v", err)
	}
	// One fixed character inside an otherwise free run: only that one is kept.
	re = regexp.MustCompile(`[A-Z]{3}E[A-Z]{10}`)
	got, err := Neutralize(Marker, re, rand.New(rand.NewPCG(1, 2)))
	if err != nil || HasMarker(got) || got[3] != 'E' || !re.MatchString(got) {
		t.Fatalf("got %q, %v", got, err)
	}
}

// TestNeutralizeIsAnchored: an unanchored pattern still validates the whole key.
func TestNeutralizeIsAnchored(t *testing.T) {
	re := regexp.MustCompile(`zz[A-Z]{14}`)
	if _, err := Neutralize("x zz"+Marker, re, rand.New(rand.NewPCG(1, 2))); err != ErrNeutralize {
		t.Fatalf("a key with text around its match was accepted: %v", err)
	}
	got, err := Neutralize("zz"+Marker, re, rand.New(rand.NewPCG(1, 2)))
	if err != nil || HasMarker(got) || got[:2] != "zz" {
		t.Fatalf("got %q, %v", got, err)
	}
}
