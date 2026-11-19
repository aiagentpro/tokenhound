package api_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/aiagentpro/tokenhound/internal/registry"
	"github.com/aiagentpro/tokenhound/pkg/config"
	"github.com/aiagentpro/tokenhound/pkg/tokenhound"
	"github.com/aiagentpro/tokenhound/tools/testkeys/keygen"
)

// TestScanBaseline: a baseline a library caller builds sets NewVsBaseline on the
// final id; config.Load reads the baseline file into Options.Baseline; an invalid
// library baseline is ErrInvalidBaseline.
func TestScanBaseline(t *testing.T) {
	reg, _, err := registry.Default()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	for i, seed := range []uint64{90, 91} {
		key, err := keygen.Key(reg, "openai", seed)
		if err != nil {
			t.Fatal(err)
		}
		name := filepath.Join(dir, string(rune('a'+i))+".env")
		if err := os.WriteFile(name, []byte("OPENAI_API_KEY="+key+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	scan := func(opts tokenhound.Options) *tokenhound.Report {
		t.Helper()
		opts.Sources = []tokenhound.Source{tokenhound.Path(dir)}
		opts.Verify.Disabled, opts.IncludeTestKeys = true, true
		res, err := tokenhound.Scan(context.Background(), opts)
		if err != nil {
			t.Fatal(err)
		}
		return res.Wait()
	}
	rep := scan(tokenhound.Options{})
	if len(rep.Findings) != 2 || rep.Findings[0].NewVsBaseline != nil {
		t.Fatalf("no baseline: %+v", rep.Findings)
	}
	old := rep.Findings[0]
	b := &tokenhound.Baseline{SchemaVersion: tokenhound.BaselineSchemaVersion, Findings: []tokenhound.BaselineFinding{
		{ID: old.ID, Provider: old.Provider, Detector: old.Detector, Redacted: old.Redacted},
	}}
	for _, f := range scan(tokenhound.Options{Baseline: b}).Findings {
		if f.NewVsBaseline == nil || *f.NewVsBaseline != (f.ID != old.ID) {
			t.Errorf("finding %s new_vs_baseline %v", f.ID, f.NewVsBaseline)
		}
	}

	for _, bad := range []*tokenhound.Baseline{
		{SchemaVersion: 2},
		{SchemaVersion: 1, Findings: []tokenhound.BaselineFinding{{ID: "th_nothex"}}},
	} {
		_, err := tokenhound.Scan(context.Background(), tokenhound.Options{Baseline: bad, Sources: []tokenhound.Source{tokenhound.Path(dir)}})
		if !errors.Is(err, tokenhound.ErrInvalidBaseline) {
			t.Errorf("err = %v", err)
		}
	}

	data := `{"schema_version": 1, "tool_version": "x", "registry_snapshot": "y", "findings": [` +
		`{"id": "` + old.ID + `", "provider": "openai", "detector": "openai", "redacted": "r"}]}` + "\n"
	if err := os.WriteFile(filepath.Join(dir, config.BaselineFile), []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	opts, err := config.Load(config.Input{Root: dir, LookupEnv: func(string) (string, bool) { return "", false },
		UserConfigDir: func() (string, error) { return "", os.ErrNotExist }})
	if err != nil {
		t.Fatal(err)
	}
	if opts.Baseline == nil || len(opts.Baseline.Findings) != 1 || opts.Baseline.Findings[0].ID != old.ID {
		t.Fatalf("Options.Baseline = %+v", opts.Baseline)
	}
	baselined := 0
	for _, f := range scan(opts).Findings {
		if f.NewVsBaseline != nil && !*f.NewVsBaseline {
			baselined++
		}
	}
	if baselined != 1 {
		t.Errorf("%d baselined findings, want 1", baselined)
	}
}
