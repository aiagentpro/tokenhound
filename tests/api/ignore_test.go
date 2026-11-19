package api_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aiagentpro/tokenhound/internal/registry"
	"github.com/aiagentpro/tokenhound/pkg/config"
	"github.com/aiagentpro/tokenhound/pkg/tokenhound"
	"github.com/aiagentpro/tokenhound/tools/testkeys/keygen"
)

// TestScanIgnoreRules: rules a library caller builds suppress through Options.Ignore,
// and rules parsed by config.Load do the same.
func TestScanIgnoreRules(t *testing.T) {
	reg, _, err := registry.Default()
	if err != nil {
		t.Fatal(err)
	}
	key, err := keygen.Key(reg, "openai", 81)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "config"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "config", "a.env"), []byte("OPENAI_API_KEY="+key+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	scan := func(opts tokenhound.Options) tokenhound.Finding {
		t.Helper()
		opts.Sources = []tokenhound.Source{tokenhound.Path(dir)}
		opts.Verify.Disabled, opts.IncludeTestKeys = true, true
		res, err := tokenhound.Scan(context.Background(), opts)
		if err != nil {
			t.Fatal(err)
		}
		rep := res.Wait()
		if len(rep.Findings) != 1 {
			t.Fatalf("%d findings", len(rep.Findings))
		}
		return rep.Findings[0]
	}
	f := scan(tokenhound.Options{Ignore: []tokenhound.IgnoreRule{{Kind: tokenhound.IgnorePath, Pattern: "config/**", Scope: tokenhound.IgnoreScopeProject}}})
	if !f.Suppressed || f.SuppressionReason != tokenhound.ReasonIgnorePath {
		t.Errorf("library rule: %+v", f)
	}

	if err := os.WriteFile(filepath.Join(dir, ".tokenhound-ignore"), []byte("id:"+f.ID+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	opts, err := config.Load(config.Input{Root: dir, LookupEnv: func(string) (string, bool) { return "", false },
		UserConfigDir: func() (string, error) { return "", os.ErrNotExist }})
	if err != nil {
		t.Fatal(err)
	}
	f = scan(tokenhound.Options{Ignore: opts.Ignore})
	if !f.Suppressed || f.SuppressionReason != tokenhound.ReasonIgnoreID {
		t.Errorf("config rule: %+v", f)
	}
}

// TestScanInvalidIgnoreRule: Scan rejects an invalid rule a library caller built, and
// the error never carries the rule value.
func TestScanInvalidIgnoreRule(t *testing.T) {
	const value = "sk-proj-TOKENHOUNDTEST-value"
	for _, r := range []tokenhound.IgnoreRule{
		{Kind: "regex", Pattern: value, Scope: tokenhound.IgnoreScopeProject},
		{Kind: tokenhound.IgnoreID, Pattern: value, Scope: tokenhound.IgnoreScopeProject},
		{Kind: tokenhound.IgnorePath, Pattern: value + "/[", Scope: tokenhound.IgnoreScopeProject},
		{Kind: tokenhound.IgnoreLoc, Pattern: value, Scope: tokenhound.IgnoreScopeProject},
	} {
		_, err := tokenhound.Scan(context.Background(), tokenhound.Options{
			Ignore:  []tokenhound.IgnoreRule{r},
			Sources: []tokenhound.Source{tokenhound.Reader("-", strings.NewReader(""))},
		})
		if !errors.Is(err, tokenhound.ErrInvalidIgnoreRule) || strings.Contains(err.Error(), value) {
			t.Errorf("rule %+v: err = %v", r.Kind, err)
		}
	}
}
