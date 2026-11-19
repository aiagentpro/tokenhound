package config

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/aiagentpro/tokenhound/pkg/model"
)

const goodBaseline = `{"schema_version": 1, "tool_version": "1.2.3", "registry_snapshot": "s", "findings": [
  {"id": "th_0123456789abcdef", "provider": "openai", "detector": "openai.project-key", "redacted": "sk-pro...a1b2 (51)"}
]}
`

func TestParseBaseline(t *testing.T) {
	b, iss := ParseBaseline([]byte(goodBaseline), "b.json")
	want := model.BaselineFinding{ID: "th_0123456789abcdef", Provider: "openai", Detector: "openai.project-key", Redacted: "sk-pro...a1b2 (51)"}
	if len(iss) != 0 || b.SchemaVersion != 1 || b.ToolVersion != "1.2.3" || b.RegistrySnapshot != "s" || len(b.Findings) != 1 || b.Findings[0] != want {
		t.Fatalf("baseline = %+v, issues %v", b, iss)
	}
	b, iss = ParseBaseline([]byte(`{"schema_version": 1, "tool_version": "", "registry_snapshot": "", "findings": []}`), "b.json")
	if len(iss) != 0 || b.Findings == nil || len(b.Findings) != 0 {
		t.Errorf("empty = %+v %v", b, iss)
	}
	for _, tc := range []struct{ name, body, want string }{
		{"syntax", `{`, "b.json: (root): invalid JSON syntax"},
		{"trailing junk", goodBaseline + "x", "b.json: (root): invalid JSON syntax"},
		{"version 2", strings.Replace(goodBaseline, `"schema_version": 1`, `"schema_version": 2`, 1), "b.json: schema_version: unsupported baseline version 2 (supported: 1)"},
		{"huge version", strings.Replace(goodBaseline, `"schema_version": 1`, `"schema_version": 1`+strings.Repeat("0", 40), 1), "b.json: schema_version: unsupported baseline version (supported: 1)"},
		{"fraction version", strings.Replace(goodBaseline, `"schema_version": 1`, `"schema_version": 1.5`, 1), "b.json: schema_version: value must be of type integer"},
		{"string version", strings.Replace(goodBaseline, `"schema_version": 1`, `"schema_version": "1"`, 1), "b.json: schema_version: value must be of type integer"},
		{"bad id", strings.Replace(goodBaseline, "th_0123456789abcdef", "th_0123456789ABCDEF", 1), "b.json: findings[0].id: value must match ^th_[0-9a-f]{16}$"},
		{"extra", strings.Replace(goodBaseline, `"redacted"`, `"secret": "x", "redacted"`, 1), "b.json: findings[0].secret: unknown field"},
		{"findings null", `{"schema_version": 1, "tool_version": "", "registry_snapshot": "", "findings": null}`, "b.json: findings: value must be of type array"},
		{"duplicate", strings.Replace(goodBaseline, "\n]}", ",\n"+`  {"id": "th_0123456789abcdef", "provider": "a", "detector": "b", "redacted": "c"}`+"\n]}", 1), "b.json: findings[1].id: duplicate id"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b, iss := ParseBaseline([]byte(tc.body), "b.json")
			var got []string
			for _, is := range iss {
				got = append(got, is.String())
			}
			if b != nil || !slices.Equal(got, []string{tc.want}) {
				t.Errorf("issues = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestResolveBaseline(t *testing.T) {
	// Absent: silent, no baseline.
	o := fixture{}.run(t).mustOK(t)
	if o.res.Baseline != nil || len(o.warns) != 0 || o.res.NewOnly {
		t.Errorf("absent = %+v %v", o.res.Baseline, o.warns)
	}
	// Absent with new_only (user tier): baseline_missing at the expected file.
	o = fixture{user: "new_only: true\n"}.run(t).mustOK(t)
	want := []string{"baseline_missing .tokenhound-baseline.json not_found"}
	if got := locations(o.warns); !o.res.NewOnly || !slices.Equal(got, want) {
		t.Errorf("missing: new_only %v warnings %v", o.res.NewOnly, got)
	}
	// The default file loads.
	o = fixture{files: map[string]string{BaselineFile: goodBaseline}, flags: Flags{NewOnly: ptr(true)}}.run(t).mustOK(t)
	if o.res.Baseline == nil || len(o.res.Baseline.Findings) != 1 || len(o.warns) != 0 || !o.res.NewOnly {
		t.Errorf("default = %+v %v", o.res.Baseline, o.warns)
	}
	// A configured project path; an absent configured file is silent too.
	o = fixture{project: "baseline: ci/base.json\n", files: map[string]string{"ci/base.json": goodBaseline}}.run(t).mustOK(t)
	if o.res.Baseline == nil {
		t.Error("configured project baseline not read")
	}
	o = fixture{project: "baseline: ci/none.json\n", files: map[string]string{BaselineFile: goodBaseline}}.run(t).mustOK(t)
	if o.res.Baseline != nil || len(o.warns) != 0 {
		t.Errorf("configured absent = %+v %v", o.res.Baseline, o.warns)
	}
	// A user-tier path resolves against the user config directory.
	o = fixture{user: "baseline: base.json\n", userFiles: map[string]string{"tokenhound/base.json": goodBaseline}}.run(t).mustOK(t)
	if o.res.Baseline == nil {
		t.Error("user baseline not read")
	}
	// Invalid: an issue with the file and field, no line.
	got := fixture{files: map[string]string{BaselineFile: `{"schema_version": 3}`}}.run(t).issues(t)
	if !slices.Equal(got, []string{".tokenhound-baseline.json: schema_version: unsupported baseline version 3 (supported: 1)"}) {
		t.Errorf("invalid = %q", got)
	}
	// Unreadable, and too large.
	got = fixture{read: func(p string) ([]byte, error) {
		if strings.HasSuffix(p, BaselineFile) {
			return nil, fs.ErrPermission
		}
		return readBounded(p)
	}}.run(t).issues(t)
	if !slices.Equal(got, []string{`baseline file ".tokenhound-baseline.json" cannot be read`}) {
		t.Errorf("unreadable = %q", got)
	}
	got = fixture{files: map[string]string{BaselineFile: strings.Repeat(" ", 1<<20+1)}}.run(t).issues(t)
	if !slices.Equal(got, []string{".tokenhound-baseline.json: (root): file is larger than 1 MiB"}) {
		t.Errorf("large = %q", got)
	}
	// A path under a file is absent.
	o = fixture{project: "baseline: f/base.json\n", files: map[string]string{"f": "x"}}.run(t).mustOK(t)
	if o.res.Baseline != nil {
		t.Error("baseline under a file")
	}
}

func TestSkipBaseline(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, BaselineFile), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	read := 0
	res, warns, err := Resolve(Input{
		Root: root, Cwd: root, SkipBaseline: true, Flags: Flags{NewOnly: ptr(true)},
		LookupEnv:     env{}.lookup,
		UserConfigDir: func() (string, error) { return "", errors.New("none") },
		ReadFile: func(p string) ([]byte, error) {
			if strings.HasSuffix(p, BaselineFile) {
				read++
			}
			return readBounded(p)
		},
	})
	if err != nil || res.Baseline != nil || len(warns) != 0 || read != 0 || !res.NewOnly {
		t.Errorf("skip: err %v baseline %v warns %v reads %d", err, res.Baseline, warns, read)
	}
}

// TestProjectNewOnly: project-tier new_only: true is dropped with
// untrusted_config_key (gate_loosening); false is harmless and kept.
func TestProjectNewOnly(t *testing.T) {
	o := fixture{project: "new_only: true\n"}.run(t).mustOK(t)
	if got := locations(o.warns); o.res.NewOnly || !slices.Equal(got, []string{"untrusted_config_key tokenhound.yaml:1:new_only gate_loosening"}) {
		t.Errorf("project true: new_only %v warnings %v", o.res.NewOnly, got)
	}
	o = fixture{project: "new_only: false\n", user: "new_only: true\n", files: map[string]string{BaselineFile: goodBaseline}}.run(t).mustOK(t)
	if !o.res.NewOnly || len(o.warns) != 0 {
		t.Errorf("project false, user true: %v %v", o.res.NewOnly, o.warns)
	}
	if got := (fixture{project: "new_only: 1\n"}).run(t).issues(t); !slices.Equal(got, []string{"tokenhound.yaml:1: new_only: value must be of type boolean"}) {
		t.Errorf("type = %q", got)
	}
	if got := (fixture{env: env{"TOKENHOUND_NEW_ONLY": "maybe"}}).run(t).issues(t); !slices.Equal(got, []string{"TOKENHOUND_NEW_ONLY: new_only: value must be true, false, 1 or 0"}) {
		t.Errorf("env = %q", got)
	}
}

func TestBaselinePathAndDisplay(t *testing.T) {
	root := t.TempDir()
	res := Defaults(false)
	if p, err := BaselinePath(res, root, root); err != nil || p != filepath.Join(root, BaselineFile) {
		t.Errorf("default = %q %v", p, err)
	}
	res.Paths["baseline"] = Path{Path: filepath.Join(root, "x", "b.json"), Tier: TierUser}
	if p, err := BaselinePath(res, root, root); err != nil || p != filepath.Join(root, "x", "b.json") {
		t.Errorf("configured = %q %v", p, err)
	}
	if got := DisplayPath(root, filepath.Join(root, "a", "b.json")); got != "a/b.json" {
		t.Errorf("inside = %q", got)
	}
	other := t.TempDir()
	if got := DisplayPath(root, filepath.Join(other, "b.json")); got != filepath.ToSlash(filepath.Join(other, "b.json")) {
		t.Errorf("outside = %q", got)
	}
	if runtime.GOOS == "windows" {
		return
	}
	// Symlinks out of the root: a directory, an existing file and a dangling link.
	if err := os.Symlink(other, filepath.Join(root, "out")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(other, "real.json"), []byte(goodBaseline), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(other, "real.json"), filepath.Join(root, "file.json")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(other, "none.json"), filepath.Join(root, BaselineFile)); err != nil {
		t.Fatal(err)
	}
	for _, p := range []Path{
		{Path: filepath.Join(root, "out", "b.json"), Tier: TierProject},
		{Path: filepath.Join(root, "file.json"), Tier: TierProject},
		{Path: filepath.Join(root, "out", "new", "deeper", "b.json"), Tier: TierProject},
	} {
		res.Paths["baseline"] = p
		if _, err := BaselinePath(res, root, root); err == nil || !strings.Contains(err.Error(), "is outside the project root") {
			t.Errorf("%s: err = %v", p.Path, err)
		}
		// A trusted tier may point anywhere.
		p.Tier = TierUser
		res.Paths["baseline"] = p
		if _, err := BaselinePath(res, root, root); err != nil {
			t.Errorf("user %s: %v", p.Path, err)
		}
	}
	// Missing directories under a directory inside the root are fine.
	res.Paths["baseline"] = Path{Path: filepath.Join(root, "in", "new", "b.json"), Tier: TierProject}
	if _, err := BaselinePath(res, root, root); err != nil {
		t.Errorf("missing dirs inside root: %v", err)
	}
	delete(res.Paths, "baseline")
	if _, err := BaselinePath(res, root, root); err == nil {
		t.Error("dangling default symlink accepted")
	}
	// Through Resolve, the escape is an issue.
	_, _, err := Resolve(Input{Root: root, Cwd: root, LookupEnv: env{}.lookup,
		UserConfigDir: func() (string, error) { return "", errors.New("none") }})
	var ce *Error
	if !errors.As(err, &ce) || ce.Error() != `baseline file ".tokenhound-baseline.json" is outside the project root` {
		t.Errorf("resolve escape = %v", err)
	}
}
