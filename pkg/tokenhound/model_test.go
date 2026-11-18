package tokenhound

import (
	"go/parser"
	"go/token"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/aiagentpro/tokenhound/pkg/model"
)

// TestAPISurface asserts no type reachable from the public API comes from an internal
// package or names a raw key field, no root or model file imports the secret or
// candidate packages, and model imports only the standard library.
func TestAPISurface(t *testing.T) {
	seen := map[reflect.Type]bool{}
	var walk func(reflect.Type, string)
	walk = func(tp reflect.Type, path string) {
		if seen[tp] {
			return
		}
		seen[tp] = true
		if strings.Contains(tp.PkgPath(), "/internal/") {
			t.Errorf("%s: type %s is from an internal package", path, tp)
		}
		switch tp.Kind() {
		case reflect.Pointer, reflect.Slice, reflect.Array, reflect.Chan:
			walk(tp.Elem(), path+"[]")
		case reflect.Func:
			for i := range tp.NumIn() {
				walk(tp.In(i), path+"(in)")
			}
			for i := range tp.NumOut() {
				walk(tp.Out(i), path+"(out)")
			}
		case reflect.Map:
			walk(tp.Key(), path+"{key}")
			walk(tp.Elem(), path+"{}")
		case reflect.Struct:
			for i := range tp.NumField() {
				f := tp.Field(i)
				name := strings.ToLower(f.Name)
				tag := strings.Split(f.Tag.Get("json"), ",")[0]
				for _, bad := range []string{"key", "rawkey", "raw_key", "secret"} {
					if name == bad || tag == bad {
						t.Errorf("%s.%s is a raw key field", path, f.Name)
					}
				}
				if f.Type.Kind() == reflect.Interface && f.IsExported() {
					t.Errorf("%s.%s is an interface and could hold anything", path, f.Name)
				}
				if f.IsExported() {
					walk(f.Type, path+"."+f.Name)
				}
			}
		}
	}
	walk(reflect.TypeFor[Report](), "Report")
	walk(reflect.TypeFor[Finding](), "Finding")
	walk(reflect.TypeFor[Event](), "Event")
	walk(reflect.TypeFor[Options](), "Options")
	walk(reflect.TypeFor[Source](), "Source")
	walk(reflect.TypeFor[Results](), "Results")
	if !seen[reflect.TypeFor[Location]()] || !seen[reflect.TypeFor[DollarsMethod]()] {
		t.Fatal("walk did not reach nested types")
	}
	// Exported methods of the public handles must not expose internal types either.
	for _, tp := range []reflect.Type{reflect.TypeFor[*Results](), reflect.TypeFor[Source]()} {
		for i := range tp.NumMethod() {
			m := tp.Method(i)
			for j := range m.Type.NumOut() {
				walk(m.Type.Out(j), tp.String()+"."+m.Name)
			}
		}
	}

	// The package directory comes from this file's path, not the working directory:
	// the examples' TestMain changes into a fixture directory.
	_, self, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("no caller information")
	}
	root := filepath.Dir(self)
	if !filepath.IsAbs(root) { // -trimpath
		root = "."
	}
	checkImports(t, root, func(name, p string) {
		if strings.HasSuffix(p, "/internal/secret") || strings.HasSuffix(p, "/internal/candidate") {
			t.Errorf("%s imports %s", name, p)
		}
	})
	checkImports(t, filepath.Join(root, "..", "model"), func(name, p string) {
		if first, _, _ := strings.Cut(p, "/"); strings.Contains(first, ".") {
			t.Errorf("%s imports %s; model imports only the standard library", name, p)
		}
	})
}

func checkImports(t *testing.T, dir string, check func(name, path string)) {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(dir, "*.go"))
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatalf("no Go files in %s", dir)
	}
	fset := token.NewFileSet()
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, imp := range f.Imports {
			p, _ := strconv.Unquote(imp.Path.Value)
			check(name, p)
		}
	}
}

// TestModelAliases asserts the root re-exports are the model's own types and values,
// so library callers compile unchanged.
func TestModelAliases(t *testing.T) {
	pairs := [][2]reflect.Type{
		{reflect.TypeOf(Finding{}), reflect.TypeOf(model.Finding{})},
		{reflect.TypeOf(Report{}), reflect.TypeOf(model.Report{})},
		{reflect.TypeOf(Warning{}), reflect.TypeOf(model.Warning{})},
		{reflect.TypeOf(Event{}), reflect.TypeOf(model.Event{})},
		{reflect.TypeOf(StatusLive), reflect.TypeOf(model.StatusLive)},
		{reflect.TypeOf(USD(0)), reflect.TypeOf(model.USD(0))},
		{reflect.TypeOf(Timestamp{}), reflect.TypeOf(model.Timestamp{})},
		{reflect.TypeOf(FixPlanResult{}), reflect.TypeOf(model.FixPlan{})},
		{reflect.TypeOf(FixStep{}), reflect.TypeOf(model.FixStep{})},
		{reflect.TypeOf(FixScopeKeeper), reflect.TypeOf(model.FixScopeKeeper)},
		{reflect.TypeOf(CredentialPart{}), reflect.TypeOf(model.CredentialPart{})},
		{reflect.TypeOf(IgnoreRule{}), reflect.TypeOf(model.IgnoreRule{})},
	}
	for _, p := range pairs {
		if p[0] != p[1] {
			t.Errorf("%v is not identical to %v", p[0], p[1])
		}
	}
	if StatusLive != model.StatusLive || StatusLive.Class() != ClassLive {
		t.Error("StatusLive re-export differs")
	}
	if !slices.Equal(SuppressionReasons(), model.SuppressionReasons()) || ReasonTestMarker != model.ReasonTestMarker ||
		IgnorePath != model.IgnorePath || IgnoreScopeMachine != model.IgnoreScopeMachine || CodeBaselineMissing != model.CodeBaselineMissing ||
		BaselineSchemaVersion != model.BaselineSchemaVersion {
		t.Error("ignore and suppression re-exports differ")
	}
	if !slices.Equal(WarningCodes(), model.WarningCodes()) || !slices.Contains(WarningCodes(), CodeFileUnreadable) {
		t.Errorf("WarningCodes() = %v", WarningCodes())
	}
	if CodeBenchmarkNetworkBlocked != model.CodeBenchmarkNetworkBlocked || ReasonNotInGroundTruth != model.ReasonNotInGroundTruth {
		t.Error("benchmark re-exports differ")
	}
	if SchemaVersion != model.SchemaVersion || EventLocationAdded != model.EventLocationAdded {
		t.Error("constant re-exports differ")
	}
}
