//go:build !benchmark

package netx

import "net/http"

// transportFor returns what a checker for purpose p sends through. A default build
// always uses the real transport; the benchmark build (transport_benchmark.go) swaps
// it for an in-process responder.
func transportFor(_ Purpose, tr *http.Transport) roundTripCloser { return tr }
