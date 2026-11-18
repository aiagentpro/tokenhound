// Package tokenhound finds leaked AI keys, verifies them safely and prices the exposure.
//
// It is the public library API: Scan, Options, the Source constructors (Path, Staged,
// History, Since, AgentSurfaces, MachineSurfaces, ProjectSurfaces, Stdin, Reader),
// FixPlan, the Finding and Report model, the progress Event types and the sentinel
// errors. The CLI and every other front door call this package and never import the
// engine or the pipeline stages directly.
//
// A scan streams progress on Results.Events (finding-detected, location-added and
// status-updated; progress, never final) and ends at a single barrier: Results.Wait
// returns the final sorted Report and Results.Findings ranges over its findings. No
// type of this package holds key material; findings and events carry only the
// redacted form, for example "sk-pro...a1b2 (51)".
//
// The library reads no config file and no environment variable on its own (the config
// package resolves tokenhound.yaml, user config and TOKENHOUND_* variables into
// Options), and it makes network calls only to verify keys, through Options.Network.
//
// Experimental: the Go API may change in a minor release until the library gets a
// semver guarantee. The stable v1.0 contracts are the CLI verbs, flags and exit codes
// and the JSON Report (schema_version 1). See docs/library.md.
package tokenhound
