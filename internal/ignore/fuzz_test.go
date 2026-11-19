package ignore

import (
	"strings"
	"testing"

	"github.com/aiagentpro/tokenhound/internal/fuzzcheck"
)

// FuzzGlob feeds an arbitrary path glob from an ignore file and an arbitrary path to
// the glob compiler and matcher. They must not panic or backtrack without bound; a
// rejected glob gives a fixed message that repeats nothing of it (AD-3); and a glob
// with no wildcard matches exactly itself.
func FuzzGlob(f *testing.F) {
	for _, s := range [][2]string{
		{"config/**", "config/a/b.env"},
		{"**/*.env", "a/.env"},
		{"src/", "src/x"},
		{"a/[", "a/["},
		{strings.Repeat("**/", 40) + "x", strings.Repeat("a/", 40) + "y"},
		{"../x", "x"},
		{"C:/x", "x"},
		{`a\b`, "a/b"},
		{"exact/name.txt", "exact/name.txt"},
	} {
		f.Add(s[0], s[1])
	}
	f.Fuzz(func(t *testing.T, pattern, name string) {
		g, err := Compile(pattern)
		if err != nil {
			fuzzcheck.NoInput(t, []byte(pattern), "glob error message", Message(err))
			return
		}
		got := g.Match(name)
		if !strings.ContainsAny(pattern, `*?[\`) && !strings.HasSuffix(pattern, "/") {
			if want := name == pattern; got != want {
				t.Fatalf("literal glob Match = %v, want %v", got, want)
			}
		}
	})
}
