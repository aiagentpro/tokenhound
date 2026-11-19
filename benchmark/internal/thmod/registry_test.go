package thmod

import (
	"reflect"
	"strings"
	"testing"
)

func TestLoadRegistry(t *testing.T) {
	reg, err := LoadRegistry("testdata")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(reg.Surfaces, []string{"alpha", "beta"}) {
		t.Fatalf("surfaces %v", reg.Surfaces)
	}
	if len(reg.Providers) != 2 || reg.Providers[0].ID != "pair" {
		t.Fatalf("providers %+v", reg.Providers)
	}
	pair, _ := reg.Provider("pair")
	dets := pair.PrimaryDetectors()
	if len(dets) != 2 || dets[0].ID != "pair.id" || dets[1].ID != "pair.token" {
		t.Fatalf("primary detectors %+v", dets)
	}
	if !dets[0].IsPaired() || !dets[0].NeedsContext() || dets[1].IsPaired() || dets[1].NeedsContext() {
		t.Error("pairing or context flags wrong")
	}
	if got := dets[0].EnvNames(); !reflect.DeepEqual(got, []string{"PAIR_ID", "PAIR_SECRET"}) {
		t.Errorf("paired env names %v", got)
	}
	if v := dets[0].VerifyBlock(); v == nil || !reflect.DeepEqual(v.Extract, []string{"org"}) {
		t.Errorf("provider verify block %+v", v)
	}
	if v := dets[1].VerifyBlock(); v == nil || !reflect.DeepEqual(v.Extract, []string{"tier"}) {
		t.Errorf("pattern verify block %+v", v)
	}
	solo, _ := reg.Provider("solo")
	d := solo.PrimaryDetectors()[0]
	if d.VerifyBlock() != nil {
		t.Error("solo has no verify block")
	}
	if got := d.EnvNames(); !reflect.DeepEqual(got, []string{"SOLO_API_KEY"}) {
		t.Errorf("derived env name %v", got)
	}
}

func TestLoadRegistryMissing(t *testing.T) {
	if _, err := LoadRegistry(t.TempDir()); err == nil {
		t.Fatal("empty dir accepted")
	}
}

func TestEnvNamesOnePerPart(t *testing.T) {
	reg, err := LoadRegistry("testdata")
	if err != nil {
		t.Fatal(err)
	}
	pair, _ := reg.Provider("pair")
	d := pair.PrimaryDetectors()[0]
	EnvOverrides[d.ID] = "SINGLE"
	defer delete(EnvOverrides, d.ID)
	if got := d.EnvNames(); len(got) != d.PartCount() || d.PartCount() != 2 {
		t.Fatalf("paired detector env names %v for %d parts", got, d.PartCount())
	}
	pair.EnvVars = nil
	if got := d.EnvNames(); len(got) != 2 || got[1] != "PAIR_SECRET" {
		t.Fatalf("derived part names %v", got)
	}
}

func TestCheckModule(t *testing.T) {
	commit := "feecd1927feb6a7346d19b01622792bee3c7beeb"
	ok := []struct {
		s           Source
		sum, origin string
	}{
		{Source{Version: commit}, "h1:any", commit},
		{Source{Version: "v1.0.0", Sum: "h1:x"}, "h1:x", commit},
	}
	for _, c := range ok {
		if err := checkModule(c.s, c.sum, c.origin); err != nil {
			t.Errorf("%+v: %v", c.s, err)
		}
	}
	bad := []struct {
		s           Source
		sum, origin string
	}{
		{Source{Version: commit}, "h1:any", ""},                      // no origin: cannot prove the pin
		{Source{Version: commit}, "h1:any", strings.Repeat("a", 40)}, // another commit
		{Source{Version: "v1.0.0"}, "h1:x", commit},                  // tag without sum
		{Source{Version: "v1.0.0", Sum: "h1:x"}, "h1:y", commit},     // sum differs
	}
	for _, c := range bad {
		if err := checkModule(c.s, c.sum, c.origin); err == nil {
			t.Errorf("%+v sum %s origin %q accepted", c.s, c.sum, c.origin)
		}
	}
}

func TestGitEnvDropsGitVariables(t *testing.T) {
	t.Setenv("GIT_DIR", "/elsewhere")
	t.Setenv("GIT_INDEX_FILE", "/elsewhere/index")
	for _, kv := range GitEnv("X=1") {
		if strings.HasPrefix(kv, "GIT_DIR=") || strings.HasPrefix(kv, "GIT_INDEX_FILE=") {
			t.Fatalf("leaked %s", kv)
		}
	}
}
