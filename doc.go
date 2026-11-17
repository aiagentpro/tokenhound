// Package tokenhound finds leaked AI keys, verifies them safely and prices the exposure.
//
// It is the public library API: Scan, Options, the Finding and Report model and the
// source constructors. The CLI and every other front door call this package and never
// import the engine or the pipeline stages directly.
package tokenhound
