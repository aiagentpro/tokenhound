package ignore

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/aiagentpro/tokenhound/pkg/model"
)

func TestCheck(t *testing.T) {
	proj, mach := model.IgnoreScopeProject, model.IgnoreScopeMachine
	for _, tc := range []struct {
		r    model.IgnoreRule
		want error
	}{
		{model.IgnoreRule{Kind: model.IgnoreID, Pattern: "th_0123456789abcdef", Scope: proj}, nil},
		{model.IgnoreRule{Kind: model.IgnoreID, Pattern: "th_0123456789ABCDEF", Scope: proj}, ErrBadID},
		{model.IgnoreRule{Kind: model.IgnoreID, Pattern: "th_xyz", Scope: proj}, ErrBadID},
		{model.IgnoreRule{Kind: model.IgnoreDetector, Pattern: "openai.project", Scope: proj}, nil},
		{model.IgnoreRule{Kind: model.IgnoreDetector, Pattern: "", Scope: proj}, ErrEmpty},
		{model.IgnoreRule{Kind: model.IgnoreDetector, Pattern: "a b", Scope: proj}, ErrBadDetector},
		{model.IgnoreRule{Kind: model.IgnorePath, Pattern: "config/**", Scope: proj}, nil},
		{model.IgnoreRule{Kind: model.IgnorePath, Pattern: "/etc/**", Scope: proj}, ErrAbsolute},
		{model.IgnoreRule{Kind: model.IgnorePath, Pattern: `\x`, Scope: proj}, ErrAbsolute},
		{model.IgnoreRule{Kind: model.IgnorePath, Pattern: `src\secret.txt`, Scope: proj}, ErrBackslash},
		{model.IgnoreRule{Kind: model.IgnoreLoc, Pattern: `src\b.go`, Line: 1, Scope: proj}, ErrBackslash},
		{model.IgnoreRule{Kind: model.IgnorePath, Pattern: "./src/**", Scope: proj}, ErrBadSegment},
		{model.IgnoreRule{Kind: model.IgnorePath, Pattern: "a//b", Scope: proj}, ErrBadSegment},
		{model.IgnoreRule{Kind: model.IgnorePath, Pattern: "a/./b", Scope: proj}, ErrBadSegment},
		{model.IgnoreRule{Kind: model.IgnorePath, Pattern: "config/", Scope: proj}, nil},
		{model.IgnoreRule{Kind: model.IgnorePath, Pattern: "config//", Scope: proj}, ErrBadSegment},
		{model.IgnoreRule{Kind: model.IgnorePath, Pattern: "~/a//x", Scope: mach}, ErrBadSegment},
		{model.IgnoreRule{Kind: model.IgnoreLoc, Pattern: "src/", Line: 1, Scope: proj}, ErrBadSegment},
		{model.IgnoreRule{Kind: model.IgnorePath, Pattern: "C:/x", Scope: proj}, ErrAbsolute},
		{model.IgnoreRule{Kind: model.IgnorePath, Pattern: "a/../b", Scope: proj}, ErrParent},
		{model.IgnoreRule{Kind: model.IgnorePath, Pattern: "a/[", Scope: proj}, ErrBadGlob},
		{model.IgnoreRule{Kind: model.IgnorePath, Pattern: "", Scope: proj}, ErrEmpty},
		{model.IgnoreRule{Kind: model.IgnorePath, Pattern: "~/.cursor/**", Scope: mach}, nil},
		{model.IgnoreRule{Kind: model.IgnorePath, Pattern: ".cursor/**", Scope: mach}, ErrBadMachine},
		{model.IgnoreRule{Kind: model.IgnoreLoc, Pattern: "src/b.go", Line: 12, Scope: proj}, nil},
		{model.IgnoreRule{Kind: model.IgnoreLoc, Pattern: "src/[b.go", Line: 12, Scope: proj}, nil}, // exact, not a glob
		{model.IgnoreRule{Kind: model.IgnoreLoc, Pattern: "src/b.go", Scope: proj}, ErrBadLine},
		{model.IgnoreRule{Kind: "nope", Pattern: "x", Scope: proj}, ErrBadKind},
		{model.IgnoreRule{Kind: model.IgnorePath, Pattern: "x", Scope: "org"}, ErrBadScope},
	} {
		if err := Check(tc.r); !errors.Is(err, tc.want) || (tc.want == nil && err != nil) {
			t.Errorf("Check(%+v) = %v, want %v", tc.r, err, tc.want)
		}
	}
}

func TestGlob(t *testing.T) {
	for _, tc := range []struct {
		glob, name string
		want       bool
	}{
		{"config/**", "config/a.env", true},
		{"config/**", "config/x/y/a.env", true},
		{"config/**", "config", true},
		{"config/**", "src/config/a.env", false},
		{"config/", "config/a.env", true},
		{"**/*.env", "a.env", true},
		{"**/*.env", "x/y/a.env", true},
		{"**/*.env", "x/y/a.env.bak", false},
		{"*.env", "x/a.env", false},
		{"a/**/**/b", "a/b", true},
		{"a/**/b", "a/x/y/b", true},
		{"a?c", "abc", true},
		{"[ab]c", "bc", true},
		{"[^ab]c", "bc", false},
		{"Config/**", "config/a.env", false}, // case-sensitive on every OS
		{"~/.cursor/**", "~/.cursor/mcp.json", true},
		{"a.zip!/**", "a.zip!/inner/k.txt", true},
		{"src/b.go", "src/b.go", true},
	} {
		g, err := Compile(tc.glob)
		if err != nil {
			t.Fatalf("Compile(%q): %v", tc.glob, err)
		}
		if got := g.Match(tc.name); got != tc.want {
			t.Errorf("%q.Match(%q) = %v, want %v", tc.glob, tc.name, got, tc.want)
		}
	}
	if _, err := Compile("a/["); !errors.Is(err, ErrBadGlob) {
		t.Errorf("Compile(bad) = %v", err)
	}
}

// TestGlobManyDoubleStars: many non-adjacent "**" segments against a deep path that
// does not match finish quickly (memoised, not exponential backtracking).
func TestGlobManyDoubleStars(t *testing.T) {
	g, err := Compile(strings.Repeat("**/a/", 30) + "z")
	if err != nil {
		t.Fatal(err)
	}
	name := strings.Repeat("a/", 200) + "b"
	start := time.Now()
	if g.Match(name) {
		t.Fatal("matched")
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Errorf("Match took %v", d)
	}
	if !g.Match(strings.Repeat("a/", 40) + "z") {
		t.Error("deep matching path not matched")
	}
}

func TestErrorsCarryNoValue(t *testing.T) {
	const secret = "sk-proj-TOKENHOUNDTEST"
	for _, k := range []model.IgnoreKind{model.IgnoreID, model.IgnoreDetector, model.IgnorePath, model.IgnoreLoc, "x"} {
		err := Check(model.IgnoreRule{Kind: k, Pattern: "/" + secret + " [", Scope: model.IgnoreScopeProject})
		if err == nil {
			t.Fatalf("%s: no error", k)
		}
		if s := err.Error(); len(s) == 0 || strings.Contains(s, secret) {
			t.Errorf("%s: error %q carries the value", k, s)
		}
	}
}
