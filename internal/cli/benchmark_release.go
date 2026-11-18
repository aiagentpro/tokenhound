//go:build !benchmark

package cli

import "io"

// benchmarkVersion returns version unchanged: this is not a benchmark build (see
// benchmark_benchmark.go).
func benchmarkVersion(version string) string { return version }

// benchmarkStart does nothing in a default build (see benchmark_benchmark.go).
func benchmarkStart(func(string) (string, bool), io.Writer) *fatalError { return nil }
