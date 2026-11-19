// Package registry embeds the TokenHound registry data: the snapshot manifest, the
// JSON Schemas and the provider, spend and surface YAML files. It holds data only; internal/registry
// parses, validates and serves it.
//
// Directory embeds skip files whose names start with "_" or ".", so
// providers/_template.yaml, spend/_template.yaml and surfaces/_template.yaml are never
// part of the snapshot.
package registry

import "embed"

// FS holds snapshot.yaml, schema/, providers/, spend/ and surfaces/.
//
//go:embed snapshot.yaml schema providers spend surfaces
var FS embed.FS
