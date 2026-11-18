//go:build benchmark

package benchtruth

import (
	"bytes"
	"errors"
	"io"
	"os"
	"strconv"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/aiagentpro/tokenhound/docs/schema"
	"github.com/aiagentpro/tokenhound/internal/netx"
	"github.com/aiagentpro/tokenhound/internal/registry"
	"github.com/aiagentpro/tokenhound/internal/yamlschema"
)

// MaxBytes bounds the ground truth file.
const MaxBytes = 64 << 20

// Fixed messages. None quotes the file, its path or foreign error text.
const (
	msgUnset      = "set " + netx.BenchTruthEnv + " to a ground truth file (docs/benchmark.md)"
	msgUnreadable = "cannot read the ground truth file named by " + netx.BenchTruthEnv
	msgNotRegular = "the ground truth file named by " + netx.BenchTruthEnv + " is not a regular file"
	msgTooLarge   = "the ground truth file named by " + netx.BenchTruthEnv + " is larger than 64 MiB"
	msgSchema     = "the ground truth file does not match docs/schema/bench-truth.v1.json"
)

// LoadEnv loads the ground truth named by TOKENHOUND_BENCH_TRUTH (read with lookupEnv)
// and checks it against reg. Every error is a *netx.BenchTruthError with fixed text.
func LoadEnv(lookupEnv func(string) (string, bool), reg *registry.Registry) (*netx.BenchTruth, error) {
	path, _ := lookupEnv(netx.BenchTruthEnv)
	if len(bytes.TrimSpace([]byte(path))) == 0 {
		return nil, netx.NewBenchTruthError(msgUnset)
	}
	return Load(path, reg)
}

// Load reads path (a regular file of at most MaxBytes, checked before it is opened, so
// a FIFO or device never blocks), then Check.
func Load(path string, reg *registry.Registry) (*netx.BenchTruth, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return nil, netx.NewBenchTruthError(msgUnreadable)
	}
	if !fi.Mode().IsRegular() {
		return nil, netx.NewBenchTruthError(msgNotRegular)
	}
	if fi.Size() > MaxBytes {
		return nil, netx.NewBenchTruthError(msgTooLarge)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, netx.NewBenchTruthError(msgUnreadable)
	}
	defer func() { _ = f.Close() }()
	// The opened file must be the regular file that was checked.
	if ofi, err := f.Stat(); err != nil || !ofi.Mode().IsRegular() || !os.SameFile(fi, ofi) {
		return nil, netx.NewBenchTruthError(msgNotRegular)
	}
	data, err := io.ReadAll(io.LimitReader(f, MaxBytes+1))
	if err != nil {
		return nil, netx.NewBenchTruthError(msgUnreadable)
	}
	if len(data) > MaxBytes {
		return nil, netx.NewBenchTruthError(msgTooLarge)
	}
	return Check(data, reg)
}

// Check validates data against docs/schema/bench-truth.v1.json, parses it and checks
// every credential against reg: the provider exists, has a verify block, and a limits
// object with more than one entry is refused when a verify block of the provider reads
// limits from a header (a header carries one value).
func Check(data []byte, reg *registry.Registry) (*netx.BenchTruth, error) {
	if !ValidSchema(data) {
		return nil, netx.NewBenchTruthError(msgSchema)
	}
	t, err := netx.ParseBenchTruth(data)
	if err != nil {
		var te *netx.BenchTruthError
		if errors.As(err, &te) {
			return nil, te
		}
		return nil, netx.NewBenchTruthError(msgSchema)
	}
	if reg == nil {
		return nil, netx.NewBenchTruthError("the registry is unavailable to check the ground truth")
	}
	for i, a := range t.Answers() {
		at := "ground truth credentials[" + strconv.Itoa(i) + "]: "
		p, ok := reg.Provider(a.Provider)
		if !ok {
			return nil, netx.NewBenchTruthError(at + "provider is not in the registry")
		}
		blocks := verifyBlocks(p)
		if len(blocks) == 0 {
			return nil, netx.NewBenchTruthError(at + "provider has no verify block")
		}
		if len(a.Evidence.Limits) > 1 {
			for _, v := range blocks {
				if v.Extract != nil && v.Extract.Limits != nil && v.Extract.Limits.Header != "" {
					return nil, netx.NewBenchTruthError(at + "limits has more than one entry but the provider reads limits from a header")
				}
			}
		}
	}
	return t, nil
}

// verifyBlocks returns the provider's verify block and its patterns' own blocks.
func verifyBlocks(p registry.Provider) []registry.Verify {
	var out []registry.Verify
	if p.Verify != nil {
		out = append(out, *p.Verify)
	}
	for _, pt := range p.Patterns {
		if pt.Verify != nil {
			out = append(out, *pt.Verify)
		}
	}
	return out
}

// ValidSchema reports whether data is one JSON document valid against
// docs/schema/bench-truth.v1.json.
func ValidSchema(data []byte) bool {
	sch, err := yamlschema.Compile(schema.BenchTruthV1ID, schema.BenchTruthV1)
	if err != nil {
		return false
	}
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(data))
	if err != nil {
		return false
	}
	return sch.Validate(doc) == nil
}
