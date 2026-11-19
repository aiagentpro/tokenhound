package report

import (
	"io"

	tokenhound "github.com/aiagentpro/tokenhound/pkg/tokenhound"
)

// FormatInfo describes one registered output format.
type FormatInfo struct {
	// Name is the --format name, one of the closed AD-10 list.
	Name string
	// File is the file name the format is written as under -o <dir>; "" means the
	// format always goes to stdout (terminal).
	File string
	// Binary says the output is not text and is never written to a terminal.
	Binary bool
}

// format is one registry entry: its description and its pure render function.
type format struct {
	FormatInfo
	render func(w io.Writer, r *tokenhound.Report, opts TerminalOptions) error
}

// formatRegistry lists every format Render implements, in the order of the closed AD-10
// list (terminal, json, csv, junit, sarif, gha, gitlab, html, card, badge, slack,
// teams, webhook). It is the only place a format is wired in: Render, the CLI's
// accepted --format values and the -o <dir> file names all read it.
//
// A reporter registers itself with one entry at its place in that order (see the
// sarif, gha, card and badge entries below).
//
// A render function is pure: its output depends only on r and opts. It writes to an
// in-memory buffer, so it returns only its own errors; Render reports write failures
// of the caller's writer as ErrWrite and writes nothing when rendering fails.
var formatRegistry = []format{
	{FormatInfo{Name: FormatTerminal}, func(w io.Writer, r *tokenhound.Report, opts TerminalOptions) error {
		_, err := io.WriteString(w, renderTerminal(r, opts))
		return err
	}},
	{FormatInfo{Name: FormatJSON, File: "tokenhound.json"}, func(w io.Writer, r *tokenhound.Report, _ TerminalOptions) error {
		b, err := renderJSON(r)
		if err != nil {
			return err
		}
		_, err = w.Write(b)
		return err
	}},
	{FormatInfo{Name: FormatSARIF, File: "tokenhound.sarif"}, func(w io.Writer, r *tokenhound.Report, _ TerminalOptions) error {
		b, err := renderSARIF(r)
		if err != nil {
			return err
		}
		_, err = w.Write(b)
		return err
	}},
	// gha takes --new-only from the terminal options.
	{FormatInfo{Name: FormatGHA, File: "tokenhound.gha.txt"}, func(w io.Writer, r *tokenhound.Report, opts TerminalOptions) error {
		_, err := io.WriteString(w, renderGHA(r, GHAOptions{NewOnly: opts.NewOnly}))
		return err
	}},
	// The card renders with no label here; RenderCard takes one.
	{FormatInfo{Name: FormatCard, File: "tokenhound.png", Binary: true}, func(w io.Writer, r *tokenhound.Report, _ TerminalOptions) error {
		return RenderCard(w, CardDataFrom(r, ""))
	}},
	{FormatInfo{Name: FormatBadge, File: "tokenhound.svg"}, func(w io.Writer, r *tokenhound.Report, _ TerminalOptions) error {
		_, err := io.WriteString(w, renderBadge(r))
		return err
	}},
}

// Formats returns the names of the formats Render implements, in documented order.
func Formats() []string {
	names := make([]string, len(formatRegistry))
	for i, f := range formatRegistry {
		names[i] = f.Name
	}
	return names
}

// Lookup returns the description of the registered format name.
func Lookup(name string) (FormatInfo, bool) {
	f, ok := lookup(name)
	return f.FormatInfo, ok
}

func lookup(name string) (format, bool) {
	for _, f := range formatRegistry {
		if f.Name == name {
			return f, true
		}
	}
	return format{}, false
}
