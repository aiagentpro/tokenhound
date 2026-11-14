// Package model is a stub of the model package for the lint self-test.
package model

// Warning mirrors the report warning shape.
type Warning struct {
	Code       string
	Location   string
	DetailCode string
}
