package corpus

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aiagentpro/tokenhound/benchmark/internal/lock"
	"github.com/aiagentpro/tokenhound/benchmark/internal/thmod"
)

// pinnedPlan plans the full committed corpus with the pinned TokenHound registry
// and tools/testkeys; skipped only when the commit is not in this clone and
// BENCH_REQUIRE_PIN is not 1.
func pinnedPlan(t *testing.T, seed uint64) (*Plan, *thmod.Registry) {
	t.Helper()
	l, err := lock.Load(filepath.Join("..", "..", "tools.lock"))
	if err != nil {
		t.Fatal(err)
	}
	src := thmod.FromLock(l)
	t.Cleanup(thmod.Cleanup)
	dir, err := src.Dir(context.Background())
	if thmod.PinMissing(err) {
		t.Skip("pinned TokenHound commit not in this clone: " + err.Error())
	}
	if err != nil {
		t.Fatal(err)
	}
	reg, err := thmod.LoadRegistry(dir)
	if err != nil {
		t.Fatal(err)
	}
	tpls, err := LoadTemplates(filepath.Join("..", "..", "templates"))
	if err != nil {
		t.Fatal(err)
	}
	p, err := NewPlan(context.Background(), Options{Seed: seed, Scale: ScaleFull, Templates: tpls, Registry: reg, Keys: TestKeys{Src: src}})
	if err != nil {
		t.Fatal(err)
	}
	return p, reg
}

// TestDecoyLinesMatchNoPattern renders the committed templates and checks that no
// decoy line matches any registry pattern, keyword-gated ones included.
func TestDecoyLinesMatchNoPattern(t *testing.T) {
	p, reg := pinnedPlan(t, 20261113)
	checked := 0
	for _, in := range p.Instances {
		for fi := range in.Template.Files {
			content, slots := p.renderFile(in, fi, false)
			lines := strings.Split(content, "\n")
			for _, s := range slots {
				if s.decoy < 0 {
					continue
				}
				checked++
				line := lines[s.line-1]
				for _, prov := range reg.Providers {
					for _, pat := range prov.Patterns {
						if pat.Regex.MatchString(line) {
							t.Errorf("%s/%s line %d: decoy line matches %s.%s", in.Base, in.Template.Files[fi].RelPath, s.line, prov.ID, pat.Name)
						}
					}
				}
			}
		}
	}
	if checked < MinDecoys {
		t.Fatalf("checked %d decoy lines", checked)
	}
}
