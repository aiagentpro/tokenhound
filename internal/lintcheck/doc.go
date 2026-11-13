// Package lintcheck owns the lint self-test fixtures under testdata. The fixture module
// in testdata/src has one violating fixture for every forbidigo pattern and every
// depguard rule in .golangci.yml, plus allowed fixtures that must stay clean;
// scripts/lint-selftest.sh checks the hits against testdata/expect.txt.
package lintcheck
