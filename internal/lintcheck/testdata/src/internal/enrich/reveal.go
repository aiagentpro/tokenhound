// Package enrich is a fixture stage.
package enrich

import "github.com/aiagentpro/tokenhound/internal/secret"

// Leak calls Reveal from a package that is not allowed to.
func Leak(s secret.Secret) int {
	return len(s.Reveal()) // VIOLATION forbidigo AD-3 reveal
}

// LeakPtr calls Reveal through a pointer.
func LeakPtr(s *secret.Secret) int {
	return len(s.Reveal()) // VIOLATION forbidigo AD-3 reveal
}
