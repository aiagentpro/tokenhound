//go:build benchmark

package cli

import (
	"errors"
	"io"
	"strings"

	"github.com/aiagentpro/tokenhound/internal/benchtruth"
	"github.com/aiagentpro/tokenhound/internal/netx"
	"github.com/aiagentpro/tokenhound/internal/registry"
)

// This file exists only in a benchmark build (go build -tags benchmark): verification
// answers come from a ground truth file instead of the providers (internal/netx
// transport_benchmark.go), and the version says so.

// benchmarkBanner is printed to stderr every time a benchmark build starts.
const benchmarkBanner = "Benchmark build: verification answers come from ground truth."

// benchmarkVersion marks the version of a benchmark build as SemVer build metadata:
// X.Y.Z+benchmark, or X.Y.Z+meta.benchmark when the version already has metadata.
func benchmarkVersion(version string) string {
	if strings.Contains(version, "+") {
		return version + ".benchmark"
	}
	return version + "+benchmark"
}

// benchmarkStart loads the ground truth named by TOKENHOUND_BENCH_TRUTH with
// internal/benchtruth (bounded regular-file read, schema, parser, and every credential
// checked against the embedded registry), hands it to netx and prints the banner. It
// runs before every command, help and version included. Any failure is one fixed line
// (no file content, no foreign error text) and no command runs.
func benchmarkStart(lookupEnv func(string) (string, bool), stderr io.Writer) *fatalError {
	reg, _, err := registry.Default()
	if err != nil || reg == nil {
		return &fatalError{msg: "embedded registry failed to load"}
	}
	truth, err := benchtruth.LoadEnv(lookupEnv, reg)
	if err != nil {
		var te *netx.BenchTruthError
		if errors.As(err, &te) {
			return &fatalError{msg: "benchmark build: " + te.Reason()}
		}
		return &fatalError{msg: "benchmark build: the ground truth file is invalid"}
	}
	netx.SetBenchTruth(truth)
	writeLine(stderr, benchmarkBanner)
	return nil
}
