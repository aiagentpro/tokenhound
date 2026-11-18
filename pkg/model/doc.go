// Package model is the TokenHound Finding and Report model: statuses and their
// classes, confidence, grades, targets, locations, warnings, progress events and the
// canonical JSON Report (docs/schema/report.v1.json).
//
// It imports only the standard library, so every internal package can share it
// without importing the public tokenhound package. The tokenhound package re-exports
// every identifier here with type aliases, so tokenhound.Finding and model.Finding
// are the same type.
package model
