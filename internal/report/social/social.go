// Package social is how tools/socialpreview reaches the share card renderer for the
// repository social preview without making it public library API (Story 4.14).
//
// pkg/report owns the fonts and the integer rasterizer that keep the share card
// byte-identical on every OS. It registers an unexported poster renderer here at
// init; a caller imports pkg/report (blank import is enough) and calls Render. The
// package imports nothing from this module, so it never widens pkg/report's imports
// beyond itself.
package social

import (
	"errors"
	"io"
)

// Width and Height are the social preview size GitHub recommends.
const (
	Width  = 1280
	Height = 640
)

// MaxHeadlineLines is the most lines the headline may wrap to at the smallest size.
const MaxHeadlineLines = 3

var (
	// ErrHeadlineTooLong: the headline needs more than MaxHeadlineLines lines.
	ErrHeadlineTooLong = errors.New("social: the headline does not fit in three lines")
	// ErrNoRenderer: pkg/report was not linked in (import it).
	ErrNoRenderer = errors.New("social: no renderer registered; import pkg/report")
)

var renderer func(w io.Writer, headline, footer string) error

// Register sets the renderer. pkg/report calls it at init.
func Register(f func(w io.Writer, headline, footer string) error) { renderer = f }

// Render writes the Width x Height PNG preview: the wordmark in Hound amber on ink,
// headline, an amber accent rule and footer. The PNG's Description text chunk is the
// headline. The output depends only on its arguments and the embedded fonts.
func Render(w io.Writer, headline, footer string) error {
	if renderer == nil {
		return ErrNoRenderer
	}
	return renderer(w, headline, footer)
}
