package main

import (
	"go/ast"
	"go/types"
	"strings"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/passes/inspect"
	"golang.org/x/tools/go/ast/inspector"
	"golang.org/x/tools/go/types/typeutil"
)

// Analyzer reports error values passed to formatting and logging calls (AD-3).
var Analyzer = &analysis.Analyzer{
	Name:     "errtext",
	Doc:      "reports error values formatted by fmt print functions or passed to log and log/slog outside internal/warnx (AD-3 text hygiene)",
	Requires: []*analysis.Analyzer{inspect.Analyzer},
	Run:      run,
}

// fmtFuncs are the fmt functions that turn their arguments into text.
// fmt.Errorf is deliberately absent: wrapping with %w keeps the error a value.
var fmtFuncs = map[string]bool{
	"Sprint": true, "Sprintf": true, "Sprintln": true,
	"Print": true, "Printf": true, "Println": true,
	"Fprint": true, "Fprintf": true, "Fprintln": true,
	"Append": true, "Appendf": true, "Appendln": true,
}

var errorType = types.Universe.Lookup("error").Type().Underlying().(*types.Interface)

func run(pass *analysis.Pass) (any, error) {
	if exempt(pass.Pkg.Path()) {
		return nil, nil
	}
	ins := pass.ResultOf[inspect.Analyzer].(*inspector.Inspector)
	ins.Preorder([]ast.Node{(*ast.CallExpr)(nil)}, func(n ast.Node) {
		call := n.(*ast.CallExpr)
		if strings.HasSuffix(pass.Fset.Position(call.Pos()).Filename, "_test.go") {
			return
		}
		fn, ok := typeutil.Callee(pass.TypesInfo, call).(*types.Func)
		if !ok || fn.Pkg() == nil {
			return
		}
		name := calleeName(fn)
		if name == "" {
			return
		}
		for _, arg := range call.Args {
			if isError(pass.TypesInfo.TypeOf(arg)) {
				pass.Reportf(arg.Pos(), "[AD-3 errtext] error value passed to %s; build warnings with warnx.From(err) and log typed fields", name)
			}
		}
	})
	return nil, nil
}

// exempt reports whether a package may handle error text: internal/warnx.
func exempt(path string) bool {
	return path == "internal/warnx" || strings.HasSuffix(path, "/internal/warnx") ||
		strings.Contains(path, "/internal/warnx/")
}

// calleeName returns a display name when fn is a checked formatting or logging
// function, or "" otherwise.
func calleeName(fn *types.Func) string {
	pkg := fn.Pkg().Path()
	switch pkg {
	case "fmt":
		if fmtFuncs[fn.Name()] {
			return "fmt." + fn.Name()
		}
	case "log", "log/slog":
		// Every function and method in log and log/slog writes or builds log output.
		short := pkg[strings.LastIndex(pkg, "/")+1:]
		return short + "." + fn.Name()
	}
	return ""
}

func isError(t types.Type) bool {
	if t == nil {
		return false
	}
	if b, ok := t.(*types.Basic); ok && b.Kind() == types.UntypedNil {
		return false
	}
	return types.Implements(t, errorType)
}
