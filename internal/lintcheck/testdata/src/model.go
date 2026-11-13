// Package tokenhound is a stub of the root model package for the lint self-test.
package tokenhound

// Warning mirrors the report warning shape.
type Warning struct {
	Code       string
	Location   string
	DetailCode string
}
