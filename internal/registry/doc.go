// Package registry loads and validates the provider, surface and spend registries (YAML
// validated by JSON Schema) from the embedded snapshot or a refreshed copy.
//
// Registry YAML is the only source of patterns, verify requests and links: there are
// no provider-specific code paths. Load validates a registry file system and reports
// every problem as "registry/<file>:<line>: <field>: <message>"; Default serves the
// snapshot embedded in the binary. Lookups return copies and iterate in id order.
package registry
