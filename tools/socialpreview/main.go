// Command socialpreview renders the repository social preview, a 1280x640 PNG in the
// DESIGN.md identity (ink background, Hound amber wordmark, the headline sentence, no
// key material), with the share card's fonts and renderer, reached through
// internal/report/social (pkg/report registers it; it is not library API). The
// headline and footer live here. The output is byte-identical on every OS.
//
// By default it writes docs/media/social-preview.png. With -check it writes nothing and
// fails if the committed file differs from what it renders (CI drift check). The
// maintainer uploads the file by hand (docs/releasing.md, "Repository settings").
//
// Usage: go run ./tools/socialpreview [-check] [-o docs/media/social-preview.png]
//
// Exit codes: 0 written or up to date, 1 the committed file is missing or differs,
// 2 usage error or the file cannot be written.
package main

import (
	"bytes"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/aiagentpro/tokenhound/internal/report/social"
	// pkg/report registers the renderer with internal/report/social.
	_ "github.com/aiagentpro/tokenhound/pkg/report"
)

// Path is the committed social preview, relative to the repository root.
const Path = "docs/media/social-preview.png"

// Headline is the preview's headline sentence and PNG alt text: the README pitch. It
// holds no number and no key material.
const Headline = "Find the AI keys your coding agents have spread, see which are live and what they cost, and stop them going public."

// Footer is the line under the accent rule.
const Footer = "npx tokenhound  ·  github.com/aiagentpro/tokenhound"

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("socialpreview", flag.ContinueOnError)
	fs.SetOutput(stderr)
	check := fs.Bool("check", false, "fail if the file differs from the rendered preview; write nothing")
	out := fs.String("o", Path, "the PNG file")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 {
		_, _ = fmt.Fprintln(stderr, "usage: socialpreview [-check] [-o docs/media/social-preview.png]")
		return 2
	}
	var buf bytes.Buffer
	if social.Render(&buf, Headline, Footer) != nil {
		_, _ = fmt.Fprintln(stderr, "socialpreview: cannot render the preview")
		return 2
	}
	if *check {
		have, err := os.ReadFile(*out)
		if err != nil {
			_, _ = fmt.Fprintf(stderr, "socialpreview: %s is missing; run go run ./tools/socialpreview\n", *out)
			return 1
		}
		if !bytes.Equal(have, buf.Bytes()) {
			_, _ = fmt.Fprintf(stderr, "socialpreview: %s differs from the rendered preview; run go run ./tools/socialpreview and commit it\n", *out)
			return 1
		}
		_, _ = fmt.Fprintf(stdout, "socialpreview: %s is up to date\n", *out)
		return 0
	}
	if os.MkdirAll(filepath.Dir(*out), 0o755) != nil || os.WriteFile(*out, buf.Bytes(), 0o644) != nil {
		_, _ = fmt.Fprintf(stderr, "socialpreview: cannot write %s\n", *out)
		return 2
	}
	_, _ = fmt.Fprintf(stdout, "socialpreview: wrote %s (%dx%d, %d bytes)\n", *out, social.Width, social.Height, buf.Len())
	return 0
}
