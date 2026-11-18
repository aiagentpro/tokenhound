//go:build benchmark

package api_test

import (
	"os"
	"path/filepath"
	"testing"
)

// TestMain points TOKENHOUND_BENCH_TRUTH at an empty ground truth file: a benchmark
// build's live verifier refuses to start without one (library callers load it from
// the environment, docs/benchmark.md), and these tests scan with verification on.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "tokenhound-bench-truth")
	if err != nil {
		panic("temp dir")
	}
	path := filepath.Join(dir, "truth.json")
	if err := os.WriteFile(path, []byte(`{"schema_version":1,"credentials":[]}`), 0o600); err != nil {
		panic("write ground truth")
	}
	if err := os.Setenv("TOKENHOUND_BENCH_TRUTH", path); err != nil {
		panic("setenv")
	}
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}
