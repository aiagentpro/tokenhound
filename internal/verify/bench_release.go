//go:build !benchmark

package verify

import (
	"github.com/aiagentpro/tokenhound/internal/netx"
	"github.com/aiagentpro/tokenhound/internal/registry"
)

// benchHook wires the benchmark responder into a verify client. A default build has
// no responder, so it does nothing (see bench_benchmark.go).
func benchHook(*netx.Client, *registry.Registry) error { return nil }
