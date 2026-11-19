// Package secret is a stub of the opaque secret type for the lint self-test.
package secret

// Secret holds key material.
type Secret struct{ v string }

// New wraps key material.
func New(v string) Secret { return Secret{v: v} }

// Reveal returns the key material.
func (s Secret) Reveal() string { return s.v }

// String calls Reveal inside the defining package, which is allowed.
func (s Secret) String() string { return s.Reveal()[:0] + "redacted" }
