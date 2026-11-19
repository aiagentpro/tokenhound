//go:build !benchmark

package cli

import (
	"strings"
	"testing"
)

// benchTestEnv prepares a test that calls Run with the real environment. A default
// build needs nothing; a benchmark build needs a ground truth file
// (benchmark_benchmark_test.go).
func benchTestEnv(testing.TB) {}

// TestDefaultBuildIsNotBenchmark: a default build keeps its version, needs no ground
// truth and prints no banner.
func TestDefaultBuildIsNotBenchmark(t *testing.T) {
	if got := benchmarkVersion("1.2.3"); got != "1.2.3" {
		t.Errorf("version = %q", got)
	}
	var errOut strings.Builder
	if fe := benchmarkStart(func(string) (string, bool) { return "", false }, &errOut); fe != nil || errOut.Len() != 0 {
		t.Errorf("benchmarkStart = %v, stderr %q", fe, errOut.String())
	}
}
