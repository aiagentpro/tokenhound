// Package engine wires the scan pipeline: it connects the stages (source, decode,
// detect, suppress, verify, enrich, grade, fixplan) over bounded channels, runs the
// worker pools and the single barrier after enrich, applies timeouts and sorts findings
// once. It is the only package that imports stage packages.
package engine
