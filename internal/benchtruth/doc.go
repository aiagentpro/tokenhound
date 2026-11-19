// Package benchtruth loads the ground truth file of a benchmark build (go build -tags
// benchmark, see docs/benchmark.md). Every other file of the package carries the
// benchmark build tag, so a default build holds no code from it.
package benchtruth
