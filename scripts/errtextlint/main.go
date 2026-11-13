// Command errtextlint enforces the AD-3 text hygiene rule that forbidigo cannot see:
// outside internal/warnx and _test.go files, an error value must not be passed to a
// fmt print function (Sprint*, Print*, Fprint*, Append*) or to any log or log/slog
// function, method or attribute constructor. fmt.Errorf with %w stays allowed.
//
// Usage: go run ./scripts/errtextlint ./...
package main

import "golang.org/x/tools/go/analysis/singlechecker"

func main() { singlechecker.Main(Analyzer) }
