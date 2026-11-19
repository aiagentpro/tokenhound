package api_test

import (
	"flag"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

var update = flag.Bool("update", false, "rewrite testdata/exported.golden from the root package")

// exportedSurface parses the non-test files of the root package and returns one line
// per exported identifier ("const X", "func X", "method T.M", "type T", "field T.F",
// "var X"), sorted, plus the identifiers that have no doc comment.
func exportedSurface(t *testing.T, dir string) (surface, undocumented []string) {
	t.Helper()
	fset := token.NewFileSet()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	add := func(line string, doc ...*ast.CommentGroup) {
		surface = append(surface, line)
		for _, d := range doc {
			if d != nil && strings.TrimSpace(d.Text()) != "" {
				return
			}
		}
		undocumented = append(undocumented, line)
	}
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, filepath.Join(dir, name), nil, parser.ParseComments)
		if err != nil {
			t.Fatal(err)
		}
		if file.Name.Name != "tokenhound" {
			t.Fatalf("%s is package %s", name, file.Name.Name)
		}
		for _, decl := range file.Decls {
			switch d := decl.(type) {
			case *ast.FuncDecl:
				if !d.Name.IsExported() {
					continue
				}
				if d.Recv == nil {
					add("func "+d.Name.Name, d.Doc)
					continue
				}
				recv := d.Recv.List[0].Type
				if s, ok := recv.(*ast.StarExpr); ok {
					recv = s.X
				}
				if id, ok := recv.(*ast.Ident); ok && id.IsExported() {
					add("method "+id.Name+"."+d.Name.Name, d.Doc)
				}
			case *ast.GenDecl:
				for _, spec := range d.Specs {
					switch s := spec.(type) {
					case *ast.TypeSpec:
						if !s.Name.IsExported() {
							continue
						}
						add("type "+s.Name.Name, s.Doc, d.Doc)
						st, ok := s.Type.(*ast.StructType)
						if !ok || s.Assign != 0 {
							continue
						}
						for _, f := range st.Fields.List {
							for _, n := range f.Names {
								if n.IsExported() {
									add("field "+s.Name.Name+"."+n.Name, f.Doc, f.Comment)
								}
							}
						}
					case *ast.ValueSpec:
						kind := "var"
						if d.Tok == token.CONST {
							kind = "const"
						}
						for _, n := range s.Names {
							if n.IsExported() {
								add(kind+" "+n.Name, s.Doc, s.Comment, d.Doc)
							}
						}
					}
				}
			}
		}
	}
	slices.Sort(surface)
	slices.Sort(undocumented)
	return surface, undocumented
}

// TestExportedSurface: the exported identifiers of the root package match
// testdata/exported.golden (run with -update to accept a change), and every one has a
// doc comment. The Go API is experimental until the semver gate; this golden makes
// every change to it a visible, reviewed diff.
func TestExportedSurface(t *testing.T) {
	surface, undocumented := exportedSurface(t, filepath.Join("..", "..", "pkg", "tokenhound"))
	for _, u := range undocumented {
		t.Errorf("no doc comment: %s", u)
	}
	got := strings.Join(surface, "\n") + "\n"
	golden := filepath.Join("testdata", "exported.golden")
	if *update {
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(golden, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatal(err)
	}
	if got != strings.ReplaceAll(string(want), "\r\n", "\n") {
		w := strings.Split(strings.TrimSuffix(strings.ReplaceAll(string(want), "\r\n", "\n"), "\n"), "\n")
		for _, line := range surface {
			if !slices.Contains(w, line) {
				t.Errorf("exported but not in the golden: %s", line)
			}
		}
		for _, line := range w {
			if !slices.Contains(surface, line) {
				t.Errorf("in the golden but not exported: %s", line)
			}
		}
		t.Error("exported surface changed; run go test ./tests/api -run TestExportedSurface -update and review the diff")
	}
	for _, must := range []string{
		"func Scan", "type Options", "type Source", "func Path", "func Staged", "func History", "func Since",
		"func AgentSurfaces", "func Stdin", "func Reader", "func FixPlan", "type FixPlanResult", "type Finding",
		"type Report", "type Event", "type EventKind", "const EventFindingDetected", "var ErrInvalidOptions",
		"var ErrNoSources", "var ErrInvalidSource", "method Results.Events", "method Results.Wait", "method Results.Findings",
	} {
		if !slices.Contains(surface, must) {
			t.Errorf("surface lacks %s", must)
		}
	}
}

// TestExportedSurfaceFlagsMissingDocs proves the doc check on a tiny package.
func TestExportedSurfaceFlagsMissingDocs(t *testing.T) {
	dir := t.TempDir()
	src := "package tokenhound\n\n// Documented is documented.\nfunc Documented() {}\n\nfunc Bare() {}\n\n" +
		"type T struct{ X int }\n\n// Codes.\nconst (\n\tA = 1\n\tb = 2\n)\n\n// R is documented.\ntype R struct{}\n\nfunc (R) M() {}\n"
	if err := os.WriteFile(filepath.Join(dir, "x.go"), []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	surface, undocumented := exportedSurface(t, dir)
	if want := []string{"const A", "field T.X", "func Bare", "func Documented", "method R.M", "type R", "type T"}; !slices.Equal(surface, want) {
		t.Errorf("surface = %v, want %v", surface, want)
	}
	if want := []string{"field T.X", "func Bare", "method R.M", "type T"}; !slices.Equal(undocumented, want) {
		t.Errorf("undocumented = %v, want %v", undocumented, want)
	}
}
