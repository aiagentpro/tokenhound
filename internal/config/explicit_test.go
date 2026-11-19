package config

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/aiagentpro/tokenhound/pkg/model"
)

// writeOutside writes s to name in a new directory outside any fixture root and
// returns its absolute path.
func writeOutside(t *testing.T, name, s string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// TestExplicitIgnoreFile: Input.IgnoreFile replaces the configured and default
// project ignore file, may sit outside the root, keeps project scope with
// root-relative patterns, and is required.
func TestExplicitIgnoreFile(t *testing.T) {
	base := writeOutside(t, "base.ignore", "path:config/**\n")
	o := fixture{
		project:    "ignore_file: ci/head.ignore\n",
		files:      map[string]string{"ci/head.ignore": "path:*.env\n", IgnoreFile: "path:never\n"},
		ignoreFile: base,
	}.run(t).mustOK(t)
	want := model.IgnoreRule{Kind: model.IgnorePath, Pattern: "config/**", Scope: model.IgnoreScopeProject, Source: "base.ignore", SourceLine: 1}
	if len(o.res.Ignore) != 1 || o.res.Ignore[0] != want {
		t.Errorf("rules = %+v", o.res.Ignore)
	}

	// An empty stand-in silences the head-ref default file.
	empty := writeOutside(t, "empty.ignore", "")
	o = fixture{files: map[string]string{IgnoreFile: "id:th_0123456789abcdef\n"}, ignoreFile: empty}.run(t).mustOK(t)
	if len(o.res.Ignore) != 0 {
		t.Errorf("empty stand-in rules = %+v", o.res.Ignore)
	}

	// Relative to Cwd (the fixture root).
	o = fixture{files: map[string]string{"x/y.ignore": "path:a\n"}, ignoreFile: "x/y.ignore"}.run(t).mustOK(t)
	if len(o.res.Ignore) != 1 || o.res.Ignore[0].Pattern != "x/a" {
		t.Errorf("relative rules = %+v", o.res.Ignore)
	}

	// Missing is an issue, even though the default file would be optional.
	missing := filepath.Join(t.TempDir(), "none.ignore")
	got := fixture{ignoreFile: missing}.run(t).issues(t)
	if !slices.Equal(got, []string{`ignore file "` + filepath.ToSlash(missing) + `" cannot be read`}) {
		t.Errorf("issues = %q", got)
	}
}

// TestExplicitBaselineFile: Input.BaselineFile replaces the configured and default
// baseline, may sit outside the root, and a missing one is no baseline with the
// usual baseline_missing warning under new_only.
func TestExplicitBaselineFile(t *testing.T) {
	const other = `{"schema_version": 1, "tool_version": "1", "registry_snapshot": "s", "findings": []}`
	base := writeOutside(t, "base.json", goodBaseline)
	o := fixture{
		project:      "baseline: ci/head.json\n",
		files:        map[string]string{"ci/head.json": other, BaselineFile: other},
		baselineFile: base,
	}.run(t).mustOK(t)
	if o.res.Baseline == nil || len(o.res.Baseline.Findings) != 1 {
		t.Errorf("baseline = %+v", o.res.Baseline)
	}
	p, err := BaselinePath(o.res, o.root, o.root)
	if err != nil || p != base {
		t.Errorf("BaselinePath = %q %v", p, err)
	}

	missing := filepath.Join(t.TempDir(), "none.json")
	o = fixture{files: map[string]string{BaselineFile: goodBaseline}, baselineFile: missing, flags: Flags{NewOnly: ptr(true)}}.run(t).mustOK(t)
	want := []string{"baseline_missing " + filepath.ToSlash(missing) + " not_found"}
	if o.res.Baseline != nil || !slices.Equal(locations(o.warns), want) {
		t.Errorf("missing: baseline %+v warnings %v", o.res.Baseline, locations(o.warns))
	}
}
