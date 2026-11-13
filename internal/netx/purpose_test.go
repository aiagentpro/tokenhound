package netx

import "testing"

func TestPurposes(t *testing.T) {
	want := []Purpose{"verify", "registry", "forge", "alert", "image", "git", "ping"}
	got := Purposes()
	if len(got) != len(want) {
		t.Fatalf("Purposes() = %v", got)
	}
	for i := range want {
		if got[i] != want[i] || !got[i].Valid() {
			t.Errorf("purpose %d = %q valid=%v, want %q", i, got[i], got[i].Valid(), want[i])
		}
	}
	for _, p := range []Purpose{"", "telemetry", "VERIFY", "verify "} {
		if p.Valid() {
			t.Errorf("%q is valid", p)
		}
	}
}

func TestNewUnknownPurpose(t *testing.T) {
	c, err := New(Purpose("telemetry"), Config{}, mustAllow(t, apiHost))
	if c != nil {
		t.Fatal("client returned for unknown purpose")
	}
	e := netxErr(t, err, CodePurpose)
	if e.Purpose != "" {
		t.Errorf("invalid purpose kept: %q", e.Purpose)
	}
}

func TestEveryPurposeNeedsAllowlist(t *testing.T) {
	for _, p := range Purposes() {
		if _, err := New(p, Config{}, nil); err == nil {
			t.Errorf("%s: nil allowlist accepted", p)
		} else {
			wantCode(t, err, CodeConfig)
		}
		c, err := New(p, Config{}, mustAllow(t))
		if err != nil {
			t.Fatalf("%s: %v", p, err)
		}
		before := Dials()
		_, err = c.Do(get(t, nil, "https://"+apiHost+"/"))
		wantCode(t, err, CodeHostNotAllowed)
		if Dials() != before {
			t.Errorf("%s: empty allowlist dialled", p)
		}
	}
}
