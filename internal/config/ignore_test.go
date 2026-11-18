package config

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/aiagentpro/tokenhound/pkg/model"
)

const sampleIgnore = `# accepted fixtures

  path:testdata/**
path:config/
id:th_0123456789abcdef
detector:generic.high-entropy
loc:src/app.py:12
	# indented comment
path:./a//b/*.env
`

func TestParseIgnoreKinds(t *testing.T) {
	rules, iss := ParseIgnore([]byte(sampleIgnore), IgnoreFile, model.IgnoreScopeProject, "", IgnoreFile)
	if len(iss) != 0 {
		t.Fatalf("issues = %v", iss)
	}
	p := model.IgnoreScopeProject
	want := []model.IgnoreRule{
		{Kind: model.IgnorePath, Pattern: "testdata/**", Scope: p, Source: IgnoreFile, SourceLine: 3},
		{Kind: model.IgnorePath, Pattern: "config/**", Scope: p, Source: IgnoreFile, SourceLine: 4},
		{Kind: model.IgnoreID, Pattern: "th_0123456789abcdef", Scope: p, Source: IgnoreFile, SourceLine: 5},
		{Kind: model.IgnoreDetector, Pattern: "generic.high-entropy", Scope: p, Source: IgnoreFile, SourceLine: 6},
		{Kind: model.IgnoreLoc, Pattern: "src/app.py", Line: 12, Scope: p, Source: IgnoreFile, SourceLine: 7},
		{Kind: model.IgnorePath, Pattern: "a/b/*.env", Scope: p, Source: IgnoreFile, SourceLine: 9},
	}
	if !reflect.DeepEqual(rules, want) {
		t.Errorf("rules =\n%+v\nwant\n%+v", rules, want)
	}
}

// TestParseIgnoreCRLFAndBOM: the same rules saved with CRLF line endings and a BOM
// parse to identical rules.
func TestParseIgnoreCRLFAndBOM(t *testing.T) {
	lf, _ := ParseIgnore([]byte(sampleIgnore), IgnoreFile, model.IgnoreScopeProject, "", IgnoreFile)
	crlf := "\xEF\xBB\xBF" + strings.ReplaceAll(sampleIgnore, "\n", "\r\n")
	got, iss := ParseIgnore([]byte(crlf), IgnoreFile, model.IgnoreScopeProject, "", IgnoreFile)
	if len(iss) != 0 || !reflect.DeepEqual(got, lf) {
		t.Errorf("CRLF/BOM rules = %+v (%v), want %+v", got, iss, lf)
	}
}

func TestParseIgnorePrefixAndMachine(t *testing.T) {
	rules, iss := ParseIgnore([]byte("path:*.env\nloc:a/b.go:3\nid:th_0123456789abcdef\n"), "sub/x.ignore", model.IgnoreScopeProject, "sub/", "sub/x.ignore")
	if len(iss) != 0 || rules[0].Pattern != "sub/*.env" || rules[1].Pattern != "sub/a/b.go" || rules[2].Pattern != "th_0123456789abcdef" {
		t.Errorf("prefixed rules = %+v %v", rules, iss)
	}
	rules, iss = ParseIgnore([]byte("path:.cursor/**\npath:~/.claude/\nloc:.zsh_history:4\nloc:~/x:1\n"), "u", model.IgnoreScopeMachine, "", UserIgnoreFile)
	var pats []string
	for _, r := range rules {
		pats = append(pats, r.Pattern)
		if r.Scope != model.IgnoreScopeMachine {
			t.Errorf("scope = %q", r.Scope)
		}
	}
	if len(iss) != 0 || !slices.Equal(pats, []string{"~/.cursor/**", "~/.claude/**", "~/.zsh_history", "~/x"}) {
		t.Errorf("machine patterns = %q %v", pats, iss)
	}
}

func TestParseIgnoreErrors(t *testing.T) {
	const secret = "sk-proj-TOKENHOUNDTESTabcdef"
	for _, tc := range []struct{ line, want string }{
		{"foo:bar", "unknown rule kind (want path:, id:, detector: or loc:)"},
		{"no colon " + secret, "unknown rule kind (want path:, id:, detector: or loc:)"},
		{"id:th_xyz", "id: id must be th_ followed by 16 lowercase hex characters"},
		{"id:" + secret, "id: id must be th_ followed by 16 lowercase hex characters"},
		{"loc:a.go:x", "loc: line must be a positive decimal integer"},
		{"loc:a.go:0", "loc: line must be a positive decimal integer"},
		{"loc:a.go:+3", "loc: line must be a positive decimal integer"},
		{"loc:a.go", "loc: want <path>:<line>"},
		{"loc:12", "loc: want <path>:<line>"},
		{"loc:/abs/a.go:3", "loc: path must be relative"},
		{"path:", "path: value is empty"},
		{"id:   ", "id: value is empty"},
		{"detector:a " + secret, "detector: detector id must not contain whitespace"},
		{"path:/etc/" + secret, "path: path must be relative"},
		{"path:C:/x", "path: path must be relative"},
		{"path:../" + secret, "path: path must not contain a .. segment"},
		{"path:a/[" + secret, "path: invalid glob"},
		{"path:.", "path: value is empty"},
		{`path:src\` + secret, "path: path must use forward slashes"},
		{`loc:src\b.go:3`, "loc: path must use forward slashes"},
	} {
		_, iss := ParseIgnore([]byte("# c\n\n"+tc.line+"\n"), IgnoreFile, model.IgnoreScopeProject, "", IgnoreFile)
		if len(iss) != 1 {
			t.Errorf("%q: issues = %v", tc.line, iss)
			continue
		}
		if got := iss[0].String(); got != ".tokenhound-ignore:3: "+tc.want {
			t.Errorf("%q: issue = %q, want %q", tc.line, got, tc.want)
		}
		if strings.Contains(iss[0].String(), secret) {
			t.Errorf("issue echoes the value: %q", iss[0])
		}
	}
}

func TestResolveIgnore(t *testing.T) {
	t.Run("default absent is silent", func(t *testing.T) {
		o := fixture{}.run(t).mustOK(t)
		if o.res.Ignore != nil {
			t.Errorf("rules = %+v", o.res.Ignore)
		}
	})
	t.Run("default file", func(t *testing.T) {
		o := fixture{files: map[string]string{IgnoreFile: "path:config/**\n"}}.run(t).mustOK(t)
		if len(o.res.Ignore) != 1 || o.res.Ignore[0].Pattern != "config/**" || o.res.Ignore[0].Source != IgnoreFile {
			t.Errorf("rules = %+v", o.res.Ignore)
		}
	})
	t.Run("malformed line", func(t *testing.T) {
		got := fixture{files: map[string]string{IgnoreFile: "path:a\n\nfoo:bar\nid:th_xyz\n"}}.run(t).issues(t)
		want := []string{
			".tokenhound-ignore:3: unknown rule kind (want path:, id:, detector: or loc:)",
			".tokenhound-ignore:4: id: id must be th_ followed by 16 lowercase hex characters",
		}
		if !slices.Equal(got, want) {
			t.Errorf("issues = %q", got)
		}
	})
	t.Run("explicit file in a subdirectory", func(t *testing.T) {
		o := fixture{
			project: "ignore_file: ci/th.ignore\n",
			files:   map[string]string{"ci/th.ignore": "path:*.env\n", IgnoreFile: "path:never\n"},
		}.run(t).mustOK(t)
		if len(o.res.Ignore) != 1 || o.res.Ignore[0].Pattern != "ci/*.env" || o.res.Ignore[0].Source != "ci/th.ignore" {
			t.Errorf("rules = %+v", o.res.Ignore)
		}
	})
	t.Run("explicit missing", func(t *testing.T) {
		got := fixture{project: "ignore_file: nope.ignore\n"}.run(t).issues(t)
		if !slices.Equal(got, []string{`ignore file "nope.ignore" cannot be read`}) {
			t.Errorf("issues = %q", got)
		}
	})
	t.Run("explicit is a directory", func(t *testing.T) {
		o := fixture{project: "ignore_file: d\n", files: map[string]string{"d/x": ""}}.run(t)
		if got := o.issues(t); !slices.Equal(got, []string{`ignore file "d" cannot be read`}) {
			t.Errorf("issues = %q", got)
		}
	})
	t.Run("project path outside root", func(t *testing.T) {
		o := fixture{project: "ignore_file: ../x.ignore\n", files: map[string]string{IgnoreFile: "id:th_0123456789abcdef\n"}}.run(t).mustOK(t)
		if !slices.Contains(locations(o.warns), "config_path_outside_root tokenhound.yaml:1:ignore_file parent_traversal") {
			t.Errorf("warnings = %v", locations(o.warns))
		}
		if len(o.res.Ignore) != 1 || o.res.Ignore[0].Kind != model.IgnoreID {
			t.Errorf("default file not used: %+v", o.res.Ignore)
		}
	})
	t.Run("user tier explicit file outside root", func(t *testing.T) {
		o := fixture{
			user:      "ignore_file: shared.ignore\n",
			userFiles: map[string]string{"tokenhound/shared.ignore": "path:vendor/\n"},
		}.run(t).mustOK(t)
		if len(o.res.Ignore) != 1 || o.res.Ignore[0].Pattern != "vendor/**" || o.res.Ignore[0].Source != "shared.ignore" ||
			o.res.Ignore[0].Scope != model.IgnoreScopeProject {
			t.Errorf("rules = %+v", o.res.Ignore)
		}
	})
	t.Run("user machine file", func(t *testing.T) {
		o := fixture{
			files:     map[string]string{IgnoreFile: "id:th_0123456789abcdef\n"},
			userFiles: map[string]string{UserIgnoreFile: "path:.cursor/**\n"},
		}.run(t).mustOK(t)
		want := []model.IgnoreRule{
			{Kind: model.IgnoreID, Pattern: "th_0123456789abcdef", Scope: model.IgnoreScopeProject, Source: IgnoreFile, SourceLine: 1},
			{Kind: model.IgnorePath, Pattern: "~/.cursor/**", Scope: model.IgnoreScopeMachine, Source: UserIgnoreFile, SourceLine: 1},
		}
		if !reflect.DeepEqual(o.res.Ignore, want) {
			t.Errorf("rules = %+v", o.res.Ignore)
		}
	})
	t.Run("user machine file malformed", func(t *testing.T) {
		o := fixture{userFiles: map[string]string{UserIgnoreFile: "path:/abs\n"}}.run(t)
		got := o.issues(t)
		if len(got) != 1 || !strings.HasSuffix(got[0], "/tokenhound/ignore:1: path: path must be relative") {
			t.Errorf("issues = %q", got)
		}
	})
	t.Run("no user config dir", func(t *testing.T) {
		_, _, err := Resolve(Input{
			Root: t.TempDir(), LookupEnv: env{}.lookup,
			UserConfigDir: func() (string, error) { return "", os.ErrNotExist },
		})
		if err != nil {
			t.Fatal(err)
		}
	})
	t.Run("too large", func(t *testing.T) {
		big := strings.Repeat("# x\n", (1<<20)/4+1)
		got := fixture{files: map[string]string{IgnoreFile: big}}.run(t).issues(t)
		if !slices.Equal(got, []string{".tokenhound-ignore:1: file is larger than 1 MiB"}) {
			t.Errorf("issues = %q", got)
		}
	})
}

// TestIgnoreSymlinkEscape: a project ignore file that is a symlink to a file outside
// the root is a config error.
func TestIgnoreSymlinkEscape(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need privileges on Windows")
	}
	outside := filepath.Join(t.TempDir(), "outside.ignore")
	if err := os.WriteFile(outside, []byte("path:**\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(root, IgnoreFile)); err != nil {
		t.Fatal(err)
	}
	_, _, err := Resolve(Input{Root: root, Cwd: root, LookupEnv: env{}.lookup, UserConfigDir: func() (string, error) { return "", nil }})
	if err == nil || !strings.Contains(err.Error(), `ignore file ".tokenhound-ignore" is outside the project root`) {
		t.Errorf("err = %v", err)
	}
}
